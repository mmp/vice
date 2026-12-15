// cmd/checkwx/main.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

// checkwx reports the weather that the scenarios use but that resources/wx
// lacks, as happens when scenarios are added without re-running the weather
// pipeline. It is run from the top of the repository and reads the stations
// that wxscrape fetches from the weather bucket, with the credentials in
// VICE_GCS_CREDENTIALS if it is set.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/log"
	"github.com/mmp/vice/scenario"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"cloud.google.com/go/storage"
	"google.golang.org/api/option"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	scraped, err := scrapedMETARStations()
	if err != nil {
		return err
	}

	db.InitDB()
	fac, err := scenario.WXFacilities(log.New(false, "warn", ""))
	if err != nil {
		return err
	}

	bundled, err := wx.METARAirports()
	if err != nil {
		return err
	}

	atmos, err := readBundledManifest("atmos")
	if err != nil {
		return err
	}
	precip, err := readBundledManifest("precip")
	if err != nil {
		return err
	}

	// wxpackage bundles the METAR of the towered airports and of the
	// scenarios' IFR airports, those that wxscrape fetches, whether for
	// themselves or for a substitute.
	airports := slices.Clone(fac.Airports)
	for icao := range db.DB.Airports {
		if db.DB.HasTower(icao) {
			airports = append(airports, string(icao))
		}
	}
	slices.Sort(airports)
	airports = slices.Compact(airports)
	airports = util.FilterSlice(airports, func(ap string) bool {
		if donor, ok := wx.METARSubstitutes[ap]; ok {
			ap = donor
		}
		return slices.Contains(scraped, ap)
	})
	missingMETAR := util.FilterSlice(airports, func(ap string) bool {
		_, ok := slices.BinarySearch(bundled, av.ICAOAirportCode(ap))
		return !ok
	})

	facilities := slices.Concat(fac.TRACONs, fac.ARTCCs)
	missingAtmos := util.FilterSlice(facilities, func(f string) bool {
		_, ok := atmos.GetTimestamps(f)
		return !ok
	})
	missingPrecip := util.FilterSlice(facilities, func(f string) bool {
		_, ok := precip.GetTimestamps(f)
		return !ok
	})
	// Sims can only start on days that have both.
	noDays := util.FilterSlice(facilities, func(f string) bool { return len(wx.FacilityTimeIntervals(f)) == 0 })

	if len(missingMETAR) == 0 && len(missingAtmos) == 0 && len(missingPrecip) == 0 && len(noDays) == 0 {
		fmt.Printf("resources/wx has METAR for all %d fetched towered and scenario IFR airports and atmospheric data and radar for all %d facilities\n",
			len(airports), len(facilities))
		return nil
	}

	msg := "resources/wx is missing weather that the scenarios use; run cmd/wxingest/cloudrun/run.sh to update it"
	if len(missingMETAR) > 0 {
		msg += "\n  METAR: " + strings.Join(missingMETAR, " ")
	}
	if len(missingAtmos) > 0 {
		msg += "\n  atmospheric data: " + strings.Join(missingAtmos, " ")
	}
	if len(missingPrecip) > 0 {
		msg += "\n  radar: " + strings.Join(missingPrecip, " ")
	}
	if len(noDays) > 0 {
		msg += "\n  days with both atmospheric data and radar: " + strings.Join(noDays, " ")
	}
	return errors.New(msg)
}

// scrapedMETARStations returns the stations that wxscrape fetches METAR from,
// from the weather bucket.
func scrapedMETARStations() ([]string, error) {
	ctx := context.Background()
	var opts []option.ClientOption
	if creds := os.Getenv("VICE_GCS_CREDENTIALS"); creds != "" {
		opts = append(opts, option.WithAuthCredentialsJSON(option.ServiceAccount, []byte(creds)))
	}
	client, err := storage.NewClient(ctx, opts...)
	if err != nil {
		return nil, err
	}
	defer client.Close()

	r, err := client.Bucket("vice-wx").Object(wx.METARStationsPath).NewReader(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", wx.METARStationsPath, err)
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", wx.METARStationsPath, err)
	}
	return strings.Fields(string(b)), nil
}

// readBundledManifest loads the manifest that resources/wx has for prefix.
func readBundledManifest(prefix string) (*wx.Manifest, error) {
	r, err := readBundled(wx.ManifestPath(prefix))
	if err != nil {
		return nil, err
	}
	m, err := wx.LoadManifest(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", wx.ManifestPath(prefix), err)
	}
	return m, nil
}

// readBundled returns a reader for the file at path within resources/wx.
func readBundled(path string) (*bytes.Reader, error) {
	b, err := fs.ReadFile(util.GetResourcesFS(), "wx/"+path)
	if err != nil {
		return nil, err
	}
	return bytes.NewReader(b), nil
}
