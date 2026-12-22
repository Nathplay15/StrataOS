// Package agenda is the logic of the Agenda & Contacts app: events and
// contacts as the web interface edits them, read from and written to the
// iCalendar / vCard objects that CalDAV and CardDAV clients (iPhone,
// DAVx⁵, Thunderbird) store in the same files (package davcal).
//
// Editing an object keeps what the web form does not show (attendees,
// photos, other alarms' properties, client extensions): only the fields the
// form owns are replaced.
package agenda

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Limits of what the web form writes.
const (
	MaxTitle     = 200
	MaxLocation  = 200
	MaxNotes     = 8000
	MaxReminders = 5
	// MaxRange bounds one listing of occurrences.
	MaxRange = 400 * 24 * time.Hour
	// MaxOccurrences bounds the occurrences of one listing.
	MaxOccurrences = 5000
)

const prodID = "-//StrataOS//Agenda//EN"

// Repeat is the recurrence rule as the form shows it (RRULE basics).
type Repeat struct {
	Freq     string   `json:"freq"`               // DAILY | WEEKLY | MONTHLY | YEARLY
	Interval int      `json:"interval,omitempty"` // every n (1 when 0)
	Count    int      `json:"count,omitempty"`    // ends after n times
	Until    string   `json:"until,omitempty"`    // ends on this day (YYYY-MM-DD)
	ByDay    []string `json:"byDay,omitempty"`    // MO TU WE TH FR SA SU (weekly)
	// Rule is the RRULE as stored; Custom: it says more than the form
	// shows (written back unchanged unless the form changes the repeat).
	Rule   string `json:"rule,omitempty"`
	Custom bool   `json:"custom,omitempty"`
}

