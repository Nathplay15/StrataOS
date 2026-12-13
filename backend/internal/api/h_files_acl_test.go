package api

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/acl"
	"strataos/internal/store"
)

func TestACLRoutes(t *testing.T) {
	s := newTestServer(t)
	s.fileRoutes()
	addTestUsers(s)
	admin := albumClient(t, s, "admin", "admin")
	root := "/srv/strata/main"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	os.WriteFile(filepath.Join(root, "doc.txt"), []byte("hello"), 0o644)
	t.Cleanup(func() { os.RemoveAll(root) })
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "main", Path: root, Permissions: map[string]string{}})
		return nil
	})

	oldHas, oldG, oldS := acl.Has, acl.Getfacl, acl.Setfacl
	acl.Has = func() bool { return true }
	var setCalls [][]string
	acl.Getfacl = func(path string) (string, error) {
		return "# file: " + path + "\nuser::rwx\ngroup::r-x\nother::r--\n", nil
	}
	acl.Setfacl = func(path string, args ...string) (string, error) {
		setCalls = append(setCalls, append([]string{path}, args...))
		return "", nil
	}
	t.Cleanup(func() { acl.Has, acl.Getfacl, acl.Setfacl = oldHas, oldG, oldS })

	// GET: parsed entries, always an array.
	w := admin.req("GET", "/api/files/acl?path="+root+"/doc.txt", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"entries":[{"type":"user"`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	// Path outside storage: 403.
	w = admin.req("GET", "/api/files/acl?path=/etc/passwd", nil)
	if w.Code != 403 {
		t.Fatalf("outside: %d %s", w.Code, w.Body.String())
	}
	// Symlink refused.
	os.Symlink("/etc/passwd", filepath.Join(root, "link.txt"))
	w = admin.req("GET", "/api/files/acl?path="+root+"/link.txt", nil)
	if w.Code != 403 {
		t.Fatalf("symlink: %d %s", w.Code, w.Body.String())
	}
	// PUT: valid entries run setfacl -b + -m.
	body := map[string]any{"path": root + "/doc.txt", "entries": []map[string]any{
		{"type": "user", "perms": "rwx"},
		{"type": "user", "name": "root", "perms": "r-x"},
		{"type": "group", "perms": "r-x"},
		{"type": "mask", "perms": "rwx"},
		{"type": "other", "perms": "---"},
	}}
	w = admin.req("PUT", "/api/files/acl", body)
	if w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	if len(setCalls) != 2 || setCalls[0][1] != "-b" || setCalls[1][2] != "u::rwx,u:root:r-x,g::r-x,m::rwx,o::---" {
		t.Errorf("setfacl calls: %v", setCalls)
	}
	// PUT with invalid entries: 400, setfacl not run.
	setCalls = nil
	bad := map[string]any{"path": root + "/doc.txt", "entries": []map[string]any{{"type": "user", "perms": "rwx!"}}}
	w = admin.req("PUT", "/api/files/acl", bad)
	if w.Code != 400 || len(setCalls) != 0 {
		t.Fatalf("bad put: %d %s calls=%v", w.Code, w.Body.String(), setCalls)
	}
}

// Only the owner of a file (or an administrator) may change its ACL: write
// access to the share is not enough.
func TestACLOwnership(t *testing.T) {
	s := newTestServer(t)
	s.fileRoutes()
	addTestUsers(s)
	root := "/srv/strata/main"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	me, err := user.Current()
	if err != nil {
		t.Skip("no current user")
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: me.Username, Role: "user"})
		st.Shares = append(st.Shares, &store.Share{Name: "main", Path: root, Permissions: map[string]string{"bob": "rw", me.Username: "rw"}})
		return nil
	})
	// The file belongs to the account running the tests.
	os.WriteFile(filepath.Join(root, "mine.txt"), []byte("hello"), 0o644)

	oldHas, oldG, oldS := acl.Has, acl.Getfacl, acl.Setfacl
	acl.Has = func() bool { return true }
	acl.Getfacl = func(path string) (string, error) {
		return "# file: " + path + "\nuser::rw-\ngroup::r--\nother::---\n", nil
	}
	var set int
	acl.Setfacl = func(path string, args ...string) (string, error) { set++; return "", nil }
	t.Cleanup(func() { acl.Has, acl.Getfacl, acl.Setfacl = oldHas, oldG, oldS })

	entries := []map[string]any{
		{"type": "user", "perms": "rw-"},
		{"type": "group", "perms": "r--"},
		{"type": "other", "perms": "---"},
	}
	// The owner (a plain user) may change it.
	owner := albumClient(t, s, me.Username, "user")
	w := owner.req("PUT", "/api/files/acl", map[string]any{"path": root + "/mine.txt", "entries": entries})
	if w.Code != 200 || set != 2 {
		t.Fatalf("owner put: %d %s set=%d", w.Code, w.Body.String(), set)
	}
	// Another account with write access on the share may not.
	bob := albumClient(t, s, "bob", "user")
	set = 0
	w = bob.req("PUT", "/api/files/acl", map[string]any{"path": root + "/mine.txt", "entries": entries})
	if w.Code != 403 || set != 0 {
		t.Fatalf("non-owner put: %d %s set=%d", w.Code, w.Body.String(), set)
	}
	// An administrator may.
	admin := albumClient(t, s, "admin", "admin")
	w = admin.req("PUT", "/api/files/acl", map[string]any{"path": root + "/mine.txt", "entries": entries})
	if w.Code != 200 {
		t.Fatalf("admin put: %d %s", w.Code, w.Body.String())
	}
}

// A folder above a share (volume root) is not readable through the ACL
// route just because the caller has a share below it.
func TestACLAncestorRefused(t *testing.T) {
	s := newTestServer(t)
	s.fileRoutes()
	addTestUsers(s)
	root := "/srv/strata/main"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "main", Path: root, Permissions: map[string]string{"bob": "rw"}})
		return nil
	})
	oldHas := acl.Has
	acl.Has = func() bool { return true }
	t.Cleanup(func() { acl.Has = oldHas })
	bob := albumClient(t, s, "bob", "user")
	for _, p := range []string{"/srv/strata", "/srv/strata/other"} {
		w := bob.req("GET", "/api/files/acl?path="+p, nil)
		if w.Code != 403 {
			t.Errorf("GET acl %s: %d %s, want 403", p, w.Code, w.Body.String())
		}
	}
}
