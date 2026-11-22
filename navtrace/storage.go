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
	"os"
	"path/filepath"
	"sync"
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
// when the process recording it exited, ends partway through a record; Load
// returns the records before it.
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
	enc := newEncoder(f)
	err = enc.encode(Record{Header: &t.Header})
	for _, r := range t.Records {
		if err == nil {
			err = enc.encode(r)
		}
	}
	if e := enc.close(); err == nil {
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
// of the server's own sessions. The store stops saving traces when they
// reach maxBytes in total.
type UploadStore struct {
	root     string
	maxBytes int64
	lg       *log.Logger

	mu    sync.Mutex
	bytes int64 // Size of the uploaded traces under root
	full  bool  // Whether the store is full, so that it says so only once
}

const uploadDirPrefix = "uploads-"

// NewUploadStore returns an UploadStore that saves traces under root until
// they hold maxBytes, counting the ones already there.
func NewUploadStore(root string, maxBytes int64, lg *log.Logger) (*UploadStore, error) {
	paths, err := filepath.Glob(filepath.Join(root, uploadDirPrefix+"*", "*"))
	if err != nil {
		return nil, err
	}
	s := &UploadStore{root: root, maxBytes: maxBytes, lg: lg}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			return nil, err
		}
		s.bytes += info.Size()
	}

	lg.Infof("Saving uploaded nav traces in %s, which holds %d MB of its %d MB limit", root, s.bytes>>20, maxBytes>>20)
	return s, nil
}

// Save saves an uploaded trace, unless the store is full or the trace is not
// one that an upload Session sends. It logs any problem.
func (s *UploadStore) Save(trace []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()

	n := int64(len(trace))
	if s.bytes+n > s.maxBytes {
		if !s.full {
			s.lg.Warnf("Nav trace upload: not saving traces, since %s holds %d MB", s.root, s.bytes>>20)
			s.full = true
		}
		return
	}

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
	s.bytes += n
	s.lg.Infof("Saved uploaded nav trace %s", path)
}
