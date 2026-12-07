// videomaps/library.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package videomaps

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/mmp/vice/util"
	"github.com/vmihailenco/msgpack/v5"
)

// ---------- on-wire types -----------------------------------------------

// mapLibraryMagic is the 4-byte file header. The digit is the single
// version indicator for the on-disk format — bumping it (and the file
// header's structure / geometry payload shape together) makes old
// loaders fail with a clear error.
const mapLibraryMagic = "VMV3"

// wireFileHeader is the msgpack-encoded header block that immediately
// follows the magic + header length. It contains only metadata; the
// geometry payloads live in the flate-compressed region after it and
// are addressed by (GeomOffset, GeomLen).
type wireFileHeader struct {
	STARSMaps  []wireSTARSEntry `msgpack:"s"`
	ERAMGroups []wireERAMGroup  `msgpack:"e"`
}

type wireSTARSEntry struct {
	Name       string `msgpack:"n"`
	Label      string `msgpack:"l"`
	Id         int    `msgpack:"i"`
	Group      uint8  `msgpack:"g"`
	Category   int8   `msgpack:"c"`
	Color      uint8  `msgpack:"co"`
	GeomOffset uint32 `msgpack:"o"`
	GeomLen    uint32 `msgpack:"sz"`
}

type wireERAMGroup struct {
	Name       string          `msgpack:"n"`
	LabelLine1 string          `msgpack:"l1"`
	LabelLine2 string          `msgpack:"l2"`
	BCGNames   []string        `msgpack:"b"`
	Maps       []wireERAMEntry `msgpack:"m"`

	// Base geometry for the group, drawn unconditionally.
	BaseGeomOffset uint32 `msgpack:"bo,omitempty"`
	BaseGeomLen    uint32 `msgpack:"bz,omitempty"`
}

type wireERAMEntry struct {
	LabelLine1 string `msgpack:"l1"`
	LabelLine2 string `msgpack:"l2"`
	GeomOffset uint32 `msgpack:"o"`
	GeomLen    uint32 `msgpack:"sz"`
}

// ---------- LibrarySpec: metadata-only loader -----------------------------

// LibrarySpec carries everything server startup needs to validate
// scenario references without touching the geometry region. It also
// remembers the underlying file so callers can compute Hash() lazily.
type LibrarySpec struct {
	header     *wireFileHeader
	filesystem fs.FS
	filename   string
}

// HasMap returns true if name matches a STARS map's Name, or matches
// the combined label of any ERAM map within any group. An empty name
// never matches, so the unlabeled placeholders that hold empty
// filter-menu slots' positions stay invisible to name lookup.
func (s *LibrarySpec) HasMap(name string) bool {
	if s == nil || s.header == nil || name == "" {
		return false
	}
	for _, m := range s.header.STARSMaps {
		if m.Name == name {
			return true
		}
	}
	for _, g := range s.header.ERAMGroups {
		for _, m := range g.Maps {
			if combineLabels(m.LabelLine1, m.LabelLine2) == name {
				return true
			}
		}
	}
	return false
}

// STARSMapId returns the STARS DCB Id for the named map. Returns 0 if
// the name is unknown or the map has no DCB Id assigned (0 is the
// sentinel for "no Id" since STARS commands reject Id 0 anyway).
func (s *LibrarySpec) STARSMapId(name string) int {
	if s == nil || s.header == nil {
		return 0
	}
	for _, m := range s.header.STARSMaps {
		if m.Name == name {
			return m.Id
		}
	}
	return 0
}

// HasMapGroup returns true if name matches an ERAM group's name.
func (s *LibrarySpec) HasMapGroup(name string) bool {
	if s == nil || s.header == nil {
		return false
	}
	for _, g := range s.header.ERAMGroups {
		if g.Name == name {
			return true
		}
	}
	return false
}

