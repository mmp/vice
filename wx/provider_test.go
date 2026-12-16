// wx/provider_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package wx

import (
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mmp/vice/log"

	"log/slog"
)

type testAtmosBackend struct {
	calls int
	t0    time.Time
	t1    time.Time
	soa   *AtmosByPointSOA
}

func (b *testAtmosBackend) getPrecip(facility string, t time.Time) ([]byte, time.Time, error) {
	return nil, time.Time{}, nil
}

func (b *testAtmosBackend) getAtmosGrid(facility string, t time.Time, station string) (*AtmosByPointSOA, time.Time, time.Time, error) {
	b.calls++
	return b.soa, b.t0, b.t1, nil
}

func TestProviderCachesAtmosGridByReturnedInterval(t *testing.T) {
	t0 := time.Date(2025, time.August, 6, 12, 0, 0, 0, time.UTC)
	backend := &testAtmosBackend{
		t0:  t0,
		t1:  t0.Add(time.Hour),
		soa: &AtmosByPointSOA{},
	}
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	provider := newProvider(lg, backend)

	if _, _, _, err := provider.GetAtmosGrid("P31", t0.Add(10*time.Minute), "KTPA"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := provider.GetAtmosGrid("P31", t0.Add(20*time.Minute), "KTPA"); err != nil {
		t.Fatal(err)
	}

	if backend.calls != 1 {
		t.Fatalf("backend calls = %d, want 1", backend.calls)
	}
}

// stalledBackend never answers, like a server on a network that has stopped
// delivering packets.
type stalledBackend struct{ unblock chan struct{} }

func (b stalledBackend) getPrecip(facility string, t time.Time) ([]byte, time.Time, error) {
	<-b.unblock
	return nil, time.Time{}, nil
}

func (b stalledBackend) getAtmosGrid(facility string, t time.Time, station string) (*AtmosByPointSOA, time.Time, time.Time, error) {
	<-b.unblock
	return nil, time.Time{}, time.Time{}, nil
}

func TestProviderGivesUpOnStalledPrecipRequest(t *testing.T) {
	lg := &log.Logger{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// The provider's cache runs a goroutine that never exits, which synctest
	// does not allow.
	provider := newProvider(lg, nil)

	synctest.Test(t, func(t *testing.T) {
		backend := stalledBackend{unblock: make(chan struct{})}
		defer close(backend.unblock)
		provider.backend = backend

		start := time.Now()
		if _, _, err := provider.GetPrecip("P31", start); err == nil {
			t.Errorf("expected an error from the resources fallback")
		}
		// The client gives up on the local server after 5s.
		if d := time.Since(start); d != backendFallbackTimeout {
			t.Errorf("GetPrecip took %s", d)
		}
	})
}

// testStore is an ObjectStore whose objects hold their own paths.
type testStore struct{}

func (testStore) GetReader(path string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(path)), nil
}

func TestGCSPrecipHoldsImageThroughGaps(t *testing.T) {
	t0 := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	gapStart, gapEnd := t0.Add(2*time.Hour), t0.Add(5*time.Hour)
	times := timesEvery(t0, t0.Add(8*time.Hour), 5*time.Minute, gapStart, gapEnd)
	precip, err := MakeManifestFromMap(map[string][]time.Time{"P31": times})
	if err != nil {
		t.Fatal(err)
	}
	g := &gcsBackend{gcsClient: testStore{}, precipManifest: precip}

	if _, _, err := g.getPrecip("P31", t0.Add(-time.Minute)); err == nil {
		t.Errorf("expected an error before the data")
	}

	for _, tc := range []struct {
		t         time.Time
		wantImage time.Time
		wantNext  time.Time
	}{
		{t0, t0, t0.Add(5 * time.Minute)}, // on an image
		{t0.Add(7 * time.Minute), t0.Add(5 * time.Minute), t0.Add(10 * time.Minute)},
		{gapStart.Add(2 * time.Hour), gapStart.Add(-5 * time.Minute), gapEnd},
		{t0.Add(8 * time.Hour), t0.Add(8 * time.Hour), noNextTime},  // the last image
		{t0.Add(10 * time.Hour), t0.Add(8 * time.Hour), noNextTime}, // after the data
	} {
		encoded, next, err := g.getPrecip("P31", tc.t)
		if err != nil {
			t.Fatalf("%s: %v", tc.t, err)
		}
		if want := BuildObjectPath("precip", "P31", tc.wantImage); string(encoded) != want || !next.Equal(tc.wantNext) {
			t.Errorf("%s: got %q, next %s; want %q, next %s", tc.t, encoded, next, want, tc.wantNext)
		}
	}
}
