package api

import (
	"reflect"
	"testing"

	"strataos/internal/storage"
)

func TestPlanSteps(t *testing.T) {
	raid, vol, err := planSteps(storagePlanReq{Kind: "raid5", Name: "volume1", Devices: []string{"/dev/sda", "/dev/sdb", "/dev/sdc"}})
	if err != nil || raid == nil || raid.Level != "5" || len(raid.Devices) != 3 {
		t.Fatalf("raid5: %v %+v", err, raid)
	}
	if !reflect.DeepEqual(vol.Devices, []string{"/dev/md/volume1"}) || vol.FSType != "btrfs" || vol.DataProfile != "single" {
		t.Fatalf("raid5 volume: %+v", vol)
	}
	raid, vol, err = planSteps(storagePlanReq{Kind: "btrfs-raid1", Name: "volume1", Devices: []string{"/dev/sda", "/dev/sdb"}})
	if err != nil || raid != nil || vol.DataProfile != "raid1" || len(vol.Devices) != 2 {
		t.Fatalf("raid1: %v %+v %+v", err, raid, vol)
	}
	if _, _, err := planSteps(storagePlanReq{Kind: "raid5", Name: "volume1", Devices: []string{"/dev/sda", "/dev/sdb"}}); err == nil {
		t.Fatal("raid5 on two disks accepted")
	}
	if _, _, err := planSteps(storagePlanReq{Kind: "btrfs-raid1", Name: "volume1", Devices: []string{"/dev/sda"}}); err == nil {
		t.Fatal("mirror on one disk accepted")
	}
	if _, _, err := planSteps(storagePlanReq{Kind: "zfs", Name: "volume1", Devices: []string{"/dev/sda"}}); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, _, err := planSteps(storagePlanReq{Kind: "btrfs-single", Name: "../x", Devices: []string{"/dev/sda"}}); err == nil {
		t.Fatal("bad name accepted")
	}
}

func TestUSBDisksRefused(t *testing.T) {
	disks := []storage.BlockDevice{{Name: "sda", Path: "/dev/sda", Transport: "sata"}, {Name: "sde", Path: "/dev/sde", Transport: "usb"}}
	if got := usbDevices(disks, []string{"/dev/sda", "/dev/sde"}); !reflect.DeepEqual(got, []string{"/dev/sde"}) {
		t.Fatalf("usbDisks = %v", got)
	}
	if got := usbDevices(disks, []string{"/dev/sda"}); len(got) != 0 {
		t.Fatalf("usbDisks = %v", got)
	}
}