// Hash returns a hash of the underlying video map file.
func (s *LibrarySpec) Hash() ([]byte, error) {
	if s == nil {
		return nil, errors.New("nil LibrarySpec")
	}
	f, err := s.filesystem.Open(s.filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return util.Hash(f)
}

// LoadLibrarySpec opens a video map file and decodes only the metadata
// header, leaving the flate-compressed geometry region untouched.
func LoadLibrarySpec(path string) (*LibrarySpec, error) {
	filesystem := mapLibraryFS(path)
	f, err := filesystem.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	hdr, err := readMapLibraryHeaderOnly(f)
	if err != nil {
		return nil, err
	}

	return &LibrarySpec{
		header:     hdr,
		filesystem: filesystem,
		filename:   path,
	}, nil
}

// readMapLibraryHeaderOnly reads just the magic + headerLen + header msgpack
// from f and stops without slurping the geometry region. Used by
// LoadLibrarySpec so server startup / lint cost is proportional to the
// header size rather than the (multi-MB) compressed geometry that follows.
func readMapLibraryHeaderOnly(f fs.File) (*wireFileHeader, error) {
	var prefix [8]byte
	if _, err := io.ReadFull(f, prefix[:]); err != nil {
		return nil, fmt.Errorf("video map: short prefix: %w", err)
	}
	if string(prefix[:4]) != mapLibraryMagic {
		return nil, fmt.Errorf("video map: wrong magic %q (expected %q); "+
			"re-import with the latest version of cmd/crc2vice",
			prefix[:4], mapLibraryMagic)
	}
	headerLen := binary.LittleEndian.Uint32(prefix[4:8])
	headerBytes := make([]byte, headerLen)
	if _, err := io.ReadFull(f, headerBytes); err != nil {
		return nil, fmt.Errorf("video map: short header: %w", err)
	}
	hdr := &wireFileHeader{}
	if err := msgpack.Unmarshal(headerBytes, hdr); err != nil {
		return nil, fmt.Errorf("video map: header decode: %w", err)
	}
	return hdr, nil
}

// ---------- LoadLibrary: full load ---------------------------------

func LoadLibrary(path string) (*Library, error) {
	filesystem := mapLibraryFS(path)
	f, err := filesystem.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	contents, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return decodeMapLibrary(contents, path)
}

// decodeMapLibrary turns a complete video map file into a Library. Split out
// of LoadLibrary so tests can decode from memory through exactly the same
// code the loader uses rather than a parallel copy of it. path is only used in
// error messages.
func decodeMapLibrary(contents []byte, path string) (*Library, error) {
	hdr, body, err := parseMapLibraryHeader(contents)
	if err != nil {
		return nil, err
	}

	// Decompress the geometry region.
	fr := flate.NewReader(bytes.NewReader(body))
	defer fr.Close()
	geom, err := io.ReadAll(fr)
	if err != nil {
		return nil, fmt.Errorf("video map %s: geometry decompress: %w", path, err)
	}

	lib := &Library{
		Maps:          make(map[string]STARSMap, len(hdr.STARSMaps)),
		ERAMMapGroups: make(map[string]ERAMMapGroup, len(hdr.ERAMGroups)),
	}

	for _, e := range hdr.STARSMaps {
		lines, symbols, labels, err := decodeGeometry(geom, e.GeomOffset, e.GeomLen)
		if err != nil {
			return nil, fmt.Errorf("video map %s: STARS %q: %w", path, e.Name, err)
		}
		lib.Maps[e.Name] = STARSMap{
			Name:     e.Name,
			Label:    e.Label,
			Id:       e.Id,
			Group:    int(e.Group),
			Category: int(e.Category),
			Color:    int(e.Color),
			Lines:    lines,
			Symbols:  symbols,
			Labels:   labels,
		}
	}

	for _, g := range hdr.ERAMGroups {
		group := ERAMMapGroup{
			Name:       g.Name,
			LabelLine1: g.LabelLine1,
			LabelLine2: g.LabelLine2,
			BCGNames:   g.BCGNames,
			Maps:       make([]ERAMMap, len(g.Maps)),
		}
		for i, m := range g.Maps {
			lines, symbols, labels, err := decodeGeometry(geom, m.GeomOffset, m.GeomLen)
			if err != nil {
				return nil, fmt.Errorf("video map %s: ERAM %s/%s: %w",
					path, g.Name, combineLabels(m.LabelLine1, m.LabelLine2), err)
			}
			group.Maps[i] = ERAMMap{
				LabelLine1: m.LabelLine1,
				LabelLine2: m.LabelLine2,
				Lines:      lines,
				Symbols:    symbols,
				Labels:     labels,
			}
		}
		if g.BaseGeomLen > 0 {
			lines, symbols, labels, err := decodeGeometry(geom, g.BaseGeomOffset, g.BaseGeomLen)
			if err != nil {
				return nil, fmt.Errorf("video map %s: ERAM %s base map: %w", path, g.Name, err)
			}
			group.BaseMap = ERAMMap{Lines: lines, Symbols: symbols, Labels: labels}
		}
		lib.ERAMMapGroups[g.Name] = group
	}

	return lib, nil
}

// HashCheckLoadLibrary loads the file only if its hash matches.
func HashCheckLoadLibrary(path string, wantHash []byte) (*Library, error) {
	filesystem := mapLibraryFS(path)
	f, err := filesystem.Open(path)
	if err != nil {
		return nil, err
	}
	gotHash, herr := util.Hash(f)
	f.Close()
	if herr != nil {
		return nil, herr
	}
	if !bytesEqual(gotHash, wantHash) {
		return nil, errors.New("hash mismatch")
	}
	return LoadLibrary(path)
}

// parseMapLibraryHeader runs the magic/length/msgpack validation against
// an in-memory slice and returns the decoded header along with the
// remaining bytes (the flate-compressed geometry region).
func parseMapLibraryHeader(contents []byte) (*wireFileHeader, []byte, error) {
	if len(contents) < 8 {
		return nil, nil, errors.New("video map file too short")
	}
	if string(contents[:4]) != mapLibraryMagic {
		return nil, nil, fmt.Errorf("video map: wrong magic %q (expected %q); "+
			"re-import with cmd/crc2vice or convert with cmd/upgradevideomap",
			contents[:4], mapLibraryMagic)
	}
	headerLen := binary.LittleEndian.Uint32(contents[4:8])
	if uint64(headerLen)+8 > uint64(len(contents)) {
		return nil, nil, errors.New("video map: header length out of bounds")
	}
	hdr := &wireFileHeader{}
	if err := msgpack.Unmarshal(contents[8:8+headerLen], hdr); err != nil {
		return nil, nil, fmt.Errorf("video map: header decode: %w", err)
	}
	body := contents[8+headerLen:]
	return hdr, body, nil
}

// ---------- SaveLibrary: write path --------------------------------

// SaveLibrary encodes a library to the wire format and writes it
// to w. Iteration order over the input maps is deterministic (sorted by
// name) so files re-import bit-stable across runs.
func SaveLibrary(w io.Writer, lib *Library) error {
	// First pass: assemble the geometry blob region, recording offsets.
	var geom bytes.Buffer

	hdr := wireFileHeader{}

	for m := range util.SortedMapValues(lib.Maps) {
		offset := uint32(geom.Len())
		payload := encodeGeometry(m.Lines, m.Symbols, m.Labels)
		geom.Write(payload)
		hdr.STARSMaps = append(hdr.STARSMaps, wireSTARSEntry{
			Name:       m.Name,
			Label:      m.Label,
			Id:         m.Id,
			Group:      uint8(m.Group),
			Category:   int8(m.Category),
			Color:      uint8(m.Color),
			GeomOffset: offset,
			GeomLen:    uint32(len(payload)),
		})
	}

	for g := range util.SortedMapValues(lib.ERAMMapGroups) {
		wg := wireERAMGroup{
			Name:       g.Name,
			LabelLine1: g.LabelLine1,
			LabelLine2: g.LabelLine2,
			BCGNames:   g.BCGNames,
			Maps:       make([]wireERAMEntry, len(g.Maps)),
		}
		for i, m := range g.Maps {
			offset := uint32(geom.Len())
			payload := encodeGeometry(m.Lines, m.Symbols, m.Labels)
			geom.Write(payload)
			wg.Maps[i] = wireERAMEntry{
				LabelLine1: m.LabelLine1,
				LabelLine2: m.LabelLine2,
				GeomOffset: offset,
				GeomLen:    uint32(len(payload)),
			}
		}
		if !g.BaseMap.IsEmpty() {
			offset := uint32(geom.Len())
			payload := encodeGeometry(g.BaseMap.Lines, g.BaseMap.Symbols, g.BaseMap.Labels)
			geom.Write(payload)
			wg.BaseGeomOffset = offset
			wg.BaseGeomLen = uint32(len(payload))
		}
		hdr.ERAMGroups = append(hdr.ERAMGroups, wg)
	}

	// Marshal the header and flate-compress the geometry region.
	headerBytes, err := msgpack.Marshal(&hdr)
	if err != nil {
		return fmt.Errorf("video map header encode: %w", err)
	}

	var compressed bytes.Buffer
	zw, err := flate.NewWriter(&compressed, flate.BestCompression)
	if err != nil {
		return err
	}
	if _, err := zw.Write(geom.Bytes()); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}

	// Write [magic][headerLen][header][geometryFlate].
	if _, err := w.Write([]byte(mapLibraryMagic)); err != nil {
		return err
	}
	var hdrLen [4]byte
	binary.LittleEndian.PutUint32(hdrLen[:], uint32(len(headerBytes)))
	if _, err := w.Write(hdrLen[:]); err != nil {
		return err
	}
	if _, err := w.Write(headerBytes); err != nil {
		return err
	}
	if _, err := w.Write(compressed.Bytes()); err != nil {
		return err
	}
	return nil
}

