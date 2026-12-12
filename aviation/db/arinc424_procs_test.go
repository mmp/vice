// aviation/db/arinc424_procs_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package db

import (
	"bytes"
	"io"
	"slices"
	"strings"
	"testing"

	av "github.com/mmp/vice/aviation"
	"github.com/mmp/vice/math"
	"github.com/mmp/vice/util"
)

func parseRecords(lines []string) ARINC424Result {
	return ParseARINC424(strings.NewReader(strings.Join(lines, "\r\n") + "\r\n"))
}

// approachRoute returns the encoded route of the approach that starts at
// the given fix.
func approachRoute(t *testing.T, result ARINC424Result, icao av.ICAOAirportCode, id, first string) string {
	t.Helper()
	appr, ok := result.Airports[icao].Approaches[id]
	if !ok {
		t.Fatalf("%s: no approach %s", icao, id)
	}
	i := slices.IndexFunc(appr.Waypoints, func(wps av.WaypointArray) bool { return wps[0].Fix == first })
	if i == -1 {
		t.Fatalf("%s %s: no route from %s in %v", icao, id, first, appr.Waypoints)
	}
	return appr.Waypoints[i].Encode()
}

// The KDLH ILS 9 holds in lieu of a procedure turn at the DL compass
// locator, which is charted at PYKLA, the final approach fix.
func TestParseARINC424CompassLocator(t *testing.T) {
	pykla := "SUSAP KDLHK3CPYKLA K30    R     N46504568W092211771                       W0010     NAR           PYKLA                    733002403"
	approach := []string{
		"SUSAP KDLHK3FI09   ADLH   010DLH  K3D 0V       IF                                             18000                 0 NS   733201808",
		"SUSAP KDLHK3FI09   ADLH   020DL   K3DB0NY      TF                                 + 03300                           0 NS   733211808",
		"SUSAP KDLHK3FI09   ADLH   030DL   K3DB0NE AR   HF IDLHK3      273200780933T010PI  + 03300                           0 NS   733221808",
		"SUSAP KDLHK3FI09   I      010CFBSJK3PC0E  I    IF IDLHK3      27330118        PI  J 033000330018000                 0 NS   733231808",
		"SUSAP KDLHK3FI09   I      020PYKLAK3PC0E  F    CF IDLHK3      2733007809300040PI  H 0330003284        -300DL    K3DB0 NS   733241808",
		"SUSAP KDLHK3FI09   I      030RW09 K3PG0GY M    CF IDLHK3      2733002209300056PI    01487             -300          0 NS   733251808",
	}
	enrouteNDB := "SUSADB       DL    K3003790HOMW N46504459W092211778                       E0000           NARPYKLA                         269011811"

	for _, withFix := range []bool{true, false} {
		lines := []string{enrouteNDB}
		if withFix {
			lines = append(lines, pykla)
		}
		result := parseRecords(append(lines, approach...))

		want := "DLH PYKLA/a3300+/hilpt1.0min/pta3300/iaf/faf/flyover"
		if got := approachRoute(t, result, "KDLH", "I9", "DLH"); got != want {
			t.Errorf("fix given %v: expected %q, got %q", withFix, want, got)
		}
		if _, ok := result.Navaids["DL"]; ok {
			t.Errorf("fix given %v: DL is in the navaids", withFix)
		}
		// The locator is added under its name only where no fix has it.
		n, ok := result.Navaids["PYKLA"]
		if ok == withFix {
			t.Errorf("fix given %v: PYKLA in the navaids %v", withFix, ok)
		}
		if ok && (n.Type != "NDB" || n.Location != parseLatLong([]byte("N46504459"), []byte("W092211778"))) {
			t.Errorf("fix given %v: unexpected PYKLA navaid %+v", withFix, n)
		}
	}
}

// Every compass locator a procedure refers to is in the CIFP, and is charted
// at the fix of its name where there is one.
func TestCIFPCompassLocators(t *testing.T) {
	InitDB()
	r := util.LoadResource("FAACIFP18.zst")
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	locators := readCompassLocators(data)

	for line := range bytes.Lines(data) {
		if len(line) < 132 || line[0] != 'S' || line[4] != 'P' || !bytes.ContainsRune([]byte("DEF"), rune(line[12])) ||
			(line[38] != '0' && line[38] != '1') {
			continue
		}
		rec := parseSSA(line)
		for _, ref := range [][3]string{{rec.fix, rec.fixRegion, rec.fixSection},
			{rec.recommendedNavaid, rec.navaidRegion, rec.navaidSection}} {
			if len(ref[0]) == 0 || len(ref[0]) > 2 {
				continue
			}
			l, ok := lookupCompassLocator(locators, rec.icao, ref[0], ref[1], ref[2])
			if !ok {
				t.Errorf("%s %s: no compass locator %s", rec.icao, rec.id, ref[0])
			} else if f, ok := DB.Fixes[l.name]; ok && math.NMDistance2LL(f.Location, l.location) > 0.5 {
				t.Errorf("%s %s: %s is %.1fnm from %s", rec.icao, rec.id, ref[0],
					math.NMDistance2LL(f.Location, l.location), l.name)
			}
		}
	}
}

