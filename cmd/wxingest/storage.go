// cmd/wxingest/storage.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"maps"
	"os"
	fpath "path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"cloud.google.com/go/storage"
	"github.com/klauspost/compress/zstd"
	"github.com/mmp/vice/util"
	"github.com/vmihailenco/msgpack/v5"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

// ListedObject holds the size and GCS CRC32C checksum returned by a bucket
// listing.
type ListedObject struct {
	Size   int64
	CRC32C uint32
}

var crc32cTable = crc32.MakeTable(crc32.Castagnoli)

// StorageBackend abstracts the object store. List and ChanList match their
// path against object names as a literal prefix, so callers should include a
// trailing slash to enumerate a single "directory": "atmos/" then does not
// also match "atmos-avg/...".
type StorageBackend interface {
	List(path string) (map[string]int64, error)
	ListFrom(path, startOffset string) (map[string]int64, error)
	ListRange(path, startOffset, endOffset string) (map[string]int64, error)
	ListWithCRC(path string) (map[string]ListedObject, error)
	ListPrefixes(prefix string) ([]string, error)
	ChanList(ctx context.Context, path string, ch chan<- string) error
	OpenRead(path string) (io.ReadCloser, error)
	OpenRange(path string, offset, length int64) (io.ReadCloser, error)
	ReadObject(path string, result any) error
	Store(path string, r io.Reader) (int64, error)
	StoreObject(path string, object any) (int64, error)
	Copy(dst, src string) error
	Delete(path string) error
	Close()
}

// Pool a limited number of them to keep memory use under control.
var zstdEncoders chan *zstd.Encoder

func initZstdEncoders() {
	nenc := runtime.GOMAXPROCS(0)
	zstdEncoders = make(chan *zstd.Encoder, nenc)
	for range nenc {
		ze, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression), zstd.WithEncoderConcurrency(1))
		if err != nil {
			panic(err)
		}
		zstdEncoders <- ze
	}
}

// encodeObject msgpack encodes and zstd compresses object into memory; a
// pooled encoder is held only for the duration of compression so that slow
// uploads don't limit concurrency.
func encodeObject(object any) ([]byte, error) {
	zw := <-zstdEncoders
	defer func() { zstdEncoders <- zw }()

	var buf bytes.Buffer
	zw.Reset(&buf)
	if err := msgpack.NewEncoder(zw).Encode(object); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type SinkWriter struct{}

func (w *SinkWriter) Write(b []byte) (int, error) {
	return len(b), nil
}

type DryRunBackend struct {
	g StorageBackend // for read-only operations
}

func (d DryRunBackend) List(path string) (map[string]int64, error) {
	return d.g.List(path)
}

func (d DryRunBackend) ListFrom(path, startOffset string) (map[string]int64, error) {
	return d.g.ListFrom(path, startOffset)
}

func (d DryRunBackend) ListRange(path, startOffset, endOffset string) (map[string]int64, error) {
	return d.g.ListRange(path, startOffset, endOffset)
}

func (d DryRunBackend) ListWithCRC(path string) (map[string]ListedObject, error) {
	return d.g.ListWithCRC(path)
}

func (d DryRunBackend) ListPrefixes(prefix string) ([]string, error) {
	return d.g.ListPrefixes(prefix)
}

func (d DryRunBackend) ChanList(ctx context.Context, path string, ch chan<- string) error {
	return d.g.ChanList(ctx, path, ch)
}

func (d DryRunBackend) OpenRead(path string) (io.ReadCloser, error) {
	return d.g.OpenRead(path)
}

func (d DryRunBackend) OpenRange(path string, offset, length int64) (io.ReadCloser, error) {
	return d.g.OpenRange(path, offset, length)
}

func (d DryRunBackend) ReadObject(path string, result any) error {
	return d.g.ReadObject(path, result)
}

func (d DryRunBackend) Store(path string, r io.Reader) (int64, error) {
	return io.Copy(&SinkWriter{}, r)
}

func (d DryRunBackend) StoreObject(path string, object any) (int64, error) {
	b, err := encodeObject(object)
	if err != nil {
		return 0, err
	}
	return int64(len(b)), nil
}

func (d DryRunBackend) Copy(dst, src string) error { return nil }

func (d DryRunBackend) Delete(path string) error { return nil }

func (d DryRunBackend) Close() {}

type GCSBackend struct {
	ctx       context.Context
	client    *storage.Client
	bucket    *storage.BucketHandle
	listOps   atomic.Int64
	insertOps atomic.Int64
	deleteOps atomic.Int64
}

func MakeGCSBackend(bucketName string) (StorageBackend, error) {
	// Use VICE_GCS_CREDENTIALS when set; otherwise fall back to Application
	// Default Credentials (e.g. the attached service account on Cloud Run).
	var opts []option.ClientOption
	if credsJSON := os.Getenv("VICE_GCS_CREDENTIALS"); credsJSON != "" {
		opts = append(opts, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(credsJSON)))
	}

	client, err := storage.NewClient(context.Background(), opts...)
	if err != nil {
		return nil, err
	}
	// By default the client only retries idempotent operations, which
	// excludes writes, copies, and deletes without preconditions. Ours are
	// safe to repeat, and retrying with backoff is how GCS expects clients to
	// handle 429s while a bucket scales up to a burst of Cloud Run tasks.
	client.SetRetry(storage.WithPolicy(storage.RetryAlways))

	return &GCSBackend{
		ctx:    context.Background(),
		client: client,
		bucket: client.Bucket(bucketName),
	}, nil
}

