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

// getfacl/setfacl run as root on the descriptor opened at check time, never
// on the path: a folder of the path swapped for a symlink to outside the
// share after the checks (a user can create symlinks in a share) must not
// redirect them. Before the fix, setfacl got t.abs and followed the swap.
func TestACLOpenNotRedirectedBySwappedFolder(t *testing.T) {
	base := t.TempDir()
	share := filepath.Join(base, "share")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{filepath.Join(share, "sub"), filepath.Join(outside, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(share, "sub", "f.txt"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(outside, "sub", "f.txt"), []byte("not mine"), 0o644)
	os.Symlink(filepath.Join(outside, "sub", "f.txt"), filepath.Join(share, "link.txt"))
	tg := target{root: share, rel: "sub/f.txt", abs: filepath.Join(share, "sub", "f.txt")}

	// A symlink at the end is refused.
	if af, err := aclOpen(target{root: share, rel: "link.txt"}); err == nil {
		af.Close()
		t.Fatal("aclOpen accepted a final symlink")
	}

	af, err := aclOpen(tg)
	if err != nil {
		t.Fatal(err)
	}
	defer af.Close()
	if me := os.Getuid(); af.uid != me {
		t.Errorf("owner %d, want %d", af.uid, me)
	}
	// The user swaps the folder for a symlink to outside the share.
	if err := os.Rename(filepath.Join(share, "sub"), filepath.Join(share, "sub.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "sub"), filepath.Join(share, "sub")); err != nil {
		t.Fatal(err)
	}
	orig, _ := os.Stat(filepath.Join(share, "sub.old", "f.txt"))
	out, _ := os.Stat(filepath.Join(outside, "sub", "f.txt"))
	if viaPath, _ := os.Stat(tg.abs); !os.SameFile(viaPath, out) {
		t.Fatal("test setup: the path should now lead outside")
	}
	got, err := os.Stat(af.path())
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(got, orig) || os.SameFile(got, out) {
		t.Fatal("the path given to getfacl/setfacl follows the swapped folder outside the share")
	}

	// With the real tools (when present and the file system has ACLs):
	// setfacl changes the checked file, not the outside one.
	if !acl.Has() || acl.Validate([]acl.Entry{{Type: "user", Name: "nobody", Perms: "r--"}}) != nil {
		return
	}
	if _, err := user.Lookup("nobody"); err != nil {
		return
	}
	entries := []acl.Entry{
		{Type: "user", Perms: "rw-"},
		{Type: "user", Name: "nobody", Perms: "r--"},
		{Type: "group", Perms: "r--"},
		{Type: "mask", Perms: "r--"},
		{Type: "other", Perms: "r--"},
	}
	if err := acl.Set(af.path(), entries); err != nil {
		t.Skipf("setfacl unavailable here: %v", err)
	}
	has := func(p string) bool {
		e, _ := acl.Get(p)
		for _, x := range e {
			if x.Name == "nobody" {
				return true
			}
		}
		return false
	}
	if !has(filepath.Join(share, "sub.old", "f.txt")) || has(filepath.Join(outside, "sub", "f.txt")) {
		t.Fatal("setfacl did not act on the checked file only")
	}
}
