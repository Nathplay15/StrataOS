package scheduler

import (
	"testing"

	"strataos/internal/store"
)

// Disk test plans (0.24) are scheduled tasks of type "smart".
func TestValidateSmartPlan(t *testing.T) {
	ok := func(id string) (string, bool) { return "", false }
	s := store.Schedule{Name: "Quick test", Type: "smart", SmartTest: "short", Cron: "0 4 * * 0,3", Target: "/dev/disk/by-id/ata-A, /dev/disk/by-id/ata-B /dev/disk/by-id/ata-A"}
	if err := Validate(&s, ok); err != nil {
		t.Fatal(err)
	}
	if s.TargetKind != "disks" || s.Target != "/dev/disk/by-id/ata-A,/dev/disk/by-id/ata-B" {
		t.Errorf("normalised to %q %q", s.TargetKind, s.Target)
	}
	s.Target = ""
	if Validate(&s, ok) != nil || s.Target != "all" {
		t.Errorf("empty target: every disk, got %q", s.Target)
	}
	for _, bad := range []string{"sda", "/dev/../etc/passwd", "/dev/sda'x"} {
		s.Target = bad
		if Validate(&s, ok) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	s.Target, s.SmartTest = "all", "conveyance"
	if Validate(&s, ok) == nil {
		t.Error("only short and long tests")
	}
}
