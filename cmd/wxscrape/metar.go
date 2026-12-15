// cmd/wxscrape/metar.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/aviation/db"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
	"github.com/mmp/vice/wx"

	"cloud.google.com/go/storage"
)

const (
	// metarRefetch is how often each airport is refetched: well inside the
	// 36 hours of history that a fetch returns, so that consecutive fetches
	// overlap and leave no holes.
	metarRefetch = 20 * time.Hour
	// metarPass is how long one pass over all of the airports takes; the
	// requests are spaced to fill it, however many airports there are.
	metarPass = 4 * time.Hour
	// The airports that come due are worked through back-to-back, so an
	// airport can legitimately run several hours past due before the scraper
	// reaches it.
	metarOverdue = 26 * time.Hour

	// metarStationsRefresh is how often the scraper looks up which airports
	// publish METARs.
	metarStationsRefresh = 24 * time.Hour
	// metarStationsChange is the most that a lookup may change the number
	// of stations, as a fraction, before the scraper takes the lookup for an
	// error and keeps the stations that it has.
	metarStationsChange = 0.1
)

func fetchMETAR(ctx context.Context, bucket *storage.BucketHandle, c *category) {
	airports := loadMETARStations(ctx, bucket)
	for {
		airports = refreshMETARStations(ctx, bucket, airports)
		if len(airports) > 0 {
			break
		}
		LogError("No METAR stations to fetch; looking them up again in an hour")
		time.Sleep(time.Hour)
	}
	c.setSources(airports)
	lookedUp := time.Now()

	// One airport per request: a request returns at most 400 reports, and
	// an AWOS that reports every 20 minutes has about 110 in 36 hours.
	tick := time.NewTicker(metarPass / time.Duration(len(airports)))
	tock := time.Tick(time.Hour)
	for {
		if time.Since(lookedUp) > metarStationsRefresh {
			airports = refreshMETARStations(ctx, bucket, airports)
			c.setSources(airports)
			tick.Reset(metarPass / time.Duration(len(airports)))
			lookedUp = time.Now()
		}

		perm := rand.Perm(len(airports))
		for _, i := range perm {
			ap := airports[i]
			if age, ok := c.sinceFetch(ap); !ok {
				LogInfo("%s: fetching METAR: no previous fetch", ap)
			} else if age < metarRefetch {
				LogInfo("%s: skipping METAR fetch, last fetch %s ago", ap, age)
				continue
			} else {
				LogInfo("%s: fetching METAR: last fetch %s ago", ap, age)
			}

			if doWithBackoff(func() Status { return fetchAirportMETAR(ctx, bucket, ap, c) }) {
				c.markFetched(ap)
			} else {
				c.recordFailure("%s: unable to fetch METAR; giving up for this cycle", ap)
			}

			<-tick.C
		}

		<-tock
	}
}

// refreshMETARStations looks up the METAR stations and returns them, after
// storing them at wx.METARStationsPath, so that a restart has them to check a
// lookup against. It returns current instead if the lookup fails, changes
// the number of stations by more than metarStationsChange, or can't be
// stored: then the next refresh sees the same change and tries again, and the
// stored list stays the one being fetched.
func refreshMETARStations(ctx context.Context, bucket *storage.BucketHandle, current []string) []string {
	found, err := findMETARStations()
	if err != nil {
		LogError("METAR station lookup: %v; keeping the %d stations from before", err, len(current))
		return current
	}
	if !plausibleStationChange(len(current), len(found)) {
		LogError("METAR station lookup found %d stations, where there were %d; keeping those", len(found), len(current))
		return current
	}

	added, removed := slices.Clone(found), slices.Clone(current)
	added = slices.DeleteFunc(added, func(st string) bool { _, ok := slices.BinarySearch(current, st); return ok })
	removed = slices.DeleteFunc(removed, func(st string) bool { _, ok := slices.BinarySearch(found, st); return ok })
	LogInfo("%d METAR stations; added %v, removed %v", len(found), added, removed)

	if len(added) > 0 || len(removed) > 0 {
		if !doWithBackoff(func() Status {
			w := bucket.Object(wx.METARStationsPath).NewWriter(ctx)
			_, err := io.WriteString(w, strings.Join(found, "\n")+"\n")
			if cerr := w.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				LogError("%s: %v", wx.METARStationsPath, err)
				return StatusTransientFailure
			}
			return StatusSuccess
		}) {
			LogError("%s: unable to store; keeping the %d stations from before", wx.METARStationsPath, len(current))
			return current
		}
	}
	return found
}

