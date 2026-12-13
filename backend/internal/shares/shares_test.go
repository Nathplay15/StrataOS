package shares

import (
	"io/fs"
	"os"
	"path/filepath"
	"strataos/internal/store"
	"strings"
	"testing"
	"time"
)

func TestPurgeRecycle(t *testing.T) {
	share := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "precious.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-40 * 24 * time.Hour)
	mk := func(rel string, mtime time.Time) string {
		p := filepath.Join(share, ".recycle", rel)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("x"), 0o644)
		_ = os.Chtimes(p, mtime, mtime)
		return p
	}
	oldFile := mk("alice/docs/old.txt", old)
	newFile := mk("alice/new.txt", time.Now())
	// A file of a folder deleted recently: old modification time, deletion
	// time in its access time.
	inFolder := mk("alice/folder/old-content.txt", old)
	_ = os.Chtimes(inFolder, time.Now(), old)
	// A symlink planted by a user must never be followed into the outside folder.
	link := filepath.Join(share, ".recycle", "alice", "evil")
	_ = os.Symlink(outside, link)

	n, _ := PurgeRecycle(share, 30)
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Errorf("old file was not purged")
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Errorf("recent file was purged")
	}
	if _, err := os.Stat(inFolder); err != nil {
		t.Errorf("a file deleted recently with its folder was purged")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Errorf("purge followed a symlink outside the share")
	}
	if _, err := os.Stat(filepath.Join(share, ".recycle", "alice", "docs")); !os.IsNotExist(err) {
		t.Errorf("empty folder was not removed")
	}
	if n != 1 {
		t.Errorf("removed %d entries, want 1", n)
	}
}

func TestValidateNFS(t *testing.T) {
	for _, c := range [][2]string{{"", ""}, {"10.0.2.0/24", ""}, {"*", "rw,sync,no_subtree_check,root_squash"},
		{"host.lan, 192.168.1.0/24 fe80::/64 @netgroup", "ro,sec=krb5:krb5i,anonuid=1000,fsid=1"}} {
		if err := ValidateNFS(c[0], c[1]); err != nil {
			t.Errorf("%q / %q rejected: %v", c[0], c[1], err)
		}
	}
	for _, c := range [][2]string{{"-rw,no_root_squash", ""}, {"a(rw)", ""}, {"*", "rw) *(rw,no_root_squash"},
		{"*", "rw\n/ *(rw"}, {"*", "rw\r/ *(rw"}, {"*", "rw no_root_squash"}, {"*", `rw"`}, {"\"x\"", ""}} {
		if ValidateNFS(c[0], c[1]) == nil {
			t.Errorf("%q / %q accepted", c[0], c[1])
		}
	}
}

