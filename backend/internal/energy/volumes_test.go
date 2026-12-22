package energy

import (
	"slices"
	"testing"
)

func TestDiskDelays(t *testing.T) {
	disks := []string{"/dev/sda", "/dev/sdb", "/dev/sdc", "/dev/sdd"}
	vols := []VolumeSpindown{
		{Key: "vol:a", Disks: []string{"/dev/sda", "/dev/sdb"}, Min: 60},
		{Key: "zfs:tank", Disks: []string{"/dev/sdc"}, Min: 0},
		{Key: "vol:gone", Disks: []string{"/dev/sdz"}, Min: 5}, // disk not present
	}
	got := DiskDelays(disks, 20, vols)
	want := map[string]int{"/dev/sda": 60, "/dev/sdb": 60, "/dev/sdc": 0, "/dev/sdd": 20}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for d, v := range want {
		if got[d] != v {
			t.Fatalf("%s: got %d, want %d (%v)", d, got[d], v, got)
		}
	}
	// A disk shared by two volumes: never wins, else the longest delay.
	shared := DiskDelays([]string{"/dev/sda"}, 20, []VolumeSpindown{{Disks: []string{"/dev/sda"}, Min: 30}, {Disks: []string{"/dev/sda"}, Min: 120}})
	if shared["/dev/sda"] != 120 {
		t.Fatalf("longest: %v", shared)
	}
	shared = DiskDelays([]string{"/dev/sda"}, 20, []VolumeSpindown{{Disks: []string{"/dev/sda"}, Min: 30}, {Disks: []string{"/dev/sda"}, Min: 0}, {Disks: []string{"/dev/sda"}, Min: 60}})
	if shared["/dev/sda"] != 0 {
		t.Fatalf("never: %v", shared)
	}
}

func TestValidateVolumes(t *testing.T) {
	if err := ValidateVolumes(map[string]int{"vol:abc": 30, "zfs:tank": 0}); err != nil {
		t.Fatal(err)
	}
	for _, m := range []map[string]int{{"abc": 30}, {"vol:": 30}, {"lvm:x": 30}, {"vol:a b": 1}, {"zfs:tank/data": 1}, {"vol:a": -1}, {"vol:a": 331}} {
		if ValidateVolumes(m) == nil {
			t.Fatalf("accepted %v", m)
		}
	}
}

func TestVolumeWarnings(t *testing.T) {
	cases := []struct {
		kind  string
		n     int
		min   int
		wants []string
	}{
		{"zfs", 3, 30, []string{WarnZFS}},
		{"raid", 2, 60, []string{WarnArray}},
		{"btrfs", 2, 10, []string{WarnArray, WarnShortWear}},
		{"ext4", 1, 10, []string{WarnShortWear}},
		{"ext4", 1, 0, []string{}},
	}
	for _, c := range cases {
		if got := VolumeWarnings(c.kind, c.n, c.min); !slices.Equal(got, c.wants) {
			t.Fatalf("%s/%d/%d: got %v, want %v", c.kind, c.n, c.min, got, c.wants)
		}
	}
}

func TestSleepRule(t *testing.T) {
	r := []PowerRule{{ID: "s", Enabled: true, Action: ActSleep, Days: []int{1}, Time: "23:00"}}
	if err := ValidateRules(r); err != nil {
		t.Fatal(err)
	}
}