func (g *GCSBackend) List(path string) (map[string]int64, error) {
	return g.ListRange(path, "", "")
}

func (g *GCSBackend) ListFrom(path, startOffset string) (map[string]int64, error) {
	return g.ListRange(path, startOffset, "")
}

func (g *GCSBackend) ListRange(path, startOffset, endOffset string) (map[string]int64, error) {
	query := storage.Query{
		Projection:  storage.ProjectionNoACL,
		Prefix:      path,
		StartOffset: startOffset,
		EndOffset:   endOffset,
	}

	it := g.bucket.Objects(g.ctx, &query)
	pager := iterator.NewPager(it, 1000, "")

	m := make(map[string]int64)
	for {
		var objects []*storage.ObjectAttrs
		pageToken, err := pager.NextPage(&objects)
		if err != nil {
			return nil, err
		}

		g.listOps.Add(1)

		for _, obj := range objects {
			if obj.Name != path { // don't return the root ~folder
				m[obj.Name] = obj.Size
			}
		}

		if pageToken == "" {
			break
		}
	}

	return m, nil
}

func (g *GCSBackend) ListWithCRC(path string) (map[string]ListedObject, error) {
	query := storage.Query{
		Projection: storage.ProjectionNoACL,
		Prefix:     path,
	}

	it := g.bucket.Objects(g.ctx, &query)
	pager := iterator.NewPager(it, 1000, "")

	m := make(map[string]ListedObject)
	for {
		var objects []*storage.ObjectAttrs
		pageToken, err := pager.NextPage(&objects)
		if err != nil {
			return nil, err
		}

		g.listOps.Add(1)

		for _, obj := range objects {
			if obj.Name != path {
				m[obj.Name] = ListedObject{Size: obj.Size, CRC32C: obj.CRC32C}
			}
		}

		if pageToken == "" {
			break
		}
	}

	return m, nil
}

func (g *GCSBackend) ListPrefixes(prefix string) ([]string, error) {
	query := storage.Query{
		Projection: storage.ProjectionNoACL,
		Prefix:     prefix,
		Delimiter:  "/",
	}

	it := g.bucket.Objects(g.ctx, &query)
	pager := iterator.NewPager(it, 1000, "")

	var prefixes []string
	for {
		var objects []*storage.ObjectAttrs
		pageToken, err := pager.NextPage(&objects)
		if err != nil {
			return nil, err
		}

		g.listOps.Add(1)

		for _, obj := range objects {
			if obj.Prefix != "" {
				prefixes = append(prefixes, obj.Prefix)
			}
		}

		if pageToken == "" {
			break
		}
	}

	slices.Sort(prefixes)
	return prefixes, nil
}

func (g *GCSBackend) ChanList(ctx context.Context, path string, ch chan<- string) error {
	query := storage.Query{
		Projection: storage.ProjectionNoACL,
		Prefix:     path,
	}

	it := g.bucket.Objects(ctx, &query)
	pager := iterator.NewPager(it, 1000, "")

	for {
		var objects []*storage.ObjectAttrs
		pageToken, err := pager.NextPage(&objects)
		if err != nil {
			return err
		}

		g.listOps.Add(1)

		for _, obj := range objects {
			if obj.Name != path { // don't return the root ~folder
				select {
				case <-ctx.Done():
					return ctx.Err()
				case ch <- obj.Name:
				}
			}
		}

		if pageToken == "" {
			return nil
		}
	}
}

