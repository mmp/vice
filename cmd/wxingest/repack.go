// cmd/wxingest/repack.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mmp/vice/util"
	"golang.org/x/sync/errgroup"
)

// repackStartMonth is the earliest month probed under archive/WX/; wxscrape
// began writing there in August 2025.
var repackStartMonth = time.Date(2025, time.January, 1, 0, 0, 0, 0, time.UTC)

// repackReadAhead is the sliding range-read buffer size used while streaming
// repacked zips during -verify.
const repackReadAhead = 4 << 20

// repackRadar repacks legacy archive/WX/<FAC>/<time>.gob objects into
// per-facility-month uncompressed zips under archive/radar/<FAC>-<YYYY-MM>.zip,
// or verifies existing repacked zips against archive/WX/ when verify is true.
func repackRadar(sb StorageBackend, verify bool) error {
	return repackRadarThrough(sb, verify, time.Now().UTC())
}

func repackRadarThrough(sb StorageBackend, verify bool, now time.Time) error {
	prefixes, err := sb.ListPrefixes("archive/WX/")
	if err != nil {
		return fmt.Errorf("listing archive/WX/ prefixes: %w", err)
	}
	var facilities []string
	for _, p := range prefixes {
		fac := strings.TrimSuffix(strings.TrimPrefix(p, "archive/WX/"), "/")
		if fac != "" {
			facilities = append(facilities, fac)
		}
	}
	slices.Sort(facilities)

	existingZips, err := sb.List("archive/radar/")
	if err != nil {
		return fmt.Errorf("listing archive/radar/: %w", err)
	}

	var months []string
	endMonth := time.Date(now.UTC().Year(), now.UTC().Month(), 1, 0, 0, 0, 0, time.UTC)
	for m := repackStartMonth; !m.After(endMonth); m = m.AddDate(0, 1, 0) {
		months = append(months, m.Format("2006-01"))
	}

	type shard struct {
		facility string
		ym       string
	}
	var shards []shard
	for _, fac := range facilities {
		for _, ym := range months {
			if shardOwns(fac + "-" + ym) {
				shards = append(shards, shard{facility: fac, ym: ym})
			}
		}
	}

	LogInfo("repackradar (verify=%v): %d facilities, %d owned facility-months", verify, len(facilities), len(shards))

	if verify {
		return verifyRepackedRadar(sb, facilities, existingZips, func() []struct{ facility, ym string } {
			out := make([]struct{ facility, ym string }, len(shards))
			for i, s := range shards {
				out[i] = struct{ facility, ym string }{s.facility, s.ym}
			}
			return out
		}())
	}

	var repacked, skipped, totalObjs, totalBytes atomic.Int64
	readSem := make(chan struct{}, max(*nWorkers, 1))
	var eg errgroup.Group
	eg.SetLimit(4)

	for _, s := range shards {
		eg.Go(func() error {
			zipPath := fmt.Sprintf("archive/radar/%s-%s.zip", s.facility, s.ym)
			if sz, ok := existingZips[zipPath]; ok && sz > 0 {
				skipped.Add(1)
				return nil
			}

			nObj, nBytes, err := repackFacilityMonth(sb, s.facility, s.ym, zipPath, readSem)
			if err != nil {
				return fmt.Errorf("%s: %w", zipPath, err)
			}
			if nObj == 0 {
				return nil
			}
			repacked.Add(1)
			totalObjs.Add(nObj)
			totalBytes.Add(nBytes)
			LogInfo("Repacked %s: %d objects, %s", zipPath, nObj, util.ByteCount(nBytes))
			return nil
		})
	}

	err = eg.Wait()
	LogInfo("Repack complete: %d zips written (%d objects, %s), %d already complete and skipped",
		repacked.Load(), totalObjs.Load(), util.ByteCount(totalBytes.Load()), skipped.Load())
	return err
}

