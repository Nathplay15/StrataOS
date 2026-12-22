package health

import (
	"strconv"
	"time"

	"strataos/internal/i18n"
)

// The disk health assistant (0.19.1): the SMART history of a disk turned
// into one plain verdict, with its reason in one sentence. The rules are
// conservative: a disk is only said to need replacing on signs that do not
// heal (dead sectors that keep appearing, a failed self-assessment, an SSD
// worn out), never on one odd reading.

// Verdict levels, from best to worst.
const (
	VerdictUnknown = "unknown" // the disk gives no health data (virtual disk, USB bridge)
	VerdictOK      = "ok"
	VerdictWatch   = "watch" // keep an eye on it, nothing to do yet
	VerdictSoon    = "soon"  // replace it in the coming weeks
	VerdictNow     = "now"   // replace it now
)

// Verdict is the health prediction of a disk.
type Verdict struct {
	Level string `json:"level"`
	// Reason is an English server text ({0}… are Args): one sentence.
	Reason string   `json:"reason"`
	Args   []string `json:"args,omitempty"`
	// Field is the history value the reason is about, for the trend chart:
	// sectors (reallocated + unreadable), me, us, sp, crc, tp, poh; "" none.
	Field string `json:"field,omitempty"`
}

// Text is the reason in English, arguments filled in.
func (v Verdict) Text() string {
	args := make([]any, len(v.Args))
	for i, a := range v.Args {
		args[i] = a
	}
	return sub(v.Reason, args...)
}

// VerdictRank orders the levels (unknown and ok are 0).
func VerdictRank(level string) int {
	switch level {
	case VerdictWatch:
		return 1
	case VerdictSoon:
		return 2
	case VerdictNow:
		return 3
	}
	return 0
}

// DiskFacts is what the prediction reads about a disk.
type DiskFacts struct {
	// Kind: hdd | ssd | nvme | "" (unknown).
	Kind string
	// Passed is the overall SMART self-assessment (nil: unknown).
	Passed *bool
	// Points is the SMART history, in time order; the last one is the
	// current reading.
	Points []Point
}

// Thresholds of the rules.
const (
	predictWindow  = 30 * 24 * time.Hour
	failNowDays    = 14    // the dead sectors double within two weeks
	failSoonDays   = 90    // … within three months
	burstNow       = 50    // new damaged sectors within a week
	unreadableNow  = 100   // sectors that cannot be read (pending or offline uncorrectable)
	unreadableSoon = 10    //
	reallocSoon    = 100   // sectors already swapped for spare ones
	wearSoon       = 90    // SSD: % of the rated endurance used
	wearWatch      = 80    //
	spareNow       = 10    // NVMe: % of spare cells left
	hotHDD         = 55    // °C, held over the last readings
	hotSSD         = 70    //
	oldHDDHours    = 50000 // about 5.7 years powered on
)

// sectors counts the damaged sectors of a reading: reallocated ones, plus
// the unreadable ones (pending and offline uncorrectable mostly count the
// same sectors: the larger of the two). nil when the disk reports none.
func sectors(s Point) *int64 {
	if s.Reallocated == nil && s.Pending == nil && s.Uncorrectable == nil {
		return nil
	}
	return p64(val(s.Reallocated) + max(val(s.Pending), val(s.Uncorrectable)))
}

func unreadable(s Point) int64 { return max(val(s.Pending), val(s.Uncorrectable)) }