// Event is one event as the web form edits it.
type Event struct {
	UID      string `json:"uid,omitempty"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Notes    string `json:"notes,omitempty"`
	AllDay   bool   `json:"allDay,omitempty"`
	// Start and End: RFC 3339 times, or days (YYYY-MM-DD) for an all-day
	// event, End being then its last day (included).
	Start     string  `json:"start"`
	End       string  `json:"end"`
	Repeat    *Repeat `json:"repeat,omitempty"`
	Reminders []int   `json:"reminders,omitempty"` // minutes before the start
}

// Errors of the form.
var (
	ErrTitle  = errors.New("the event needs a title")
	ErrTimes  = errors.New("invalid start or end")
	ErrOrder  = errors.New("the end is before the start")
	ErrRepeat = errors.New("invalid repeat")
	ErrRemind = errors.New("invalid reminder")
	ErrNoData = errors.New("no event in this object")
)

const dayFmt = "2006-01-02"

// NewUID makes a UID for a new object (also its file name, plus .ics).
func NewUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func clean(s string, max int, multiline bool) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if r == '\n' && multiline {
			return r
		}
		if r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, strings.ReplaceAll(s, "\r\n", "\n"))
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// span is a checked Event: its times in loc.
type span struct {
	start, end time.Time // end exclusive; all-day: midnight of the day after
	allDay     bool
}

func parseSpan(ev Event, loc *time.Location) (span, error) {
	var sp span
	sp.allDay = ev.AllDay
	if ev.AllDay {
		a, err1 := time.ParseInLocation(dayFmt, ev.Start, loc)
		b, err2 := time.ParseInLocation(dayFmt, ev.End, loc)
		if ev.End == "" {
			b, err2 = a, nil
		}
		if err1 != nil || err2 != nil {
			return sp, ErrTimes
		}
		if b.Before(a) {
			return sp, ErrOrder
		}
		sp.start, sp.end = a, b.AddDate(0, 0, 1)
	} else {
		a, err1 := time.Parse(time.RFC3339, ev.Start)
		b, err2 := time.Parse(time.RFC3339, ev.End)
		if ev.End == "" {
			b, err2 = a.Add(time.Hour), nil
		}
		if err1 != nil || err2 != nil {
			return sp, ErrTimes
		}
		if b.Before(a) {
			return sp, ErrOrder
		}
		sp.start, sp.end = a.In(loc).Truncate(time.Second), b.In(loc).Truncate(time.Second)
	}
	if sp.start.Year() < 1900 || sp.start.Year() > 2200 || sp.end.Sub(sp.start) > 3*366*24*time.Hour {
		return sp, ErrTimes
	}
	return sp, nil
}

var weekdays = map[string]rrule.Weekday{"MO": rrule.MO, "TU": rrule.TU, "WE": rrule.WE, "TH": rrule.TH, "FR": rrule.FR, "SA": rrule.SA, "SU": rrule.SU}

// ruleOf writes the form's repeat as an RRULE value.
func ruleOf(r *Repeat, loc *time.Location) (string, error) {
	if r == nil || r.Freq == "" {
		return "", nil
	}
	parts := []string{}
	switch r.Freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
		parts = append(parts, "FREQ="+r.Freq)
	default:
		return "", ErrRepeat
	}
	if r.Interval < 0 || r.Interval > 999 || r.Count < 0 || r.Count > 9999 || (r.Count > 0 && r.Until != "") {
		return "", ErrRepeat
	}
	if r.Interval > 1 {
		parts = append(parts, "INTERVAL="+strconv.Itoa(r.Interval))
	}
	if r.Count > 0 {
		parts = append(parts, "COUNT="+strconv.Itoa(r.Count))
	}
	if r.Until != "" {
		d, err := time.ParseInLocation(dayFmt, r.Until, loc)
		if err != nil {
			return "", ErrRepeat
		}
		// Through the whole last day.
		parts = append(parts, "UNTIL="+d.AddDate(0, 0, 1).Add(-time.Second).UTC().Format("20060102T150405Z"))
	}
	if len(r.ByDay) > 0 {
		if r.Freq != "WEEKLY" || len(r.ByDay) > 7 {
			return "", ErrRepeat
		}
		seen := map[string]bool{}
		var days []string
		for _, d := range r.ByDay {
			if _, ok := weekdays[d]; !ok {
				return "", ErrRepeat
			}
			if !seen[d] {
				seen[d] = true
				days = append(days, d)
			}
		}
		parts = append(parts, "BYDAY="+strings.Join(days, ","))
	}
	return strings.Join(parts, ";"), nil
}

// repeatOf reads an RRULE value for the form.
func repeatOf(rule string, loc *time.Location) *Repeat {
	if rule == "" {
		return nil
	}
	r := &Repeat{Rule: rule}
	for _, kv := range strings.Split(rule, ";") {
		k, v, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(k) {
		case "FREQ":
			r.Freq = strings.ToUpper(v)
		case "INTERVAL":
			r.Interval, _ = strconv.Atoi(v)
		case "COUNT":
			r.Count, _ = strconv.Atoi(v)
		case "UNTIL":
			var t time.Time
			var err error
			if len(v) == 8 {
				t, err = time.ParseInLocation("20060102", v, loc)
			} else if strings.HasSuffix(v, "Z") {
				t, err = time.Parse("20060102T150405Z", v)
			} else {
				t, err = time.ParseInLocation("20060102T150405", v, loc)
			}
			if err != nil {
				r.Custom = true
			} else {
				r.Until = t.In(loc).Format(dayFmt)
			}
		case "BYDAY":
			for _, d := range strings.Split(strings.ToUpper(v), ",") {
				if _, ok := weekdays[d]; ok {
					r.ByDay = append(r.ByDay, d)
				} else {
					r.Custom = true
				}
			}
		case "WKST":
		default:
			r.Custom = true
		}
	}
	switch r.Freq {
	case "DAILY", "WEEKLY", "MONTHLY", "YEARLY":
	default:
		r.Custom = true
	}
	if len(r.ByDay) > 0 && r.Freq != "WEEKLY" {
		r.Custom = true
	}
	return r
}

// Decode reads an iCalendar object.
func Decode(data []byte) (*ical.Calendar, error) {
	return ical.NewDecoder(bytes.NewReader(data)).Decode()
}

// Encode writes an iCalendar object.
func Encode(cal *ical.Calendar) ([]byte, error) {
	var buf bytes.Buffer
	if err := ical.NewEncoder(&buf).Encode(cal); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// master is the main VEVENT of an object (not an exception of a series).
func master(cal *ical.Calendar) *ical.Component {
	var first *ical.Component
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent {
			continue
		}
		if first == nil {
			first = c
		}
		if c.Props.Get(ical.PropRecurrenceID) == nil {
			return c
		}
	}
	return first
}

// setRaw sets a property's value as it is written (no VALUE parameter).
func setRaw(props ical.Props, name, v string) {
	p := ical.NewProp(name)
	p.Value = v
	props.Set(p)
}

// setTextNoType sets an escaped text value without a VALUE parameter (for
// properties whose type is not TEXT by default, like X- ones).
func setTextNoType(props ical.Props, name, v string) {
	p := ical.NewProp(name)
	p.SetText(v)
	p.Params.Del(ical.ParamValue)
	props.Set(p)
}

func text(c *ical.Component, name string) string {
	v, _ := c.Props.Text(name)
	return v
}

// dateTime reads a DTSTART-like property: its time, whether it is a day,
// and its location (TZID, else loc for floating times).
func dateTime(p *ical.Prop, loc *time.Location) (time.Time, bool, error) {
	if p == nil {
		return time.Time{}, false, ErrTimes
	}
	v := p.Value
	day := p.ValueType() == ical.ValueDate || (p.Params.Get(ical.ParamValue) == "" && len(v) == 8)
	if day {
		t, err := time.ParseInLocation("20060102", v, loc)
		return t, true, err
	}
	if tz := p.Params.Get(ical.PropTimezoneID); tz != "" {
		if l, err := loadLocation(tz); err == nil {
			loc = l
		}
	}
	if strings.HasSuffix(v, "Z") {
		t, err := time.Parse("20060102T150405Z", v)
		return t, false, err
	}
	t, err := time.ParseInLocation("20060102T150405", v, loc)
	return t, false, err
}

// loadLocation also reads the Windows-like and prefixed TZIDs some clients
// write ("/freeassociation.sourceforge.net/Europe/Paris").
func loadLocation(tz string) (*time.Location, error) {
	tz = strings.Trim(tz, `"`)
	if l, err := time.LoadLocation(tz); err == nil {
		return l, nil
	}
	parts := strings.Split(tz, "/")
	for i := range parts {
		if l, err := time.LoadLocation(strings.Join(parts[i:], "/")); err == nil && i > 0 {
			return l, nil
		}
	}
	return nil, fmt.Errorf("unknown time zone %q", tz)
}

