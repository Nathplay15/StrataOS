package system

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDeviceCounters(t *testing.T) {
	dev := "Inter-|   Receive                                                |  Transmit\n" +
		" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n" +
		"    lo:  500  5 0 0 0 0 0 0  500  5 0 0 0 0 0 0\n  eth0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0\n"
	n := netCounters(dev, func(s string) bool { return s != "lo" })
	if len(n) != 1 || n["eth0"] != [2]uint64{1000, 2000} {
		t.Errorf("net: %v", n)
	}
	d := diskCounters("   8       0 sda 10 0 8 0 20 0 16 0 0 0 0\n   8       1 sda1 10 0 8 0 20 0 16 0 0 0 0\n   7       0 loop0 1 0 8 0 0 0 0 0 0 0 0\n")
	if len(d) != 2 || d["sda"] != [2]uint64{4096, 8192} {
		t.Errorf("disks: %v", d)
	}
	s := speeds(map[string][2]uint64{"a": {100, 100}, "reset": {500, 500}}, map[string][2]uint64{"a": {300, 500}, "reset": {1, 1}, "new": {9, 9}}, 2)
	if len(s) != 1 || s["a"] != (IO{100, 200}) {
		t.Errorf("speeds: %v", s)
	}
}

func TestDeviceHistory(t *testing.T) {
	m := &Monitor{max: 180, prevDisks: map[string][2]uint64{"sda": {}, "sdb": {}},
		devices: []devSample{{t: 1, disk: map[string]IO{"sda": {1, 2}, "sdb": {10, 20}}}, {t: 2, net: map[string]IO{"eth0": {5, 6}}, disk: map[string]IO{"sda": {3, 4}}}}}
	if h := m.DeviceHistory(false, []string{"sda", "sdb"}); len(h) != 2 || h[0] != (IOPoint{1, 11, 22}) || h[1] != (IOPoint{2, 3, 4}) {
		t.Errorf("history: %v", h)
	}
	if h := m.DeviceHistory(true, []string{"eth0"}); h[1] != (IOPoint{2, 5, 6}) {
		t.Errorf("net history: %v", h)
	}
	if now, ok := m.DiskNow([]string{"sda"}); !ok || now != (IO{3, 4}) {
		t.Errorf("now: %v %v", now, ok)
	}
	if _, ok := m.DiskNow([]string{"zfs"}); ok {
		t.Error("an unknown device is not measured")
	}
}

func TestBlockNames(t *testing.T) {
	d := t.TempDir()
	for _, n := range []string{"sda1", "sdb1", "sdc1"} {
		if err := os.WriteFile(filepath.Join(d, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(d, "sda1"), filepath.Join(d, "by-label")); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"sda1", "sdb1"} {
		if err := os.MkdirAll(filepath.Join(d, "fs", "uuid-1", "devices", n), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if got := blockNames([]string{filepath.Join(d, "by-label")}, filepath.Join(d, "fs")); !slices.Equal(got, []string{"sda1", "sdb1"}) {
		t.Errorf("btrfs on two drives: %v", got)
	}
	if got := blockNames([]string{filepath.Join(d, "sdc1"), filepath.Join(d, "gone")}, filepath.Join(d, "fs")); !slices.Equal(got, []string{"sdc1"}) {
		t.Errorf("single device: %v", got)
	}
}
