package storage

import "testing"

const showOut = `Label: 'bm'  uuid: 5c6a1f0e-1111-2222-3333-444455556666
	Total devices 2 FS bytes used 196608
	devid    1 size 10737418240 used 2172649472 path /dev/sdk
	*** Some devices missing

Label: none  uuid: 0a0a0a0a-1111-2222-3333-444455556666
	Total devices 1 FS bytes used 1000
	devid    1 size 1073741824 used 100 path /dev/vda3

Label: 'fast'  uuid: 7d7d7d7d-1111-2222-3333-444455556666
	Total devices 3 FS bytes used 1000
	devid    1 size 10737418240 used 1 path /dev/sdb
	devid    2 size 0 used 0 path  MISSING
	devid    3 size 10737418240 used 1 path /dev/sdd

`

func TestParseBtrfsShow(t *testing.T) {
	l := ParseBtrfsShow(showOut)
	if len(l) != 3 {
		t.Fatalf("got %d filesystems: %+v", len(l), l)
	}
	if f := l[0]; f.Label != "bm" || f.Total != 2 || len(f.Devices) != 1 || f.Missing != 1 || len(f.MissingIDs) != 0 || f.Devices[0].Path != "/dev/sdk" {
		t.Errorf("unmounted with a missing disk: %+v", f)
	}
	if f := l[1]; f.Label != "" || f.Missing != 0 || f.Total != 1 {
		t.Errorf("single device: %+v", f)
	}
	if f := l[2]; f.Missing != 1 || len(f.MissingIDs) != 1 || f.MissingIDs[0] != 2 || len(f.Devices) != 2 {
		t.Errorf("mounted degraded: %+v", f)
	}
}

func TestBtrfsProfiles(t *testing.T) {
	// Chunks written while degraded are "single" next to the RAID 1 ones.
	d, m := parseBtrfsProfiles("Data, single: total=1, used=1\nData, RAID1: total=1, used=1\nSystem, RAID1: total=1, used=1\nMetadata, RAID1: total=1, used=1\nGlobalReserve, single: total=1, used=0\n")
	if d != "raid1" || m != "raid1" {
		t.Errorf("profiles %s %s", d, m)
	}
	for p, n := range map[string]int{"raid1": 1, "RAID10": 1, "raid1c3": 2, "raid1c4": 3, "single": 0, "raid0": 0, "dup": 0} {
		if BtrfsTolerates(p) != n {
			t.Errorf("%s tolerates %d", p, BtrfsTolerates(p))
		}
	}
}

func btrfsFacts(mounted bool) ReplaceFacts {
	g := ReplaceGroup{ID: "btrfs:5c6a1f0e-1111-2222-3333-444455556666", Kind: "btrfs", Name: "bm", Level: "raid1", Tolerates: 1,
		Members: []ReplaceMember{{Name: "/dev/sdk", Disk: "/dev/sdk", Serial: "A", Size: 10 << 30, State: "active"}, {Name: "2", State: "missing", Detail: "devid 2"}}}
	if !mounted {
		g.Level, g.Tolerates = "", 0
		g.Members[1].Name = ""
		g.Unsupported = "The volume is not mounted: mount it in degraded mode first (Storage Manager → Volumes), then replace the missing disk."
	}
	return ReplaceFacts{Disks: []BlockDevice{disk("sdk", 10<<30, "btrfs"), disk("sdm", 12<<30, "free")}, Groups: []ReplaceGroup{g}}
}

func TestPlanBtrfs(t *testing.T) {
	p := PlanReplace(btrfsFacts(true), ReplaceSel{Group: "btrfs:5c6a1f0e-1111-2222-3333-444455556666"})
	if p.Refusal != "" || p.Mode != "degraded" || p.Old == nil || p.Old.Name != "2" || p.Left != 0 || p.Need != 10<<30 {
		t.Fatalf("plan: %+v", p)
	}
	if c := candidate(p, "/dev/sdm"); !c.OK {
		t.Errorf("free disk refused: %+v", c)
	}
	if len(p.Steps) == 0 || p.Steps[1][:13] != "btrfs replace" {
		t.Errorf("steps: %v", p.Steps)
	}
	if levelName(*p.Group) != "Btrfs RAID 1" {
		t.Errorf("level name %q", levelName(*p.Group))
	}
	p = PlanReplace(btrfsFacts(false), ReplaceSel{Group: "btrfs:5c6a1f0e-1111-2222-3333-444455556666"})
	if p.Refusal == "" || p.Refusal[:26] != "The volume is not mounted:" {
		t.Errorf("unmounted volume: %q", p.Refusal)
	}
	// A present disk: copied first.
	p = PlanReplace(btrfsFacts(true), ReplaceSel{Disk: "/dev/sdk"})
	if p.Mode != "add-first" {
		t.Errorf("present disk: %+v", p)
	}
}

func TestParseReplaceProgress(t *testing.T) {
	if f := parseReplaceProgress("12.3% done, 0 write errs, 0 uncorr. read errs"); f != 12.3 {
		t.Errorf("progress %v", f)
	}
}

func TestBtrfsMountOf(t *testing.T) {
	out := "/ 11111111-1111-1111-1111-111111111111\n/srv/strata/bm 2a2a2a2a-0000-4000-8000-000000000001\n/srv/strata/bm/sub 2a2a2a2a-0000-4000-8000-000000000001\n"
	if got := btrfsMountOf(out, "2A2A2A2A-0000-4000-8000-000000000001"); got != "/srv/strata/bm" {
		t.Errorf("got %q", got)
	}
	if got := btrfsMountOf(out, "11111111-1111-1111-1111-111111111111"); got != "" {
		t.Errorf("system root offered: %q", got)
	}
}