// ---------- helpers ----------------------------------------------------

func mapLibraryFS(path string) fs.FS {
	if filepath.IsAbs(path) {
		return util.RootFS{}
	}
	return util.GetResourcesFS()
}

func combineLabels(a, b string) string {
	a = strings.TrimSpace(a)
	b = strings.TrimSpace(b)
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + " " + b
}

func bytesEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// PrintLibrary prints a table of the maps in the given file.
func PrintLibrary(path string, e *util.ErrorLogger) {
	vmf, err := LoadLibrary(path)
	if err != nil {
		e.Error(err)
		return
	}

	if len(vmf.Maps) > 0 {
		fmt.Printf("STARS MAPS\n")
		fmt.Printf("%5s\t%20s\t%s\n", "Id", "Label", "Name")
		for m := range util.SortedMapValues(vmf.Maps) {
			fmt.Printf("%5d\t%20s\t%s\n", m.Id, m.Label, m.Name)
		}
	}

	if len(vmf.ERAMMapGroups) > 0 {
		fmt.Printf("\nERAM GROUPS\n")
		for g := range util.SortedMapValues(vmf.ERAMMapGroups) {
			fmt.Printf("  %s (%s / %s)\n", g.Name, g.LabelLine1, g.LabelLine2)
			if !g.BaseMap.IsEmpty() {
				fmt.Printf("    [base map: %d lines, %d symbols, %d labels]\n",
					len(g.BaseMap.Lines), len(g.BaseMap.Symbols), len(g.BaseMap.Labels))
			}
			for i, m := range g.Maps {
				fmt.Printf("    %2d  %s\n", i+1, m.Label())
			}
			fmt.Printf("\n")
		}
	}
}