// endOf is the end of an event (DTEND, DTSTART+DURATION, or a day / no
// length when absent).
func endOf(c *ical.Component, start time.Time, day bool, loc *time.Location) time.Time {
	if p := c.Props.Get(ical.PropDateTimeEnd); p != nil {
		if t, _, err := dateTime(p, loc); err == nil && !t.Before(start) {
			return t
		}
	}
	if p := c.Props.Get(ical.PropDuration); p != nil {
		if d, err := p.Duration(); err == nil && d >= 0 {
			if day && d%(24*time.Hour) == 0 {
				return start.AddDate(0, 0, int(d/(24*time.Hour)))
			}
			return start.Add(d)
		}
	}
	if day {
		return start.AddDate(0, 0, 1)
	}
	return start
}

// remindersOf reads the alarms relative to the start, in minutes before.
func remindersOf(c *ical.Component, start, end time.Time) []int {
	var out []int
	for _, a := range c.Children {
		if a.Name != ical.CompAlarm {
			continue
		}
		p := a.Props.Get(ical.PropTrigger)
		if p == nil {
			continue
		}
		var before time.Duration
		if p.ValueType() == ical.ValueDateTime || strings.HasSuffix(p.Value, "Z") {
			t, err := time.Parse("20060102T150405Z", p.Value)
			if err != nil {
				continue
			}
			before = start.Sub(t)
		} else {
			d, err := p.Duration()
			if err != nil {
				continue
			}
			if strings.EqualFold(p.Params.Get("RELATED"), "END") {
				d += end.Sub(start)
			}
			before = -d
		}
		m := int(before / time.Minute)
		if m < 0 || m > 60*24*28 {
			continue
		}
		dup := false
		for _, x := range out {
			dup = dup || x == m
		}
		if !dup {
			out = append(out, m)
		}
	}
	return out
}

