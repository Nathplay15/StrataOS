package pets

import (
	"math"
	"slices"
	"strings"
	"time"
)

// DateLayout is how days are written (local time of the NAS).
const DateLayout = "2006-01-02"

// RemindHour is the hour reminders are sent on their day.
const RemindHour = 9

// VaccineNotice: a booster is announced this many days before (time to
// book the vet).
const VaccineNotice = 7

// ParseDay reads a day in local time.
func ParseDay(s string) (time.Time, error) {
	return time.ParseInLocation(DateLayout, s, time.Local)
}

// CheckDay checks a day ("" only when optional).
func CheckDay(s string, optional bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		if optional {
			return "", nil
		}
		return "", Invalid("choose a date")
	}
	d, err := ParseDay(s)
	if err != nil || d.Year() < 1950 || d.Year() > 2200 {
		return "", Invalid("invalid date")
	}
	return d.Format(DateLayout), nil
}

// CheckTime checks a time of day (15:04).
func CheckTime(s string) (string, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return "", Invalid("invalid time")
	}
	return t.Format("15:04"), nil
}

// CheckRepeat normalizes a repetition (Every 0: once).
func CheckRepeat(r Repeat) (Repeat, error) {
	if r.Every == 0 {
		return Repeat{}, nil
	}
	limit := map[string]int{"day": 365, "week": 104, "month": 60}[r.Unit]
	if limit == 0 || r.Every < 0 || r.Every > limit {
		return Repeat{}, Invalid("invalid repetition")
	}
	return r, nil
}

// CheckKg checks a weight in kilograms (rounded to the gram).
func CheckKg(kg float64) (float64, error) {
	if math.IsNaN(kg) || kg <= 0 || kg > MaxKg {
		return 0, Invalid("invalid weight")
	}
	return math.Round(kg*1000) / 1000, nil
}

// AddRepeat returns the day r after day (a month later is the same day of
// the month, or the last day of a shorter month).
func AddRepeat(day string, r Repeat) string {
	d, err := ParseDay(day)
	if err != nil || r.Every <= 0 {
		return day
	}
	switch r.Unit {
	case "day":
		d = d.AddDate(0, 0, r.Every)
	case "week":
		d = d.AddDate(0, 0, 7*r.Every)
	case "month":
		y, m, dd := d.Date()
		first := time.Date(y, m+time.Month(r.Every), 1, 0, 0, 0, 0, time.Local)
		last := first.AddDate(0, 1, -1).Day()
		d = time.Date(first.Year(), first.Month(), min(dd, last), 0, 0, 0, 0, time.Local)
	}
	return d.Format(DateLayout)
}

// NextAfter moves day forward by r until it is after the day after.
func NextAfter(day string, r Repeat, after string) string {
	if r.Every <= 0 {
		return day
	}
	for i := 0; day <= after && i < 100000; i++ {
		day = AddRepeat(day, r)
	}
	return day
}

// Given records that a treatment was given on day (today) by user: its next
// time is one repetition later, nothing for a treatment given once or past
// its last day.
func Given(t *Treatment, user, day string, now time.Time) {
	t.Last, t.LastBy, t.LastAt = day, user, now
	t.Reminded = ""
	if t.Repeat.Every <= 0 {
		t.Next = ""
		return
	}
	t.Next = AddRepeat(day, t.Repeat)
	if t.Until != "" && t.Next > t.Until {
		t.Next = ""
	}
}

// ReminderDone checks off a reminder done on day: a repeating one moves to
// its next day after today, another one is done.
func ReminderDone(rm *Reminder, day string) {
	rm.Reminded = ""
	if rm.Repeat.Every <= 0 {
		rm.Done = true
		return
	}
	rm.Due = NextAfter(rm.Due, rm.Repeat, day)
}