// plausibleStationChange reports whether a lookup that found n stations,
// where there were before, is believable: anything is, at first, and after
// that only a change of at most metarStationsChange.
func plausibleStationChange(before, n int) bool {
	return before == 0 || math.Abs(float32(n-before)) <= metarStationsChange*float32(before)
}

// loadMETARStations returns the stations that the scraper accepted last,
// sorted, or none if it has never stored any.
func loadMETARStations(ctx context.Context, bucket *storage.BucketHandle) []string {
	r, err := bucket.Object(wx.METARStationsPath).NewReader(ctx)
	if err != nil {
		LogError("%s: %v", wx.METARStationsPath, err)
		return nil
	}
	defer r.Close()

	b, err := io.ReadAll(r)
	if err != nil {
		LogError("%s: %v", wx.METARStationsPath, err)
		return nil
	}
	return slices.Sorted(strings.FieldsSeq(string(b)))
}

func fetchAirportMETAR(ctx context.Context, bucket *storage.BucketHandle, ap string, c *category) Status {
	const aviationWeatherCenterDataApi = `https://aviationweather.gov/api/data/metar?ids=%s&format=json&hours=%d`
	requestUrl := fmt.Sprintf(aviationWeatherCenterDataApi, ap, 36 /* hours */)

	path := filepath.Join("scrape", "metar", ap, time.Now().Format(time.RFC3339)+".txt")
	status := downloadToGCS(ctx, bucket, requestUrl, path)
	switch status {
	case StatusSuccess:
		c.recordUpload(path)
		LogInfo("%s: downloaded METAR data", ap)
	case StatusNoData:
		LogError("%s: publishes no METAR", ap)
	}
	return status
}

// usCountries are the airport database's country codes for the United
// States and its territories.
var usCountries = []string{"US", "PR", "VI", "GU", "AS", "MP", "UM"}

// findMETARStations returns, sorted, the airports in the United States and
// its territories that the AWC lists as METAR stations.
func findMETARStations() ([]string, error) {
	db.InitDB()

	// A METAR station has an ICAO code; a code that starts with a digit is
	// an FAA local identifier.
	var ids []string
	for id, ap := range db.DB.Airports {
		if slices.Contains(usCountries, ap.Country) && len(id) == 4 && unicode.IsLetter(rune(id[0])) {
			ids = append(ids, string(id))
		}
	}
	slices.Sort(ids)

	const stationInfoURL = "https://aviationweather.gov/api/data/stationinfo?ids=%s&format=json"
	var stations []string
	// A response holds at most 400 entries.
	for batch := range slices.Chunk(ids, 400) {
		var info []struct {
			ICAO     string   `json:"icaoId"`
			SiteType []string `json:"siteType"`
		}
		url := fmt.Sprintf(stationInfoURL, strings.Join(batch, ","))
		if !doWithBackoff(func() Status { return getJSON(url, &info) }) {
			return nil, fmt.Errorf("%s: unable to fetch station information", url)
		}
		for _, si := range info {
			if si.ICAO != "" && slices.Contains(si.SiteType, "METAR") {
				stations = append(stations, string(db.CurrentAirportId(av.ICAOAirportCode(si.ICAO))))
			}
		}
		time.Sleep(2 * time.Second)
	}

	slices.Sort(stations)
	return slices.Compact(stations), nil
}

