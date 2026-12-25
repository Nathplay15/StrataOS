package api

import (
	"testing"

	"strataos/internal/storage"
)

// A new array synchronising for the first time: a line of progress, no
// alert, no notification; a rebuild stays a warning and is notified.
func TestRaidInitialSyncIsProgress(t *testing.T) {
	first := storage.RaidArray{Name: "md127", Label: "volume1", Health: "healthy", InitialSync: true, SyncAction: "recovery", SyncProgress: 12.4}
	rebuild := storage.RaidArray{Name: "md126", Label: "volume2", Health: "rebuilding", SyncAction: "recovery", SyncProgress: 40}
	if a := storageAlerts([]storage.RaidArray{first}, nil, nil, false, 90); len(a) != 0 {
		t.Fatalf("first sync gave alerts: %+v", a)
	}
	if a := storageAlerts([]storage.RaidArray{rebuild}, nil, nil, false, 90); len(a) != 1 || a[0].Level != "warning" {
		t.Fatalf("rebuild: %+v", a)
	}
	if ops := raidOps([]storage.RaidArray{first, rebuild}); len(ops) != 1 || ops[0].key != "raid:volume2:recovery" {
		t.Fatalf("notified operations: %+v", ops)
	}
	n := raidNotes([]storage.RaidArray{first, rebuild})
	if len(n) != 1 || n[0].Level != "info" || n[0].Args[0] != "volume1" || n[0].Args[1] != "12" {
		t.Fatalf("notes: %+v", n)
	}
	h := withNotes(homeStatus{Items: []statusItem{}}, []storage.RaidArray{first})
	if len(h.Items) != 0 || len(h.Notes) != 1 {
		t.Fatalf("status: %+v", h)
	}
}
