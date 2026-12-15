package api

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// Recursive operations on a parent folder respect the nested rights:
// ZIP/download/copy/properties skip a closed sub-share and another
// account's recycle bin, and delete/trash/rename/move of the parent are
// refused whole instead of destroying what locateFor refuses directly.
func TestNestedShareRecursiveOps(t *testing.T) {
	s := newTestServer(t)
	vol, err := os.MkdirTemp("/srv/strata", "nested-rec-*")
	if err != nil {
		t.Skip("cannot create a volume folder in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(vol) })
	docs := filepath.Join(vol, "Docs")
	private := filepath.Join(docs, "Private")
	readonly := filepath.Join(docs, "ReadOnly")
	plain := filepath.Join(docs, "Plain")
	sub := filepath.Join(docs, "Sub")
	subPrivate := filepath.Join(sub, "Closed")
	for _, d := range []string{private, readonly, plain, subPrivate,
		filepath.Join(docs, ".recycle", "alice"), filepath.Join(docs, ".recycle", "bob")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for f, body := range map[string]string{
		filepath.Join(docs, "open.txt"):                      "open",
		filepath.Join(private, "secret.txt"):                 "secret",
		filepath.Join(readonly, "ro.txt"):                    "ro",
		filepath.Join(plain, "p.txt"):                        "plain",
		filepath.Join(sub, "keep.txt"):                       "keep",
		filepath.Join(subPrivate, "hidden.txt"):              "hidden",
		filepath.Join(docs, ".recycle", "alice", "mine.txt"): "mine",
		filepath.Join(docs, ".recycle", "bob", "his.txt"):    "his",
	} {
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Docs", Path: docs, Permissions: map[string]string{"alice": "rw"}, RecycleBin: true},
			&store.Share{Name: "Private", Path: private, Permissions: map[string]string{"alice": "none"}},
			&store.Share{Name: "ReadOnly", Path: readonly, Permissions: map[string]string{"alice": "ro"}},
			&store.Share{Name: "Closed", Path: subPrivate, Permissions: map[string]string{"alice": "none"}},
		)
		return nil
	})
	allow := s.aclAllowFor("alice", false)
	write := s.aclWriteFor("alice", false)
	for p, want := range map[string]bool{
		filepath.Join(docs, "open.txt"):                      true,
		filepath.Join(private, "secret.txt"):                 false,
		filepath.Join(readonly, "ro.txt"):                    false, // readable, not writable
		filepath.Join(docs, ".recycle", "alice", "mine.txt"): true,
		filepath.Join(docs, ".recycle", "bob", "his.txt"):    false,
	} {
		if got := write(p); got != want {
			t.Errorf("aclWriteFor(%s) = %v, want %v", p, got, want)
		}
	}

	docsT, err := s.locateFor("alice", false, docs)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := docsT.open()
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()

	// zipTree: closed and foreign-bin content stays out, readable nested
	// (ro) and the own bin stay in.
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	skipped, err := zipTree(context.Background(), rt, docsT, allow, zw)
	if err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if skipped == 0 {
		t.Error("zipTree skipped nothing")
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	joined := strings.Join(names, "\n")
	for _, want := range []string{"open.txt", "ReadOnly/ro.txt", ".recycle/alice/mine.txt", "Plain/p.txt"} {
		if !strings.Contains(joined, want) {
			t.Errorf("zip missing %s:\n%s", want, joined)
		}
	}
	for _, bad := range []string{"Private", "secret", ".recycle/bob", "his.txt", "Closed", "hidden"} {
		if strings.Contains(joined, bad) {
			t.Errorf("zip leaks %s:\n%s", bad, joined)
		}
	}

	// copyTree: same filtering.
	dst := filepath.Join(vol, "Copy")
	if err := os.MkdirAll(dst, 0o755); err != nil {
		t.Fatal(err)
	}
	drt, err := os.OpenRoot(vol)
	if err != nil {
		t.Fatal(err)
	}
	defer drt.Close()
	skipped, err = copyTree(context.Background(), rt, drt, docsT.rel, "Copy/Docs", docs, allow, func(string) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if skipped == 0 {
		t.Error("copyTree skipped nothing")
	}
	for _, f := range []string{"Copy/Docs/open.txt", "Copy/Docs/ReadOnly/ro.txt", "Copy/Docs/.recycle/alice/mine.txt"} {
		if _, err := os.Stat(filepath.Join(vol, f)); err != nil {
			t.Errorf("copy missing %s", f)
		}
	}
	for _, f := range []string{"Copy/Docs/Private", "Copy/Docs/.recycle/bob", "Copy/Docs/Sub/Closed"} {
		if _, err := os.Lstat(filepath.Join(vol, f)); err == nil {
			t.Errorf("copy leaks %s", f)
		}
	}

	// Properties count only what alice may read.
	files, _, total, _ := walkProps(rt, docsT.rel, docs, allow)
	// open, ro, plain, keep, mine = 5 files; secret/hidden/his excluded.
	if files != 5 {
		t.Errorf("walkProps files = %d, want 5 (total %d)", files, total)
	}

	// Removable tree: the parent is refused, a plain folder is fine,
	// an administrator is unchanged.
	if err := s.checkRemovableTree("alice", false, docsT); err == nil {
		t.Error("checkRemovableTree accepted Docs with a closed sub-share and bob's bin")
	}
	plainT, err := s.locateFor("alice", false, plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.checkRemovableTree("alice", false, plainT); err != nil {
		t.Errorf("checkRemovableTree refused a plain folder: %v", err)
	}
	if err := s.checkRemovableTree("alice", true, docsT); err != nil {
		t.Errorf("checkRemovableTree refused an administrator: %v", err)
	}

	// Routes: delete/trash/rename/move of the parent are refused and the
	// closed content survives; the folder ZIP download is filtered.
	s.fileRoutes()
	s.fileMoreRoutes()
	alice := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("alice", "user", "192.0.2.9", time.Hour)}}
	if code, _ := alice.do("POST", "/api/files/delete", map[string]any{"paths": []string{docs}}); code != http.StatusForbidden {
		t.Errorf("delete parent: %d, want 403", code)
	}
	if code, _ := alice.do("POST", "/api/files/trash", map[string]any{"paths": []string{sub}}); code != http.StatusForbidden {
		t.Errorf("trash parent of closed: %d, want 403", code)
	}
	if code, _ := alice.do("POST", "/api/files/rename", map[string]any{"from": sub, "to": filepath.Join(docs, "Sub2")}); code != http.StatusForbidden {
		t.Errorf("rename parent of closed: %d, want 403", code)
	}
	if code, _ := alice.do("POST", "/api/files/copy", map[string]any{"paths": []string{sub}, "to": plain, "move": true}); code != http.StatusForbidden {
		t.Errorf("move parent of closed: %d, want 403", code)
	}
	for _, f := range []string{filepath.Join(private, "secret.txt"), filepath.Join(subPrivate, "hidden.txt"), filepath.Join(docs, ".recycle", "bob", "his.txt")} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("closed content destroyed: %s", f)
		}
	}
	w := alice.req("GET", "/api/files/download?path="+docs, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("download zip: %d %s", w.Code, w.Body.String())
	}
	zr, err = zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names = names[:0]
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	joined = strings.Join(names, "\n")
	if strings.Contains(joined, "secret") || strings.Contains(joined, "his.txt") || !strings.Contains(joined, "open.txt") {
		t.Errorf("download zip leaks or misses:\n%s", joined)
	}

	// WebDAV: same refusal on delete and rename of the parent.
	dav := &davFS{s: s, user: "alice"}
	if err := dav.RemoveAll(context.Background(), "Docs/Sub"); err == nil {
		t.Error("DAV delete of a parent of a closed share accepted")
	}
	if err := dav.Rename(context.Background(), "Docs/Sub", "Docs/Sub2"); err == nil {
		t.Error("DAV rename of a parent of a closed share accepted")
	}
	if _, err := os.Stat(filepath.Join(subPrivate, "hidden.txt")); err != nil {
		t.Error("DAV destroyed the closed content")
	}
}
