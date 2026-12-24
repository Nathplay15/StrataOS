package api

import (
	"encoding/json"
	"testing"
	"time"

	"strataos/internal/storage"
)

// The badge counts what the status counts ("2 things to look at"): not the
// alerts the administrators chose not to be reminded of; backup and update
// items keep their kind; the summary carries space and last backup.
func TestBadgeOf(t *testing.T) {
	last := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	h := homeStatus{Level: "warning", Items: []statusItem{
		{Level: "error", Key: "RAID array data (md0) is degraded", Area: "storage"},
		{Level: "warning", Key: "The backup “{0}” failed", Args: []string{"Weekly"}, Area: "backup"},
		{Level: "warning", Key: "Updates are ready to install", Area: "update"},
		{Level: "warning", Key: "Volume data is 95% full", Area: "storage", Known: true},
	}}
	h.Space.Free, h.Space.Total = 100, 1000
	h.Protection = &statusProtection{LastSuccess: &last, Tasks: 2}
	b := badgeOf(h)
	if b.Count != 3 || len(b.Problems) != 3 {
		t.Fatalf("count %d: %+v", b.Count, b.Problems)
	}
	if b.Problems[0].Kind != "storage" || b.Problems[1].Kind != "backup" || b.Problems[1].Message != "The backup “Weekly” failed" || b.Problems[2].Kind != "update" {
		t.Fatalf("%+v", b.Problems)
	}
	if b.Summary.Free != 100 || b.Summary.Total != 1000 || b.Summary.LastBackup == nil || !b.Summary.LastBackup.Equal(last) || b.Summary.Backups != 2 {
		t.Fatalf("%+v", b.Summary)
	}
	// All fine: no number.
	if b := badgeOf(homeStatus{Level: "ok", Items: []statusItem{}}); b.Count != 0 || b.Problems == nil || b.Summary.LastBackup != nil {
		t.Fatalf("%+v", b)
	}
	// Red with only known alerts: still one thing to look at, as the Overview says.
	if b := badgeOf(homeStatus{Level: "error", Items: []statusItem{{Level: "error", Key: "x", Known: true}}}); b.Count != 1 || b.Problems[0].Kind != "storage" {
		t.Fatalf("%+v", b)
	}
}

// The RAID state is the worst of the arrays, pools and Btrfs volumes.
func TestRaidState(t *testing.T) {
	for _, c := range []struct {
		raids []storage.RaidArray
		pools []storage.ZPool
		vols  []volumeSummary
		want  string
	}{
		{nil, nil, []volumeSummary{{Kind: "ext4", Health: "healthy"}}, "none"},
		{[]storage.RaidArray{{Health: "healthy"}}, nil, nil, "ok"},
		{[]storage.RaidArray{{Health: "healthy"}, {Health: "rebuilding"}}, nil, nil, "rebuilding"},
		{[]storage.RaidArray{{Health: "rebuilding"}}, []storage.ZPool{{Health: "DEGRADED"}}, nil, "degraded"},
		{[]storage.RaidArray{{Health: "inactive"}}, []storage.ZPool{{Health: "ONLINE"}}, nil, "failed"},
		{nil, []storage.ZPool{{Health: "ONLINE"}}, nil, "ok"},
		{nil, []storage.ZPool{{Health: "FAULTED"}}, nil, "failed"},
		{nil, nil, []volumeSummary{{Kind: "btrfs", Health: "degraded"}}, "degraded"},
	} {
		if got := raidState(c.raids, c.pools, c.vols); got != c.want {
			t.Errorf("%+v %+v %+v: %s, want %s", c.raids, c.pools, c.vols, got, c.want)
		}
	}
}

// The push payload carries the number only when it is set.
func TestPushPayloadBadge(t *testing.T) {
	var m map[string]any
	_ = json.Unmarshal(pushPayload("nas", mobileEvent{Subject: "x"}), &m)
	if _, ok := m["badge"]; ok {
		t.Fatal("no badge field without a count")
	}
	n := 3
	_ = json.Unmarshal(pushPayload("nas", mobileEvent{Subject: "x", Badge: &n}), &m)
	if m["badge"] != float64(3) {
		t.Fatalf("%v", m)
	}
}
