package energy

import (
	"math"
	"testing"
	"time"
)

func TestMeasured(t *testing.T) {
	loc := time.UTC
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	// 24 hourly readings of 20 W: 0.48 kWh over 24 h (the last one counts 1.5 h at most).
	var pts []Sample
	for i := 0; i < 24; i++ {
		pts = append(pts, Sample{T: from.Add(time.Duration(i) * time.Hour).Unix(), Watts: 20})
	}
	kwh, cov := Measured(pts, from, from.Add(24*time.Hour))
	if math.Abs(kwh-0.48) > 1e-9 || cov != 24*time.Hour {
		t.Fatalf("kwh %v covered %v", kwh, cov)
	}
	// A reading stands for at most 25 h (one point a day after a week).
	kwh, cov = Measured([]Sample{{T: from.Unix(), Watts: 10}, {T: from.Add(72 * time.Hour).Unix(), Watts: 10}}, from, from.Add(96*time.Hour))
	if cov != 25*time.Hour+90*time.Minute || math.Abs(kwh-0.265) > 1e-9 {
		t.Fatalf("gap: kwh %v covered %v", kwh, cov)
	}
	// Readings before the period count only from its start.
	_, cov = Measured([]Sample{{T: from.Add(-time.Hour).Unix(), Watts: 10}, {T: from.Add(time.Hour).Unix(), Watts: 10}}, from, from.Add(2*time.Hour))
	if cov != 2*time.Hour {
		t.Fatalf("start: covered %v", cov)
	}
}

func TestMonthReport(t *testing.T) {
	loc := time.UTC
	nov := time.Date(2026, 11, 1, 0, 0, 0, 0, loc)
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, loc)
	var pts []Sample
	for h := 0; h < 30*24; h++ {
		pts = append(pts, Sample{T: nov.Add(time.Duration(h) * time.Hour).Unix(), Watts: 30})
	}
	r := MonthReport(pts, nov, time.Time{}, now, 0.25, 0, 40)
	if r.Source != "measured" || r.Month != "2026-11" || r.Days != 30 || r.KWh != 21.6 || r.AvgWatts != 30 || r.Cost != 5.4 {
		t.Fatalf("measured: %+v", r)
	}
	// No readings: the typical power entered, else the estimate.
	oct := time.Date(2026, 10, 15, 0, 0, 0, 0, loc)
	r = MonthReport(nil, oct, time.Time{}, now, 0, 25, 40)
	if r.Source != "typical" || r.KWh != 18.6 || r.Cost != 0 {
		t.Fatalf("typical: %+v", r)
	}
	r = MonthReport(nil, oct, time.Time{}, now, 0.2, 0, 40)
	if r.Source != "estimated" || r.KWh != 29.76 || r.Cost != 5.95 {
		t.Fatalf("estimated: %+v", r)
	}
	// The current month counts up to now; a NAS set up mid-month from then.
	r = MonthReport(nil, now, time.Time{}, now, 0, 0, 10)
	if r.Month != "2026-12" || r.Days != 9.5 || r.KWh != 2.28 {
		t.Fatalf("current: %+v", r)
	}
	r = MonthReport(nil, nov, time.Date(2026, 11, 21, 0, 0, 0, 0, loc), now, 0, 0, 10)
	if r.Days != 10 || r.KWh != 2.4 {
		t.Fatalf("since: %+v", r)
	}
	if r := MonthReport(nil, oct, nov, now, 0, 0, 10); r.Days != 0 || r.KWh != 0 {
		t.Fatalf("before setup: %+v", r)
	}
}

func TestEstimateAndMoney(t *testing.T) {
	if w := EstimateWatts(Hardware{HDD: 2, SSD: 1}); w != 28.5 {
		t.Fatalf("estimate %v", w)
	}
	if w := EstimateWatts(Hardware{HDD: 2, Spindown: true}); w != 22 {
		t.Fatalf("estimate spindown %v", w)
	}
	if Money(4.6, "") != "4.60 €" || Money(4.6, "$") != "$4.60" || Money(12, "CHF") != "12.00 CHF" {
		t.Fatal("money")
	}
	if !ValidCurrency("€") || !ValidCurrency("CHF") || ValidCurrency("EUROS") || ValidCurrency("<b>") {
		t.Fatal("currency")
	}
}
