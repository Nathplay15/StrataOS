package api

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/crypt"
	"strataos/internal/store"
)

// setupCipherShare creates an encrypted share whose folder still uses the
// legacy encoding, on a temporary volume.
func setupCipherShare(t *testing.T, s *Server, vol, rel string) (old, newd string) {
	t.Helper()
	sharePath := filepath.Join(vol, rel)
	if err := os.MkdirAll(sharePath, 0o755); err != nil {
		t.Fatal(err)
	}
	old, err := crypt.LegacyCipherDir(vol, sharePath)
	if err != nil || old == "" {
		t.Fatalf("LegacyCipherDir(%q) = %q, %v", rel, old, err)
	}
	newd, err = crypt.CipherDir(vol, sharePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "gocryptfs.conf"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	err = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{
			Name: rel, Path: sharePath, Encrypted: true, CipherDir: old,
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return old, newd
}

func cipherDirOf(t *testing.T, s *Server, name string) string {
	t.Helper()
	var got string
	s.store.Read(func(st *store.State) {
		if sh := st.Share(name); sh != nil {
			got = sh.CipherDir
		}
	})
	return got
}

func TestMigrateCipherDirs(t *testing.T) {
	s := newTestServer(t)
	vol := t.TempDir()
	old, newd := setupCipherShare(t, s, vol, "a__b")
	s.migrateCipherDirsWith(func(string) string { return vol }, func(name, o, n string) error {
		return s.store.Update(func(st *store.State) error {
			st.Share(name).CipherDir = n
			return nil
		})
	})
	if _, err := os.Lstat(filepath.Join(newd, "gocryptfs.conf")); err != nil {
		t.Errorf("folder not renamed to %s: %v", newd, err)
	}
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Errorf("old folder %s still there", old)
	}
	if got := cipherDirOf(t, s, "a__b"); got != newd {
		t.Errorf("store CipherDir = %q, want %q", got, newd)
	}
}

// A real legacy collision: "a/b" and "a__b" both reference the same old
// folder. The migration must not steal it for either share.
func TestMigrateCipherDirsCollisionRefused(t *testing.T) {
	s := newTestServer(t)
	vol := t.TempDir()
	old, newd := setupCipherShare(t, s, vol, "a__b")
	// The other share of the collision, pointing at the same folder.
	otherPath := filepath.Join(vol, "a", "b")
	if err := os.MkdirAll(otherPath, 0o755); err != nil {
		t.Fatal(err)
	}
	err := s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{
			Name: "a/b", Path: otherPath, Encrypted: true, CipherDir: old,
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	updated := false
	s.migrateCipherDirsWith(func(string) string { return vol }, func(name, o, n string) error {
		updated = true
		return nil
	})
	if updated {
		t.Errorf("store updated despite the collision")
	}
	if _, err := os.Lstat(filepath.Join(old, "gocryptfs.conf")); err != nil {
		t.Errorf("shared folder was moved away: %v", err)
	}
	if _, err := os.Lstat(newd); !os.IsNotExist(err) {
		t.Errorf("folder renamed to %s despite the collision", newd)
	}
	if got := cipherDirOf(t, s, "a__b"); got != old {
		t.Errorf("store CipherDir = %q, want unchanged %q", got, old)
	}
}

// When the store update fails after the rename, the folder is rolled back
// so the share keeps pointing at its data and a later apply can retry.
func TestMigrateCipherDirsStoreFailureRollsBack(t *testing.T) {
	s := newTestServer(t)
	vol := t.TempDir()
	old, newd := setupCipherShare(t, s, vol, "a__b")
	s.migrateCipherDirsWith(func(string) string { return vol }, func(name, o, n string) error {
		return errors.New("store unavailable")
	})
	if _, err := os.Lstat(filepath.Join(old, "gocryptfs.conf")); err != nil {
		t.Errorf("folder not rolled back to %s: %v", old, err)
	}
	if _, err := os.Lstat(newd); !os.IsNotExist(err) {
		t.Errorf("folder left at %s after a failed store update", newd)
	}
	if got := cipherDirOf(t, s, "a__b"); got != old {
		t.Errorf("store CipherDir = %q, want unchanged %q", got, old)
	}
}
