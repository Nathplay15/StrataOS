package api

import (
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// Erasing storage (wiping a disk, deleting a volume with its data) asks for
// the admin password again, checked by the server: a signed-in session
// alone, left open or stolen, cannot erase a disk. Removing a volume from the
// list without erasing it keeps the data and needs no password.
func TestStorageEraseNeedsPassword(t *testing.T) {
	s := newTestServer(t)
	s.storageRoutes()
	hash, _ := hashPassword("Admin-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users,
			&store.User{Username: "admin", Role: "admin", PasswordHash: hash},
			&store.User{Username: "sso", Role: "admin"}) // no password: identity provider
		st.Volumes = append(st.Volumes, &store.Volume{ID: "v1", Name: "data", MountPoint: "/srv/strata-test-v1", FSType: "btrfs"})
		// A share on the volume makes the delete stop at its guard, after
		// the password check, so the test never touches a real disk.
		st.Shares = append(st.Shares, &store.Share{Name: "docs", Path: "/srv/strata-test-v1/docs"})
		return nil
	})
	client := func(user string) *jarClient {
		return &jarClient{t: t, s: s, host: testHost,
			jar: map[string]string{cookieName: s.sessions.create(user, "admin", "192.0.2.9", time.Hour)}}
	}
	admin := client("admin")

	expect := func(what string, code int, body, want string) {
		t.Helper()
		if !strings.Contains(body, want) {
			t.Errorf("%s: %d %s, want %q", what, code, body, want)
		}
	}

	// Wipe a disk: refused without the password or with a wrong one,
	// before the disk is even looked at.
	w := admin.req("POST", "/api/storage/disks/wipe", map[string]any{"device": "/dev/strata-test-none"})
	expect("wipe without password", w.Code, w.Body.String(), "incorrect password")
	w = admin.req("POST", "/api/storage/disks/wipe", map[string]any{"device": "/dev/strata-test-none", "password": "wrong"})
	expect("wipe with a wrong password", w.Code, w.Body.String(), "incorrect password")
	if w.Code != 400 {
		t.Errorf("wipe with a wrong password: status %d, want 400", w.Code)
	}

	// Delete a volume and erase it: same.
	w = admin.req("DELETE", "/api/storage/volumes/v1?wipe=1", nil)
	expect("erase volume without password", w.Code, w.Body.String(), "incorrect password")
	w = admin.req("DELETE", "/api/storage/volumes/v1?wipe=1", map[string]any{"password": "wrong"})
	expect("erase volume with a wrong password", w.Code, w.Body.String(), "incorrect password")
	// With the password, the request goes on to the usual checks.
	w = admin.req("DELETE", "/api/storage/volumes/v1?wipe=1", map[string]any{"password": "Admin-Pass-1"})
	expect("erase volume with the password", w.Code, w.Body.String(), "used by shares")
	// Removing it from the list only (data kept): no password asked.
	w = admin.req("DELETE", "/api/storage/volumes/v1", nil)
	expect("remove volume without erasing", w.Code, w.Body.String(), "used by shares")

	// The volume is still there: nothing was done by the refused requests.
	s.store.Read(func(st *store.State) {
		if st.Volume("v1") == nil {
			t.Error("the volume was removed")
		}
	})

	// An account without a password proves it by a recent sign-in.
	sso := client("sso")
	w = sso.req("DELETE", "/api/storage/volumes/v1?wipe=1", map[string]any{})
	expect("sso fresh session", w.Code, w.Body.String(), "used by shares")
	old := s.sessions.add(&session{User: "sso", Role: "admin",
		Created: time.Now().Add(-time.Hour), Expires: time.Now().Add(time.Hour), IP: "192.0.2.9"})
	stale := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: old}}
	w = stale.req("POST", "/api/storage/disks/wipe", map[string]any{"device": "/dev/strata-test-none"})
	expect("sso old session", w.Code, w.Body.String(), "sign in again")
}

// Wrong passwords are limited like every other confirmation.
func TestStorageEraseAttemptsAreLimited(t *testing.T) {
	s := newTestServer(t)
	s.storageRoutes()
	hash, _ := hashPassword("Admin-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", PasswordHash: hash})
		return nil
	})
	admin := &jarClient{t: t, s: s, host: testHost,
		jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.9", time.Hour)}}
	var last int
	for i := 0; i <= limiterMax; i++ {
		last = admin.req("POST", "/api/storage/disks/wipe", map[string]any{"device": "/dev/x", "password": "wrong"}).Code
	}
	if last != 429 {
		t.Fatalf("after %d wrong passwords: %d, want 429", limiterMax+1, last)
	}
}
