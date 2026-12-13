// aviation/towerhours.go
// Copyright(c) vice contributors, licensed under the GNU Public License, Version 3.
// SPDX: GPL-3.0-only

package aviation

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mmp/vice/util"
)

// TowerHours is when a part-time control tower is open: at any time that one
// of its periods covers.
type TowerHours []TowerPeriod

// TowerPeriod is a time of day when a tower is open, on the days of the week
// and in the part of the year that it applies to.
type TowerPeriod struct {
	// Open and Close are minutes after midnight. A period whose Close is at
	// or before its Open runs past midnight into the next day.
	Open, Close int
	UTC         bool // Open and Close are UTC, not the airport's local time
	// EarlierInDST is the FAA's "++": the period is an hour earlier while
	// daylight saving time is in effect at the airport.
	EarlierInDST bool
	Days         Weekdays
	// From and Until are the first and last days of the part of the year
	// that the period applies to. From is zero for a period that applies all
	// year.
	From, Until MonthDay
	Clock       ClockRule
}

// Weekdays is a set of days of the week: bit i is time.Weekday(i).
type Weekdays uint8

const (
	allWeekdays Weekdays = 1<<7 - 1
	monFri      Weekdays = 0b0111110
	satSun      Weekdays = 0b1000001
)

// MonthDay is a day of the year.
type MonthDay struct {
	Month time.Month
	Day   int
}

// ClockRule limits a period to standard time or to daylight saving time.
type ClockRule int

const (
	AnyClock ClockRule = iota
	StandardTimeOnly
	DaylightTimeOnly
)

// Operating reports whether the tower is open at t. loc is the airport's
// time zone.
func (h TowerHours) Operating(t time.Time, loc *time.Location) bool {
	dst := t.In(loc).IsDST()
	return slices.ContainsFunc(h, func(p TowerPeriod) bool { return p.covers(t, loc, dst) })
}

func (p TowerPeriod) covers(t time.Time, loc *time.Location, dst bool) bool {
	if p.Clock == StandardTimeOnly && dst || p.Clock == DaylightTimeOnly && !dst {
		return false
	}
	t = t.In(util.Select(p.UTC, time.UTC, loc))
	if p.EarlierInDST && dst {
		// Moving the period an hour earlier is moving t an hour later.
		t = t.Add(time.Hour)
	}
	m := 60*t.Hour() + t.Minute()
	if p.Close > p.Open {
		return m >= p.Open && m < p.Close && p.appliesOn(t)
	}
	return m >= p.Open && p.appliesOn(t) || m < p.Close && p.appliesOn(t.AddDate(0, 0, -1))
}

// appliesOn reports whether the period opens on the day of t.
func (p TowerPeriod) appliesOn(t time.Time) bool {
	if p.Days&(1<<t.Weekday()) == 0 {
		return false
	}
	if p.From.Month == 0 {
		return true
	}
	d := MonthDay{t.Month(), t.Day()}
	if p.From.atOrBefore(p.Until) {
		return p.From.atOrBefore(d) && d.atOrBefore(p.Until)
	}
	return p.From.atOrBefore(d) || d.atOrBefore(p.Until)
}

func (d MonthDay) atOrBefore(e MonthDay) bool {
	return d.Month < e.Month || d.Month == e.Month && d.Day <= e.Day
}

// UnmarshalJSON takes the tower hours of a scenario file, a string that
// ParseTowerHours reads, or the periods that a saved sim stores.
func (h *TowerHours) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*h = nil
		return nil
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return json.Unmarshal(b, (*[]TowerPeriod)(h))
	}
	hours, err := ParseTowerHours(s)
	if err != nil {
		return fmt.Errorf("tower hours %q: %w", s, err)
	}
	*h = hours
	return nil
}

