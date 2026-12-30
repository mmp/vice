// wx/manifest.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/mmp/vice/util"
	"github.com/vmihailenco/msgpack/v5"
)

// ManifestFilename is the standard filename for int64-based compressed manifests
const ManifestFilename = "manifest-int64time.msgpack.zst"

// METARStationsPath is where, in the weather bucket, wxscrape keeps the
// stations that it fetches METAR from.
const METARStationsPath = "scrape/metar-stations.txt"

// RawManifest is the underlying storage format for manifests.
// It maps facility identifiers to compressed, delta-encoded int64 Unix timestamps.
type RawManifest map[string][]byte

// Manifest represents a weather data manifest that maps facilities to
// compressed timestamps. The manifest provides efficient access to available
// data timestamps for each location.
type Manifest struct {
	// data maps facility identifiers to compressed, delta-encoded int64 timestamps
	data RawManifest
}

// NewManifest creates an empty manifest
func NewManifest() *Manifest {
	return &Manifest{data: make(RawManifest)}
}

// MakeManifest creates a manifest from raw manifest data.
// This is useful when loading data from storage systems.
func MakeManifest(data RawManifest) *Manifest {
	return &Manifest{data: data}
}

func MakeManifestFromMap(m map[string][]time.Time) (*Manifest, error) {
	manifest := NewManifest()
	for facility, times := range m {
		if err := manifest.SetFacilityTimestamps(facility, times); err != nil {
			return nil, err
		}
	}
	return manifest, nil
}

// SetFacilityTimestamps stores timestamps for a facility (TRACON or ARTCC).
func (m *Manifest) SetFacilityTimestamps(facilityID string, times []time.Time) error {
	timestamps := util.UnixTimestamps(times)

	// Sort and compress
	slices.Sort(timestamps)
	compressed, err := compressTimestamps(timestamps)
	if err != nil {
		return err
	}

	m.data[facilityID] = compressed
	return nil
}

// LoadManifest reads a manifest from an io.Reader.
// The manifest format is msgpack-encoded RawManifest, compressed with zstd.
func LoadManifest(r io.Reader) (*Manifest, error) {
	zr, err := zstd.NewReader(r)
	if err != nil {
		return nil, fmt.Errorf("failed to create zstd reader: %w", err)
	}
	defer zr.Close()

	var data RawManifest
	if err := msgpack.NewDecoder(zr).Decode(&data); err != nil {
		return nil, fmt.Errorf("failed to decode manifest: %w", err)
	}

	return MakeManifest(data), nil
}

// Save writes the manifest to an io.Writer in the standard format
// (msgpack + zstd compression)
func (m *Manifest) Save(w io.Writer) error {
	zw, err := zstd.NewWriter(w, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		return fmt.Errorf("failed to create zstd writer: %w", err)
	}
	defer zw.Close()

	if err := msgpack.NewEncoder(zw).Encode(m.data); err != nil {
		return fmt.Errorf("failed to encode manifest: %w", err)
	}

	if err := zw.Close(); err != nil {
		return fmt.Errorf("failed to close zstd writer: %w", err)
	}

	return nil
}

// RemoveFacility removes the facility and its timestamps.
func (m *Manifest) RemoveFacility(facilityID string) {
	delete(m.data, facilityID)
}

// Filter returns a new manifest containing only timestamps for which keep
// returns true, along with whether any timestamps were dropped. Facilities
// with no remaining timestamps are omitted.
func (m *Manifest) Filter(keep func(time.Time) bool) (*Manifest, bool, error) {
	filtered := NewManifest()
	changed := false
	for _, facility := range m.Facilities() {
		times, ok := m.GetTimestamps(facility)
		if !ok {
			continue
		}
		kept := util.FilterSlice(times, keep)
		if len(kept) != len(times) {
			changed = true
		}
		if len(kept) > 0 {
			if err := filtered.SetFacilityTimestamps(facility, kept); err != nil {
				return nil, false, err
			}
		}
	}
	return filtered, changed, nil
}

// GetTimestamps retrieves and decompresses the timestamps for a specific facility.
// Returns nil, false if the facility is not in the manifest.
func (m *Manifest) GetTimestamps(identifier string) ([]time.Time, bool) {
	compressed, ok := m.data[identifier]
	if !ok {
		return nil, false
	}

	timestamps, err := decompressTimestamps(compressed)
	if err != nil {
		return nil, false
	}
	return util.TimesFromUnixTimestamps(timestamps), true
}

