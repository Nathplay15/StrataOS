package energy

import (
	"os"
	"path/filepath"
	"testing"
)

// SAS/SCSI disks are asked with smartctl (hdparm -C, ATA only, calls them
// asleep when they are not); disks on ATA ports and USB stay with hdparm.
func TestSCSIDiskState(t *testing.T) {
	old, oldPower := SysRoot, smartctlPower
	SysRoot = t.TempDir()
	t.Cleanup(func() { SysRoot, smartctlPower = old, oldPower })
	block := filepath.Join(SysRoot, "sys/block")
	_ = os.MkdirAll(block, 0o755)
	links := map[string]string{
		"sdw": "../devices/pci0000:00/0000:00:1f.2/ata1/host0/target0:0:0/0:0:0:0/block/sdw",
		"sdx": "../devices/pci0000:00/0000:00:14.0/usb2/2-1/2-1:1.0/host6/target6:0:0/6:0:0:0/block/sdx",
		"sdy": "../devices/pci0000:00/0000:00:01.0/0000:01:00.0/host2/port-2:0/end_device-2:0/target2:0:0/2:0:0:0/block/sdy",
		"sdz": "../devices/pci0000:00/0000:00:05.0/virtio2/host3/target3:0:0/3:0:0:0/block/sdz",
	}
	for n, l := range links {
		_ = os.Symlink(l, filepath.Join(block, n))
	}
	for dev, want := range map[string]bool{"/dev/sdw": false, "/dev/sdx": false, "/dev/sdy": true, "/dev/sdz": true, "/dev/nvme0n1": false, "/dev/sdq": false} {
		if got := scsiDisk(dev); got != want {
			t.Errorf("scsiDisk(%s) = %v, want %v", dev, got, want)
		}
	}
	out := map[string]string{
		"/dev/sdy": `{"smartctl":{"messages":[{"string":"Device is in STANDBY BY TIMER mode, exit(2)","severity":"information"}],"exit_status":2},"device":{"protocol":"SCSI"}}`,
		"/dev/sdz": `{"smartctl":{"exit_status":0},"device":{"name":"/dev/sdz","protocol":"SCSI"},"scsi_model_name":"QEMU QEMU HARDDISK"}`,
	}
	smartctlPower = func(dev string) string { return out[dev] }
	if got := DiskState("/dev/sdy"); got != "standby" {
		t.Errorf("sleeping SAS disk: %s", got)
	}
	if got := DiskState("/dev/sdz"); got != "active" {
		t.Errorf("awake SCSI disk: %s", got)
	}
	for in, want := range map[string]string{
		`{"smartctl":{"messages":[{"string":"Device is in LOW POWER mode, exit(2)"}],"exit_status":2},"device":{"protocol":"SCSI"}}`: "standby",
		`{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)"}],"exit_status":2},"device":{"protocol":"ATA"}}`:    "standby",
		`{"smartctl":{"messages":[{"string":"Smartctl open device: /dev/sdq failed: No such device"}],"exit_status":2},"device":{}}`: "unknown",
		``:        "unknown",
		`garbage`: "unknown",
	} {
		if got := scsiPowerState(in); got != want {
			t.Errorf("scsiPowerState(%s) = %s, want %s", in, got, want)
		}
	}
}
