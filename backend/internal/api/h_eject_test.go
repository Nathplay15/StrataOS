package api

import (
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
)

func TestMountsAndUUIDsOf(t *testing.T) {
	d := storage.BlockDevice{Path: "/dev/sdb", Children: []storage.BlockDevice{
		{Path: "/dev/sdb1", UUID: "u1", Mountpoints: []string{"/srv/strata/usb1"}},
		{Path: "/dev/sdb2", UUID: "u2", Mountpoints: []string{"/media/x", "/srv/strata/usb1"}},
	}}
	if got := mountsOf(d); !slices.Equal(got, []string{"/srv/strata/usb1", "/media/x"}) {
		t.Errorf("mounts %v", got)
	}
	if got := uuidsOf(d); !slices.Equal(got, []string{"u1", "u2"}) {
		t.Errorf("uuids %v", got)
	}
}

func TestPathUnder(t *testing.T) {
	roots := []string{"/srv/strata/usb1/"}
	for p, want := range map[string]bool{"/srv/strata/usb1": true, "/srv/strata/usb1/a": true, "/srv/strata/usb10": false, "/srv": false} {
		if pathUnder(p, roots) != want {
			t.Errorf("pathUnder(%q) != %v", p, want)
		}
	}
	if pathUnder("/x", []string{""}) {
		t.Error("an empty root holds nothing")
	}
}

func TestEjectBlocked(t *testing.T) {
	if ejectBlocked(storage.BlockDevice{ActiveUse: "mounted"}) != "" {
		t.Error("a mounted disk can be ejected")
	}
	for use, want := range map[string]string{"raid": "RAID array md0", "zfs": "export the pool", "lvm": "LVM", "swap": "swap"} {
		if got := ejectBlocked(storage.BlockDevice{ActiveUse: use, ActiveBy: "md0"}); !strings.Contains(got, want) {
			t.Errorf("%s: %q", use, got)
		}
	}
}

func TestEjectedRecently(t *testing.T) {
	ejecting.Lock()
	ejecting.uuids["e1"] = time.Now()
	ejecting.uuids["e2"] = time.Now().Add(-11 * time.Minute)
	ejecting.uuids["e3"] = time.Now()
	ejecting.Unlock()
	if !ejectedRecently("e1", true) {
		t.Error("just ejected, still plugged: left unmounted")
	}
	if ejectedRecently("e2", true) {
		t.Error("ejected 11 minutes ago: mounted again")
	}
	if ejectedRecently("e3", false) || ejectedRecently("e3", true) {
		t.Error("unplugged: forgotten, mounted when plugged back")
	}
	if ejectedRecently("other", true) {
		t.Error("never ejected")
	}
}

func TestSharesOffline(t *testing.T) {
	ejecting.Lock()
	ejecting.mounts["/srv/strata-test-usb-a"] = true
	ejecting.Unlock()
	defer func() {
		ejecting.Lock()
		delete(ejecting.mounts, "/srv/strata-test-usb-a")
		ejecting.Unlock()
	}()
	st := &store.State{
		Volumes: []*store.Volume{
			{ID: "a", MountPoint: "/srv/strata-test-usb-a", USB: true},   // being ejected
			{ID: "b", MountPoint: "/srv/strata-test-usb-b", USB: true},   // unplugged (not mounted)
			{ID: "c", MountPoint: "/srv/strata-test-data-c", USB: false}, // data volume: never hidden here
		},
		Shares: []*store.Share{
			{Name: "Backups", Path: "/srv/strata-test-usb-a/Backups"},
			{Name: "Old", Path: "/srv/strata-test-usb-b"},
			{Name: "Photos", Path: "/srv/strata-test-data-c/Photos"},
		},
	}
	off := sharesOffline(st)
	if !off["Backups"] || !off["Old"] || off["Photos"] || len(off) != 2 {
		t.Errorf("offline %v", off)
	}
}

func TestEjectAdminOnly(t *testing.T) {
	s := newTestServer(t)
	s.ejectRoutes()
	s.smartPlanRoutes()
	hash, _ := hashPassword("Alice-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", PasswordHash: hash})
		return nil
	})
	u := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("alice", "user", "192.0.2.9", time.Hour)}}
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/api/storage/eject?device=/dev/sdz", nil},
		{"POST", "/api/storage/eject", map[string]string{"device": "/dev/sdz"}},
		{"GET", "/api/storage/test-plans", nil},
		{"GET", "/api/storage/disks/smart-results", nil},
	} {
		code, body := u.do(c.method, c.path, c.body)
		if code != 403 {
			t.Errorf("%s %s as a plain user: %d %s", c.method, c.path, code, body)
		}
	}
}
