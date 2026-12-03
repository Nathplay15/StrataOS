package api

import (
	"errors"
	"strings"
	"testing"

	"strataos/internal/i18n"
	"strataos/internal/plainerr"
	"strataos/internal/storage"
	"strataos/internal/store"
)

func TestBtrfsMissingOf(t *testing.T) {
	const uuid = "5c6a1f0e-1111-2222-3333-444455556666"
	list := []storage.BtrfsFS{{UUID: uuid, Total: 2, Missing: 1, Devices: []storage.BtrfsDevice{{ID: 1, Path: "/dev/sdk"}}}}
	v := store.Volume{Name: "bm", FSType: "btrfs", UUID: strings.ToUpper(uuid), MountPoint: "/srv/strata/bm-test-none", Profile: "raid1",
		Members: []store.VolumeMember{{Devid: 1, Serial: "A"}, {Devid: 2, Serial: "STRATA-VD-11", Model: "QEMU HARDDISK"}}}
	m := btrfsMissingOf(v, list)
	if m == nil || m.Missing != 1 || !m.CanMount || m.Mounted || m.Tolerates != 1 || len(m.Disks) != 1 || m.Disks[0].Serial != "STRATA-VD-11" || m.Group != "btrfs:"+uuid {
		t.Fatalf("missing: %+v", m)
	}
	if got := missingNames(m); got != "S/N STRATA-VD-11 (QEMU HARDDISK)" {
		t.Errorf("names: %q", got)
	}
	err := btrfsMissingErr(v, m)
	var pe *plainerr.Error
	if !errors.As(err, &pe) || pe.Code != "btrfs-missing" || !strings.Contains(err.Error(), "Your data is intact") {
		t.Errorf("error: %v", err)
	}
	if fr := i18n.T("fr", err.Error()); fr == err.Error() || !strings.Contains(fr, "STRATA-VD-11") {
		t.Errorf("not translated: %q", fr)
	}
	v.Profile = "single"
	m = btrfsMissingOf(v, list)
	if m.CanMount {
		t.Errorf("single profile mountable: %+v", m)
	}
	if fr := i18n.T("fr", btrfsMissingErr(v, m).Error()); !strings.Contains(fr, "STRATA-VD-11") || fr == btrfsMissingErr(v, m).Error() {
		t.Errorf("not translated: %q", fr)
	}
	list[0].Missing = 0
	if btrfsMissingOf(v, list) != nil {
		t.Error("complete volume reported")
	}
	// The other texts of this feature are translated too.
	for _, msg := range []string{
		"A disk of the volume bm is missing (S/N X): the volume works in degraded mode, without a second copy of new data. Replace the disk.",
		"A disk of the volume bm is missing (S/N X): the volume is not mounted. Your data is intact: mount it in degraded mode, then replace the disk.",
		"A disk of the volume bm is missing (S/N X) and the volume keeps no second copy of its data: reconnect that disk.",
		"Volume bm was mounted in degraded mode at startup: a disk is missing (S/N X). Your data is intact, but new data has no second copy until the disk is replaced.",
		"Disk missing",
		"The volume is not mounted: mount it in degraded mode first (Storage Manager → Volumes), then replace the missing disk.",
		"Btrfs does not say which of its devices is missing: check the volume in Storage Manager → Volumes, then try again.",
		"Erase the new disk",
		"btrfs replace: Btrfs copies the data of /dev/sdk onto it, the volume stays usable",
		"Btrfs takes /dev/sdk out of the volume at the end",
		"btrfs replace: Btrfs rebuilds the data of the missing disk onto it from the other copies, the volume stays usable",
		"Btrfs rewrites in the volume's profile what was written while the disk was missing (balance)",
		"the copy reported write errors: run a scrub and check the disks",
	} {
		if i18n.T("fr", msg) == msg {
			t.Errorf("not translated: %q", msg)
		}
	}
}