func (g *GCSBackend) OpenRead(path string) (io.ReadCloser, error) {
	return g.bucket.Object(path).NewReader(g.ctx)
}

func (g *GCSBackend) OpenRange(path string, offset, length int64) (io.ReadCloser, error) {
	return g.bucket.Object(path).NewRangeReader(g.ctx, offset, length)
}

func (g *GCSBackend) ReadObject(path string, result any) error {
	r, err := g.OpenRead(path)
	if err != nil {
		return err
	}
	defer r.Close()

	zr, err := zstd.NewReader(r)
	if err != nil {
		return err
	}
	defer zr.Close()

	return msgpack.NewDecoder(zr).Decode(result)
}

func (g *GCSBackend) Store(path string, r io.Reader) (int64, error) {
	g.insertOps.Add(1)

	wCtx, cancel := context.WithCancel(g.ctx)
	defer cancel()

	objw := g.bucket.Object(path).NewWriter(wCtx)
	n, err := io.Copy(objw, r)
	if err != nil {
		return n, err
	}
	return n, objw.Close()
}

func (g *GCSBackend) StoreObject(path string, object any) (int64, error) {
	b, err := encodeObject(object)
	if err != nil {
		return 0, err
	}
	return g.Store(path, bytes.NewReader(b))
}

func (g *GCSBackend) Copy(dst, src string) error {
	g.insertOps.Add(1)
	_, err := g.bucket.Object(dst).CopierFrom(g.bucket.Object(src)).Run(g.ctx)
	return err
}

func (g *GCSBackend) Delete(path string) error {
	if !strings.HasPrefix(path, "scrape/") {
		return errors.New("Can only delete from scrape/")
	}
	g.deleteOps.Add(1)
	return g.bucket.Object(path).Delete(g.ctx)
}

func (g *GCSBackend) Close() { g.client.Close() }

func (g *GCSBackend) ReportClassAOperations() {
	list := g.listOps.Load()
	insert := g.insertOps.Load()
	del := g.deleteOps.Load()
	total := list + insert
	cost := float32(total) / 1000 * 0.005
	LogInfo("GCS Class A operations: %d list, %d insert, %d total (~$%.02f); %d delete (free)", list, insert, total, cost, del)
}

///////////////////////////////////////////////////////////////////////////

// TrackingBackend wraps a StorageBackend and tracks bytes uploaded/downloaded
type TrackingBackend struct {
	sb   StorageBackend
	up   atomic.Int64
	down atomic.Int64
}

func NewTrackingBackend(sb StorageBackend) *TrackingBackend {
	return &TrackingBackend{sb: sb}
}

func (t *TrackingBackend) List(path string) (map[string]int64, error) {
	return t.sb.List(path)
}

func (t *TrackingBackend) ListFrom(path, startOffset string) (map[string]int64, error) {
	return t.sb.ListFrom(path, startOffset)
}

func (t *TrackingBackend) ListRange(path, startOffset, endOffset string) (map[string]int64, error) {
	return t.sb.ListRange(path, startOffset, endOffset)
}

func (t *TrackingBackend) ListWithCRC(path string) (map[string]ListedObject, error) {
	return t.sb.ListWithCRC(path)
}

func (t *TrackingBackend) ListPrefixes(prefix string) ([]string, error) {
	return t.sb.ListPrefixes(prefix)
}

func (t *TrackingBackend) ChanList(ctx context.Context, path string, ch chan<- string) error {
	return t.sb.ChanList(ctx, path, ch)
}

func (t *TrackingBackend) OpenRead(path string) (io.ReadCloser, error) {
	rc, err := t.sb.OpenRead(path)
	if err != nil {
		return nil, err
	}
	// Wrap the reader to count bytes
	return &countingReadCloser{
		ReadCloser: rc,
		n:          &t.down,
	}, nil
}

func (t *TrackingBackend) OpenRange(path string, offset, length int64) (io.ReadCloser, error) {
	rc, err := t.sb.OpenRange(path, offset, length)
	if err != nil {
		return nil, err
	}
	return &countingReadCloser{
		ReadCloser: rc,
		n:          &t.down,
	}, nil
}

func (t *TrackingBackend) ReadObject(path string, result any) error {
	// We don't need to track bytes for ReadObject since it uses OpenRead internally
	// and OpenRead already tracks the bytes
	return t.sb.ReadObject(path, result)
}

