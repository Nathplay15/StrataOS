package api

import (
	"testing"

	"strataos/internal/storage"
)

func TestPlanDisks(t *testing.T) {
	disks := []storage.BlockDevice{
		{Path: "/dev/sda", Serial: "A"},
		{Path: "/dev/sdb", Serial: "B"},
		{Path: "/dev/sdc", Transport: "usb", Serial: "U"}, // external: not in "all"
		{Path: "/dev/vda", System: true, Removable: true}, // system disk: tested
	}
	got, missing := planDisks("all", disks)
	if len(got) != 3 || got[2].Path != "/dev/vda" || len(missing) != 0 {
		t.Errorf("all: %v %v", got, missing)
	}
	got, missing = planDisks("/dev/sdb,/dev/sdc,/dev/sdb,/dev/disk/by-id/gone", disks)
	if len(got) != 2 || got[0].Path != "/dev/sdb" || got[1].Path != "/dev/sdc" {
		t.Errorf("named: %v", got)
	}
	if len(missing) != 1 || missing[0] != "/dev/disk/by-id/gone" {
		t.Errorf("missing: %v", missing)
	}
}