func val(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func p64(v int64) *int64 { return &v }

// growth is what a counter gained over the points newer than since: the sum
// of its rises (a counter reset is not a fall) and how many readings saw it
// rise.
func growth(pts []Point, since int64, get func(Point) *int64) (gained int64, steps int) {
	var prev *int64
	for _, p := range pts {
		v := get(p)
		if v == nil {
			continue
		}
		if prev != nil && p.T > since && *v > *prev {
			gained += *v - *prev
			steps++
		}
		prev = v
	}
	return gained, steps
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// Predict turns the history of a disk into its verdict.
func Predict(f DiskFacts, now time.Time) Verdict {
	if len(f.Points) == 0 {
		if f.Passed != nil && !*f.Passed {
			return Verdict{Level: VerdictNow, Reason: "The disk fails its own health check (SMART)"}
		}
		return Verdict{Level: VerdictUnknown, Reason: "This disk gives no health data"}
	}
	last := f.Points[len(f.Points)-1]
	since := now.Add(-predictWindow).Unix()
	best := Verdict{Level: VerdictOK, Reason: "No sign of wear"}
	consider := func(v Verdict) {
		if VerdictRank(v.Level) > VerdictRank(best.Level) {
			best = v
		}
	}
	plural := func(n int64, one, many string) string { return i18n.Plural(int(n), one, many) }

	// Replace now.
	if f.Passed != nil && !*f.Passed {
		consider(Verdict{Level: VerdictNow, Reason: "The disk fails its own health check (SMART)"})
	}
	if u := last.PercentUsed; u != nil && *u >= 100 {
		consider(Verdict{Level: VerdictNow, Reason: "The SSD has used up its rated endurance", Field: "us"})
	}
	if sp := last.Spare; sp != nil && *sp < spareNow {
		consider(Verdict{Level: VerdictNow, Reason: "The SSD has almost no spare cells left ({0}%)", Args: []string{itoa(*sp)}, Field: "sp"})
	}
	// A count says more than a projection: first.
	if n := unreadable(last); n >= unreadableSoon {
		level := VerdictSoon
		if n >= unreadableNow {
			level = VerdictNow
		}
		consider(Verdict{Level: level, Reason: "{0} sectors can no longer be read", Args: []string{itoa(n)}, Field: "sectors"})
	}
	if days, field, ok := FailIn(f.Points, now); ok && days <= failSoonDays {
		level := VerdictSoon
		if days <= failNowDays {
			level = VerdictNow
		}
		d := max(int64(days+0.5), 1)
		reason := plural(d, "Damaged sectors keep appearing: at this pace their number doubles in about {0} day", "Damaged sectors keep appearing: at this pace their number doubles in about {0} days")
		fld := "sectors"
		if field == "me" {
			reason = plural(d, "Media errors keep appearing: at this pace their number doubles in about {0} day", "Media errors keep appearing: at this pace their number doubles in about {0} days")
			fld = "me"
		}
		consider(Verdict{Level: level, Reason: reason, Args: []string{itoa(d)}, Field: fld})
	}
	if gained, _ := growth(f.Points, now.Add(-7*24*time.Hour).Unix(), sectors); gained >= burstNow {
		consider(Verdict{Level: VerdictNow, Reason: "{0} new damaged sectors in the last 7 days", Args: []string{itoa(gained)}, Field: "sectors"})
	}
	// Damaged sectors and media errors: new ones, or old ones that stay.
	for _, c := range []struct {
		field                   string
		get                     func(Point) *int64
		newOne, newMany         string
		stableOne, stableMany   string
		severalOne, severalMany string
	}{
		{"sectors", sectors,
			"{0} new damaged sector in the last 30 days", "{0} new damaged sectors in the last 30 days",
			"{0} damaged sector, not increasing", "{0} damaged sectors, not increasing",
			"{0} new damaged sector in the last 30 days, in several steps", "{0} new damaged sectors in the last 30 days, in several steps"},
		{"me", func(p Point) *int64 { return p.MediaErrors },
			"{0} new media error in the last 30 days", "{0} new media errors in the last 30 days",
			"{0} media error, not increasing", "{0} media errors, not increasing",
			"{0} new media error in the last 30 days, in several steps", "{0} new media errors in the last 30 days, in several steps"},
	} {
		cur := c.get(last)
		if cur == nil || *cur == 0 {
			continue
		}
		gained, steps := growth(f.Points, since, c.get)
		switch {
		case steps >= 2:
			consider(Verdict{Level: VerdictSoon, Reason: plural(gained, c.severalOne, c.severalMany), Args: []string{itoa(gained)}, Field: c.field})
		case steps == 1:
			consider(Verdict{Level: VerdictWatch, Reason: plural(gained, c.newOne, c.newMany), Args: []string{itoa(gained)}, Field: c.field})
		default:
			consider(Verdict{Level: VerdictWatch, Reason: plural(*cur, c.stableOne, c.stableMany), Args: []string{itoa(*cur)}, Field: c.field})
		}
	}
	if re := last.Reallocated; re != nil && *re >= reallocSoon {
		consider(Verdict{Level: VerdictSoon, Reason: "{0} sectors were already replaced by spare ones", Args: []string{itoa(*re)}, Field: "sectors"})
	}

	// SSD wear.
	if u := last.PercentUsed; u != nil && *u < 100 {
		switch {
		case *u >= wearSoon:
			consider(Verdict{Level: VerdictSoon, Reason: "The SSD has used a large part of its rated endurance ({0}%)", Args: []string{itoa(*u)}, Field: "us"})
		case *u >= wearWatch:
			consider(Verdict{Level: VerdictWatch, Reason: "The SSD has used a large part of its rated endurance ({0}%)", Args: []string{itoa(*u)}, Field: "us"})
		}
	}

	// Signs that are not the disk wearing out: watch only.
	if _, steps := growth(f.Points, since, func(p Point) *int64 { return p.CRCErrors }); steps > 0 {
		consider(Verdict{Level: VerdictWatch, Reason: "Cable errors are increasing: check the cable of this disk (the disk itself is fine)", Field: "crc"})
	}
	hot := int64(hotHDD)
	if f.Kind == "ssd" || f.Kind == "nvme" {
		hot = hotSSD
	}
	if t, ok := heldTemperature(f.Points, 3); ok && t >= hot {
		consider(Verdict{Level: VerdictWatch, Reason: "The disk runs hot ({0} °C): check the fans and the air flow", Args: []string{itoa(t)}, Field: "tp"})
	}
	if h := last.PowerOnHours; f.Kind == "hdd" && h != nil && *h >= oldHDDHours {
		consider(Verdict{Level: VerdictWatch, Reason: "The disk has been running for about {0} years: older disks fail more often", Args: []string{itoa(*h / 8766)}, Field: "poh"})
	}
	return best
}

// heldTemperature is the lowest temperature of the last n readings that
// report one: one hot reading among cooler ones is not a disk running hot.
func heldTemperature(pts []Point, n int) (int64, bool) {
	var low int64
	seen := 0
	for i := len(pts) - 1; i >= 0 && seen < n; i-- {
		if t := pts[i].Temperature; t != nil {
			if seen == 0 || *t < low {
				low = *t
			}
			seen++
		}
	}
	return low, seen > 0
}
