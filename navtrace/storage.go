// navtrace/storage.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package navtrace

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mmp/vice/log"
)

// Trace is a whole trace in memory: its header and the records after it,
// as a Writer writes them and Load reads them.
type Trace struct {
	Header  Header
	Records []Record // what follows the header, in order
}

// Load reads the trace at path. A trace whose Writer never finished it, as
// when the process recording it exited, can end partway through a record;
// Load returns the records before it. CompressUnfinished makes such a trace
// one that Load reads.
func Load(path string) (*Trace, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gz, err := gzip.NewReader(bufio.NewReader(f))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	t, err := decode(gz)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

// decode reads the JSON lines of a trace, returning the records before one
// that is cut off.
func decode(r io.Reader) (*Trace, error) {
	dec := json.NewDecoder(r)

	var first Record
	if err := dec.Decode(&first); err != nil {
		return nil, err
	}
	if first.Header == nil {
		return nil, errors.New("doesn't start with a header")
	}
	t := &Trace{Header: *first.Header}
	if t.Header.Version != FormatVersion {
		return nil, fmt.Errorf("trace format version %d; this reads version %d", t.Header.Version, FormatVersion)
	}

	for {
		var r Record
		err := dec.Decode(&r)
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return t, nil
		} else if err != nil {
			return nil, err
		}
		t.Records = append(t.Records, r)
	}
}

// maxUploadBytes bounds the size of an uploaded trace once it is
// decompressed. An hour's flight takes about 1 MB.
const maxUploadBytes = 16 << 20

// saveUpload saves a trace that a Session uploaded into dir, named as a
// Session names its files, and returns its path. It refuses a trace that
// isn't complete, that a human controller didn't command, or that is
// larger than maxUploadBytes decompressed.
func saveUpload(dir string, trace []byte) (string, error) {
	gz, err := gzip.NewReader(bytes.NewReader(trace))
	if err != nil {
		return "", err
	}
	lines, err := io.ReadAll(io.LimitReader(gz, maxUploadBytes+1))
	if err != nil {
		return "", err
	} else if len(lines) > maxUploadBytes {
		return "", fmt.Errorf("trace is larger than %d bytes", maxUploadBytes)
	}

	t, err := decode(bytes.NewReader(lines))
	if err != nil {
		return "", err
	} else if t.End() == nil {
		return "", errors.New("trace has no end")
	} else if !t.HumanControlled() {
		return "", errors.New("no human controller commanded the aircraft")
	}

	f, path, err := createTraceFile(dir, t.Header.Facility, t.Header.Callsign, t.Header.Recorded, HumanExt)
	if err != nil {
		return "", err
	}
	_, err = f.Write(trace)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		os.Remove(path)
		return "", err
	}
	return path, nil
}

// Save writes the trace to path, replacing any file there. It writes a
// temporary file first so that a reader never sees a partly written trace.
func (t *Trace) Save(path string) error {
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	enc := newEncoder(gz)
	err = enc.encode(Record{Header: &t.Header})
	for _, r := range t.Records {
		if err == nil {
			err = enc.encode(r)
		}
	}
	if e := enc.flush(); err == nil {
		err = e
	}
	if e := gz.Close(); err == nil {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

// CompressUnfinished compresses the traces below root that a process was
// still writing when it exited, and removes their uncompressed files. It
// takes every uncompressed trace to be one of those, so it must not be called
// while a Session writes below root.
func CompressUnfinished(root string) error {
	var c compressor
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, unfinishedExt) {
			return err
		}
		if err := c.compressUnfinished(path); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func (c *compressor) compressUnfinished(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	// A file that the process didn't write a whole header to holds nothing
	// to keep.
	var first Record
	if json.NewDecoder(f).Decode(&first) == nil && first.Header != nil {
		_, err = c.compressFile(f, filepath.Dir(path), first.Header, Ext)
	}
	f.Close()
	if err != nil {
		return err
	}
	return os.Remove(path)
}

// End returns the trace's end record, or nil if the trace was never finished.
func (t *Trace) End() *End {
	if n := len(t.Records); n > 0 && t.Records[n-1].End != nil {
		return t.Records[n-1].End
	}
	return nil
}

// HumanControlled reports whether a human controller gave the aircraft any
// command.
func (t *Trace) HumanControlled() bool {
	if e := t.End(); e != nil {
		return e.human()
	}
	for _, r := range t.Records {
		if r.Command != nil && r.Command.Human {
			return true
		}
	}
	return false
}

// UploadStore saves the traces that local sims upload to a server. Each UTC
// day's traces go in their own directory under root, beside the directories
// of the server's own sessions.
type UploadStore struct {
	root     string
	finished func(path string) // may be nil
	lg       *log.Logger
}

const uploadDirPrefix = "uploads-"

// NewUploadStore returns an UploadStore that saves traces under root. If
// finished is not nil, the store passes it the path of each trace that it
// saves, and finished may remove the trace.
func NewUploadStore(root string, finished func(path string), lg *log.Logger) *UploadStore {
	lg.Infof("Saving uploaded nav traces in %s", root)
	return &UploadStore{root: root, finished: finished, lg: lg}
}

// Save saves an uploaded trace, unless it is not one that an upload Session
// sends. It logs any problem.
func (s *UploadStore) Save(trace []byte) {
	dir := filepath.Join(s.root, uploadDirPrefix+time.Now().UTC().Format("2006-01-02"))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.lg.Warnf("Nav trace upload: %v", err)
		return
	}
	path, err := saveUpload(dir, trace)
	if err != nil {
		s.lg.Warnf("Nav trace upload: %v", err)
		return
	}
	s.lg.Infof("Saved uploaded nav trace %s", path)
	if s.finished != nil {
		s.finished(path)
	}
}
