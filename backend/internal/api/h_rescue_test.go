package api

import (
	"testing"

	"strataos/internal/storage"
	"strataos/internal/store"
)

func TestRescueHelpers(t *testing.T) {
	free := storage.BlockDevice{Path: "/dev/sdz", Children: []storage.BlockDevice{{Path: "/dev/sdz1", FSType: "vfat"}}}
	if blockInUse(free) {
		t.Error("an unmounted stick is free")
	}
	for _, used := range []storage.BlockDevice{
		{Path: "/dev/sdz", Children: []storage.BlockDevice{{Path: "/dev/sdz1", Mountpoints: []string{"/media/x"}}}},
		{Path: "/dev/sdz", Children: []storage.BlockDevice{{Path: "/dev/sdz1", FSType: "linux_raid_member"}}},
		{Path: "/dev/sdz", FSType: "zfs_member"},
	} {
		if !blockInUse(used) {
			t.Errorf("in use: %+v", used)
		}
	}
	st := &store.State{Backups: []*store.BackupTask{
		{ID: "a", Name: "cloud", Kind: "restic", DestType: "s3", Sources: []string{"/srv/strata/main/Photos"}},
		{ID: "b", Name: "usb", Kind: "restic", DestType: "local"},
		{ID: "c", Name: "usb away", Kind: "restic", DestType: "local", Offsite: true},
		{ID: "d", Name: "rsync", Kind: "rsync", DestType: "ssh"},
		{ID: "e", Name: "pull", Kind: "restic", DestType: "s3", SourceType: "ssh"},
	}}
	var ids []string
	for _, m := range offsiteTasks(st) {
		ids = append(ids, m["id"])
	}
	if len(ids) != 2 || ids[0] != "a" || ids[1] != "c" {
		t.Errorf("off-site tasks: %v", ids)
	}
	dir := sysBackupDir("/srv/strata/main/system")
	setOffsiteSource(st, "a", dir, true)
	setOffsiteSource(st, "a", dir, true)
	if s := st.Backup("a").Sources; len(s) != 2 || s[1] != "/srv/strata/main/system/strataos-system-backup" {
		t.Errorf("added once: %v", s)
	}
	setOffsiteSource(st, "a", dir, false)
	setOffsiteSource(st, "zz", dir, true)
	if s := st.Backup("a").Sources; len(s) != 1 {
		t.Errorf("removed: %v", s)
	}
	if keepOf(store.SystemBackupPlan{}) != 2 || keepOf(store.SystemBackupPlan{Keep: 4}) != 4 {
		t.Error("keep")
	}
}
