package api

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/store"
)

// A directory admin removed from the admin group stays downgraded on every
// request: the stored role must not resurrect admin on alternate requests.
func TestDirectoryRoleDowngradeDoesNotOscillate(t *testing.T) {
	now := time.Now()
	dir := store.Directory{Type: "ldap", AdminGroup: "admins", JoinedAt: now.Add(-time.Hour)}
	u := &store.User{Username: "alice", Role: "admin", Source: "ldap"}
	ss := &session{User: "alice", Role: "admin"}
	for i := 0; i < 5; i++ {
		refreshSessionRole(ss, u, dir, now.Add(time.Duration(i)*10*time.Second), func() bool { return false })
		if ss.Role != "user" {
			t.Fatalf("request %d: role %q, want user", i, ss.Role)
		}
	}
	// Still in the group: admin is kept, and a local role change still syncs.
	refreshSessionRole(ss, u, dir, now.Add(2*time.Minute), func() bool { return true })
	if ss.Role != "admin" {
		t.Fatalf("directory admin lost: %q", ss.Role)
	}
	local := &store.User{Username: "bob", Role: "user"}
	ss2 := &session{User: "bob", Role: "admin"}
	refreshSessionRole(ss2, local, store.Directory{}, now, func() bool { return true })
	if ss2.Role != "user" {
		t.Fatalf("local downgrade not synced: %q", ss2.Role)
	}
}

// dropOtherUser cuts SSO app sessions even when no other web session exists.
func TestDropOtherUserAlwaysDropsSSO(t *testing.T) {
	s := &sessions{m: map[string]*session{"k1": {User: "alice", Expires: time.Now().Add(time.Hour)}}}
	dropped := ""
	s.onDrop = func(user string) { dropped = user }
	if n := s.dropOtherUser("alice", "k1"); n != 0 {
		t.Fatalf("dropped %d web sessions, want 0", n)
	}
	if dropped != "alice" {
		t.Fatal("SSO sessions not dropped")
	}
}

func TestSecretGETCoversAutoBackupFiles(t *testing.T) {
	for _, p := range []string{"/api/vpn/peers/x/config", "/api/vpn/my/devices/x/config", "/api/config/auto/files/backup.json"} {
		if !secretGET(p) {
			t.Errorf("%s should require the write scope", p)
		}
	}
	for _, p := range []string{"/api/users", "/api/backups/ssh-key", "/api/downloads"} {
		if secretGET(p) {
			t.Errorf("%s should stay readable", p)
		}
	}
}

// Upload authorization judges the physical destination: a symlink inside a
// share pointing elsewhere resolves through its longest existing ancestor,
// including a not-yet-existing leaf under it.
func TestResolveAncestor(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if got, want := resolveAncestor(filepath.Join(link, "sub", "f.txt")), filepath.Join(real, "sub", "f.txt"); got != want {
		t.Errorf("resolveAncestor = %q, want %q", got, want)
	}
	if got, want := resolveAncestor(filepath.Join(real, "f.txt")), filepath.Join(real, "f.txt"); got != want {
		t.Errorf("resolveAncestor plain = %q, want %q", got, want)
	}
}

func TestDeviceGrantDenied(t *testing.T) {
	if !deviceGrantDenied(false, false, nil, false, false, []string{"docker"}) {
		t.Error("groups:[docker] at creation not denied")
	}
	if deviceGrantDenied(true, true, []string{"docker"}, true, true, []string{"docker"}) {
		t.Error("keeping an existing grant denied")
	}
	if deviceGrantDenied(false, false, nil, false, false, []string{"famille", "users"}) {
		t.Error("plain groups denied")
	}
}
