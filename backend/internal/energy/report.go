package energy

import (
	"fmt"
	"math"
	"strings"
	"time"
)

// Sample is one consumption reading, in watts, at Unix time T.
type Sample struct {
	T     int64
	Watts float64
}

// maxGap: a reading stands for the time until the next one, at most this
// long (the history keeps one point a day after a week).
const maxGap = 25 * time.Hour

// Measured integrates readings over [from, to): the energy in kWh and the
// time the readings cover. Each reading stands for the time until the next
// one (at most maxGap); the last one for at most an hour and a half.
func Measured(pts []Sample, from, to time.Time) (kWh float64, covered time.Duration) {
	for i, p := range pts {
		start := time.Unix(p.T, 0)
		end := start.Add(90 * time.Minute)
		if i+1 < len(pts) {
			next := time.Unix(pts[i+1].T, 0)
			end = start.Add(min(next.Sub(start), maxGap))
		}
		if start.Before(from) {
			start = from
		}
		if end.After(to) {
			end = to
		}
		if !end.After(start) || p.Watts <= 0 {
			continue
		}
		d := end.Sub(start)
		covered += d
		kWh += p.Watts * d.Hours() / 1000
	}
	return kWh, covered
}

// Hardware is what an estimate is made of when nothing measures the power.
type Hardware struct {
	HDD, SSD int  // rotating disks, SSD/NVMe
	Spindown bool // hard disks sleep when idle
}

// Typical powers (W): the board, processor, memory and fans of a small
// NAS; a 3.5" hard disk spinning; a hard disk that sleeps part of the time;
// an SSD.
const (
	BaseWatts      = 15.0
	HDDWatts       = 6.0
	HDDSleepyWatts = 3.5
	SSDWatts       = 1.5
)

// EstimateWatts is the average power of the NAS from its hardware.
func EstimateWatts(h Hardware) float64 {
	hdd := HDDWatts
	if h.Spindown {
		hdd = HDDSleepyWatts
	}
	return BaseWatts + float64(h.HDD)*hdd + float64(h.SSD)*SSDWatts
}

// Report is the energy used over a period.
type Report struct {
	Month    string  `json:"month"`  // YYYY-MM
	Days     float64 `json:"days"`   // length of the period counted (the current month: so far)
	KWh      float64 `json:"kwh"`    // energy used
	AvgWatts float64 `json:"watts"`  // average power
	Cost     float64 `json:"cost"`   // KWh × price (0 when no price)
	Source   string  `json:"source"` // measured | typical (the user's value) | estimated
	Coverage float64 `json:"coverage,omitempty"`
}

// MinCoverage: below this share of the period with readings, the report
// falls back on the typical or estimated power.
const MinCoverage = 0.5

// MonthReport computes the report of the month holding `month` (local
// time), from since (the NAS was set up then; zero: the whole month) up to
// now for the current month. typical is the power the user gave (0: none),
// estimate the one of the hardware.
func MonthReport(pts []Sample, month, since, now time.Time, price, typical, estimate float64) Report {
	from := time.Date(month.Year(), month.Month(), 1, 0, 0, 0, 0, month.Location())
	r := Report{Month: from.Format("2006-01")}
	to := from.AddDate(0, 1, 0)
	if to.After(now) {
		to = now
	}
	if since.After(from) {
		from = since
	}
	if !to.After(from) {
		return r
	}
	period := to.Sub(from)
	r.Days = round(period.Hours()/24, 1)
	kwh, covered := Measured(pts, from, to)
	if cov := covered.Seconds() / period.Seconds(); cov >= MinCoverage {
		// The hours without a reading count at the measured average.
		r.Source, r.Coverage = "measured", round(cov, 2)
		r.AvgWatts = kwh * 1000 / covered.Hours()
	} else if typical > 0 {
		r.Source, r.AvgWatts = "typical", typical
	} else {
		r.Source, r.AvgWatts = "estimated", estimate
	}
	r.KWh = round(r.AvgWatts*period.Hours()/1000, 2)
	r.AvgWatts = round(r.AvgWatts, 1)
	if price > 0 {
		r.Cost = round(r.KWh*price, 2)
	}
	return r
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

// Money writes an amount with its currency symbol, before it for the
// symbols written so ($, £, R$), after it otherwise (12.40 €, 12.40 CHF).
func Money(v float64, currency string) string {
	if currency == "" {
		currency = "€"
	}
	n := fmt.Sprintf("%.2f", v)
	switch currency {
	case "$", "£", "R$", "US$":
		return currency + n
	}
	return n + " " + currency
}

// ValidCurrency checks a currency symbol or code (1 to 4 characters).
func ValidCurrency(c string) bool {
	n := len([]rune(c))
	return c == "" || (n >= 1 && n <= 4 && !strings.ContainsAny(c, " \n\r\t<>&\"'"))
}