// Approach transitions that don't end at a fix of the final segment by name.
func TestParseARINC424ApproachTransitionJoins(t *testing.T) {
	result := parseRecords([]string{
		"SUSAD        CHS   K7011350VTHW N32533955W080021613    N32533955W080021613W0050000392     NARCHARLESTON                    250502609",
		"SUSAD        MAI   K7011400VTLW N30471031W085072808    N30471031W085072808E0000001281     NARMARIANNA                      255042012",
		"SUSADB       LYZ   K7003590H MW N30582049W084312989                       W0040           NARWILLIS                        270171710",
		"SUSAP KBGEK7COLEEE K70    R     N30582386W084312991                       W0052     NAR           OLEEE                    330542504",
		"SUSAP KBGEK7FI27   AMAI   010MAI  K7D 0V       IF                                             18000                 0 NS   330551208",
		"SUSAP KBGEK7FI27   AMAI   020LYZ  K7DB0N       TF                                 + 01900                           0 NS   330562503",
		"SUSAP KBGEK7FI27   AMAI   030LYZ  K7DB0NE AR   PI IBGEK7      0940006204870100PI  + 01900                           0 NS   330572503",
		"SUSAP KBGEK7FI27   I      010LEBBYK7EA0E  I    IF IBGEK7      09370156        PI  J 019000190018000                 0 NS   330582503",
		"SUSAP KBGEK7FI27   I      020OLEEEK7PC0E  F    CF IBGEK7      0937006327400092PI  H 0190001900            LYZ   K7DB0 NS   330592105",
		"SUSAP KBGEK7FI27   I      030RW27 K7PG0GY M    CF IBGEK7      0937001127400052PI    00166             -300          0 NS   330601208",
		"SUSAP KCHSK7CANGIE K70    R     N32572822W080004798                       W0083     NAR           ANGIE                    488992605",
		"SUSAP KCHSK7CIDILE K70    R     N33031122W079583553                       W0083     NAR           IDILE                    489382605",
		"SUSAP KCHSK7FD21   ACHS   010CHS  K7D 0VE AR   PI CHS K7      0000000033800150D   + 01700     18000                 0  S   491582111",
		"SUSAP KCHSK7FD21   D      010IDILEK7PC0E  I    IF CHS K7      02300100        D   + 01600     18000                 0  S   491611704",
		"SUSAP KCHSK7FD21   D      020ANGIEK7PC0E  F    CF CHS K7      0230004020300060D   + 01200                 CHS   K7D 0  S   491621704",
		"SUSAP KCHSK7FD21   D      030NASPEK7PC0EY M    CF CHS K7      0230000520300035D     00090             -297          0  S   491632306",
		"SUSAP KRUQK7FR20   AAZELL 010AZELLK7EA0E  A    IF                                             18000                 A JS   066241107",
		"SUSAP KRUQK7FR20   AAZELL 020ZUGMYK7PC0EE B 010TF                     27400103    + 02500                           A JS   066251310",
		"SUSAP KRUQK7FR20   AJOTTA 010JOTTAK7EA0E       IF                                             18000                 A JS   066260804",
		"SUSAP KRUQK7FR20   AJOTTA 020YIDPOK7PC0EE A 020TF                     13070122    + 03000                           A JS   066271709",
		"SUSAP KRUQK7FR20   AYIDPO 010YIDPOK7PC0E  A    IF                                             18000                 A JS   066281709",
		"SUSAP KRUQK7FR20   AYIDPO 020ZUGMYK7PC0EE B 010TF                     11290100    + 02500                           A JS   066291709",
		"SUSAP KRUQK7FR20   R      010ZUGMYK7PC0E  I    IF                                 + 02500     18000                 A JS   066301310",
		"SUSAP KRUQK7FR20   R      020IKPEZK7PC1E  F 010TF                     20200070    + 02500                 RW20  K7PGA JS   066311709",
	})

	for _, tc := range []struct {
		airport         av.ICAOAirportCode
		id, first, want string
	}{
		// The LYZ NDB is charted at OLEEE, the final approach fix.
		{"KBGE", "I27", "MAI", "MAI OLEEE/a1900+/pt45/pta1900/iaf/faf/flyover"},
		// The procedure turn at CHS, by the runway, is flown beyond IDILE.
		{"KCHS", "D21", "CHS", "CHS/a1700+/iaf/flyover IDILE/a1600+/pt45/pta1700/if/flyover ANGIE/a1200+/faf"},
		// The JOTTA transition joins the YIDPO transition.
		{"KRUQ", "R20", "JOTTA", "JOTTA YIDPO/a3000+/iaf ZUGMY/a2500+/if IKPEZ/a2500+/faf"},
	} {
		if got := approachRoute(t, result, tc.airport, tc.id, tc.first); got != tc.want {
			t.Errorf("%s %s: expected %q, got %q", tc.airport, tc.id, tc.want, got)
		}
	}
}