// ParseTowerHours parses tower hours in the notation of the FAA's facility
// data and Chart Supplement. Periods are separated by commas, semicolons, or
// periods, and each one has these parts:
//
//   - The times: "0700-2200" in local time, "1300-0300Z" in UTC, and
//     "1300-0300Z++" for UTC times that are an hour earlier in daylight
//     saving time. "24" is the whole day. A period that closes at or before
//     it opens runs past midnight.
//   - Optionally, the days of the week that it opens on, before or after
//     the times: "MON-FRI", "SAT & SUN", "TUE,THU", "WKDAYS", "WKENDS".
//   - Optionally, the part of the year that it applies to: "15 MAY-31 OCT",
//     "MAY 15-OCT 31", "OCT-MAR".
//   - Optionally, "EST" or "STANDARD TIME" for standard time only, or "EDT"
//     or "DALGT TIME" for daylight saving time only.
//
// "0700 MON-2300 FRI" spans the days between. "CLSD SAT-SUN" removes days
// from the periods that do not name theirs. Holidays and NOTAMs are ignored,
// as are remarks that start with "OT", "SEE", or the like.
func ParseTowerHours(s string) (TowerHours, error) {
	s = strings.ReplaceAll(strings.ToUpper(s), "M-F", "MON-FRI")
	tokens := towerHoursTokenRe.FindAllString(s, -1)
	for i, t := range tokens {
		switch t {
		case "TO", "THRU", "THROUGH":
			tokens[i] = "-"
		case "AND":
			tokens[i] = "&"
		}
	}
	p := towerHoursParser{tokens: tokens}
	if err := p.parse(); err != nil {
		return nil, err
	}
	return p.hours, nil
}

var towerHoursTokenRe = regexp.MustCompile(`\d{4}[ZL]?(?:\s*\+\+)?|H24|[A-Z/]+|\d+|[-,;&.]`)

// The words that carry nothing for the schedule.
var towerHoursFiller = map[string]bool{
	"OPR": true, "TWR": true, "OPERATES": true, "HRS": true, "TIME": true, "FR": true, "FM": true, "FROM": true,
	"BY": true, "NOTAM": true, "OR": true, "AND/OR": true,
	"HOL": true, "HOLS": true, "HOLIDAY": true, "HOLIDAYS": true, "FED": true, "FEDERAL": true, "NATL": true,
	"ALL": true, "FLD": true, "THANKSGIVING": true, "CHRISTMAS": true,
}

// The words that start a remark, which runs to the end.
var towerHoursRemarks = map[string]bool{
	"OT": true, "O/T": true, "OTR": true, "OTHER": true, "SEE": true, "CONTACT": true, "CTC": true, "EFF": true,
	"UTC": true,
}

var weekdayNames = map[string]time.Weekday{
	"SUN": time.Sunday, "MON": time.Monday, "TUE": time.Tuesday, "WED": time.Wednesday, "THU": time.Thursday,
	"THUR": time.Thursday, "FRI": time.Friday, "SAT": time.Saturday,
}

var weekdayGroups = map[string]Weekdays{
	"DLY": allWeekdays, "WKDAYS": monFri, "WKD": monFri, "WEEKDAYS": monFri,
	"WKEND": satSun, "WKENDS": satSun, "WKNDS": satSun, "WEEKEND": satSun, "WEEKENDS": satSun,
}

var monthNames = map[string]time.Month{
	"JAN": time.January, "FEB": time.February, "MAR": time.March, "APR": time.April, "MAY": time.May,
	"JUN": time.June, "JUL": time.July, "AUG": time.August, "SEP": time.September, "OCT": time.October,
	"NOV": time.November, "DEC": time.December,
}

var clockWords = map[string]ClockRule{
	"STANDARD": StandardTimeOnly, "EST": StandardTimeOnly, "CST": StandardTimeOnly, "MST": StandardTimeOnly,
	"PST": StandardTimeOnly, "DALGT": DaylightTimeOnly, "EDT": DaylightTimeOnly, "CDT": DaylightTimeOnly,
	"MDT": DaylightTimeOnly, "PDT": DaylightTimeOnly,
}

type towerHoursParser struct {
	tokens []string
	i      int
	hours  TowerHours
	// cur is the period whose times were the last ones read; qualifiers
	// that follow them are its own. pending holds the qualifiers read
	// since, which belong to the next period.
	cur     *TowerPeriod
	pending TowerPeriod
	closed  Weekdays
}

func (p *towerHoursParser) peek(k int) string {
	if p.i+k < len(p.tokens) {
		return p.tokens[p.i+k]
	}
	return ""
}

func (p *towerHoursParser) next() string {
	t := p.peek(0)
	p.i++
	return t
}

