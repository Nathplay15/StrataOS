package api

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"strataos/internal/acl"
	"strataos/internal/store"
)

// aclAllow is the predicate behind every index listing (photos, thumb,
// smart, TV/music, albums, search): a subfolder closed by ACL hides its
// files, the share root included.
func TestAclAllowClosedSubfolder(t *testing.T) {
	s := newTestServer(t)
	// A system account that does not own the test files, so the "other"
	// ACL entry is what applies to it.
	me, err := user.Lookup("nobody")
	if err != nil {
		t.Skip("no nobody account")
	}
	root := "/srv/strata/main"
	sub := filepath.Join(root, "private")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	open := filepath.Join(root, "open.jpg")
	closed := filepath.Join(sub, "closed.jpg")
	for _, p := range []string{open, closed} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "main", Path: root,
			Permissions: map[string]string{me.Username: "ro"}})
		return nil
	})
	acls := map[string]string{
		root:   "user::rwx\ngroup::---\nmask::rwx\nother::r-x\n",
		sub:    "user::rwx\ngroup::---\nmask::rwx\nother::---\n",
		open:   "user::rw-\ngroup::---\nmask::rwx\nother::r--\n",
		closed: "user::rw-\ngroup::---\nmask::rwx\nother::r--\n",
	}
	oldCanRead, oldGet := acl.CanRead, acl.Getfacl
	acl.CanRead = func() bool { return true }
	acl.Getfacl = func(p string) (string, error) {
		out, ok := acls[p]
		if !ok {
			return "", os.ErrNotExist
		}
		return out, nil
	}
	t.Cleanup(func() { acl.CanRead, acl.Getfacl = oldCanRead, oldGet })

	allow := s.aclAllowFor(me.Username, false)
	if !allow(open) {
		t.Error("open photo refused")
	}
	if allow(closed) {
		t.Error("photo in an ACL-closed subfolder allowed")
	}
	if allow("/srv/strata/other/x.jpg") {
		t.Error("photo outside the readable shares allowed")
	}
	// Closing the share root closes everything under it.
	acls[root] = "user::rwx\ngroup::---\nmask::rwx\nother::---\n"
	if s.aclAllowFor(me.Username, false)(open) {
		t.Error("photo allowed through a share root closed by ACL")
	}
}