// RawManifest returns the underlying RawManifest for compatibility with
// storage systems that need the raw format.
func (m *Manifest) RawManifest() RawManifest {
	return maps.Clone(m.data)
}

// Facilities returns a sorted list of all facility identifiers in the manifest.
func (m *Manifest) Facilities() []string {
	return util.SortedMapKeys(m.data)
}

// Count returns the number of facilities in the manifest
func (m *Manifest) Count() int {
	return len(m.data)
}

// TotalEntries returns the total number of timestamp entries across all facilities
func (m *Manifest) TotalEntries() int {
	total := 0
	for facility := range m.data {
		times, ok := m.GetTimestamps(facility)
		if ok {
			total += len(times)
		}
	}
	return total
}

// ParseWeatherObjectPath extracts the facility identifier and timestamp
// from a weather data object path.
// Expected format: "FACILITY/2025-08-06T03:00:00Z.msgpack.zst"
func ParseWeatherObjectPath(relativePath string) (identifier string, timestamp int64, err error) {
	parts := strings.Split(relativePath, "/")
	if len(parts) != 2 {
		return "", 0, fmt.Errorf("unexpected path format: %s (expected FACILITY/timestamp.msgpack.zst)", relativePath)
	}

	identifier = parts[0]
	timestampStr := strings.TrimSuffix(parts[1], ".msgpack.zst")

	t, err := time.Parse(time.RFC3339, timestampStr)
	if err != nil {
		return "", 0, fmt.Errorf("failed to parse timestamp from %s: %w", timestampStr, err)
	}

	return identifier, t.Unix(), nil
}

// All paths returned here flow into fs.FS lookups (which require "/") or
// GCS object names (also "/"), so use path.Join, not filepath.Join — the
// latter produces backslashes on Windows and breaks both consumers.

// BuildObjectPath constructs a weather data object path from a prefix, identifier, and timestamp.
// Returns a path in the format: "prefix/identifier/{RFC3339 time}.msgpack.zst"
func BuildObjectPath(prefix, identifier string, t time.Time) string {
	return path.Join(prefix, identifier, t.UTC().Format(time.RFC3339)+".msgpack.zst")
}

// ManifestPath returns the full path to a manifest file for a given prefix
func ManifestPath(prefix string) string {
	return path.Join(prefix, ManifestFilename)
}

// AtmosSeriesPath returns the path to the object holding all of a facility's
// averaged vertical profiles as an AtmosByTimeSOA--the same thing, in the
// same format, as the facility's bundled resources/wx/atmos file.
func AtmosSeriesPath(facility string) string {
	return path.Join("atmos-series", facility+".msgpack.zst")
}

// compressTimestamps delta-encodes and flate-compresses a slice of int64 timestamps.
// Returns the compressed bytes suitable for storage.
func compressTimestamps(timestamps []int64) ([]byte, error) {
	// Delta-encode the timestamps
	deltaEncoded := util.DeltaEncode(timestamps)

	// Compress with flate
	var buf bytes.Buffer
	fw, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}

	// Write the delta-encoded timestamps using binary encoding
	if err := binary.Write(fw, binary.LittleEndian, deltaEncoded); err != nil {
		return nil, err
	}

	if err := fw.Close(); err != nil {
		return nil, err
	}

	return buf.Bytes(), nil
}

// decompressTimestamps decompresses flate-compressed, delta-encoded int64 timestamps.
// Returns the original int64 timestamps.
func decompressTimestamps(compressed []byte) ([]int64, error) {
	// Decompress with flate
	fr := flate.NewReader(bytes.NewReader(compressed))
	defer fr.Close()

	// Read all decompressed data first to determine length
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, fr); err != nil {
		return nil, err
	}

	data := buf.Bytes()
	if len(data)%8 != 0 {
		return nil, fmt.Errorf("invalid decompressed data length: %d (expected multiple of 8)", len(data))
	}

	// Read int64 slice using binary encoding
	numInts := len(data) / 8
	deltaEncoded := make([]int64, numInts)
	reader := bytes.NewReader(data)
	if err := binary.Read(reader, binary.LittleEndian, deltaEncoded); err != nil {
		return nil, err
	}

	// Delta-decode
	timestamps := util.DeltaDecode(deltaEncoded)

	return timestamps, nil
}
