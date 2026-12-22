package api

// Energy report (0.19.1): the energy the NAS used each month, measured
// (hwmon or an UPS) or estimated from its hardware, and its cost with the
// user's price per kWh. A notification tells the previous month on the
// 1st; the health report has an energy section.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"strataos/internal/energy"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/ups"
)

// powerNow is the power drawn by the NAS (W): its sensors, else the UPS
// (0 when nothing reports it).
func (s *Server) powerNow() float64 {
	if w := energy.PowerNow(); w > 0 {
		return w
	}
	if uc := s.upsConfig(); uc.Mode != "off" && ups.Installed() {
		if v, err := ups.Status(uc); err == nil {
			if f, err := strconv.ParseFloat(v["ups.realpower"], 64); err == nil && f > 0 {
				return f
			}
		}
	}
	return 0
}

// estimatedWatts is the average power of the NAS from its disks.
func (s *Server) estimatedWatts(c store.Energy) float64 {
	h := energy.Hardware{HDD: len(rotatingDisks())}
	disks, _ := storage.ListDisks()
	for _, d := range disks {
		if (d.Kind == "ssd" || d.Kind == "nvme") && d.Transport != "usb" {
			h.SSD++
		}
	}
	h.Spindown = c.SpindownMin > 0 || (c.Night != nil && c.Night.Enabled && c.Night.SpindownMin > 0)
	for _, m := range c.Volumes {
		if m > 0 {
			h.Spindown = true
		}
	}
	return energy.EstimateWatts(h)
}

func (s *Server) powerSamples() []energy.Sample {
	pts := s.hist.Power()
	out := make([]energy.Sample, 0, len(pts))
	for _, p := range pts {
		out = append(out, energy.Sample{T: p.T, Watts: p.Watts})
	}
	return out
}

// energyReport is the report of the month holding m, up to now.
func (s *Server) energyReport(c store.Energy, m, now time.Time) energy.Report {
	return energy.MonthReport(s.powerSamples(), m, s.setupTime(), now, c.Price, c.TypicalWatts, s.estimatedWatts(c))
}

// setupTime is when the NAS was set up: its first account.
func (s *Server) setupTime() time.Time {
	var t time.Time
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if !u.CreatedAt.IsZero() && (t.IsZero() || u.CreatedAt.Before(t)) {
				t = u.CreatedAt
			}
		}
	})
	return t
}

// energyReportText is the notification of a month's report.
func energyReportText(r energy.Report, currency string, price bool) string {
	switch {
	case price && r.Source == "measured":
		return fmt.Sprintf("Energy used in %s: %.1f kWh, about %s (measured, average %.0f W)", r.Month, r.KWh, energy.Money(r.Cost, currency), r.AvgWatts)
	case price && r.Source == "typical":
		return fmt.Sprintf("Energy used in %s: %.1f kWh, about %s (from the typical power you entered, %.0f W)", r.Month, r.KWh, energy.Money(r.Cost, currency), r.AvgWatts)
	case price:
		return fmt.Sprintf("Energy used in %s: %.1f kWh, about %s (estimated from the hardware, average %.0f W)", r.Month, r.KWh, energy.Money(r.Cost, currency), r.AvgWatts)
	case r.Source == "measured":
		return fmt.Sprintf("Energy used in %s: %.1f kWh (measured, average %.0f W)", r.Month, r.KWh, r.AvgWatts)
	case r.Source == "typical":
		return fmt.Sprintf("Energy used in %s: %.1f kWh (from the typical power you entered, %.0f W)", r.Month, r.KWh, r.AvgWatts)
	}
	return fmt.Sprintf("Energy used in %s: %.1f kWh (estimated from the hardware, average %.0f W)", r.Month, r.KWh, r.AvgWatts)
}

// energyMonthly sends the report of the previous month on the 1st, from
// 8 AM, once.
func (s *Server) energyMonthly(now time.Time) {
	if now.Day() != 1 || now.Hour() < 8 {
		return
	}
	c := s.energyConfig()
	prev := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location()).AddDate(0, -1, 0)
	month := prev.Format("2006-01")
	if c.ReportOff || c.ReportSent == month {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Energy.ReportSent = month
		return nil
	})
	r := s.energyReport(c, prev, now)
	if r.Days == 0 {
		return
	}
	msg := energyReportText(r, c.Currency, c.Price > 0)
	s.store.Log("info", "energy", "", msg)
	s.notify("info", "Energy report", msg)
}

// energyReportLines is the energy section of the health report.
func (s *Server) energyReportLines(now time.Time) string {
	c := s.energyConfig()
	r := s.energyReport(c, now.AddDate(0, -1, 0), now)
	if r.Days == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n⚡ Energy\n")
	b.WriteString("• " + energyReportText(r, c.Currency, c.Price > 0) + "\n")
	return b.String()
}

func (s *Server) energyReportRoutes() {
	// The report of a month (default: the current one, so far) and the
	// totals of the last 12 months.
	s.admin("GET /api/energy/report", func(r *http.Request) (any, error) {
		c := s.energyConfig()
		now := time.Now()
		m := now
		if q := r.URL.Query().Get("month"); q != "" {
			t, err := time.ParseInLocation("2006-01", q, now.Location())
			if err != nil || t.After(now) {
				return nil, badRequest("invalid month")
			}
			m = t
		}
		pts := s.powerSamples()
		est := s.estimatedWatts(c)
		since := s.setupTime()
		months := []energy.Report{}
		first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		for i := 11; i >= 0; i-- {
			months = append(months, energy.MonthReport(pts, first.AddDate(0, -i, 0), since, now, c.Price, c.TypicalWatts, est))
		}
		currency := c.Currency
		if currency == "" {
			currency = "€"
		}
		return map[string]any{
			"report":   energy.MonthReport(pts, m, since, now, c.Price, c.TypicalWatts, est),
			"months":   months,
			"estimate": est, "price": c.Price, "currency": currency, "typicalWatts": c.TypicalWatts,
			"now": s.powerNow(), "reportOff": c.ReportOff,
		}, nil
	})
}