// The KIAH DUUUK4 has no common route; its runway transition for all
// runways continues each enroute transition.
func TestParseARINC424STARAllRunwayTransition(t *testing.T) {
	result := parseRecords([]string{
		"SUSAP KIAHK4EDUUUK41PSX   010PSX  K4D 0V       IF                                             18000                        220142508",
		"SUSAP KIAHK4EDUUUK41PSX   020GMANNK4PC0E       TF                                   13000          250                     220152508",
		"SUSAP KIAHK4EDUUUK41PSX   030DUUUKK4PC0EE      TF                                                                          220162508",
		"SUSAP KIAHK4EDUUUK43ALL   010DUUUKK4PC0E       IF                                             18000                        220222508",
		"SUSAP KIAHK4EDUUUK43ALL   020BIIGGK4PC0EY      TF                                 + 05000                                  220232508",
		"SUSAP KIAHK4EDUUUK43ALL   030KIAH K4PA0AE      VM                     0850                                                 220242508",
	})

	star := result.Airports["KIAH"].STARs["DUUUK4"]
	if got, want := star.Common.Encode(), "DUUUK BIIGG/a5000+/flyover/h085"; got != want {
		t.Errorf("common route: expected %q, got %q", want, got)
	}
	if got, want := star.Transitions["PSX"].Encode(), "PSX GMANN/a13000/s250 DUUUK BIIGG/a5000+/flyover/h085"; got != want {
		t.Errorf("PSX transition: expected %q, got %q", want, got)
	}
	if len(star.RunwayWaypoints) != 0 {
		t.Errorf("expected no runway transitions, got %v", star.RunwayWaypoints)
	}
}

// The KSMX BUELT4 flies a heading after takeoff and then vectors to GLJ: no
// course follows its VI leg.
func TestParseARINC424SIDVectorsToFix(t *testing.T) {
	result := parseRecords([]string{
		"SUSAP KSMXK2ASMX     0     080YHN34535980W120272910E014000261         1800018000C    MNAR    SANTA MARIA PUB/CAPT G ALLAN H206771808",
		"SUSAP KSMXK2DBUELT41RW12  010         0        CA                     1210        + 00661     18000                        206931612",
		"SUSAP KSMXK2DBUELT41RW12  020         0        VI                     1900                                                 206941702",
		"SUSAP KSMXK2DBUELT41RW12  030GLJ  K2D 0V       IF                                                                          206951612",
		"SUSAP KSMXK2DBUELT41RW12  040BUELTK2PC0EE      TF                                                                          206961612",
		"SUSAP KSMXK2DBUELT43FRAMS 010BUELTK2PC0E       IF                                             18000                        207031612",
		"SUSAP KSMXK2DBUELT43FRAMS 020         0    L   VIY                    2800                                                 207041612",
		"SUSAP KSMXK2DBUELT43FRAMS 030BUELTK2PC0E       IF                                                                          207051612",
		"SUSAP KSMXK2DBUELT43FRAMS 040GLJ  K2D 0V       TF                                                                          207061612",
		"SUSAP KSMXK2DBUELT43FRAMS 050PISMOK2PC0E       TF                                                                          207071612",
		"SUSAP KSMXK2DBUELT43FRAMS 060FRAMSK2EA0EE  R   TF                                                                          207081612",
		"SUSAP KSMXK2GRW12    0080041210 N34542980W120275169         +0030400217000055150IISMX1                                     207742202",
		"SUSAP KSMXK2GRW30    0080043010 N34533343W120264423         +0043900261000057150R                                          207762501",
	})

	sid := result.Airports["KSMX"].SIDs["BUELT4"]
	if got, want := sid.RunwayTransitions["12"].Encode(), "KSMX-30/t121/@a661+/h190 GLJ BUELT"; got != want {
		t.Errorf("runway 12: expected %q, got %q", want, got)
	}
	if got, want := sid.EnrouteTransitions["FRAMS"].Encode(), "BUELT/l280 GLJ PISMO/rd FRAMS"; got != want {
		t.Errorf("FRAMS transition: expected %q, got %q", want, got)
	}
}
