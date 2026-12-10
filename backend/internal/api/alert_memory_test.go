package api

import (
	"strings"
	"testing"
	"time"
)

// runChecks runs the checks of the health watcher on list from from to to
// (every 5 hours, a gap shorter than alertGone) and returns what was told.
func runChecks(am *alertMemory, list []alert, from, to time.Time, remind time.Duration) []alertSend {
	var out []alertSend
	for t := from; t.Before(to); t = t.Add(5 * time.Hour) {
		out = append(out, am.decide(list, t, remind)...)
	}
	return out
}

func weakAlert(level string, warnings ...string) alert {
	return alert{Level: level, Subject: "Disk weakening", Message: "Disk /dev/sda (WD S1) is getting weak: " + strings.Join(warnings, ", "),
		Key: weakDiskKey("/dev/sda", "S1", warnings)}
}

// TestAlertMemorySurvivesRestart: an alert told before a restart (an update)
// is not told again by the new process.
func TestAlertMemorySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	list := []alert{weakAlert("warning", "5 reallocated sector(s)")}

	first := &alertMemory{path: dir + "/alerts-told.json"}
	if got := first.decide(list, now, week); len(got) != 1 {
		t.Fatalf("first check: %+v", got)
	}
	// The service restarts (update): a new memory reads the same file.
	second := &alertMemory{path: dir + "/alerts-told.json"}
	if got := second.decide(list, now.Add(10*time.Minute), week); len(got) != 0 {
		t.Fatalf("told again after a restart: %+v", got)
	}
	// A growing count is the same problem.
	more := []alert{weakAlert("warning", "12 reallocated sector(s)")}
	if got := second.decide(more, now.Add(20*time.Minute), week); len(got) != 0 {
		t.Fatalf("growing count told again: %+v", got)
	}
	// A new attribute is new.
	worse := []alert{weakAlert("warning", "12 reallocated sector(s)", "3 unreadable sector(s)")}
	if got := second.decide(worse, now.Add(30*time.Minute), week); len(got) != 1 {
		t.Fatalf("new attribute not told: %+v", got)
	}
	// The reminder after a week, once in that week.
	if got := runChecks(second, worse, now.Add(time.Hour), now.Add(week+12*time.Hour), week); len(got) != 1 || !got[0].Reminder {
		t.Fatalf("weekly reminder: %+v", got)
	}
}

func TestAlertKnown(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	warn := alert{Level: "warning", Message: "Volume main is 91% full", Key: "volume-full:main"}
	am := &alertMemory{path: dir + "/alerts-told.json"}
	am.decide([]alert{warn}, now, week)
	if am.setKnown("nope", true) {
		t.Fatal("an unknown alert was marked")
	}
	if !am.setKnown("volume-full:main", true) {
		t.Fatal("setKnown failed")
	}
	// Known: no reminder, even after weeks, also after a restart.
	am = &alertMemory{path: dir + "/alerts-told.json"}
	if !am.known()["volume-full:main"] {
		t.Fatal("known not kept")
	}
	if got := runChecks(am, []alert{warn}, now.Add(time.Hour), now.Add(5*week), week); len(got) != 0 {
		t.Fatalf("known alert reminded: %+v", got)
	}
	// Worse (an error): told, and no longer known.
	worse := warn
	worse.Level = "error"
	if got := am.decide([]alert{worse}, now.Add(5*week+time.Minute), week); len(got) != 1 || got[0].Reminder {
		t.Fatalf("worse not told: %+v", got)
	}
	if am.known()["volume-full:main"] {
		t.Fatal("still known after getting worse")
	}
	// Reminders off: nothing more.
	if got := runChecks(am, []alert{worse}, now.Add(5*week+time.Hour), now.Add(9*week), 0); len(got) != 0 {
		t.Fatalf("reminder while off: %+v", got)
	}
}

func TestMarkKnown(t *testing.T) {
	s := &Server{dataDir: t.TempDir()}
	a := alert{Level: "warning", Message: "Volume main is 91% full", Key: "volume-full:main"}
	p := alert{Level: "warning", Message: "RAID array data is rebuilding (5%)", Key: "progress:md0"}
	s.alertMem().decide([]alert{a}, time.Now(), 0)
	s.alertMem().setKnown("volume-full:main", true)
	got := s.markKnown([]alert{a, p})
	if got[0].ID != "volume-full:main" || !got[0].Known || got[1].ID != "" || got[1].Known {
		t.Fatalf("markKnown: %+v", got)
	}
}
