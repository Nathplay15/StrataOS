package protect

import (
	"testing"
	"time"
)

func TestComputerHealth(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	cases := []struct {
		name    string
		lastOK  time.Time
		err     string
		enabled bool
		paused  bool
		days    int
		want    string
	}{
		{"recent", now.Add(-time.Hour), "", true, false, 7, ComputerOK},
		{"8 days", now.Add(-8 * day), "", true, false, 7, ComputerLate},
		{"8 days, alert off", now.Add(-8 * day), "", true, false, 0, ComputerOK},
		{"late beats failing", now.Add(-8 * day), "disk full", true, false, 7, ComputerLate},
		{"failing", now.Add(-day), "disk full", true, false, 7, ComputerFailing},
		{"never", time.Time{}, "", true, false, 7, ComputerNever},
		{"never, failing", time.Time{}, "no network", true, false, 7, ComputerFailing},
		{"off", time.Time{}, "", false, false, 7, ComputerOff},
		{"paused recently", now.Add(-day), "", true, true, 7, ComputerOff},
		{"paused too long", now.Add(-30 * day), "", true, true, 7, ComputerLate},
	}
	for _, c := range cases {
		if got := ComputerHealth(c.lastOK, c.err, c.enabled, c.paused, c.days, now); got != c.want {
			t.Errorf("%s: %s, want %s", c.name, got, c.want)
		}
	}
	if TimeMachineHealth(now.Add(-8*day), 7, now) != ComputerLate || TimeMachineHealth(now.Add(-day), 7, now) != ComputerOK || TimeMachineHealth(time.Time{}, 7, now) != ComputerNever {
		t.Error("time machine health")
	}
	if !NeedsAlert(ComputerLate, false) || NeedsAlert(ComputerLate, true) || NeedsAlert(ComputerNever, false) {
		t.Error("alert once per gap, not for never")
	}
}
