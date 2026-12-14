package api

import (
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/store"
)

// A nested share keeps its own rights: the most specific share containing a
// path decides alone, in locateFor and in the index predicate aclAllowFor.
// "none" or no grant there refuses, with no fallback to the parent share,
// and a symlink inside the parent must not reach around it.
func TestNestedShareRights(t *testing.T) {
	s := newTestServer(t)
	vol, err := os.MkdirTemp("/srv/strata", "nested-test-*")
	if err != nil {
		t.Skip("cannot create a volume folder in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(vol) })
	docs := filepath.Join(vol, "Docs")
	private := filepath.Join(docs, "Private")
	readonly := filepath.Join(docs, "ReadOnly")
	guest := filepath.Join(docs, "Guest")
	other := filepath.Join(vol, "Other")
	for _, d := range []string{private, readonly, guest, other,
		filepath.Join(docs, ".recycle", "alice"), filepath.Join(docs, ".recycle", "bob")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{
		filepath.Join(docs, "open.txt"), filepath.Join(private, "secret.txt"),
		filepath.Join(readonly, "ro.txt"), filepath.Join(guest, "g.txt"),
		filepath.Join(other, "o.txt"),
		filepath.Join(docs, ".recycle", "alice", "mine.txt"),
		filepath.Join(docs, ".recycle", "bob", "his.txt"),
	} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Symlinks planted in the wide share, pointing at the closed places.
	for link, to := range map[string]string{
		filepath.Join(docs, "link-private"): private,
		filepath.Join(docs, "link-file"):    filepath.Join(private, "secret.txt"),
		filepath.Join(docs, "link-ro"):      readonly,
		filepath.Join(docs, "link-other"):   other,
		filepath.Join(docs, "link-out"):     "/etc",
	} {
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares,
			&store.Share{Name: "Docs", Path: docs, Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "Private", Path: private, Permissions: map[string]string{"alice": "none"}},
			&store.Share{Name: "ReadOnly", Path: readonly, Permissions: map[string]string{"alice": "ro"}},
			&store.Share{Name: "Guest", Path: guest, Guest: true, Permissions: map[string]string{}},
			&store.Share{Name: "Other", Path: other, Permissions: map[string]string{"alice": "ro"}},
		)
		return nil
	})

	locate := func(p string) (target, error) { return s.locateFor("alice", false, p) }
	// Parent share: read/write as before.
	if tg, err := locate(filepath.Join(docs, "open.txt")); err != nil || !tg.acc.read || !tg.acc.write {
		t.Errorf("parent file: %+v, %v", tg.acc, err)
	}
	// Nested "none": refused, root and content, no parent fallback.
	for _, p := range []string{private, filepath.Join(private, "secret.txt")} {
		if _, err := locate(p); err == nil {
			t.Errorf("nested none share reachable: %s", p)
		}
	}
	// Nested "ro": read, not write (the parent's rw does not widen it).
	if tg, err := locate(filepath.Join(readonly, "ro.txt")); err != nil || !tg.acc.read || tg.acc.write {
		t.Errorf("nested ro file: %+v, %v", tg.acc, err)
	}
	// The nested share's own guest access applies; a direct "none" on a
	// guest share still refuses (checked in TestSharePermNoneWins).
	if tg, err := locate(filepath.Join(guest, "g.txt")); err != nil || !tg.acc.write {
		t.Errorf("nested guest file: %+v, %v", tg.acc, err)
	}
	// Recycle bins: mine yes, bob's no.
	if _, err := locate(filepath.Join(docs, ".recycle", "alice", "mine.txt")); err != nil {
		t.Errorf("own recycle bin refused: %v", err)
	}
	if _, err := locate(filepath.Join(docs, ".recycle", "bob", "his.txt")); err == nil {
		t.Error("another account's recycle bin reachable")
	}
	// Symlinks: into the closed share (folder or file) refused, into a
	// read-only share narrowed to read, out of the storage refused when
	// traversed (the link itself stays locatable: os.Root will not follow
	// it, and it may be deleted).
	if _, err := locate(filepath.Join(docs, "link-private", "secret.txt")); err == nil {
		t.Error("symlink into nested none share reachable")
	}
	if _, err := locate(filepath.Join(docs, "link-file")); err == nil {
		t.Error("symlink to a file of the nested none share reachable")
	}
	if tg, err := locate(filepath.Join(docs, "link-ro", "ro.txt")); err != nil || tg.acc.write {
		t.Errorf("symlink into nested ro share: %+v, %v", tg.acc, err)
	}
	if tg, err := locate(filepath.Join(docs, "link-other", "o.txt")); err != nil || tg.acc.write {
		t.Errorf("symlink into another ro share: %+v, %v", tg.acc, err)
	}
	if _, err := locate(filepath.Join(docs, "link-out", "passwd")); err == nil {
		t.Error("symlink out of the storage traversable")
	}
	if _, err := locate(filepath.Join(docs, "link-out")); err != nil {
		t.Errorf("symlink itself not locatable: %v", err)
	}
	// Above the shares: ancestor listing still works; admin is unchanged.
	if tg, err := locate(vol); err != nil || !tg.acc.ancestor {
		t.Errorf("volume ancestor: %+v, %v", tg.acc, err)
	}
	if _, err := s.locateFor("alice", true, filepath.Join(private, "secret.txt")); err != nil {
		t.Errorf("admin refused in nested share: %v", err)
	}
	// A stranger with no grant anywhere gets nothing, guest share aside.
	if _, err := s.locateFor("mallory", false, filepath.Join(docs, "open.txt")); err == nil {
		t.Error("parent share reachable without any grant")
	}
	if _, err := s.locateFor("mallory", false, filepath.Join(guest, "g.txt")); err != nil {
		t.Errorf("guest share refused to a stranger: %v", err)
	}

	// The index predicate follows the same rule, recycle included.
	allow := s.aclAllowFor("alice", false)
	for p, want := range map[string]bool{
		filepath.Join(docs, "open.txt"):                      true,
		filepath.Join(private, "secret.txt"):                 false,
		filepath.Join(readonly, "ro.txt"):                    true,
		filepath.Join(docs, ".recycle", "alice", "mine.txt"): true,
		filepath.Join(docs, ".recycle", "bob", "his.txt"):    false,
		filepath.Join(vol, "unshared.txt"):                   false,
	} {
		if got := allow(p); got != want {
			t.Errorf("aclAllow(%s) = %v, want %v", p, got, want)
		}
	}
}

// An explicit "none" wins over group grants and guest access, like the
// "invalid users" list of the SMB share.
func TestSharePermNoneWins(t *testing.T) {
	groups := []string{"family", "staff"}
	for _, tc := range []struct {
		name string
		sh   *store.Share
		want string
	}{
		{"direct none over guest", &store.Share{Guest: true, Permissions: map[string]string{"alice": "none"}}, "none"},
		{"group none over guest", &store.Share{Guest: true, Permissions: map[string]string{"@family": "none"}}, "none"},
		{"group none over other group rw", &store.Share{Permissions: map[string]string{"@family": "none", "@staff": "rw"}}, "none"},
		{"group ro", &store.Share{Permissions: map[string]string{"@family": "ro"}}, "ro"},
		{"group rw over group ro", &store.Share{Permissions: map[string]string{"@family": "ro", "@staff": "rw"}}, "rw"},
		{"direct ro over group rw", &store.Share{Permissions: map[string]string{"alice": "ro", "@staff": "rw"}}, "ro"},
		{"guest", &store.Share{Guest: true, Permissions: map[string]string{}}, "rw"},
		{"absent", &store.Share{Permissions: map[string]string{}}, ""},
	} {
		if got := sharePerm(tc.sh, "alice", groups); got != tc.want {
			t.Errorf("%s: sharePerm = %q, want %q", tc.name, got, tc.want)
		}
	}
}
