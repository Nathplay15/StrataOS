package papers

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// DefaultRemind is how many days before its end of validity an account is
// told about a paper of a category: an identity paper takes weeks to renew.
func DefaultRemind(category string) int {
	switch category {
	case "id":
		return 90
	case "insurance", "car", "house":
		return 30
	}
	return 30
}

// Reminder is a date of a paper coming soon.
type Reminder struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Kind: "expiry" or "due".
	Kind     string `json:"kind"`
	Date     string `json:"date"`
	DaysLeft int    `json:"daysLeft"`
	Category string `json:"category"`
	Owner    string `json:"owner"`
	// keys: the reminder steps this one covers (Doc.Reminded).
	keys []string
}

// Keys are the steps to record once the reminder is sent.
func (r Reminder) Keys() []string { return r.keys }

// steps lists the days before a date at which the owner is told, earliest
// first; the last step is always a week before (or the day itself for a
// payment, told a week and a day before).
func (d *Doc) steps(kind string) []int {
	if kind == "due" {
		return []int{7, 1}
	}
	lead := d.RemindDays
	switch {
	case lead < 0:
		return nil
	case lead == 0:
		lead = DefaultRemind(d.Category)
	}
	if lead <= 7 {
		return []int{lead}
	}
	return []int{lead, 7}
}

func daysBetween(from time.Time, date string) (int, bool) {
	t, err := time.ParseInLocation("2006-01-02", date, from.Location())
	if err != nil {
		return 0, false
	}
	y, m, dd := from.Date()
	today := time.Date(y, m, dd, 0, 0, 0, 0, from.Location())
	return int(math.Round(t.Sub(today).Hours() / 24)), true
}

// ToSend lists the reminders of a paper to send today: a step is reached and
// not sent yet. A paper added late (three days before its end) gets one
// reminder, not every step it missed. Past dates are not reminded.
func (d *Doc) ToSend(now time.Time) []Reminder {
	var out []Reminder
	for _, k := range []struct{ kind, date string }{{"expiry", d.Expiry}, {"due", d.Due}} {
		if k.date == "" {
			continue
		}
		left, ok := daysBetween(now, k.date)
		if !ok || left < 0 {
			continue
		}
		var keys []string
		fresh := false
		for _, st := range d.steps(k.kind) {
			if left > st {
				continue
			}
			key := fmt.Sprintf("%s|%s|%d", k.kind, k.date, st)
			keys = append(keys, key)
			if !slices.Contains(d.Reminded, key) {
				fresh = true
			}
		}
		if fresh {
			out = append(out, Reminder{ID: d.ID, Title: d.Title, Kind: k.kind, Date: k.date, DaysLeft: left, Category: d.Category, Owner: d.Owner, keys: keys})
		}
	}
	return out
}

// Upcoming lists the dates of a paper within the next days (or past by a
// month at most: an expired passport is still worth showing).
func (d *Doc) Upcoming(now time.Time, days int) []Reminder {
	var out []Reminder
	for _, k := range []struct{ kind, date string }{{"expiry", d.Expiry}, {"due", d.Due}} {
		if k.date == "" {
			continue
		}
		left, ok := daysBetween(now, k.date)
		if !ok || left > days || left < -31 || (k.kind == "due" && left < 0) {
			continue
		}
		lead := min(days, 30) // a bill shows a month ahead
		if k.kind == "expiry" {
			if st := d.steps("expiry"); len(st) > 0 {
				lead = st[0]
			} else {
				continue
			}
		}
		if left <= lead {
			out = append(out, Reminder{ID: d.ID, Title: d.Title, Kind: k.kind, Date: k.date, DaysLeft: left, Category: d.Category, Owner: d.Owner})
		}
	}
	return out
}
