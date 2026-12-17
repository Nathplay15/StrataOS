package api

import (
	"testing"

	"strataos/internal/storage"
	"strataos/internal/store"
)

func TestUSBVolumes(t *testing.T) {
	block := []storage.BlockDevice{
		{Name: "sda", Path: "/dev/sda", Transport: "sata", Children: []storage.BlockDevice{{Path: "/dev/sda1", UUID: "data-1"}}},
		{Name: "sde", Path: "/dev/sde", Transport: "usb", Children: []storage.BlockDevice{{Path: "/dev/sde1", UUID: "usb-1"}}},
	}
	b := usbOf(block)
	if !b.isUSB(store.Volume{UUID: "usb-1"}) || !b.isUSB(store.Volume{Devices: []string{"/dev/sde1"}}) {
		t.Fatal("USB volume not recognised")
	}
	if b.isUSB(store.Volume{UUID: "data-1", Devices: []string{"/dev/sda1"}}) || b.isUSB(store.Volume{}) || b.isUSB(store.Volume{Devices: []string{"/dev/sde1", "/dev/sda1"}}) {
		t.Fatal("data volume taken for a USB one")
	}
}

func TestBlankUSBDisk(t *testing.T) {
	if !blankDisk(storage.BlockDevice{Type: "disk", Size: 500e9}) {
		t.Fatal("a new disk is blank")
	}
	for _, d := range []storage.BlockDevice{
		{Type: "disk", Size: 500e9, FSType: "exfat"},
		{Type: "disk", Size: 500e9, Children: []storage.BlockDevice{{Type: "part"}}},
		{Type: "part", Size: 500e9},
		{Type: "disk", Size: 0},
		{Type: "disk", Size: 500e9, Mountpoints: []string{"/media/x"}},
	} {
		if blankDisk(d) {
			t.Fatalf("%+v taken for blank", d)
		}
	}
}

// A volume once seen on a USB disk stays a USB volume when the disk is gone.
func TestIsUSBRemembered(t *testing.T) {
	none := usbOf(nil)
	if none.isUSB(store.Volume{Devices: []string{"/dev/sde1"}}) {
		t.Fatal("unknown volume taken for USB")
	}
	if !none.isUSB(store.Volume{Devices: []string{"/dev/sde1"}, USB: true}) {
		t.Fatal("remembered USB volume not USB")
	}
}