// Parse reads the main event of an object for the form; loc is the zone of
// floating times and all-day events (the NAS's).
func Parse(data []byte, loc *time.Location) (Event, error) {
	cal, err := Decode(data)
	if err != nil {
		return Event{}, err
	}
	c := master(cal)
	if c == nil {
		return Event{}, ErrNoData
	}
	start, day, err := dateTime(c.Props.Get(ical.PropDateTimeStart), loc)
	if err != nil {
		return Event{}, ErrTimes
	}
	end := endOf(c, start, day, loc)
	ev := Event{UID: text(c, ical.PropUID), Title: text(c, ical.PropSummary), Location: text(c, ical.PropLocation),
		Notes: text(c, ical.PropDescription), AllDay: day, Reminders: remindersOf(c, start, end)}
	if day {
		last := end.AddDate(0, 0, -1)
		if last.Before(start) {
			last = start
		}
		ev.Start, ev.End = start.Format(dayFmt), last.Format(dayFmt)
	} else {
		ev.Start, ev.End = start.In(loc).Format(time.RFC3339), end.In(loc).Format(time.RFC3339)
	}
	if p := c.Props.Get(ical.PropRecurrenceRule); p != nil {
		ev.Repeat = repeatOf(p.Value, loc)
	}
	return ev, nil
}

func setTime(c *ical.Component, name string, t time.Time, day bool) {
	p := ical.NewProp(name)
	if day {
		p.SetDate(t)
	} else if t.Location() == time.UTC {
		p.Value = t.UTC().Format("20060102T150405Z")
	} else {
		p.Params.Set(ical.PropTimezoneID, t.Location().String())
		p.Value = t.Format("20060102T150405")
	}
	c.Props.Set(p)
}

func setText(c *ical.Component, name, v string) {
	if v == "" {
		c.Props.Del(name)
		return
	}
	c.Props.SetText(name, v)
}

// writeLoc is the zone of the times written: the one of the existing
// DTSTART when the NAS knows it, else loc. UTC and "Local" (no IANA name)
// write UTC times.
func writeLoc(c *ical.Component, loc *time.Location) *time.Location {
	if c != nil {
		if p := c.Props.Get(ical.PropDateTimeStart); p != nil {
			if tz := p.Params.Get(ical.PropTimezoneID); tz != "" {
				if l, err := loadLocation(tz); err == nil {
					return l
				}
			}
		}
	}
	if loc == nil || loc.String() == "Local" {
		return time.UTC
	}
	return loc
}