func (t *TrackingBackend) Store(path string, r io.Reader) (int64, error) {
	// Wrap the reader to count bytes
	cr := &countingReader{
		Reader: r,
		n:      &t.up,
	}
	n, err := t.sb.Store(path, cr)
	return n, err
}

func (t *TrackingBackend) StoreObject(path string, object any) (int64, error) {
	n, err := t.sb.StoreObject(path, object)
	if err == nil {
		t.up.Add(n)
	}
	return n, err
}

func (t *TrackingBackend) Copy(dst, src string) error {
	// Server-side copy; no bytes are transferred through this process.
	return t.sb.Copy(dst, src)
}

func (t *TrackingBackend) Delete(path string) error {
	return t.sb.Delete(path)
}

func (t *TrackingBackend) Close() {
	t.sb.Close()
}

func (t *TrackingBackend) MergeStats(other *TrackingBackend) {
	t.up.Add(other.up.Load())
	t.down.Add(other.down.Load())
}

func (t *TrackingBackend) ReportStats() {
	upBytes := t.up.Load()
	downBytes := t.down.Load()
	LogInfo("Transfer statistics: uploaded %s, downloaded %s, total %s",
		util.ByteCount(upBytes),
		util.ByteCount(downBytes),
		util.ByteCount(upBytes+downBytes))
}

// countingReader wraps an io.Reader and counts bytes read
type countingReader struct {
	io.Reader
	n *atomic.Int64
}

func (cr *countingReader) Read(p []byte) (n int, err error) {
	n, err = cr.Reader.Read(p)
	cr.n.Add(int64(n))
	return n, err
}

// countingReadCloser wraps an io.ReadCloser and counts bytes read
type countingReadCloser struct {
	io.ReadCloser
	n *atomic.Int64
}

func (trc *countingReadCloser) Read(p []byte) (n int, err error) {
	n, err = trc.ReadCloser.Read(p)
	trc.n.Add(int64(n))
	return n, err
}

///////////////////////////////////////////////////////////////////////////
// LocalBackend - writes files to a local directory

// LocalBackend writes to a local directory and reads what it has written
// from there, and everything else from GCS.
type LocalBackend struct {
	dir         string
	gcsForReads StorageBackend // for read operations (downloading HRRR, etc.)
	totalBytes  atomic.Int64
	totalFiles  atomic.Int64
	bytesPerFac sync.Map // facilityID -> *atomic.Int64
}

func MakeLocalBackend(dir string, gcsForReads StorageBackend) (*LocalBackend, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create output directory %s: %w", dir, err)
	}
	return &LocalBackend{
		dir:         dir,
		gcsForReads: gcsForReads,
	}, nil
}

func (l *LocalBackend) List(path string) (map[string]int64, error) {
	return l.ListRange(path, "", "")
}

func (l *LocalBackend) ListFrom(path, startOffset string) (map[string]int64, error) {
	return l.ListRange(path, startOffset, "")
}

func (l *LocalBackend) ListRange(path, startOffset, endOffset string) (map[string]int64, error) {
	m, err := l.gcsForReads.ListRange(path, startOffset, endOffset)
	if err != nil {
		return nil, err
	}
	maps.Copy(m, l.listLocal(path, startOffset, endOffset))
	return m, nil
}

func (l *LocalBackend) ListWithCRC(path string) (map[string]ListedObject, error) {
	m, err := l.gcsForReads.ListWithCRC(path)
	if err != nil {
		return nil, err
	}
	for rel := range l.listLocal(path, "", "") {
		if b, err := os.ReadFile(fpath.Join(l.dir, rel)); err == nil {
			m[rel] = ListedObject{Size: int64(len(b)), CRC32C: crc32.Checksum(b, crc32cTable)}
		}
	}
	return m, nil
}

func (l *LocalBackend) ListPrefixes(prefix string) ([]string, error) {
	return l.gcsForReads.ListPrefixes(prefix)
}

// listLocal returns the files written under path, which may be a prefix of
// their names, with their sizes, in [startOffset, endOffset). Like GCS's
// listing, it leaves out a file named the path itself.
func (l *LocalBackend) listLocal(path, startOffset, endOffset string) map[string]int64 {
	m := make(map[string]int64)
	fpath.WalkDir(l.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := fpath.Rel(l.dir, p)
		if err != nil {
			return nil
		}
		if rel = fpath.ToSlash(rel); strings.HasPrefix(rel, path) && rel != path && rel >= startOffset &&
			(endOffset == "" || rel < endOffset) {
			if info, err := d.Info(); err == nil {
				m[rel] = info.Size()
			}
		}
		return nil
	})
	return m
}