func repackFacilityMonth(sb StorageBackend, facility, ym, zipPath string, readSem chan struct{}) (int64, int64, error) {
	prefix := fmt.Sprintf("archive/WX/%s/%s", facility, ym)
	objs, err := sb.List(prefix)
	if err != nil {
		return 0, 0, fmt.Errorf("listing %s: %w", prefix, err)
	}
	if len(objs) == 0 {
		return 0, 0, nil
	}

	paths := slices.Sorted(maps.Keys(objs))

	type entry struct {
		name string
		raw  []byte
	}
	entriesCh := make(chan entry, 32)

	pr, pw := io.Pipe()
	zipDone := make(chan error, 1)
	go func() {
		zw := zip.NewWriter(pw)
		var err error
		for e := range entriesCh {
			if err != nil {
				continue
			}
			h := &zip.FileHeader{
				Name:   e.name,
				Method: zip.Store,
			}
			var w io.Writer
			if w, err = zw.CreateHeader(h); err == nil {
				_, err = w.Write(e.raw)
			}
		}
		if err == nil {
			err = zw.Close()
		}
		pw.CloseWithError(err)
		zipDone <- err
	}()

	var storedBytes int64
	storeDone := make(chan error, 1)
	go func() {
		var err error
		storedBytes, err = sb.Store(zipPath, pr)
		pr.CloseWithError(err)
		storeDone <- err
	}()

	readCtx, cancelReads := context.WithCancel(context.Background())
	defer cancelReads()

	var readEG errgroup.Group
	for _, p := range paths {
		readEG.Go(func() error {
			select {
			case readSem <- struct{}{}:
			case <-readCtx.Done():
				return readCtx.Err()
			}
			defer func() { <-readSem }()

			b, err := readWithRetry(sb, p)
			if err != nil {
				cancelReads()
				return fmt.Errorf("reading %s: %w", p, err)
			}

			name := strings.TrimPrefix(p, "archive/WX/")
			select {
			case entriesCh <- entry{name: name, raw: b}:
				return nil
			case <-readCtx.Done():
				return readCtx.Err()
			}
		})
	}

	readErr := readEG.Wait()
	if readErr != nil {
		// Abort the pipe before closing entriesCh so Store fails rather than
		// committing an incomplete zip.
		pw.CloseWithError(readErr)
		close(entriesCh)
		<-zipDone
		<-storeDone
		return 0, 0, readErr
	}

	close(entriesCh)
	if err := errors.Join(<-zipDone, <-storeDone); err != nil {
		return 0, 0, err
	}

	return int64(len(paths)), storedBytes, nil
}

func verifyRepackedRadar(sb StorageBackend, facilities []string, existingZips map[string]int64,
	shards []struct{ facility, ym string }) error {
	var errMu sync.Mutex
	var errs []error
	recordErr := func(err error) {
		LogError("verify: %v", err)
		errMu.Lock()
		errs = append(errs, err)
		errMu.Unlock()
	}

	// Ensure no objects predate repackStartMonth for owned facilities.
	startStr := repackStartMonth.Format("2006-01")
	var preEG errgroup.Group
	preEG.SetLimit(16)
	for _, fac := range facilities {
		if !shardOwns(fac) {
			continue
		}
		preEG.Go(func() error {
			prefix := "archive/WX/" + fac + "/"
			early, err := sb.ListRange(prefix, "", prefix+startStr)
			if err != nil {
				recordErr(fmt.Errorf("listing pre-%s objects for %s: %w", startStr, fac, err))
				return nil
			}
			if len(early) > 0 {
				recordErr(fmt.Errorf("%s has %d archive/WX/ objects before %s", fac, len(early), startStr))
			}
			return nil
		})
	}
	preEG.Wait()

	var verifiedZips, verifiedEntries atomic.Int64
	var eg errgroup.Group
	eg.SetLimit(min(max(*nWorkers, 1), 8))

	for _, s := range shards {
		eg.Go(func() error {
			prefix := fmt.Sprintf("archive/WX/%s/%s", s.facility, s.ym)
			objs, err := sb.ListWithCRC(prefix)
			if err != nil {
				recordErr(fmt.Errorf("listing %s: %w", prefix, err))
				return nil
			}
			if len(objs) == 0 {
				return nil
			}

			zipPath := fmt.Sprintf("archive/radar/%s-%s.zip", s.facility, s.ym)
			zipSize, ok := existingZips[zipPath]
			if !ok {
				recordErr(fmt.Errorf("%s missing (%d objects in %s)", zipPath, len(objs), prefix))
				return nil
			}

			ra := newRemoteRangeReaderAt(sb, zipPath, zipSize, repackReadAhead)
			zr, err := zip.NewReader(ra, zipSize)
			if err != nil {
				recordErr(fmt.Errorf("%s: open zip: %w", zipPath, err))
				return nil
			}

			expected := make(map[string]ListedObject, len(objs))
			for p, obj := range objs {
				expected[strings.TrimPrefix(p, "archive/WX/")] = obj
			}

			seen := make(map[string]struct{}, len(zr.File))
			h := crc32.New(crc32cTable)
			for _, f := range zr.File {
				if _, dup := seen[f.Name]; dup {
					recordErr(fmt.Errorf("%s: duplicate entry %s", zipPath, f.Name))
					continue
				}
				seen[f.Name] = struct{}{}
				want, ok := expected[f.Name]
				if !ok {
					recordErr(fmt.Errorf("%s: unexpected entry %s not in archive/WX/", zipPath, f.Name))
					continue
				}
				if int64(f.UncompressedSize64) != want.Size {
					recordErr(fmt.Errorf("%s (%s): size %d != archive/WX/ size %d",
						zipPath, f.Name, f.UncompressedSize64, want.Size))
					continue
				}

				rc, err := f.Open()
				if err != nil {
					recordErr(fmt.Errorf("%s (%s): open: %w", zipPath, f.Name, err))
					continue
				}
				h.Reset()
				_, copyErr := io.Copy(h, rc)
				closeErr := rc.Close()
				if err := errors.Join(copyErr, closeErr); err != nil {
					recordErr(fmt.Errorf("%s (%s): read/zip CRC failed: %w", zipPath, f.Name, err))
					continue
				}
				if got := h.Sum32(); got != want.CRC32C {
					recordErr(fmt.Errorf("%s (%s): CRC32C %08x != archive/WX/ CRC32C %08x",
						zipPath, f.Name, got, want.CRC32C))
				}
			}
			for name := range expected {
				if _, ok := seen[name]; !ok {
					recordErr(fmt.Errorf("%s: missing entry %s", zipPath, name))
				}
			}

			verifiedZips.Add(1)
			verifiedEntries.Add(int64(len(zr.File)))
			return nil
		})
	}
	eg.Wait()

	LogInfo("Verify summary: %d zips verified (%d entries checked against archive/WX/ CRC32C), %d errors",
		verifiedZips.Load(), verifiedEntries.Load(), len(errs))
	if len(errs) > 0 {
		return fmt.Errorf("verification failed with %d errors", len(errs))
	}
	return nil
}

