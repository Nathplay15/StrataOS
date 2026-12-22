package storage

import "testing"

func TestPortOf(t *testing.T) {
	for name, want := range map[string]string{
		"pci-0000:00:17.0-ata-3":                    "sata:3",
		"pci-0000:00:17.0-ata-3.0":                  "sata:3",
		"pci-0000:00:17.0-ata-3-part1":              "",
		"pci-0000:01:00.0-nvme-1":                   "nvme:1",
		"pci-0000:03:00.0-sas-phy2-lun-0":           "sas:2",
		"pci-0000:03:00.0-sas-exp0x500a-phy7-lun-0": "sas:7",
		"pci-0000:00:14.0-usb-0:2:1.0-scsi-0:0:0:0": "usb",
		"pci-0000:00:04.0-scsi-0:0:1:0":             "",
		"virtio-pci-0000:00:05.0":                   "",
	} {
		if got := PortOf(name); got != want {
			t.Errorf("%s: %q, want %q", name, got, want)
		}
	}
}
