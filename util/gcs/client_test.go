// util/gcs/client_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package gcs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type roundTripper func(*http.Request) (*http.Response, error)

func (f roundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Create asks GCS to create the object only if it does not exist, and
// reports an object that does exist with ErrExists.
func TestCreate(t *testing.T) {
	status := http.StatusOK
	var got *http.Request
	var body string
	c := &Client{
		bucket: "vice-archive",
		ctx:    context.Background(),
		httpClient: &http.Client{Transport: roundTripper(func(r *http.Request) (*http.Response, error) {
			got = r
			b, err := io.ReadAll(r.Body)
			body = string(b)
			return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("")), Request: r}, err
		})},
	}

	if err := c.Create("vice/navtraces/a b.jsonl.gz", []byte("trace")); err != nil {
		t.Fatal(err)
	}
	q := got.URL.Query()
	if got.Method != "POST" || got.URL.Path != "/upload/storage/v1/b/vice-archive/o" ||
		q.Get("name") != "vice/navtraces/a b.jsonl.gz" || q.Get("ifGenerationMatch") != "0" ||
		q.Get("uploadType") != "media" || body != "trace" {
		t.Errorf("request %s %s with body %q", got.Method, got.URL, body)
	}

	status = http.StatusPreconditionFailed
	if err := c.Create("x", nil); !errors.Is(err, ErrExists) {
		t.Errorf("got %v for an object that exists, want ErrExists", err)
	}
	status = http.StatusForbidden
	if err := c.Create("x", nil); err == nil || errors.Is(err, ErrExists) {
		t.Errorf("got %v for a refused upload", err)
	}
}