// remoteRangeReaderAt satisfies io.ReaderAt over StorageBackend.OpenRange using
// a sliding cache window. The first read near the end of the file fetches the
// tail window (covering a zip central directory in one request); sequential
// reads from the start fetch forward chunkSize windows.
type remoteRangeReaderAt struct {
	sb        StorageBackend
	path      string
	size      int64
	chunkSize int64

	mu       sync.Mutex
	bufStart int64
	buf      []byte
}

func newRemoteRangeReaderAt(sb StorageBackend, path string, size, chunkSize int64) *remoteRangeReaderAt {
	return &remoteRangeReaderAt{
		sb:        sb,
		path:      path,
		size:      size,
		chunkSize: chunkSize,
	}
}

func (r *remoteRangeReaderAt) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 || off > r.size {
		return 0, io.EOF
	}
	if off == r.size {
		return 0, io.EOF
	}

	total := 0
	for total < len(p) && off+int64(total) < r.size {
		cur := off + int64(total)
		r.mu.Lock()
		if cur < r.bufStart || cur >= r.bufStart+int64(len(r.buf)) {
			fetchStart := cur
			fetchLen := max(r.chunkSize, int64(len(p)-total))
			// When zip.NewReader probes the tail for the central directory,
			// anchor the window to the end of the object so one request covers it.
			if r.size-cur <= r.chunkSize {
				fetchStart = max(int64(0), r.size-r.chunkSize)
				fetchLen = r.size - fetchStart
			}
			if fetchStart+fetchLen > r.size {
				fetchLen = r.size - fetchStart
			}

			rc, err := r.sb.OpenRange(r.path, fetchStart, fetchLen)
			if err != nil {
				r.mu.Unlock()
				return total, err
			}
			chunk, err := io.ReadAll(rc)
			rc.Close()
			if err != nil {
				r.mu.Unlock()
				return total, err
			}
			r.bufStart = fetchStart
			r.buf = chunk
		}

		avail := r.buf[cur-r.bufStart:]
		n := copy(p[total:], avail)
		r.mu.Unlock()
		total += n
		if n == 0 {
			return total, io.ErrUnexpectedEOF
		}
	}

	if total < len(p) {
		return total, io.EOF
	}
	return total, nil
}