func (p *towerHoursParser) parse() error {
	for p.i < len(p.tokens) {
		switch t := p.peek(0); {
		case t == ";" || t == "," || t == ".":
			p.i++
			p.finishPeriod()
		case towerHoursRemarks[t]:
			p.i = len(p.tokens)
		case towerHoursFiller[t] || t == "&":
			p.i++
		case t == "24" || t == "H24":
			p.i++
			// "H24 FR 1400Z++ MON THRU 0600Z++ SAT": the span says when.
			if !p.timesFollow() {
				p.startPeriod(TowerPeriod{Open: 0, Close: 24 * 60})
			}
		case isTowerTime(t):
			if err := p.parseTimes(); err != nil {
				return err
			}
		case t == "CLSD" || t == "CLOSED" || t == "CLDS" || t == "EXC" || t == "EXCP" || t == "EXCPT" ||
			t == "EXCEPT" || t == "EXCLD" || t == "EXCLUDING":
			p.i++
			if p.atWeekday() {
				p.closed |= p.parseWeekdays()
			}
		case p.atWeekday():
			p.qualify(TowerPeriod{Days: p.parseWeekdays()})
		case monthNames[t] != 0 || isDayOfMonth(t) && monthNames[p.peek(1)] != 0:
			from, until, err := p.parseDates()
			if err != nil {
				return err
			}
			p.qualify(TowerPeriod{From: from, Until: until})
		case clockWords[t] != AnyClock:
			p.i++
			p.qualify(TowerPeriod{Clock: clockWords[t]})
		default:
			return fmt.Errorf("unexpected %q", t)
		}
	}
	p.finishPeriod()
	if p.pending != (TowerPeriod{}) {
		return fmt.Errorf("days or dates without times")
	}
	if len(p.hours) == 0 {
		return fmt.Errorf("no times")
	}
	for i := range p.hours {
		if p.hours[i].Days == 0 {
			p.hours[i].Days = allWeekdays &^ p.closed
		}
	}
	return nil
}

// timesFollow reports whether times come next, after any filler words.
func (p *towerHoursParser) timesFollow() bool {
	for k := 0; ; k++ {
		if t := p.peek(k); !towerHoursFiller[t] {
			return isTowerTime(t)
		}
	}
}

// startPeriod starts a period with the given times and the pending
// qualifiers.
func (p *towerHoursParser) startPeriod(times TowerPeriod) {
	p.finishPeriod()
	q := p.pending
	q.Open, q.Close, q.UTC, q.EarlierInDST = times.Open, times.Close, times.UTC, times.EarlierInDST
	p.cur, p.pending = &q, TowerPeriod{}
}

func (p *towerHoursParser) finishPeriod() {
	if p.cur != nil {
		p.hours = append(p.hours, *p.cur)
		p.cur = nil
	}
}

// qualify applies days, dates, or a clock rule to the current period if it
// has none of that kind yet, and otherwise holds it for the next period.
func (p *towerHoursParser) qualify(q TowerPeriod) {
	c := p.cur
	switch {
	case c != nil && q.Days != 0 && c.Days == 0:
		c.Days = q.Days
	case c != nil && q.From.Month != 0 && c.From.Month == 0:
		c.From, c.Until = q.From, q.Until
	case c != nil && q.Clock != AnyClock && c.Clock == AnyClock:
		c.Clock = q.Clock
	default:
		p.pending.Days |= q.Days
		if q.From.Month != 0 {
			p.pending.From, p.pending.Until = q.From, q.Until
		}
		if q.Clock != AnyClock {
			p.pending.Clock = q.Clock
		}
	}
}

func isTowerTime(t string) bool {
	return len(t) >= 4 && t[0] >= '0' && t[0] <= '9' && t[3] >= '0' && t[3] <= '9'
}

func isDayOfMonth(t string) bool {
	d, err := strconv.Atoi(t)
	return err == nil && len(t) <= 2 && d >= 1 && d <= 31
}

// towerTime parses "1300", "1300Z", "1300L", or "1300Z++" into minutes
// after midnight.
func towerTime(t string) (minutes int, utc, earlierInDST bool, err error) {
	hh, _ := strconv.Atoi(t[:2])
	mm, _ := strconv.Atoi(t[2:4])
	if hh > 24 || mm > 59 || hh == 24 && mm > 0 {
		return 0, false, false, fmt.Errorf("invalid time %q", t)
	}
	return 60*hh + mm, strings.Contains(t, "Z"), strings.HasSuffix(t, "++"), nil
}