// Apply writes the form's event into an object: a new one (old nil), or the
// existing one with only the fields of the form replaced. loc is the zone of
// the NAS.
func Apply(old []byte, ev Event, loc *time.Location, now time.Time) ([]byte, error) {
	ev.Title = clean(ev.Title, MaxTitle, false)
	ev.Location = clean(ev.Location, MaxLocation, false)
	ev.Notes = clean(ev.Notes, MaxNotes, true)
	if ev.Title == "" {
		return nil, ErrTitle
	}
	if len(ev.Reminders) > MaxReminders {
		return nil, ErrRemind
	}
	for _, m := range ev.Reminders {
		if m < 0 || m > 60*24*28 {
			return nil, ErrRemind
		}
	}
	var cal *ical.Calendar
	var c *ical.Component
	if old != nil {
		var err error
		if cal, err = Decode(old); err != nil {
			return nil, err
		}
		if c = master(cal); c == nil {
			return nil, ErrNoData
		}
	} else {
		cal = ical.NewCalendar()
		cal.Props.SetText(ical.PropVersion, "2.0")
		cal.Props.SetText(ical.PropProductID, prodID)
		c = ical.NewComponent(ical.CompEvent)
		uid := ev.UID
		if uid == "" {
			uid = NewUID()
		}
		c.Props.SetText(ical.PropUID, clean(uid, 200, false))
		created := ical.NewProp(ical.PropCreated)
		created.Value = now.UTC().Format("20060102T150405Z")
		c.Props.Set(created)
		cal.Children = append(cal.Children, c)
	}
	wl := writeLoc(c, loc)
	sp, err := parseSpan(ev, wl)
	if err != nil {
		return nil, err
	}
	// The repeat: unchanged when the form sends back a custom rule as is.
	rule := ""
	if ev.Repeat != nil && ev.Repeat.Custom && ev.Repeat.Rule != "" {
		if p := c.Props.Get(ical.PropRecurrenceRule); p != nil && p.Value == ev.Repeat.Rule {
			rule = p.Value
		} else {
			return nil, ErrRepeat
		}
	} else if rule, err = ruleOf(ev.Repeat, wl); err != nil {
		return nil, err
	}

	setText(c, ical.PropSummary, ev.Title)
	setText(c, ical.PropLocation, ev.Location)
	setText(c, ical.PropDescription, ev.Notes)
	c.Props.Del(ical.PropDuration)
	setTime(c, ical.PropDateTimeStart, sp.start, sp.allDay)
	setTime(c, ical.PropDateTimeEnd, sp.end, sp.allDay)
	oldRule := ""
	if p := c.Props.Get(ical.PropRecurrenceRule); p != nil {
		oldRule = p.Value
	}
	if rule == "" {
		c.Props.Del(ical.PropRecurrenceRule)
	} else {
		p := ical.NewProp(ical.PropRecurrenceRule)
		p.SetValueType(ical.ValueRecurrence)
		p.Value = rule
		c.Props.Set(p)
	}
	if rule != oldRule || rule == "" {
		// Exceptions belong to the old series.
		c.Props.Del(ical.PropExceptionDates)
		kept := cal.Children[:0]
		for _, x := range cal.Children {
			if x != c && x.Name == ical.CompEvent && x.Props.Get(ical.PropRecurrenceID) != nil {
				continue
			}
			kept = append(kept, x)
		}
		cal.Children = kept
	}
	// The reminders: the form's, as display alarms.
	var children []*ical.Component
	for _, x := range c.Children {
		if x.Name != ical.CompAlarm {
			children = append(children, x)
		}
	}
	for _, m := range ev.Reminders {
		a := ical.NewComponent(ical.CompAlarm)
		a.Props.SetText(ical.PropAction, "DISPLAY")
		a.Props.SetText(ical.PropDescription, ev.Title)
		tp := ical.NewProp(ical.PropTrigger)
		tp.Value = "-PT" + strconv.Itoa(m) + "M"
		if m == 0 {
			tp.Value = "PT0S"
		}
		a.Props.Set(tp)
		children = append(children, a)
	}
	c.Children = children
	stamp := ical.NewProp(ical.PropDateTimeStamp)
	stamp.Value = now.UTC().Format("20060102T150405Z")
	c.Props.Set(stamp)
	lm := ical.NewProp(ical.PropLastModified)
	lm.Value = stamp.Value
	c.Props.Set(lm)
	if old != nil {
		seq := 0
		if p := c.Props.Get(ical.PropSequence); p != nil {
			seq, _ = p.Int()
		}
		sq := ical.NewProp(ical.PropSequence)
		sq.Value = strconv.Itoa(seq + 1)
		c.Props.Set(sq)
	}
	ensureTimezones(cal)
	return Encode(cal)
}

// Exclude removes one occurrence of a series (EXDATE at its start).
func Exclude(old []byte, occurrence time.Time, loc *time.Location, now time.Time) ([]byte, error) {
	cal, err := Decode(old)
	if err != nil {
		return nil, err
	}
	c := master(cal)
	if c == nil || c.Props.Get(ical.PropRecurrenceRule) == nil {
		return nil, ErrRepeat
	}
	_, day, err := dateTime(c.Props.Get(ical.PropDateTimeStart), loc)
	if err != nil {
		return nil, ErrTimes
	}
	p := ical.NewProp(ical.PropExceptionDates)
	sp := c.Props.Get(ical.PropDateTimeStart)
	if day {
		p.SetDate(occurrence.In(loc))
	} else if tz := sp.Params.Get(ical.PropTimezoneID); tz != "" {
		if l, err := loadLocation(tz); err == nil {
			p.Params.Set(ical.PropTimezoneID, tz)
			p.Value = occurrence.In(l).Format("20060102T150405")
		} else {
			p.Value = occurrence.UTC().Format("20060102T150405Z")
		}
	} else if strings.HasSuffix(sp.Value, "Z") {
		p.Value = occurrence.UTC().Format("20060102T150405Z")
	} else {
		p.Value = occurrence.In(loc).Format("20060102T150405")
	}
	c.Props.Add(p)
	// An exception already made for that occurrence goes too.
	kept := cal.Children[:0]
	for _, x := range cal.Children {
		if x != c && x.Name == ical.CompEvent {
			if rid, _, err := dateTime(x.Props.Get(ical.PropRecurrenceID), loc); err == nil && rid.Equal(occurrence) {
				continue
			}
		}
		kept = append(kept, x)
	}
	cal.Children = kept
	stamp := ical.NewProp(ical.PropDateTimeStamp)
	stamp.Value = now.UTC().Format("20060102T150405Z")
	c.Props.Set(stamp)
	return Encode(cal)
}

