package release

import (
	"testing"
	"time"
)

func TestParseShow(t *testing.T) {
	out := `Package: strataos
Version: 0.19.2
Strata-Released: 2026-12-20T10:00:00Z
Strata-Security: yes
Description: x
 Version: 9.9.9

Package: strataos
Version: 0.19.1
Strata-Released: 2026-12-10T10:00:00Z

Package: strataos
Version: 0.19.0
Status: install ok installed
`
	m := ParseShow(out)
	if len(m) != 3 || !m["0.19.2"].Security || m["0.19.2"].Released.Day() != 20 || m["0.19.1"].Security || !m["0.19.0"].Released.IsZero() {
		t.Fatalf("%+v", m)
	}
}

func TestStagedPick(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	wait := 7 * day
	offers := []Offer{
		{Version: "0.19.1", Released: now.Add(-10 * day)},
		{Version: "0.19.2", Released: now.Add(-2 * day)},
	}
	// Others: the newest waits, the matured one is installed.
	if p, h := StagedPick(offers, "0.19.0", false, wait, now); p != "0.19.1" || h.Version != "0.19.2" {
		t.Fatalf("others: %q %+v", p, h)
	}
	// Early: the newest at once.
	if p, h := StagedPick(offers, "0.19.0", true, wait, now); p != "0.19.2" || h.Version != "" {
		t.Fatalf("early: %q %+v", p, h)
	}
	// Already on the matured one: nothing to install, the newest waits.
	if p, h := StagedPick(offers, "0.19.1", false, wait, now); p != "" || h.Version != "0.19.2" || !h.ReadyAt(wait).Equal(now.Add(5*day)) {
		t.Fatalf("waiting: %q %+v", p, h)
	}
	// A security fix does not wait.
	offers[1].Security = true
	if p, _ := StagedPick(offers, "0.19.1", false, wait, now); p != "0.19.2" {
		t.Fatalf("security: %q", p)
	}
	// Nothing newer.
	if p, h := StagedPick(offers, "0.19.2", false, wait, now); p != "" || h.Version != "" {
		t.Fatalf("up to date: %q %+v", p, h)
	}
	// Exactly at the end of the wait.
	if p, _ := StagedPick([]Offer{{Version: "1.0.0", Released: now.Add(-wait)}}, "0.19.2", false, wait, now); p != "1.0.0" {
		t.Fatalf("boundary: %q", p)
	}
}