func (l *LocalBackend) ChanList(ctx context.Context, path string, ch chan<- string) error {
	local := l.listLocal(path, "", "")
	for p := range local {
		ch <- p
	}

	gcsCh := make(chan string)
	errCh := make(chan error, 1)
	go func() {
		errCh <- l.gcsForReads.ChanList(ctx, path, gcsCh)
		close(gcsCh)
	}()
	for p := range gcsCh {
		if _, ok := local[p]; !ok {
			ch <- p
		}
	}
	return <-errCh
}

func (l *LocalBackend) OpenRead(path string) (io.ReadCloser, error) {
	if f, err := os.Open(fpath.Join(l.dir, path)); err == nil {
		return f, nil
	}
	return l.gcsForReads.OpenRead(path)
}

func (l *LocalBackend) OpenRange(path string, offset, length int64) (io.ReadCloser, error) {
	if f, err := os.Open(fpath.Join(l.dir, path)); err == nil {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
		if length < 0 {
			return f, nil
		}
		return struct {
			io.Reader
			io.Closer
		}{io.LimitReader(f, length), f}, nil
	}
	return l.gcsForReads.OpenRange(path, offset, length)
}

func (l *LocalBackend) ReadObject(path string, result any) error {
	b, err := os.ReadFile(fpath.Join(l.dir, path))
	if err != nil {
		return l.gcsForReads.ReadObject(path, result)
	}
	zr, err := zstd.NewReader(bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer zr.Close()
	return msgpack.NewDecoder(zr).Decode(result)
}

func (l *LocalBackend) Store(path string, r io.Reader) (int64, error) {
	fullPath := fpath.Join(l.dir, path)
	if err := os.MkdirAll(fpath.Dir(fullPath), 0755); err != nil {
		return 0, err
	}

	f, err := os.Create(fullPath)
	if err != nil {
		return 0, err
	}
	defer f.Close()

	n, err := io.Copy(f, r)
	if err != nil {
		return n, err
	}

	l.totalBytes.Add(n)
	l.totalFiles.Add(1)
	return n, nil
}

func (l *LocalBackend) StoreObject(path string, object any) (int64, error) {
	b, err := encodeObject(object)
	if err != nil {
		return 0, err
	}

	fullPath := fpath.Join(l.dir, path)
	if err := os.MkdirAll(fpath.Dir(fullPath), 0755); err != nil {
		return 0, err
	}
	if err := os.WriteFile(fullPath, b, 0644); err != nil {
		return 0, err
	}

	n := int64(len(b))
	l.totalBytes.Add(n)
	l.totalFiles.Add(1)

	// Track per-facility bytes from path like "atmos/ZDC/2026-01-28T00:00:00Z.msgpack.zst"
	parts := strings.Split(path, "/")
	if len(parts) >= 2 {
		facilityID := parts[1]
		counter, _ := l.bytesPerFac.LoadOrStore(facilityID, &atomic.Int64{})
		counter.(*atomic.Int64).Add(n)
	}

	return n, nil
}

func (l *LocalBackend) Copy(dst, src string) error {
	return nil // no-op for local backend, like Delete
}

func (l *LocalBackend) Delete(path string) error {
	return nil // no-op for local backend
}

func (l *LocalBackend) Close() {
	if l.gcsForReads != nil {
		l.gcsForReads.Close()
	}
}

func (l *LocalBackend) ReportStats() {
	LogInfo("Local output statistics: %d files, %s total",
		l.totalFiles.Load(), util.ByteCount(l.totalBytes.Load()))

	// Report per-facility sizes
	type facSize struct {
		id   string
		size int64
	}
	var sizes []facSize
	l.bytesPerFac.Range(func(key, value any) bool {
		sizes = append(sizes, facSize{id: key.(string), size: value.(*atomic.Int64).Load()})
		return true
	})

	// Sort by size descending
	slices.SortFunc(sizes, func(a, b facSize) int {
		return int(b.size - a.size)
	})

	LogInfo("Per-facility sizes:")
	for _, fs := range sizes {
		LogInfo("  %s: %s", fs.id, util.ByteCount(fs.size))
	}
}
