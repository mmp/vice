// cmd/wxscrape/precip_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

func TestPrecipBatcherRetryAndMarkFetched(t *testing.T) {
	cat := newTestCategory(precipOverdue, nil, "PHL", "ZNY")

	var attempts atomic.Int32
	var mu sync.Mutex
	uploaded := make(map[string][]byte)
	upload := func(_ context.Context, objPath string, b []byte) error {
		if attempts.Add(1) < 3 {
			return errors.New("transient GCS error")
		}
		mu.Lock()
		uploaded[objPath] = slices.Clone(b)
		mu.Unlock()
		return nil
	}

	b := startPrecipBatcher(cat, upload, time.Hour, 1<<20)
	b.initialBackoff = 5 * time.Millisecond
	b.maxBackoff = 10 * time.Millisecond

	t0 := time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(30 * time.Second)
	b.add("PHL", t0, []byte("phl-gob"))
	b.add("ZNY", t1, []byte("zny-gob"))

	// Before upload succeeds, neither facility should be marked fetched.
	if _, ok := cat.sinceFetch("PHL"); ok {
		t.Fatal("PHL marked fetched before batch upload")
	}

	b.stop()

	if attempts.Load() != 3 {
		t.Errorf("attempts = %d, want 3", attempts.Load())
	}
	for _, fac := range []string{"PHL", "ZNY"} {
		if _, ok := cat.sinceFetch(fac); !ok {
			t.Errorf("%s not marked fetched after batch upload", fac)
		}
	}

	wantPath := "scrape/WX/2027-01-02T12:00:00Z.zip"
	mu.Lock()
	raw, ok := uploaded[wantPath]
	mu.Unlock()
	if !ok {
		t.Fatalf("uploaded paths = %v, want %s", slices.Collect(maps.Keys(uploaded)), wantPath)
	}

	zr, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	entries := make(map[string]string)
	for _, f := range zr.File {
		if f.Method != zip.Store {
			t.Errorf("%s: zip method = %d, want Store (%d)", f.Name, f.Method, zip.Store)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[f.Name] = string(raw)
	}
	wantEntries := map[string]string{
		"PHL/2027-01-02T12:00:00Z.gob": "phl-gob",
		"ZNY/2027-01-02T12:00:30Z.gob": "zny-gob",
	}
	if !maps.Equal(entries, wantEntries) {
		t.Errorf("zip entries = %v, want %v", entries, wantEntries)
	}
}

func TestPrecipBatcherDropsOldestWhenFull(t *testing.T) {
	cat := newTestCategory(precipOverdue, nil, "PHL", "ZNY", "ZDC")

	block := make(chan struct{})
	startedFirst := make(chan struct{}, 1)
	var mu sync.Mutex
	var paths []string
	upload := func(_ context.Context, objPath string, b []byte) error {
		select {
		case startedFirst <- struct{}{}:
		default:
		}
		<-block
		mu.Lock()
		paths = append(paths, objPath)
		mu.Unlock()
		return nil
	}

	// Cap allows only one small zip in the unsent queue while the first is uploading.
	b := startPrecipBatcher(cat, upload, time.Hour, 400)
	t0 := time.Date(2027, time.January, 2, 12, 0, 0, 0, time.UTC)

	// First batch starts uploading and blocks.
	b.add("PHL", t0, bytes.Repeat([]byte("a"), 200))
	b.flush()
	<-startedFirst

	// Second and third batches sit in unsent; third pushes queue over 400 bytes,
	// dropping the second batch.
	b.add("ZNY", t0.Add(5*time.Minute), bytes.Repeat([]byte("b"), 200))
	b.flush()
	b.add("ZDC", t0.Add(10*time.Minute), bytes.Repeat([]byte("c"), 200))
	b.flush()

	close(block)
	b.stop()

	cat.mu.Lock()
	failures := cat.failures
	cat.mu.Unlock()
	if failures != 1 {
		t.Errorf("failures = %d, want 1", failures)
	}

	wantPaths := []string{
		"scrape/WX/2027-01-02T12:00:00Z.zip",
		"scrape/WX/2027-01-02T12:10:00Z.zip",
	}
	if !slices.Equal(paths, wantPaths) {
		t.Errorf("uploaded paths = %v, want %v", paths, wantPaths)
	}
	if _, ok := cat.sinceFetch("ZNY"); ok {
		t.Error("dropped batch facility ZNY was marked fetched")
	}
	if _, ok := cat.sinceFetch("ZDC"); !ok {
		t.Error("retained batch facility ZDC was not marked fetched")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestUploadPrecipToGCSPreconditionFailed(t *testing.T) {
	var mu sync.Mutex
	objects := make(map[string][]byte)

	rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		name := r.URL.Query().Get("name")
		if name == "" {
			const key = `"name":"`
			if idx := strings.Index(string(body), key); idx >= 0 {
				rest := string(body)[idx+len(key):]
				if before, _, ok := strings.Cut(rest, "\""); ok {
					name = before
				}
			}
		}

		mu.Lock()
		_, exists := objects[name]
		if exists && r.URL.Query().Get("ifGenerationMatch") == "0" {
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusPreconditionFailed,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"error":{"code":412,"message":"Precondition Failed"}}`)),
			}, nil
		}
		objects[name] = body
		mu.Unlock()
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"name":"` + name + `","bucket":"vice-wx","generation":"1"}`)),
		}, nil
	})

	client, err := storage.NewClient(context.Background(),
		option.WithoutAuthentication(),
		option.WithHTTPClient(&http.Client{Transport: rt}))
	if err != nil {
		t.Fatalf("storage.NewClient: %v", err)
	}
	defer client.Close()

	upload := uploadPrecipToGCS(client.Bucket(bucketName))

	const objPath = "scrape/WX/2027-01-02T12:00:00Z.zip"
	if err := upload(context.Background(), objPath, []byte("zip-bytes")); err != nil {
		t.Fatalf("first upload failed: %v", err)
	}
	// Second upload of the same object hits 412 PreconditionFailed and must be
	// treated as success (idempotent retry after an uncertain error).
	if err := upload(context.Background(), objPath, []byte("zip-bytes")); err != nil {
		t.Fatalf("duplicate upload should treat 412 as success, got: %v", err)
	}

	mu.Lock()
	_, ok := objects[objPath]
	mu.Unlock()
	if !ok {
		t.Fatalf("object %s not uploaded", objPath)
	}
}