// parseTimes parses "0700-2200", or a span over days, "0700 MON-2300 FRI".
func (p *towerHoursParser) parseTimes() error {
	open, utc0, early0, err := towerTime(p.next())
	if err != nil {
		return err
	}
	var fromDay, untilDay *time.Weekday
	if d, ok := weekdayNames[p.peek(0)]; ok {
		fromDay = &d
		p.i++
	}
	if p.next() != "-" || !isTowerTime(p.peek(0)) {
		return fmt.Errorf("expected a time range")
	}
	close, utc1, early1, err := towerTime(p.next())
	if err != nil {
		return err
	}
	if d, ok := weekdayNames[p.peek(0)]; ok && fromDay != nil {
		untilDay = &d
		p.i++
	}
	if (fromDay == nil) != (untilDay == nil) {
		return fmt.Errorf("a span over days needs a day at each end")
	}
	times := TowerPeriod{UTC: utc0 || utc1, EarlierInDST: early0 || early1}
	if fromDay == nil {
		times.Open, times.Close = open, close
		p.startPeriod(times)
		return nil
	}
	// A span is a period on each day it covers.
	p.finishPeriod()
	q := p.pending
	p.pending = TowerPeriod{}
	q.UTC, q.EarlierInDST = times.UTC, times.EarlierInDST
	for d := *fromDay; ; d = (d + 1) % 7 {
		q.Open, q.Close, q.Days = util.Select(d == *fromDay, open, 0), util.Select(d == *untilDay, close, 24*60), 1<<d
		if q.Close > q.Open {
			p.hours = append(p.hours, q)
		}
		if d == *untilDay {
			return nil
		}
	}
}

func (p *towerHoursParser) atWeekday() bool {
	_, ok := weekdayNames[p.peek(0)]
	return ok || weekdayGroups[p.peek(0)] != 0
}

// parseWeekdays parses days of the week: "MON-FRI", "SAT & SUN", "SAT,SUN",
// "WKENDS".
func (p *towerHoursParser) parseWeekdays() Weekdays {
	var days Weekdays
	for {
		if g := weekdayGroups[p.peek(0)]; g != 0 {
			days |= g
			p.i++
		} else {
			d := weekdayNames[p.next()]
			last := d
			if p.peek(0) == "-" {
				if e, ok := weekdayNames[p.peek(1)]; ok {
					last = e
					p.i += 2
				}
			}
			for ; ; d = (d + 1) % 7 {
				days |= 1 << d
				if d == last {
					break
				}
			}
		}
		// "SAT & SUN" continues the list, as does "SAT, SUN" unless the
		// day after the comma starts the next period: "MON-FRI, SAT
		// 1800-0200Z".
		if sep := p.peek(0); sep == "&" || sep == "," {
			p.i++
			if p.atWeekday() && !(sep == "," && p.weekdaysThenTimes()) {
				continue
			}
			p.i--
		}
		return days
	}
}

// weekdaysThenTimes reports whether days of the week come next and times
// follow them.
func (p *towerHoursParser) weekdaysThenTimes() bool {
	save := p.i
	defer func() { p.i = save }()
	p.parseWeekdays()
	return isTowerTime(p.peek(0))
}

// parseDates parses the part of the year that a period applies to: "15
// MAY-31 OCT", "MAY 15 - OCT 31", "OCT-MAR", "SEP 1-30", or "NOV 1 MAY 14"
// without the dash.
func (p *towerHoursParser) parseDates() (from, until MonthDay, err error) {
	from, ok := p.parseDate(1)
	if !ok {
		return from, until, fmt.Errorf("expected a date")
	}
	if p.peek(0) == "-" {
		p.i++
	}
	if isDayOfMonth(p.peek(0)) && monthNames[p.peek(1)] == 0 {
		d, _ := strconv.Atoi(p.next())
		return from, MonthDay{from.Month, d}, nil
	}
	if until, ok = p.parseDate(31); !ok {
		return from, until, fmt.Errorf("expected a date after %s", from.Month)
	}
	return from, until, nil
}

// parseDate parses "15 MAY", "MAY 15", or "MAY", which is the month's
// first day or its last, as day says.
func (p *towerHoursParser) parseDate(day int) (MonthDay, bool) {
	if isDayOfMonth(p.peek(0)) {
		if m := monthNames[p.peek(1)]; m != 0 {
			d, _ := strconv.Atoi(p.next())
			p.i++
			return MonthDay{m, d}, true
		}
		return MonthDay{}, false
	}
	m := monthNames[p.peek(0)]
	if m == 0 {
		return MonthDay{}, false
	}
	p.i++
	if isDayOfMonth(p.peek(0)) {
		d, _ := strconv.Atoi(p.next())
		return MonthDay{m, d}, true
	}
	return MonthDay{m, day}, true
}
