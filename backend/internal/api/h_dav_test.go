package api

import (
	"context"
	"errors"
	"os"
	"os/user"
	"path/filepath"
	"testing"

	"strataos/internal/store"
)

// davTestFS builds a davFS over shares created in a temp dir.
func davTestFS(t *testing.T, user string, admin bool, shares ...*store.Share) (*davFS, string) {
	t.Helper()
	s := newTestServer(t)
	root := t.TempDir()
	for _, sh := range shares {
		sh.Path = filepath.Join(root, filepath.FromSlash(sh.Path))
		if err := os.MkdirAll(sh.Path, 0o770); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.store.Update(func(st *store.State) error {
		st.Shares = shares
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// e2eRootOf stops its search at e2eTop.
	old := e2eTop
	e2eTop = root
	t.Cleanup(func() { e2eTop = old })
	return &davFS{s: s, user: user, admin: admin}, root
}

func TestDavFrozenShareReadOnlyForAdmin(t *testing.T) {
	f, _ := davTestFS(t, "root", true,
		&store.Share{Name: "Docs", Path: "Docs", Frozen: true},
		&store.Share{Name: "Full", Path: "Full", QuotaFull: true},
		&store.Share{Name: "Open", Path: "Open"},
	)
	for name, want := range map[string]bool{"Docs": false, "Full": false, "Open": true} {
		p, err := f.resolve(name + "/a.txt")
		if err != nil || p.write != want {
			t.Errorf("%s: write=%v err=%v, want write=%v", name, p.write, err, want)
		}
	}
	if _, err := f.OpenFile(context.Background(), "Docs/a.txt", os.O_CREATE|os.O_WRONLY, 0o660); err == nil {
		t.Error("admin wrote into a frozen share over DAV")
	}
}

func TestDavLockedEncryptedShareNotServed(t *testing.T) {
	f, _ := davTestFS(t, "root", true,
		&store.Share{Name: "Vault", Path: "Vault", Encrypted: true, CipherDir: "Vault-cipher"},
	)
	if _, err := f.resolve("Vault/a.txt"); err == nil {
		t.Error("locked encrypted share resolved over DAV")
	}
	if got := f.shares(); len(got) != 0 {
		t.Errorf("locked encrypted share listed: %+v", got)
	}
}

func TestDavNestedShareKeepsItsRights(t *testing.T) {
	f, root := davTestFS(t, "alice", false,
		&store.Share{Name: "Docs", Path: "Docs", Permissions: map[string]string{"alice": "rw"}},
		&store.Share{Name: "Private", Path: "Docs/Private", Permissions: map[string]string{"alice": "ro"}},
		&store.Share{Name: "Secret", Path: "Docs/Secret", Permissions: map[string]string{}},
	)
	_ = os.WriteFile(filepath.Join(root, "Docs", "Private", "a.txt"), []byte("x"), 0o640)
	_ = os.WriteFile(filepath.Join(root, "Docs", "Secret", "b.txt"), []byte("y"), 0o640)

	p, err := f.resolve("Docs/Private/a.txt")
	if err != nil || p.write {
		t.Errorf("nested ro share via parent: write=%v err=%v, want read-only", p.write, err)
	}
	if _, err := f.OpenFile(context.Background(), "Docs/Private/a.txt", os.O_WRONLY|os.O_TRUNC, 0o660); err == nil {
		t.Error("wrote into a nested read-only share through its parent")
	}
	if _, err := f.resolve("Docs/Secret/b.txt"); err == nil {
		t.Error("nested share without permission resolved through its parent")
	}
	// The parent listing must not even name the secret folder.
	file, err := f.OpenFile(context.Background(), "Docs", os.O_RDONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	ents, err := file.Readdir(-1)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if e.Name() == "Secret" {
			t.Error("parent listing names a nested share the user may not read")
		}
	}
}

func TestDavE2EFolderReadOnly(t *testing.T) {
	f, root := davTestFS(t, "alice", false,
		&store.Share{Name: "Docs", Path: "Docs", Permissions: map[string]string{"alice": "rw"}},
	)
	enc := filepath.Join(root, "Docs", "enc")
	if err := os.MkdirAll(enc, 0o770); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(enc, e2eMarker), []byte("{}"), 0o640); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(enc, "cipher.bin"), []byte("z"), 0o640)
	_ = os.WriteFile(filepath.Join(root, "Docs", "plain.txt"), []byte("p"), 0o640)

	if _, err := f.OpenFile(context.Background(), "Docs/enc/new.txt", os.O_CREATE|os.O_WRONLY, 0o660); err == nil {
		t.Error("wrote plaintext into an end-to-end encrypted folder over DAV")
	}
	if err := f.RemoveAll(context.Background(), "Docs/enc/cipher.bin"); err == nil {
		t.Error("deleted from an end-to-end encrypted folder over DAV")
	}
	if err := f.Rename(context.Background(), "Docs/plain.txt", "Docs/enc/plain.txt"); err == nil {
		t.Error("renamed into an end-to-end encrypted folder over DAV")
	}
	if err := f.Mkdir(context.Background(), "Docs/enc/sub", 0o770); err == nil {
		t.Error("created a folder in an end-to-end encrypted folder over DAV")
	}
	// Reading stays allowed, and writing outside the folder still works.
	file, err := f.OpenFile(context.Background(), "Docs/enc/cipher.bin", os.O_RDONLY, 0)
	if err != nil {
		t.Errorf("read of e2e ciphertext refused: %v", err)
	} else {
		file.Close()
	}
	w, err := f.OpenFile(context.Background(), "Docs/new.txt", os.O_CREATE|os.O_WRONLY, 0o660)
	if err != nil {
		t.Errorf("ordinary DAV write refused: %v", err)
	} else {
		w.Close()
	}
}

// The rights of the folders inside a share narrow the share right over
// WebDAV as in Files (narrowByACL): here the account owns the folders, so
// their owner bits decide.
func TestDavFollowsFolderRightsInside(t *testing.T) {
	me, err := user.Current()
	if err != nil || me.Username == "root" {
		t.Skip("needs a plain account")
	}
	f, root := davTestFS(t, me.Username, false,
		&store.Share{Name: "Docs", Path: "Docs", Permissions: map[string]string{me.Username: "rw"}},
	)
	ro, closed := filepath.Join(root, "Docs", "ro"), filepath.Join(root, "Docs", "closed")
	for _, d := range []string{ro, closed} {
		if err := os.Mkdir(d, 0o770); err != nil {
			t.Fatal(err)
		}
	}
	_ = os.Chmod(ro, 0o555)
	_ = os.Chmod(closed, 0)
	t.Cleanup(func() { _ = os.Chmod(ro, 0o770); _ = os.Chmod(closed, 0o770) })

	if p, err := f.resolve("Docs/top.txt"); err != nil || !p.write {
		t.Errorf("share root: write=%v err=%v, want writable", p.write, err)
	}
	if p, err := f.resolve("Docs/ro/a.txt"); err != nil || p.write {
		t.Errorf("read-only folder: write=%v err=%v, want read-only", p.write, err)
	}
	if _, err := f.OpenFile(context.Background(), "Docs/ro/a.txt", os.O_CREATE|os.O_WRONLY, 0o660); err == nil {
		t.Error("wrote into a read-only folder over DAV")
	}
	if _, err := f.resolve("Docs/closed/a.txt"); !errors.Is(err, os.ErrPermission) {
		t.Errorf("closed folder: err=%v, want permission denied", err)
	}
}
