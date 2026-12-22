package api

import (
	"strings"
	"testing"
	"time"

	"strataos/internal/health"
	"strataos/internal/storage"
)

func TestDiskAlertsOf(t *testing.T) {
	d := storage.BlockDevice{Path: "/dev/sdb", Model: "ST4000VN008", Serial: "ZDH1DEGR"}
	yes, no := true, false
	weak := &storage.SmartInfo{Passed: &yes, Warnings: []string{"24 reallocated sectors"}}

	// Early signs only: the 0.17.1 "getting weak" alert, unchanged.
	got := diskAlertsOf(d, weak, health.Verdict{Level: health.VerdictWatch, Reason: "{0} damaged sectors, not increasing", Args: []string{"24"}})
	if len(got) != 1 || got[0].Key != weakDiskKey(d.Path, d.Serial, weak.Warnings) || got[0].Level != "warning" {
		t.Fatalf("watch: %+v", got)
	}
	// Within weeks: one warning that says so, with the reason.
	soon := health.Verdict{Level: health.VerdictSoon, Reason: "{0} new damaged sectors in the last 30 days, in several steps", Args: []string{"24"}}
	got = diskAlertsOf(d, weak, soon)
	if len(got) != 1 || got[0].Level != "warning" || got[0].Key != "disk-replace:ZDH1DEGR" || got[0].Replace == nil || got[0].Replace.Disk != "/dev/sdb" ||
		got[0].Message != "Disk ST4000VN008 (S/N ZDH1DEGR) should be replaced in the coming weeks: 24 new damaged sectors in the last 30 days, in several steps" {
		t.Fatalf("soon: %+v", got)
	}
	// Now: an error, same key (it got worse: told again).
	now := health.Verdict{Level: health.VerdictNow, Reason: "{0} sectors can no longer be read", Args: []string{"120"}}
	got2 := diskAlertsOf(d, weak, now)
	if len(got2) != 1 || got2[0].Level != "error" || got2[0].Key != got[0].Key || !strings.Contains(got2[0].Message, "should be replaced now: 120 sectors") {
		t.Fatalf("now: %+v", got2)
	}
	// A failed SMART check keeps its own alert.
	got = diskAlertsOf(d, &storage.SmartInfo{Passed: &no}, health.Verdict{Level: health.VerdictNow, Reason: "The disk fails its own health check (SMART)"})
	if len(got) != 1 || got[0].Key != failingDiskKey(d.Path, d.Serial) {
		t.Fatalf("failing: %+v", got)
	}
	// Fine: nothing.
	if got := diskAlertsOf(d, &storage.SmartInfo{Passed: &yes}, health.Verdict{Level: health.VerdictOK}); len(got) != 0 {
		t.Fatalf("ok: %+v", got)
	}
}

// A disk to replace is told once, again when it gets worse, not at each
// check nor after a restart.
func TestDiskReplaceToldOnce(t *testing.T) {
	dir := t.TempDir()
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	d := storage.BlockDevice{Path: "/dev/sdb", Model: "ST4000VN008", Serial: "ZDH1DEGR"}
	yes := true
	info := &storage.SmartInfo{Passed: &yes, Warnings: []string{"24 reallocated sectors"}}
	soon := diskAlertsOf(d, info, health.Verdict{Level: health.VerdictSoon, Reason: "{0} new damaged sectors in the last 30 days, in several steps", Args: []string{"24"}})
	am := &alertMemory{path: dir + "/alerts-told.json"}
	if got := am.decide(soon, at, week); len(got) != 1 {
		t.Fatalf("first check: %+v", got)
	}
	// The count grows: the same problem.
	more := diskAlertsOf(d, info, health.Verdict{Level: health.VerdictSoon, Reason: "{0} new damaged sectors in the last 30 days, in several steps", Args: []string{"40"}})
	if got := am.decide(more, at.Add(5*time.Minute), week); len(got) != 0 {
		t.Fatalf("growing count told again: %+v", got)
	}
	again := &alertMemory{path: dir + "/alerts-told.json"}
	if got := again.decide(more, at.Add(10*time.Minute), week); len(got) != 0 {
		t.Fatalf("told again after a restart: %+v", got)
	}
	worse := diskAlertsOf(d, info, health.Verdict{Level: health.VerdictNow, Reason: "{0} sectors can no longer be read", Args: []string{"120"}})
	if got := again.decide(worse, at.Add(15*time.Minute), week); len(got) != 1 || got[0].Level != "error" {
		t.Fatalf("worse not told: %+v", got)
	}
}

func TestDiskReplaceItemOpensDisks(t *testing.T) {
	item := alertItem(alert{Level: "warning", Message: "Disk ST4000VN008 (S/N ZDH1DEGR) should be replaced in the coming weeks: 24 damaged sectors", Replace: &storage.ReplaceSel{Disk: "/dev/sdb"}})
	if item.Action != "/storage/disks" || item.Area != "storage" {
		t.Fatalf("a disk to replace opens the Disks page: %+v", item)
	}
}
