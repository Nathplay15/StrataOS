package lists

import (
	"slices"
	"time"
)

// DateLayout and TimeLayout are the forms of a due day and time.
const (
	DateLayout = "2006-01-02"
	TimeLayout = "15:04"
	// DefaultRemindTime is when the reminder of a task without a time is sent.
	DefaultRemindTime = "08:00"
)

// ParseDay reads a due day (at midnight, local time).
func ParseDay(s string) (time.Time, error) {
	t, err := time.ParseInLocation(DateLayout, s, time.Local)
	if err != nil {
		return time.Time{}, Invalid("invalid date")
	}
	return t, nil
}

// CheckTask validates the task fields of an item: a due day, an optional
// time (a time needs a day), a repetition (needs a day) and a reminder
// (needs a day).
func CheckTask(it *Item) error {
	if it.Due == "" {
		if it.Time != "" || it.Repeat != nil || it.Remind {
			return Invalid("choose a day first")
		}
		return nil
	}
	d, err := ParseDay(it.Due)
	if err != nil {
		return err
	}
	if it.Time != "" {
		if _, err := time.Parse(TimeLayout, it.Time); err != nil {
			return Invalid("invalid time")
		}
	}
	if it.Repeat != nil {
		r, err := CheckRepeat(*it.Repeat, d)
		if err != nil {
			return err
		}
		it.Repeat = &r
	}
	return nil
}

// CheckRepeat validates a repetition starting on the due day d.
func CheckRepeat(r Repeat, d time.Time) (Repeat, error) {
	if r.Every == 0 {
		r.Every = 1
	}
	if r.Every < 1 || r.Every > 365 {
		return r, Invalid("invalid repetition")
	}
	switch r.Unit {
	case "day":
		r.Days, r.MonthDay = nil, 0
	case "week":
		r.MonthDay = 0
		var days []int
		for _, x := range r.Days {
			if x < 0 || x > 6 {
				return r, Invalid("invalid day of the week")
			}
			if !slices.Contains(days, x) {
				days = append(days, x)
			}
		}
		slices.Sort(days)
		r.Days = days
	case "month":
		r.Days = nil
		if r.MonthDay < 1 || r.MonthDay > 31 {
			r.MonthDay = d.Day()
		}
	default:
		return r, Invalid("invalid repetition")
	}
	return r, nil
}

// weekStart is the Monday of the week of d (weeks of a repetition every N
// weeks are counted from Monday).
func weekStart(d time.Time) time.Time {
	off := (int(d.Weekday()) + 6) % 7
	return time.Date(d.Year(), d.Month(), d.Day()-off, 0, 0, 0, 0, d.Location())
}

func daysBetween(a, b time.Time) int {
	// Calendar days, immune to daylight saving changes.
	ua := time.Date(a.Year(), a.Month(), a.Day(), 0, 0, 0, 0, time.UTC)
	ub := time.Date(b.Year(), b.Month(), b.Day(), 0, 0, 0, 0, time.UTC)
	return int(ub.Sub(ua).Hours() / 24)
}

func addMonthsClamped(d time.Time, n, day int) time.Time {
	first := time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, d.Location())
	last := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, d.Location()).Day()
	return time.Date(first.Year(), first.Month(), min(day, last), 0, 0, 0, 0, d.Location())
}

// Next returns the occurrence of r after the day d.
func Next(d time.Time, r Repeat) time.Time {
	every := max(r.Every, 1)
	d = time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, d.Location())
	switch r.Unit {
	case "week":
		if len(r.Days) == 0 {
			return d.AddDate(0, 0, 7*every)
		}
		anchor := weekStart(d)
		for i := 1; i <= 7*every+7; i++ {
			c := d.AddDate(0, 0, i)
			weeks := daysBetween(anchor, weekStart(c)) / 7
			if weeks%every == 0 && slices.Contains(r.Days, int(c.Weekday())) {
				return c
			}
		}
		return d.AddDate(0, 0, 7*every)
	case "month":
		day := r.MonthDay
		if day < 1 {
			day = d.Day()
		}
		return addMonthsClamped(d, every, day)
	default:
		return d.AddDate(0, 0, every)
	}
}

// Complete checks an item off for user at now. A repeating task is not left
// checked: it moves to its next occurrence after today (an overdue task
// done late does not come back for the days missed), and the last time it
// was done is kept.
func Complete(it *Item, user string, now time.Time) {
	if it.Repeat == nil || it.Due == "" {
		it.Done, it.DoneBy, it.DoneAt = true, user, now
		return
	}
	d, err := ParseDay(it.Due)
	if err != nil {
		it.Done, it.DoneBy, it.DoneAt = true, user, now
		return
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	next := Next(d, *it.Repeat)
	for i := 0; !next.After(today) && i < 5000; i++ {
		next = Next(next, *it.Repeat)
	}
	it.Due = next.Format(DateLayout)
	it.Done, it.DoneBy, it.DoneAt = false, "", time.Time{}
	it.LastDone, it.LastDoneBy = now, user
	it.Reminded = ""
}

// DueAt is when a task is due: its day at its time, or at
// DefaultRemindTime without one. ok is false for an item without a day.
func DueAt(it *Item) (time.Time, bool) {
	if it.Due == "" {
		return time.Time{}, false
	}
	at := it.Time
	if at == "" {
		at = DefaultRemindTime
	}
	t, err := time.ParseInLocation(DateLayout+" "+TimeLayout, it.Due+" "+at, time.Local)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

// OccurrenceKey names the current occurrence of a task (what Reminded holds).
func OccurrenceKey(it *Item) string { return it.Due + " " + it.Time }

// ReminderDue tells whether the reminder of an item must be sent at now:
// asked for, not done, due, not sent yet for this occurrence, and not more
// than a day late (a NAS switched off for a week does not send a pile of
// old reminders when it starts).
func ReminderDue(it *Item, now time.Time) bool {
	if !it.Remind || it.Done || it.Reminded == OccurrenceKey(it) {
		return false
	}
	at, ok := DueAt(it)
	return ok && !now.Before(at) && now.Sub(at) < 24*time.Hour
}

// Recipients returns who receives the reminder of an item of l: its
// assignee when that account still has the list, otherwise everyone who has
// it (members lists every account of the NAS, for a list shared with all).
func Recipients(l *List, it *Item, members []string, groups func(string) []string) []string {
	if it.Assignee != "" && l.Access(it.Assignee, groups) {
		return []string{it.Assignee}
	}
	var out []string
	for _, u := range members {
		if l.Access(u, groups) {
			out = append(out, u)
		}
	}
	return out
}
