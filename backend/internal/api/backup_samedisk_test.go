package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestSameDiskCheck(t *testing.T) {
	s := newTestServer(t)
	s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "Photos de famille", Path: "/srv/strata/volume1/Photos"})
		st.Backups = append(st.Backups, &store.BackupTask{ID: "old", Name: "old", Kind: "rsync", Sources: []string{"/srv/strata/volume1/Photos"}, DestType: "local", DestPath: "/srv/strata/volume1/Copy"})
		return nil
	})
	old := whereIs
	t.Cleanup(func() { whereIs = old })
	whereIs = func(p string, _ []*store.Volume) fsWhere {
		switch {
		case strings.HasPrefix(p, "/srv/strata/volume1"):
			return fsWhere{fs: "uuid:v1", disks: []string{"sda", "sdb"}}
		case strings.HasPrefix(p, "/srv/strata/volume2"): // another volume on a disk of volume1 (partitions)
			return fsWhere{fs: "uuid:v2", disks: []string{"sdb"}}
		case strings.HasPrefix(p, "/srv/strata/usb"):
			return fsWhere{fs: "uuid:usb", disks: []string{"sdc"}}
		}
		return fsWhere{}
	}
	r := httptest.NewRequest("POST", "/api/backups", nil)
	task := func(dest string) store.BackupTask {
		return store.BackupTask{Kind: "rsync", Sources: []string{"/srv/strata/volume1/Photos"}, DestType: "local", DestPath: dest}
	}
	if err := s.sameDiskCheck(r, task("/srv/strata/volume1/Copy"), ""); err == nil || !strings.Contains(err.Error(), "same disks as Photos de famille") {
		t.Errorf("same volume: %v", err)
	}
	if err := s.sameDiskCheck(r, task("/srv/strata/volume2/Copy"), ""); err == nil {
		t.Error("same disk, other volume: accepted")
	}
	if err := s.sameDiskCheck(r, task("/srv/strata/usb/Backup"), ""); err != nil {
		t.Errorf("USB disk: %v", err)
	}
	// An existing task saved again unchanged (its name, its schedule) keeps working.
	if err := s.sameDiskCheck(r, task("/srv/strata/volume1/Copy"), "old"); err != nil {
		t.Errorf("unchanged task: %v", err)
	}
	if err := s.sameDiskCheck(r, task("/srv/strata/volume1/Other"), "old"); err == nil {
		t.Error("changed destination: accepted")
	}
	if err := s.sameDiskCheck(httptest.NewRequest("POST", "/api/backups?sameDisk=ok", nil), task("/srv/strata/volume1/Copy"), ""); err != nil {
		t.Errorf("override: %v", err)
	}
	// Other kinds and remote destinations are not looked at.
	z := task("/srv/strata/volume1/Copy")
	z.DestType = "ssh"
	if err := s.sameDiskCheck(r, z, ""); err != nil {
		t.Errorf("ssh: %v", err)
	}
}
