package api

import (
	"encoding/json"
	"testing"
	"time"

	"strataos/internal/protect"
)

// The badge counts disk, storage and backup problems; not CPU or memory
// peaks, operations in progress, notes, healthy or disabled copies.
func TestBadgeProblems(t *testing.T) {
	alerts := []alert{
		{Level: "error", Message: "RAID array data (md0) is degraded"},
		{Level: "warning", Message: "Volume data is 95% full", Key: "volume-full:data"},
		{Level: "warning", Message: "CPU usage is high", Key: "resource:cpu"},
		{Level: "warning", Message: "RAID array data is rebuilding (10%)", Key: "progress:md0"},
		{Level: "info", Message: "a note"},
	}
	copies := []protect.Copy{
		{Name: "USB", Healthy: true},
		{Name: "Old", Why: "disabled"},
		{Name: "Cloud", Why: "last run failed"},
		{Name: "Weekly", Why: "no recent success", LastOK: time.Now().Add(-30 * 24 * time.Hour)},
	}
	got := badgeProblems(alerts, copies)
	if len(got) != 4 {
		t.Fatalf("count %d: %+v", len(got), got)
	}
	if got[0].Kind != "storage" || got[2].Kind != "backup" || got[2].Message != "Cloud: last run failed" {
		t.Fatalf("%+v", got)
	}
	if n := len(badgeProblems(nil, nil)); n != 0 {
		t.Fatal("all fine: no badge")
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