// CurrentVaccines returns, for each vaccine name, its latest vaccination
// (the earlier ones are history).
func CurrentVaccines(p *Pet) []*Vaccine {
	latest := map[string]*Vaccine{}
	var order []string
	for _, v := range p.Vaccines {
		k := strings.ToLower(v.Name)
		o, ok := latest[k]
		if !ok {
			order = append(order, k)
		}
		if !ok || v.Date > o.Date || (v.Date == o.Date && v.Next > o.Next) {
			latest[k] = v
		}
	}
	out := make([]*Vaccine, 0, len(order))
	for _, k := range order {
		out = append(out, latest[k])
	}
	slices.SortFunc(out, func(a, b *Vaccine) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Due is a care to give or a date to keep: a booster, a treatment, a reminder.
type Due struct {
	Kind   string `json:"kind"` // vaccine | treatment | reminder
	ID     string `json:"id"`
	Text   string `json:"text"`
	Detail string `json:"detail,omitempty"` // dose of a treatment
	Date   string `json:"date"`
}

// DueItems returns what is planned for the pet, soonest first.
func DueItems(p *Pet) []Due {
	var out []Due
	for _, v := range CurrentVaccines(p) {
		if v.Next != "" {
			out = append(out, Due{Kind: "vaccine", ID: v.ID, Text: v.Name, Date: v.Next})
		}
	}
	for _, t := range p.Treatments {
		if t.Next != "" && (t.Until == "" || t.Next <= t.Until) {
			out = append(out, Due{Kind: "treatment", ID: t.ID, Text: t.Name, Detail: t.Dose, Date: t.Next})
		}
	}
	for _, r := range p.Reminders {
		if !r.Done && r.Due != "" {
			out = append(out, Due{Kind: "reminder", ID: r.ID, Text: r.Text, Date: r.Due})
		}
	}
	slices.SortStableFunc(out, func(a, b Due) int { return strings.Compare(a.Date, b.Date) })
	return out
}

// remindWindow is when the reminder of a care due on day is sent: from
// RemindHour that day (VaccineNotice days before for a booster) to the end
// of the day itself. A NAS that was off then sends it when it starts,
// never after the day.
func remindWindow(kind, day string) (from, to time.Time, ok bool) {
	d, err := ParseDay(day)
	if err != nil {
		return
	}
	from = d.Add(RemindHour * time.Hour)
	if kind == "vaccine" {
		from = d.AddDate(0, 0, -VaccineNotice).Add(RemindHour * time.Hour)
	}
	return from, d.AddDate(0, 0, 1), true
}

// RemindNow returns the reminders of the pet to send at now, and marks
// them sent (once per due day).
func RemindNow(p *Pet, now time.Time) []Due {
	var out []Due
	due := func(kind, day, reminded string) bool {
		if day == "" || reminded == day {
			return false
		}
		from, to, ok := remindWindow(kind, day)
		return ok && !now.Before(from) && now.Before(to)
	}
	current := CurrentVaccines(p)
	for _, v := range p.Vaccines {
		if slices.Contains(current, v) && due("vaccine", v.Next, v.Reminded) {
			v.Reminded = v.Next
			out = append(out, Due{Kind: "vaccine", ID: v.ID, Text: v.Name, Date: v.Next})
		}
	}
	for _, t := range p.Treatments {
		if (t.Until == "" || t.Next <= t.Until) && due("treatment", t.Next, t.Reminded) {
			t.Reminded = t.Next
			out = append(out, Due{Kind: "treatment", ID: t.ID, Text: t.Name, Detail: t.Dose, Date: t.Next})
		}
	}
	for _, r := range p.Reminders {
		if !r.Done && due("reminder", r.Due, r.Reminded) {
			r.Reminded = r.Due
			out = append(out, Due{Kind: "reminder", ID: r.ID, Text: r.Text, Date: r.Due})
		}
	}
	return out
}

// SetWeight adds a weighing (replacing one of the same day), kept by date.
func SetWeight(p *Pet, w Weight) error {
	p.Weights = slices.DeleteFunc(p.Weights, func(x Weight) bool { return x.Date == w.Date })
	if len(p.Weights) >= MaxWeights {
		return Invalid("too many entries: delete old ones first")
	}
	p.Weights = append(p.Weights, w)
	slices.SortFunc(p.Weights, func(a, b Weight) int { return strings.Compare(a.Date, b.Date) })
	return nil
}