func TestSmbConfValues(t *testing.T) {
	for _, bad := range []string{"/srv/strata/v/%H", `/srv/strata/v/x\`, "/srv/strata/v/\"x", "/srv/strata/v/a\nb", "/etc"} {
		if _, err := ValidatePath(bad); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
	if p, err := ValidatePath("/srv/strata/main/Photos d'été"); err != nil || p != "/srv/strata/main/Photos d'été" {
		t.Errorf("valid path rejected: %q %v", p, err)
	}
	if got := clean("desc\\\n[global]"); got != "desc/ (global)" {
		t.Errorf("clean = %q", got)
	}
}

func TestNfsClientsOpts(t *testing.T) {
	// No client given: wildcard, read-only by default (AUTH_SYS trusts the
	// clients' UIDs).
	c, o := nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x"})
	if len(c) != 1 || c[0] != "*" || !strings.Contains(o, "ro,") || strings.Contains(o, "rw,") {
		t.Errorf("wildcard: %v %q", c, o)
	}
	// Explicit clients, no options: rw kept.
	c, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSClients: "192.168.1.0/24"})
	if c[0] != "192.168.1.0/24" || !strings.Contains(o, "rw,") {
		t.Errorf("explicit clients: %v %q", c, o)
	}
	// Explicit options are respected even on a wildcard.
	_, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSOptions: "rw,sync"})
	if !strings.Contains(o, "rw,") {
		t.Errorf("explicit opts: %q", o)
	}
	// A frozen share is read-only for everyone, wildcard or not.
	_, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", Frozen: true, NFSClients: "10.0.0.0/8"})
	if strings.Contains(o, "rw,") {
		t.Errorf("frozen: %q", o)
	}
}

// A frozen (anti-ransomware) guest share keeps a read-only POSIX "other" entry:
// no writes for the guest account through the base permissions either.
func TestPrepareFrozenGuestOtherBits(t *testing.T) {
	root := "/srv/strata/main"
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Skip("cannot create /srv/strata in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	mk := func(frozen bool) fs.FileMode {
		p := filepath.Join(root, "s")
		sh := &store.Share{Name: "s", Path: p, Guest: true, Frozen: frozen, Permissions: map[string]string{}}
		if err := os.MkdirAll(p, 0o775); err != nil {
			t.Fatal(err)
		}
		if err := Prepare(sh); err != nil {
			t.Skip("Prepare needs setfacl or system tools: " + err.Error())
		}
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		os.RemoveAll(p)
		return fi.Mode()
	}
	rw := mk(false)
	ro := mk(true)
	if rw.Perm()&0o002 == 0 {
		t.Errorf("guest rw share lost other-w: %v", rw)
	}
	if ro.Perm()&0o002 != 0 {
		t.Errorf("frozen guest share still other-writable: %v", ro)
	}
	if ro.Perm()&0o004 == 0 {
		t.Errorf("frozen guest share not other-readable: %v", ro)
	}
}

func TestNfsWildcardExplicitOptsWithoutRoRw(t *testing.T) {
	// Explicit options without ro/rw: NFS would export rw by default.
	_, o := nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSOptions: "sync,root_squash"})
	if !strings.HasPrefix(o, "ro,") {
		t.Errorf("wildcard sync,root_squash: %q, want ro forced", o)
	}
	// An explicit "*" client is a wildcard too.
	_, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSClients: "*", NFSOptions: "sync"})
	if !strings.HasPrefix(o, "ro,") {
		t.Errorf("explicit * sync: %q, want ro forced", o)
	}
	// A frozen share with explicit clients and no ro/rw must not stay rw.
	_, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSClients: "10.0.0.0/8", NFSOptions: "sync", Frozen: true})
	if !strings.HasPrefix(o, "ro,") {
		t.Errorf("frozen sync: %q, want ro forced", o)
	}
	// Explicit rw on a wildcard is the admin opting in: respected.
	_, o = nfsClientsOpts(&store.Share{Path: "/srv/strata/main/x", NFSOptions: "rw,sync"})
	if !strings.HasPrefix(o, "rw,") {
		t.Errorf("wildcard rw,sync: %q, want rw kept", o)
	}
}

func TestRemoveOtherWriteTree(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	victim := filepath.Join(outside, "precious.txt")
	if err := os.WriteFile(victim, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(victim, 0o666)
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(root, 0o777)
	_ = os.Chmod(sub, 0o777)
	f := filepath.Join(sub, "file.txt")
	if err := os.WriteFile(f, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(f, 0o666)
	// A symlink inside the share must not redirect the strip outside.
	if err := os.Symlink(outside, filepath.Join(root, "evil")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(root, "evil-file")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveOtherWrite(root); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{root, sub, f} {
		fi, err := os.Lstat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm()&0o002 != 0 {
			t.Errorf("%s still other-writable: %v", p, fi.Mode())
		}
		if fi.Mode().Perm()&0o004 == 0 {
			t.Errorf("%s lost other-read: %v", p, fi.Mode())
		}
	}
	fi, err := os.Lstat(victim)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o002 == 0 {
		t.Errorf("strip followed a symlink outside the share: %v", fi.Mode())
	}
}

func TestAclOtherPerm(t *testing.T) {
	// version=2, entries: USER_OBJ rwx, OTHER r-x.
	b := []byte{2, 0, 0, 0, 1, 0, 7, 0, 0xff, 0xff, 0xff, 0xff, 0x20, 0, 5, 0, 0xff, 0xff, 0xff, 0xff}
	perm, ok := aclOtherPerm(b)
	if !ok || perm != 5 {
		t.Errorf("aclOtherPerm = %d, %v; want 5, true", perm, ok)
	}
	if _, ok := aclOtherPerm([]byte{2, 0}); ok {
		t.Errorf("short xattr accepted")
	}
}