// getJSON decodes the JSON that url returns into v, which it leaves alone
// if there is no content.
func getJSON(url string, v any) Status {
	resp, err := httpClient.Get(url)
	if err != nil {
		LogError("%s: %v", url, err)
		return StatusTransientFailure
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNoContent {
		return StatusNoData
	}
	if resp.StatusCode != http.StatusOK {
		LogError("%s: HTTP status code %d", url, resp.StatusCode)
		return StatusTransientFailure
	}
	if err := json.NewDecoder(resp.Body).Decode(v); err != nil {
		LogError("%s: %v", url, err)
		return StatusTransientFailure
	}
	return StatusSuccess
}

// backfillMETAR fills in each station's METAR history from the Iowa
// Environmental Mesonet's archive, working back a month at a time from now
// to since, which defaults to the first day of the METAR archive. For a
// station that the archive already has, it stops where the archive's history
// begins. It skips the months it has already uploaded, so a run can be
// restarted after an interruption. The records go to scrape/metar in the form
// that the AWC's data API gives them, so that ingest takes them as it does the
// scraped ones.
func backfillMETAR(ctx context.Context, bucket *storage.BucketHandle, since string) error {
	first, err := archivedMETARStarts(ctx, bucket)
	if err != nil {
		return err
	}

	var start time.Time
	if since != "" {
		if start, err = time.Parse(time.DateOnly, since); err != nil {
			return fmt.Errorf("-since: %w", err)
		}
	} else if len(first) == 0 {
		return fmt.Errorf("%s has no reports to start from; give -since", wx.ManifestPath("metar"))
	} else {
		start = slices.MinFunc(slices.Collect(maps.Values(first)), time.Time.Compare).Truncate(24 * time.Hour)
	}
	LogInfo("Backfilling METAR back to %s", start.Format(time.DateOnly))

	now := time.Now().UTC()
	// end gives where the backfill of a station stops.
	end := func(st string) time.Time {
		if t, ok := first[st]; ok {
			return t
		}
		return now
	}

	stations := loadMETARStations(ctx, bucket)
	if len(stations) == 0 {
		return fmt.Errorf("%s: no METAR stations; run the scraper first", wx.METARStationsPath)
	}
	uploaded := listExisting(ctx, bucket, "scrape/metar/")

	thisMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for month := thisMonth; month.AddDate(0, 1, 0).After(start); month = month.AddDate(0, -1, 0) {
		next := month.AddDate(0, 1, 0)
		from, to := latest(month, start), earliest(next, now)

		need := util.FilterSlice(stations, func(st string) bool {
			_, ok := uploaded[backfillPath(st, next)]
			return end(st).After(from) && !ok
		})
		LogInfo("%s: backfilling METAR for %d stations", month.Format("2006-01"), len(need))

		// IEM limits a request to 1,000 station-years; 50 station-months keeps
		// each response to a few megabytes.
		for batch := range slices.Chunk(need, 50) {
			recs, err := fetchIEMMETAR(batch, from, to)
			if err != nil {
				return err
			}

			for _, st := range batch {
				rs := util.FilterSlice(recs[st], func(r awcMETAR) bool { return r.ObsTime < end(st).Unix() })
				if len(rs) == 0 {
					LogInfo("%s: no METAR in the IEM archive for %s", st, month.Format("2006-01"))
					continue
				}
				// Storing the same object again is harmless, so a transient
				// failure, as GCS sometimes gives, is retried.
				path := backfillPath(st, next)
				if !doWithBackoff(func() Status {
					if err := storeJSON(ctx, bucket, path, rs); err != nil {
						LogError("%v", err)
						return StatusTransientFailure
					}
					return StatusSuccess
				}) {
					return fmt.Errorf("%s: unable to store", path)
				}
				LogInfo("%s: stored %d METAR for %s", st, len(rs), month.Format("2006-01"))
			}
		}
	}
	return nil
}

func latest(a, b time.Time) time.Time   { return util.Select(a.After(b), a, b) }
func earliest(a, b time.Time) time.Time { return util.Select(a.Before(b), a, b) }

// archivedMETARStarts returns the time of each archived station's first
// report, from the METAR manifest.
func archivedMETARStarts(ctx context.Context, bucket *storage.BucketHandle) (map[string]time.Time, error) {
	path := wx.ManifestPath("metar")
	r, err := bucket.Object(path).NewReader(ctx)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	defer r.Close()

	manifest, err := wx.LoadManifest(r)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	// A re-identified station's history may still be under its old id.
	first := make(map[string]time.Time)
	for _, st := range manifest.Facilities() {
		if ts, ok := manifest.GetTimestamps(st); ok && len(ts) > 0 {
			cur := string(db.CurrentAirportId(av.ICAOAirportCode(st)))
			t := slices.MinFunc(ts, time.Time.Compare)
			if f, ok := first[cur]; !ok || t.Before(f) {
				first[cur] = t
			}
		}
	}
	return first, nil
}

// backfillPath is where the backfill stores a station's records for the
// month that ends at next.
func backfillPath(st string, next time.Time) string {
	return filepath.Join("scrape", "metar", st, next.Format(time.RFC3339)+".txt")
}

func storeJSON(ctx context.Context, bucket *storage.BucketHandle, path string, v any) error {
	w := bucket.Object(path).NewWriter(ctx)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		w.Close()
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// fetchIEMMETAR returns the routine and special reports from the stations
// between from and to, keyed by station. IEM identifies a station in the
// contiguous US by its three-letter code and others by their ICAO code. A
// re-identified station's reports are asked for under its old id as well and
// returned under the current one, as ingest folds them.
func fetchIEMMETAR(stations []string, from, to time.Time) (map[string][]awcMETAR, error) {
	var ids []string
	for _, st := range stations {
		ids = append(ids, iemStationId(st))
		for old, cur := range db.RenamedAirports {
			if string(cur) == st {
				ids = append(ids, iemStationId(string(old)))
			}
		}
	}

	reports := make(map[string][]iemReport)
	for _, special := range []bool{false, true} {
		url := fmt.Sprintf("https://mesonet.agron.iastate.edu/cgi-bin/request/asos.py?station=%s&data=metar"+
			"&sts=%s&ets=%s&tz=Etc/UTC&format=onlycomma&report_type=%d", strings.Join(ids, ","),
			from.Format(time.RFC3339), to.Format(time.RFC3339), util.Select(special, 4, 3))

		var rows [][]string
		if !doWithBackoff(func() Status { return getIEMRows(url, &rows) }) {
			return nil, fmt.Errorf("%s: unable to fetch METAR", url)
		}
		// IEM throttles each address to a request a second.
		time.Sleep(2 * time.Second)

		for _, row := range rows {
			obs, err := time.Parse("2006-01-02 15:04", row[1])
			if err != nil {
				LogError("%s: %v", row[1], err)
				continue
			}
			raw := row[2]
			id, _, _ := strings.Cut(raw, " ")
			st := string(db.CurrentAirportId(av.ICAOAirportCode(id)))
			if st != id {
				raw = strings.ReplaceAll(raw, id, st)
			}
			if slices.Contains(stations, st) {
				reports[st] = append(reports[st], iemReport{obs: obs, raw: raw, special: special})
			}
		}
	}

	recs := make(map[string][]awcMETAR)
	for st, rs := range reports {
		regular := regularSpecialMinutes(rs)
		for _, r := range rs {
			metarType := util.Select(r.special && !regular[r.obs.Minute()], "SPECI", "METAR")
			recs[st] = append(recs[st], makeAWCMETAR(st, metarType, r.raw, r.obs))
		}
		slices.SortFunc(recs[st], func(a, b awcMETAR) int { return cmp.Compare(a.ObsTime, b.ObsTime) })
	}
	return recs, nil
}

func iemStationId(st string) string {
	if len(st) == 4 && st[0] == 'K' {
		return st[1:]
	}
	return st
}

// iemReport is a report from the IEM archive, which gives its text without
// the type and says separately whether it was a special.
type iemReport struct {
	obs     time.Time
	raw     string
	special bool
}

// regularSpecialMinutes returns the minutes past the hour at which a station's
// reports that IEM calls specials come about as often as its routine ones. An
// AWOS reports every 20 minutes, and IEM calls the reports at :15 and :35
// specials, while the AWC calls all of them routine.
func regularSpecialMinutes(rs []iemReport) map[int]bool {
	routine := 0
	specials := make(map[int]int)
	for _, r := range rs {
		if r.special {
			specials[r.obs.Minute()]++
		} else {
			routine++
		}
	}

	regular := make(map[int]bool)
	for minute, n := range specials {
		if 2*n >= routine && routine > 0 {
			regular[minute] = true
		}
	}
	return regular
}

// getIEMRows reads the station, time, and report text of each row that an
// IEM request returns into rows. IEM doesn't quote the text, which may hold a
// quote or a comma, so a row's first two commas end its first two fields. A
// report with a byte outside printable ASCII is garbled; IEM has a few, while
// the AWC drops them, so they are dropped here as well.
func getIEMRows(url string, rows *[][]string) Status {
	resp, err := httpClient.Get(url)
	if err != nil {
		LogError("%s: %v", url, err)
		return StatusTransientFailure
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		LogError("%s: HTTP status code %d", url, resp.StatusCode)
		return StatusTransientFailure
	}
	return readIEMRows(url, resp.Body, rows)
}

func readIEMRows(url string, r io.Reader, rows *[][]string) Status {
	*rows = nil
	sc := bufio.NewScanner(r)
	if !sc.Scan() || strings.TrimSuffix(sc.Text(), "\r") != "station,valid,metar" {
		LogError("%s: unexpected response", url)
		return StatusTransientFailure
	}
	garbled := 0
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if strings.ContainsFunc(line, func(r rune) bool { return r < ' ' || r > '~' }) {
			garbled++
			continue
		}
		if row := strings.SplitN(line, ",", 3); len(row) == 3 {
			*rows = append(*rows, row)
		}
	}
	if err := sc.Err(); err != nil {
		LogError("%s: %v", url, err)
		return StatusTransientFailure
	}
	if garbled > 0 {
		LogInfo("%s: dropped %d garbled reports", url, garbled)
	}
	return StatusSuccess
}

// awcMETAR is a report in the form that the AWC's data API gives it, as far
// as the report's text determines it.
type awcMETAR struct {
	ICAO       string   `json:"icaoId"`
	ObsTime    int64    `json:"obsTime"`
	ReportTime string   `json:"reportTime"`
	Temp       *float32 `json:"temp,omitempty"`
	Dewp       *float32 `json:"dewp,omitempty"`
	WindDir    any      `json:"wdir,omitempty"` // degrees, or "VRB"
	WindSpeed  *int     `json:"wspd,omitempty"`
	WindGust   *int     `json:"wgst,omitempty"`
	Altim      *float32 `json:"altim,omitempty"`
	MetarType  string   `json:"metarType"`
	RawOb      string   `json:"rawOb"`
}

// makeAWCMETAR makes the record for a report of the given type (METAR or
// SPECI) whose text, without the type, is raw. A group that is missing or
// garbled leaves its fields out, as the AWC's null does.
func makeAWCMETAR(icao, metarType, raw string, obs time.Time) awcMETAR {
	g := wx.ParseMETARGroups(raw)
	m := awcMETAR{
		ICAO:       icao,
		ObsTime:    obs.Unix(),
		ReportTime: awcReportTime(metarType, obs).Format("2006-01-02T15:04:05.000Z"),
		Temp:       g.Temperature,
		Dewp:       g.Dewpoint,
		WindSpeed:  g.WindSpeed,
		WindGust:   g.WindGust,
		Altim:      g.Altimeter,
		MetarType:  metarType,
		RawOb:      metarType + " " + raw,
	}
	if g.WindSpeed != nil {
		if g.WindDir != nil {
			m.WindDir = *g.WindDir
		} else {
			m.WindDir = "VRB"
		}
	}
	return m
}

// awcReportTime is the AWC's reportTime: the next hour for a routine report
// taken in the last 15 minutes of the hour, as routine reports are, and
// otherwise the observation time.
func awcReportTime(metarType string, obs time.Time) time.Time {
	if metarType == "METAR" && obs.Minute() >= 45 {
		return obs.Truncate(time.Hour).Add(time.Hour)
	}
	return obs
}
