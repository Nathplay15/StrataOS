package upkeep

import (
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Status of a task.
const (
	StatusOverdue = "overdue" // past its date or its mileage
	StatusSoon    = "soon"    // within its reminder delay
	StatusOK      = "ok"
	StatusUnknown = "unknown" // never done: no date to count from
)

// Due is when a task is next due.
type Due struct {
	Task  string `json:"task"`
	Title string `json:"title"`
	// Date: the next date (by months, or the fixed due date); "" if none.
	Date string `json:"date,omitempty"`
	// Km: the mileage it is due at (by km); 0 if none.
	Km int `json:"km,omitempty"`
	// KmLeft: kilometres until then (negative: past).
	KmLeft *int `json:"kmLeft,omitempty"`
	// KmDate: the day the mileage should be reached at the usual pace.
	KmDate string `json:"kmDate,omitempty"`
	// Days: days left until the earliest of Date and KmDate (negative: late).
	Days   *int   `json:"days,omitempty"`
	Status string `json:"status"`
	// LastDate, LastKm: when it was last done.
	LastDate string `json:"lastDate,omitempty"`
	LastKm   int    `json:"lastKm,omitempty"`
}

func day(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }

func daysBetween(a, b time.Time) int { return int(math.Round(day(b).Sub(day(a)).Hours() / 24)) }

// addMonths adds months to a date, staying in the month (31 Jan + 1 month
// is 28 or 29 Feb, not 2 or 3 March).
func addMonths(t time.Time, m int) time.Time {
	y, mo, d := t.Date()
	first := time.Date(y, mo+time.Month(m), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(d, last), 0, 0, 0, 0, time.UTC)
}

// Mileage is the last known mileage of a vehicle and the day it was read
// (from the readings and the history).
func (a *Asset) Mileage() (km int, date string) {
	for _, p := range a.kmPoints() {
		if p.Date > date || (p.Date == date && p.Km > km) {
			km, date = p.Km, p.Date
		}
	}
	return
}

func (a *Asset) kmPoints() []Reading {
	pts := make([]Reading, 0, len(a.Readings)+len(a.Events))
	pts = append(pts, a.Readings...)
	for _, e := range a.Events {
		if e.Km > 0 {
			pts = append(pts, Reading{Date: e.Date, Km: e.Km})
		}
	}
	sort.Slice(pts, func(i, j int) bool { return pts[i].Date < pts[j].Date })
	return pts
}

// KmPerYear is the usual pace of a vehicle, from its readings over the
// last two years (at least 30 days apart); 0 when not known.
func (a *Asset) KmPerYear() int {
	pts := a.kmPoints()
	if len(pts) < 2 {
		return 0
	}
	last := pts[len(pts)-1]
	lt, err := ParseDate(last.Date)
	if err != nil {
		return 0
	}
	from := lt.AddDate(-2, 0, 0).Format(time.DateOnly)
	for _, p := range pts {
		if p.Date < from {
			continue
		}
		ft, err := ParseDate(p.Date)
		if err != nil {
			continue
		}
		d := daysBetween(ft, lt)
		if d < 30 || last.Km <= p.Km {
			return 0
		}
		return int(math.Round(float64(last.Km-p.Km) / float64(d) * 365))
	}
	return 0
}

// last is when a task was last done: its latest event, or what was said
// when it was made.
func (a *Asset) last(t *Task) (date string, km int) {
	date, km = t.LastDate, t.LastKm
	for _, e := range a.Events {
		if e.Task != t.ID {
			continue
		}
		if e.Date > date {
			date = e.Date
			if e.Km > 0 {
				km = e.Km
			}
		} else if e.Date == date && e.Km > km {
			km = e.Km
		}
	}
	return
}

// DueOf computes when a task of the asset is next due, on day now.
func (a *Asset) DueOf(t *Task, now time.Time) Due {
	d := Due{Task: t.ID, Title: t.Title, Status: StatusUnknown}
	d.LastDate, d.LastKm = a.last(t)
	today := day(now)
	days := func(s string) *int {
		if x, err := ParseDate(s); err == nil {
			n := daysBetween(today, x)
			return &n
		}
		return nil
	}
	// By date.
	switch {
	case t.DueDate != "":
		d.Date = t.DueDate
	case t.Months > 0 && d.LastDate != "":
		if lt, err := ParseDate(d.LastDate); err == nil {
			d.Date = addMonths(lt, t.Months).Format(time.DateOnly)
		}
	}
	var dd, kd *int
	if d.Date != "" {
		dd = days(d.Date)
	}
	// By mileage (vehicles only).
	kmLate, kmSoon := false, false
	if t.Km > 0 && Vehicle(a.Kind) && d.LastKm > 0 {
		d.Km = d.LastKm + t.Km
		if cur, curDate := a.Mileage(); curDate != "" {
			left := d.Km - cur
			d.KmLeft = &left
			kmLate, kmSoon = left <= 0, left <= DefaultRemindKm
			if pace := a.KmPerYear(); pace > 0 && left > 0 {
				if ct, err := ParseDate(curDate); err == nil {
					est := ct.AddDate(0, 0, int(math.Round(float64(left)/float64(pace)*365)))
					d.KmDate = est.Format(time.DateOnly)
					kd = days(d.KmDate)
				}
			}
		}
	}
	switch {
	case dd != nil && kd != nil:
		d.Days = dd
		if *kd < *dd {
			d.Days = kd
		}
	case dd != nil:
		d.Days = dd
	case kd != nil:
		d.Days = kd
	}
	switch {
	case kmLate || (dd != nil && *dd < 0):
		d.Status = StatusOverdue
	case kmSoon || (d.Days != nil && *d.Days <= t.remind()):
		d.Status = StatusSoon
	case d.Days != nil || d.KmLeft != nil:
		d.Status = StatusOK
	}
	return d
}

func (t *Task) remind() int {
	if t.RemindDays > 0 {
		return t.RemindDays
	}
	return DefaultRemindDays
}

// DueAll lists the tasks of the asset with when they are due, the most
// urgent first.
func (a *Asset) DueAll(now time.Time) []Due {
	out := make([]Due, 0, len(a.Tasks))
	for i := range a.Tasks {
		out = append(out, a.DueOf(&a.Tasks[i], now))
	}
	SortDue(out)
	return out
}

var statusRank = map[string]int{StatusOverdue: 0, StatusSoon: 1, StatusOK: 2, StatusUnknown: 3}

// CompareDue orders the late tasks first, then by days left, then by title.
func CompareDue(x, y Due) int {
	if rx, ry := statusRank[x.Status], statusRank[y.Status]; rx != ry {
		return rx - ry
	}
	dx, dy := math.MaxInt, math.MaxInt
	if x.Days != nil {
		dx = *x.Days
	}
	if y.Days != nil {
		dy = *y.Days
	}
	switch {
	case dx < dy:
		return -1
	case dx > dy:
		return 1
	}
	return strings.Compare(x.Title, y.Title)
}

// SortDue puts the late tasks first, then by days left.
func SortDue(ds []Due) { slices.SortStableFunc(ds, CompareDue) }

// Key identifies one occurrence of a task being due (a reminder is sent
// once per key): its date or mileage.
func (d Due) Key() string {
	k := d.LastDate + "|" + d.Date
	if d.Km > 0 {
		k += "|" + strconv.Itoa(d.Km)
	}
	return k
}

// Costs are the money spent on an asset.
type Costs struct {
	Total    int64            `json:"total"`
	ThisYear int64            `json:"thisYear"`
	ByYear   map[string]int64 `json:"byYear"`
}

// CostsOf sums the costs of the history of an asset.
func (a *Asset) CostsOf(now time.Time) Costs {
	c := Costs{ByYear: map[string]int64{}}
	year := strconv.Itoa(now.Year())
	for _, e := range a.Events {
		if e.Cost == 0 || len(e.Date) < 4 {
			continue
		}
		c.Total += e.Cost
		c.ByYear[e.Date[:4]] += e.Cost
		if e.Date[:4] == year {
			c.ThisYear += e.Cost
		}
	}
	return c
}

// Reminder is a task to tell its people about.
type Reminder struct {
	Asset Asset
	Due   Due
}

// Reminders lists the tasks that came within their reminder delay (or are
// late) and whose people were not told yet about this occurrence.
func (s *Store) Reminders(now time.Time) []Reminder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Reminder
	for _, a := range s.m {
		for i := range a.Tasks {
			t := &a.Tasks[i]
			d := a.DueOf(t, now)
			if d.Status != StatusSoon && d.Status != StatusOverdue {
				continue
			}
			if t.Reminded == d.Key() {
				continue
			}
			out = append(out, Reminder{Asset: a.Clone(), Due: d})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Asset.ID != out[j].Asset.ID {
			return out[i].Asset.ID < out[j].Asset.ID
		}
		return out[i].Due.Task < out[j].Due.Task
	})
	return out
}
