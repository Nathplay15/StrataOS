package smartplan

import (
	"fmt"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestTargets(t *testing.T) {
	for _, c := range []struct {
		in    string
		all   bool
		disks int
	}{{"", true, 0}, {"all", true, 0}, {" all ", true, 0}, {"/dev/sda", false, 1}, {"/dev/sda, /dev/sdb /dev/sda", false, 2}} {
		all, d := Targets(c.in)
		if all != c.all || len(d) != c.disks {
			t.Errorf("Targets(%q) = %v %v", c.in, all, d)
		}
	}
	if JoinTargets(nil) != "all" || JoinTargets([]string{"a", "b"}) != "a,b" {
		t.Error("JoinTargets")
	}
}

func TestSkipAsleep(t *testing.T) {
	now := time.Date(2026, 12, 25, 4, 0, 0, 0, time.UTC)
	recent, old := now.Add(-7*24*time.Hour), now.Add(-40*24*time.Hour)
	for _, c := range []struct {
		kind   string
		asleep bool
		last   time.Time
		skip   bool
	}{
		{"short", true, recent, true},
		{"short", true, old, false},         // not tested for a month: wake it
		{"short", true, time.Time{}, false}, // never tested
		{"short", false, recent, false},     // awake: test
		{"long", true, recent, false},       // extended tests always run
	} {
		if got := SkipAsleep(c.kind, c.asleep, c.last, now); got != c.skip {
			t.Errorf("SkipAsleep(%s, %v, %v) = %v", c.kind, c.asleep, c.last, got)
		}
	}
}

func TestOutcome(t *testing.T) {
	now := time.Now()
	yes, no := true, false
	for _, c := range []struct {
		st     State
		age    time.Duration
		status string
		done   bool
	}{
		{State{Running: true}, time.Hour, "running", false},
		{State{Running: true}, 31 * time.Hour, "aborted", true},
		{State{Passed: &yes, Result: "Completed without error"}, 3 * time.Minute, "passed", true},
		{State{Passed: &no, Result: "Completed: read failure"}, 3 * time.Minute, "failed", true},
		{State{Passed: &no, Result: "Aborted by host"}, 3 * time.Minute, "aborted", true},
		{State{Passed: &no, Result: "Interrupted (host reset)"}, 3 * time.Minute, "aborted", true},
		{State{}, time.Minute, "running", false},
		{State{}, 10 * time.Minute, "aborted", true},
	} {
		s, _, d := Outcome(c.st, now.Add(-c.age), now)
		if s != c.status || d != c.done {
			t.Errorf("Outcome(%+v, %v) = %s %v, want %s %v", c.st, c.age, s, d, c.status, c.done)
		}
	}
}

func TestAddKeepsPerDisk(t *testing.T) {
	var list []store.SmartResult
	t0 := time.Now()
	for i := range 30 {
		list = Add(list, store.SmartResult{ID: fmt.Sprint(i), Disk: "A", Status: "passed", Started: t0.Add(time.Duration(i) * time.Minute)})
		list = Add(list, store.SmartResult{ID: fmt.Sprint(i), Disk: "B", Status: "skipped", Started: t0.Add(time.Duration(i) * time.Minute)})
	}
	n := map[string]int{}
	for _, x := range list {
		n[x.Disk]++
	}
	if n["A"] != store.MaxSmartResultsPerDisk || n["B"] != store.MaxSmartResultsPerDisk {
		t.Fatalf("kept %v", n)
	}
	if list[0].Disk != "B" || list[0].ID != "29" {
		t.Fatalf("newest first: %+v", list[0])
	}
	if got := LastTested(list, "A"); !got.Equal(t0.Add(29 * time.Minute)) {
		t.Errorf("LastTested A = %v", got)
	}
	if got := LastTested(list, "B"); !got.IsZero() {
		t.Errorf("skipped runs do not count: %v", got)
	}
}

func TestDiskKey(t *testing.T) {
	if DiskKey("S1", "/dev/disk/by-id/x", "/dev/sda") != "S1" || DiskKey("", "/dev/disk/by-id/x", "/dev/sda") != "/dev/disk/by-id/x" || DiskKey("", "", "/dev/sda") != "/dev/sda" {
		t.Error("DiskKey")
	}
}
