// swim/swim_test.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package swim

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

var testStart = time.Date(2026, 12, 22, 17, 0, 0, 0, time.UTC)

func encodeAll(t testing.TB, feedName string, messages []Message) []byte {
	t.Helper()
	feed, ok := FeedByName(feedName)
	if !ok {
		t.Fatalf("no feed %q", feedName)
	}
	e := NewEncoder(feed)
	for _, m := range messages {
		if err := e.Add(m); err != nil {
			t.Fatal(err)
		}
	}
	b, err := e.Encode()
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// decodeAll returns the records of each subject as compact text.
func decodeAll(t testing.TB, data []byte) [][]string {
	t.Helper()
	var subjects [][]string
	err := Decode(data, func(r Record) error {
		if r.Subject == len(subjects) {
			subjects = append(subjects, nil)
		}
		subjects[r.Subject] = append(subjects[r.Subject], recordText(r))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return subjects
}

func recordText(r Record) string {
	var sb strings.Builder
	for _, e := range r.Events {
		name := e.Path[strings.LastIndex(e.Path, "/")+1:]
		switch e.Kind {
		case StartElement:
			sb.WriteString("<" + name + ">")
		case EndElement:
			sb.WriteString("</>")
		case Value:
			if strings.HasPrefix(name, "@") || strings.HasPrefix(name, "#") {
				sb.WriteString(name + "=")
			}
			sb.WriteString(e.Text + ";")
		}
	}
	return sb.String()
}

func TestTracks(t *testing.T) {
	// Two aircraft in one message, with the values changing at varying rates.
	var messages []Message
	want := make([][]string, 2)
	for i := range 40 {
		now := testStart.Add(time.Duration(i) * 4800 * time.Millisecond)
		mrt := now.Format(millisLayout)
		payload := `<?xml version="1.0"?><ns2:TATrackAndFlightPlan xmlns:ns2="urn:x"><src>PCT</src>`
		for j := range 2 {
			x, y := 1000+i*37*(1-2*j), -500+i*i*j
			beacon := []string{"1200", "0457"}[j]
			payload += fmt.Sprintf(`<record><recSeqNum>%d</recSeqNum><track><trackNum>%d</trackNum><mrtTime>%s</mrtTime>`+
				`<xPos>%d</xPos><yPos>%d</yPos><lat>38.%d</lat><vx>%d</vx><reportedBeaconCode>%s</reportedBeaconCode></track></record>`,
				i, 100+j, mrt, x, y, 5+i%5, i, beacon)
			lat := ""
			if i == 0 {
				lat = "<lat>38.5;</>"
			}
			want[j] = append(want[j], fmt.Sprintf("#destination=TAIS/PCT;<TATrackAndFlightPlan><src>PCT;</><record><track>"+
				"<trackNum>%d;</><mrtTime>%s;</><xPos>%d;</><yPos>%d;</>%s<reportedBeaconCode>%s;</></></></>",
				100+j, mrt, x, y, lat, beacon))
		}
		payload += "</ns2:TATrackAndFlightPlan>"
		messages = append(messages, Message{Sent: now, Destination: "TAIS/PCT", Payload: payload})
	}

	data := encodeAll(t, "stdds", messages)
	got := decodeAll(t, data)
	if len(got) != 2 {
		t.Fatalf("%d subjects, want 2", len(got))
	}
	for j := range want {
		if !slices.Equal(got[j], want[j]) {
			t.Errorf("subject %d:\n got %q\nwant %q", j, got[j], want[j])
		}
	}
}

func TestStatusMessagesAreDropped(t *testing.T) {
	data := encodeAll(t, "STDDS", []Message{
		{Sent: testStart, Destination: "ISMC/all", Payload: "<status>1</status>"},
		{Sent: testStart, Destination: "TAIS/all/false/ST/x", Payload: "<status>1</status>"},
		{Sent: testStart, Destination: "TDES/x", Payload: "\n"},
	})
	if got := decodeAll(t, data); len(got) != 0 {
		t.Errorf("got %q", got)
	}
}

// TestValues makes sure that each kind of value survives, alone, repeated in
// an element, and when it follows values of other kinds in the same field.
func TestValues(t *testing.T) {
	values := []string{
		"5", "-5", "0", "511", "511.25", "-0.004", "0457", "0A3", "", " ", "12345678901234567890", "1.12345678901234",
		"42.75 -85.4", "+412/-159", "-3/-4", "7/", "a/b", "+5", "1e5", ".5", "5.", "-",
		"2026-12-22T17:00:01Z", "2026-12-22T17:00:01.250Z", "2026-02-30T17:00:01Z", "2026-12-22T25:00:00Z",
		"a & b <c> \"d\"", "naïve",
	}
	escape := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&#62;", `"`, "&#x22;")
	var messages []Message
	var want []string
	add := func(vs ...string) {
		payload, text := "<NasMessage>", "#destination=FD;#sent=2026-12-22T17:00:00Z;<NasMessage>"
		for _, v := range vs {
			payload += fmt.Sprintf(`<v a="%s">%s</v>`, escape.Replace(v), escape.Replace(v))
			text += "<v>@a=" + v + ";"
			if v != "" {
				text += v + ";"
			}
			text += "</>"
		}
		messages = append(messages, Message{Sent: testStart, Destination: "FD", Payload: payload + "</NasMessage>"})
		want = append(want, text+"</>")
	}
	for _, v := range values {
		add(v)
		add(v)
		add(v, v, v)
		add("5", v)
	}
	add(values...)

	got := decodeAll(t, encodeAll(t, "TFDM", messages))
	if len(got) != 1 || len(got[0]) != len(want) {
		t.Fatalf("got %d subjects, want 1 with %d records", len(got), len(want))
	}
	for i := range want {
		if g := strings.ReplaceAll(got[0][i], "17:00:01.000Z", "17:00:01Z"); g != want[i] {
			t.Errorf("record %d:\n got %q\nwant %q", i, g, want[i])
		}
	}
}

func TestRepeatedElements(t *testing.T) {
	row := func(cells ...int) string {
		s := "<row>"
		for _, c := range cells {
			s += fmt.Sprintf("<cell>%d</cell>", c)
		}
		return s + "</row>"
	}
	var messages []Message
	var want []string
	for _, rows := range [][]string{
		{row(1)},
		{row(1), row(2)},
		{row(1, 2), row(3, 4), row(5, 6)},
		{row(1, 2), row(3, 4, 5), row(6, 7, 8), row(9)},
		{row(1, 2, 3), "<other/>", row(1, 2, 3)},
		{"<other/>", "<other/>", "<other/>"},
	} {
		payload := "<NasMessage>" + strings.Join(rows, "\n") + "</NasMessage>"
		messages = append(messages, Message{Sent: testStart, Destination: "FD", Payload: payload})
		text := strings.NewReplacer("</cell>", ";</>", "</row>", "</>", "<other/>", "<other></>", "\n", "", "</NasMessage>", "</>").Replace(payload)
		want = append(want, "#destination=FD;#sent=2026-12-22T17:00:00Z;"+text)
	}
	got := decodeAll(t, encodeAll(t, "TFDM", messages))
	if len(got) != 1 || !slices.Equal(got[0], want) {
		t.Errorf("\n got %q\nwant %q", got, want)
	}
}

func TestInvalidMessage(t *testing.T) {
	feed, _ := FeedByName("TFDM")
	for _, payload := range []string{"plain text", "<a><b></a>", "<a>", "<a b>", "<a b=c/>", "</a>", "<", "<a/><![CDATA[x"} {
		e := NewEncoder(feed)
		if err := e.Add(Message{Sent: testStart, Destination: "FD", Payload: payload}); err == nil {
			t.Errorf("%q: no error", payload)
		}
		data, err := e.Encode()
		if err != nil {
			t.Fatal(err)
		}
		want := "#destination=FD;#sent=2026-12-22T17:00:00Z;#unparsed=" + payload + ";"
		if got := decodeAll(t, data); len(got) != 1 || got[0][0] != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestCorruptedFile(t *testing.T) {
	data := encodeAll(t, "TFDM", []Message{{Sent: testStart, Destination: "FD", Payload: "<a>1</a>"}})
	ignore := func(Record) error { return nil }
	for i := range data {
		bad := slices.Clone(data)
		bad[i] ^= 0x10
		if Decode(bad, ignore) == nil {
			t.Errorf("no error with byte %d changed", i)
		}
		if Decode(data[:i], ignore) == nil {
			t.Errorf("no error with only %d bytes", i)
		}
	}
}

func FuzzRoundTrip(f *testing.F) {
	f.Add("<a><b>1</b><b>2</b></a>", "<a><b>2 3</b></a>")
	f.Add(`<a x="+1/-2"/>`, "<a>2026-12-22T17:00:01Z</a>")
	feed, _ := FeedByName("TFDM")
	f.Fuzz(func(t *testing.T, a, b string) {
		e := NewEncoder(feed)
		for _, payload := range []string{a, b, a} {
			_ = e.Add(Message{Sent: testStart, Destination: "FD", Payload: payload})
		}
		data, err := e.Encode()
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for _, s := range decodeAll(t, data) {
			n += len(s)
		}
		if n != e.Records() {
			t.Errorf("%d records, want %d", n, e.Records())
		}
	})
}