// ensureTimezones adds a VTIMEZONE for each TZID used and not defined.
func ensureTimezones(cal *ical.Calendar) {
	have := map[string]bool{}
	for _, c := range cal.Children {
		if c.Name == ical.CompTimezone {
			have[text(c, ical.PropTimezoneID)] = true
		}
	}
	used := map[string]int{} // TZID -> first year used
	var walk func(c *ical.Component)
	walk = func(c *ical.Component) {
		if c.Name == ical.CompTimezone {
			return
		}
		for _, ps := range c.Props {
			for _, p := range ps {
				if tz := p.Params.Get(ical.PropTimezoneID); tz != "" {
					y, _ := strconv.Atoi(p.Value[:min(4, len(p.Value))])
					if cur, ok := used[tz]; !ok || (y > 0 && y < cur) {
						used[tz] = y
					}
				}
			}
		}
		for _, x := range c.Children {
			walk(x)
		}
	}
	walk(cal.Component)
	var tzs []*ical.Component
	for tz, year := range used {
		if have[tz] {
			continue
		}
		l, err := loadLocation(tz)
		if err != nil {
			continue
		}
		if year < 1900 {
			year = time.Now().Year()
		}
		tzs = append(tzs, Timezone(tz, l, year))
	}
	if len(tzs) > 0 {
		cal.Children = append(tzs, cal.Children...)
	}
}

// Timezone describes loc as a VTIMEZONE from year on: its standard and
// daylight times, with yearly rules worked out from that year's changes.
func Timezone(tzid string, loc *time.Location, year int) *ical.Component {
	tz := ical.NewComponent(ical.CompTimezone)
	tz.Props.SetText(ical.PropTimezoneID, tzid)
	jan := time.Date(year, 1, 1, 0, 0, 0, 0, loc)
	type change struct {
		at       time.Time // local wall time just before the change
		instant  time.Time
		from, to int
	}
	var changes []change
	prev := jan
	_, prevOff := prev.Zone()
	for t := jan.Add(time.Hour); t.Year() == year; t = t.Add(time.Hour) {
		_, off := t.Zone()
		if off != prevOff {
			// Find the exact second.
			lo, hi := t.Add(-time.Hour), t
			for hi.Sub(lo) > time.Second {
				mid := lo.Add(hi.Sub(lo) / 2)
				if _, o := mid.Zone(); o == prevOff {
					lo = mid
				} else {
					hi = mid
				}
			}
			changes = append(changes, change{at: hi.UTC().Add(time.Duration(prevOff) * time.Second), instant: hi, from: prevOff, to: off})
			prevOff = off
		}
	}
	offset := func(s int) string {
		sign := "+"
		if s < 0 {
			sign, s = "-", -s
		}
		return fmt.Sprintf("%s%02d%02d", sign, s/3600, s%3600/60)
	}
	if len(changes) == 0 {
		_, off := jan.Zone()
		name, _ := jan.Zone()
		std := ical.NewComponent(ical.CompTimezoneStandard)
		setRaw(std.Props, ical.PropDateTimeStart, "19700101T000000")
		setRaw(std.Props, ical.PropTimezoneOffsetFrom, offset(off))
		setRaw(std.Props, ical.PropTimezoneOffsetTo, offset(off))
		std.Props.SetText(ical.PropTimezoneName, name)
		tz.Children = append(tz.Children, std)
		return tz
	}
	days := []string{"SU", "MO", "TU", "WE", "TH", "FR", "SA"}
	for _, ch := range changes {
		kind := ical.CompTimezoneStandard
		if ch.to > ch.from {
			kind = ical.CompTimezoneDaylight
		}
		c := ical.NewComponent(kind)
		at := ch.at
		setRaw(c.Props, ical.PropDateTimeStart, at.Format("20060102T150405"))
		setRaw(c.Props, ical.PropTimezoneOffsetFrom, offset(ch.from))
		setRaw(c.Props, ical.PropTimezoneOffsetTo, offset(ch.to))
		name, _ := ch.instant.In(loc).Zone()
		c.Props.SetText(ical.PropTimezoneName, name)
		// Which weekday of the month: the last one when no other follows.
		n := (at.Day()-1)/7 + 1
		last := at.AddDate(0, 0, 7).Month() != at.Month()
		ord := strconv.Itoa(n)
		if last {
			ord = "-1"
		}
		rr := ical.NewProp(ical.PropRecurrenceRule)
		rr.SetValueType(ical.ValueRecurrence)
		rr.Value = "FREQ=YEARLY;BYMONTH=" + strconv.Itoa(int(at.Month())) + ";BYDAY=" + ord + days[at.Weekday()]
		c.Props.Set(rr)
		tz.Children = append(tz.Children, c)
	}
	return tz
}

