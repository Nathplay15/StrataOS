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
