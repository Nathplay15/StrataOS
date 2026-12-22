package agenda

import (
	"sort"
	"strings"
	"time"

	"github.com/emersion/go-ical"
	"github.com/teambition/rrule-go"
)

// Occurrence is one event (or one time of a repeated event) in a range.
type Occurrence struct {
	Calendar  string `json:"calendar"`
	ID        string `json:"id"` // object name
	Title     string `json:"title"`
	Location  string `json:"location,omitempty"`
	Start     string `json:"start"` // RFC 3339, or a day (all day)
	End       string `json:"end"`   // all day: last day (included)
	AllDay    bool   `json:"allDay,omitempty"`
	Recurring bool   `json:"recurring,omitempty"`
	// Birthday of a contact (Calendar "birthdays", ID the contact).
	Birthday bool `json:"birthday,omitempty"`
	Age      int  `json:"age,omitempty"`

	At        time.Time `json:"-"` // start
	Until     time.Time `json:"-"` // end (exclusive)
	Reminders []int     `json:"-"` // minutes before At
}

// exdates reads EXDATE values (one or a comma list per property).
func exdates(c *ical.Component, loc *time.Location) []time.Time {
	var out []time.Time
	for _, p := range c.Props[ical.PropExceptionDates] {
		for _, v := range strings.Split(p.Value, ",") {
			q := p
			q.Value = strings.TrimSpace(v)
			if t, _, err := dateTime(&q, loc); err == nil {
				out = append(out, t)
			}
		}
	}
	return out
}

func overlaps(start, end, from, to time.Time) bool {
	if end.Equal(start) {
		return !start.Before(from) && start.Before(to)
	}
	return start.Before(to) && end.After(from)
}

func occurrence(c *ical.Component, start, end time.Time, day bool, loc *time.Location) Occurrence {
	o := Occurrence{Title: text(c, ical.PropSummary), Location: text(c, ical.PropLocation), AllDay: day, At: start, Until: end}
	if day {
		last := end.AddDate(0, 0, -1)
		if last.Before(start) {
			last = start
		}
		o.Start, o.End = start.Format(dayFmt), last.Format(dayFmt)
	} else {
		o.Start, o.End = start.In(loc).Format(time.RFC3339), end.In(loc).Format(time.RFC3339)
	}
	o.Reminders = remindersOf(c, start, end)
	return o
}

// Expand lists the occurrences of an object's events in [from, to): its
// single events, the times of its repeated ones (without the excluded and
// cancelled ones), and their exceptions. loc is the zone of floating times
// and all-day events.
func Expand(data []byte, from, to time.Time, loc *time.Location) ([]Occurrence, error) {
	cal, err := Decode(data)
	if err != nil {
		return nil, err
	}
	return expandCal(cal, from, to, loc), nil
}

func cancelled(c *ical.Component) bool {
	return strings.EqualFold(text(c, ical.PropStatus), "CANCELLED")
}

func expandCal(cal *ical.Calendar, from, to time.Time, loc *time.Location) []Occurrence {
	var out []Occurrence
	type key struct {
		uid string
		at  int64
	}
	overridden := map[key]bool{}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropRecurrenceID) == nil {
			continue
		}
		if rid, _, err := dateTime(c.Props.Get(ical.PropRecurrenceID), loc); err == nil {
			overridden[key{text(c, ical.PropUID), rid.Unix()}] = true
		}
		start, day, err := dateTime(c.Props.Get(ical.PropDateTimeStart), loc)
		if err != nil || cancelled(c) {
			continue
		}
		end := endOf(c, start, day, loc)
		if overlaps(start, end, from, to) {
			o := occurrence(c, start, end, day, loc)
			o.Recurring = true
			out = append(out, o)
		}
	}
	for _, c := range cal.Children {
		if c.Name != ical.CompEvent || c.Props.Get(ical.PropRecurrenceID) != nil || cancelled(c) {
			continue
		}
		start, day, err := dateTime(c.Props.Get(ical.PropDateTimeStart), loc)
		if err != nil {
			continue
		}
		end := endOf(c, start, day, loc)
		rp := c.Props.Get(ical.PropRecurrenceRule)
		if rp == nil {
			if overlaps(start, end, from, to) {
				out = append(out, occurrence(c, start, end, day, loc))
			}
			continue
		}
		opt, err := rrule.StrToROptionInLocation(rp.Value, start.Location())
		if err != nil || opt.Freq == rrule.SECONDLY || opt.Freq == rrule.MINUTELY {
			continue // a rule that cannot be listed in bounded time
		}
		opt.Dtstart = start
		rule, err := rrule.NewRRule(*opt)
		if err != nil {
			continue
		}
		set := rrule.Set{}
		set.RRule(rule)
		for _, x := range exdates(c, loc) {
			set.ExDate(x)
		}
		dur := end.Sub(start)
		days := 0
		if day {
			days = int((dur + 12*time.Hour) / (24 * time.Hour))
		}
		uid := text(c, ical.PropUID)
		// Iterate from the first time, up to the range's end, within bounds.
		next := set.Iterator()
		steps, n := 0, 0
		for t, ok := next(); ok && t.Before(to) && steps < maxSteps && n < MaxOccurrences; t, ok = next() {
			steps++
			e := t.Add(dur)
			if day {
				e = t.AddDate(0, 0, days)
			}
			if !overlaps(t, e, from, to) || overridden[key{uid, t.Unix()}] {
				continue
			}
			n++
			o := occurrence(c, t, e, day, loc)
			o.Recurring = true
			out = append(out, o)
		}
	}
	return out
}

// maxSteps bounds the times computed for one repeated event (an hourly
// rule over decades).
const maxSteps = 500000

// Sort orders occurrences by start, all-day ones first, then by title.
func Sort(occ []Occurrence) {
	sort.SliceStable(occ, func(i, j int) bool {
		a, b := occ[i], occ[j]
		if !a.At.Equal(b.At) {
			return a.At.Before(b.At)
		}
		if a.AllDay != b.AllDay {
			return a.AllDay
		}
		return a.Title < b.Title
	})
}