// ---- Import and export ----

// Item is one object made from an imported file.
type Item struct {
	UID  string
	Data []byte
}

// SplitICS cuts an .ics file (one or more VCALENDAR) into one object per
// UID, each with the time zones it uses. max bounds the objects.
func SplitICS(data []byte, max int) ([]Item, error) {
	dec := ical.NewDecoder(bytes.NewReader(data))
	tzs := map[string]*ical.Component{}
	groups := map[string][]*ical.Component{}
	var order []string
	for {
		cal, err := dec.Decode()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(order) > 0 {
				break // trailing garbage after valid calendars
			}
			return nil, err
		}
		for _, c := range cal.Children {
			switch c.Name {
			case ical.CompTimezone:
				tzs[text(c, ical.PropTimezoneID)] = c
			case ical.CompEvent, ical.CompToDo:
				uid := text(c, ical.PropUID)
				if uid == "" {
					uid = NewUID()
					c.Props.SetText(ical.PropUID, uid)
				}
				if c.Props.Get(ical.PropDateTimeStamp) == nil {
					p := ical.NewProp(ical.PropDateTimeStamp)
					p.Value = time.Now().UTC().Format("20060102T150405Z")
					c.Props.Set(p)
				}
				if _, ok := groups[uid]; !ok {
					if len(order) >= max {
						return nil, fmt.Errorf("too many events in the file (at most %d)", max)
					}
					order = append(order, uid)
				}
				groups[uid] = append(groups[uid], c)
			}
		}
	}
	var out []Item
	for _, uid := range order {
		cal := ical.NewCalendar()
		cal.Props.SetText(ical.PropVersion, "2.0")
		cal.Props.SetText(ical.PropProductID, prodID)
		used := map[string]bool{}
		for _, c := range groups[uid] {
			for _, ps := range c.Props {
				for _, p := range ps {
					if tz := p.Params.Get(ical.PropTimezoneID); tz != "" {
						used[tz] = true
					}
				}
			}
		}
		for tz := range used {
			if c, ok := tzs[tz]; ok {
				cal.Children = append(cal.Children, c)
			}
		}
		cal.Children = append(cal.Children, groups[uid]...)
		ensureTimezones(cal)
		b, err := Encode(cal)
		if err != nil {
			continue // an invalid event is skipped, not the whole file
		}
		out = append(out, Item{UID: uid, Data: b})
	}
	return out, nil
}

// MergeICS joins objects into one .ics file (each time zone once).
func MergeICS(objs [][]byte, name string) ([]byte, error) {
	cal := ical.NewCalendar()
	cal.Props.SetText(ical.PropVersion, "2.0")
	cal.Props.SetText(ical.PropProductID, prodID)
	if name != "" {
		setTextNoType(cal.Props, "X-WR-CALNAME", clean(name, 100, false))
	}
	seen := map[string]bool{}
	var tzs, items []*ical.Component
	for _, b := range objs {
		c, err := Decode(b)
		if err != nil {
			continue
		}
		for _, x := range c.Children {
			switch x.Name {
			case ical.CompTimezone:
				if id := text(x, ical.PropTimezoneID); !seen[id] {
					seen[id] = true
					tzs = append(tzs, x)
				}
			case ical.CompEvent, ical.CompToDo, ical.CompJournal:
				items = append(items, x)
			}
		}
	}
	if len(items) == 0 {
		// An empty calendar is still a valid file.
		return []byte("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:" + prodID + "\r\nEND:VCALENDAR\r\n"), nil
	}
	cal.Children = append(tzs, items...)
	return Encode(cal)
}
