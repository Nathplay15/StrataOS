package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/backup"
	"strataos/internal/protect"
	"strataos/internal/store"
	"strataos/internal/sysdisk"
)

// fakeRepo is a restic repository of one version holding system backups.
type fakeRepo map[string][]byte // original path → content

func signedSysBackup(archive []byte, host string, created time.Time) (manifest, sig []byte) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sum := sha256.Sum256(archive)
	m := sysdisk.Manifest{Format: 1, Hostname: host, Created: created, Arch: "amd64", Archive: "system.tar.zst", Size: int64(len(archive)),
		SHA256: hex.EncodeToString(sum[:]), SigningKey: base64.StdEncoding.EncodeToString(pub), KeyFingerprint: sysdisk.KeyFingerprint(pub)}
	b, _ := json.MarshalIndent(m, "", "  ")
	b = append(b, '\n')
	return b, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, b)) + "\n")
}

func useFakeRepo(t *testing.T, repo fakeRepo) {
	t.Helper()
	os1, ol, od := offsiteSnapshots, offsiteList, offsiteDump
	t.Cleanup(func() { offsiteSnapshots, offsiteList, offsiteDump = os1, ol, od })
	offsiteSnapshots = func(ctx context.Context, tk store.BackupTask) ([]backup.ResticSnapshot, error) {
		return []backup.ResticSnapshot{
			{ID: "old", Time: time.Now().Add(-48 * time.Hour), Paths: []string{"/srv/strata/main/Backups/strataos-system-backup"}},
			{ID: "new", Time: time.Now(), Paths: []string{"/srv/strata/main/Photos", "/srv/strata/main/Backups/strataos-system-backup"}},
		}, nil
	}
	offsiteList = func(ctx context.Context, tk store.BackupTask, snap, dir string, rec bool) ([]protect.Entry, bool, error) {
		if snap != "new" {
			return nil, false, errors.New("old version read")
		}
		seen := map[string]bool{}
		var out []protect.Entry
		for p := range repo {
			if filepath.Dir(filepath.Dir(p)) == dir {
				n := filepath.Base(filepath.Dir(p))
				if !seen[n] {
					seen[n] = true
					out = append(out, protect.Entry{Path: filepath.Dir(p), Name: n, Dir: true})
				}
			}
		}
		return out, false, nil
	}
	offsiteDump = func(ctx context.Context, tk store.BackupTask, snap, p string, zip bool, w io.Writer) error {
		b, ok := repo[p]
		if !ok {
			return errors.New("no such file")
		}
		_, err := w.Write(b)
		return err
	}
}

func TestOffsiteSystemBackups(t *testing.T) {
	root := "/srv/strata/main/Backups/strataos-system-backup"
	archive := bytes.Repeat([]byte("sys"), 5000)
	m1, s1 := signedSysBackup(archive, "nas", time.Date(2026, 12, 20, 4, 30, 0, 0, time.UTC))
	m2, _ := signedSysBackup(archive, "nas", time.Date(2026, 12, 13, 4, 30, 0, 0, time.UTC))
	repo := fakeRepo{
		root + "/nas-2026-12-20_04-30-00/manifest.json":  m1,
		root + "/nas-2026-12-20_04-30-00/manifest.sig":   s1,
		root + "/nas-2026-12-20_04-30-00/system.tar.zst": archive,
		root + "/nas-2026-12-13_04-30-00/manifest.json":  m2, // unsigned: not offered
		root + "/nas-2026-12-13_04-30-00/system.tar.zst": archive,
	}
	useFakeRepo(t, repo)
	task := store.BackupTask{ID: "a", Name: "Cloud", Kind: "restic"}
	found, err := findOffsiteSysBackups(context.Background(), task)
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].Name != "nas-2026-12-20_04-30-00" || found[0].Point != "new" || found[0].Hostname != "nas" || found[0].SHA256 == "" {
		t.Fatalf("found %+v", found)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "nas-2026-12-20_04-30-00")
	m, err := fetchSysBackup(context.Background(), task, "new", found[0].Path, dest, func(string, ...any) {}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if m.Hostname != "nas" {
		t.Fatalf("manifest %+v", m)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "system.tar.zst")); !bytes.Equal(b, archive) {
		t.Fatal("archive differs")
	}
	if fi, _ := os.Stat(filepath.Join(dest, "system.tar.zst")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("archive mode %v", fi.Mode())
	}
	// A damaged archive is refused and leaves nothing behind.
	repo[root+"/nas-2026-12-20_04-30-00/system.tar.zst"] = append(bytes.Clone(archive), 'x')
	dest2 := filepath.Join(dir, "again")
	if _, err := fetchSysBackup(context.Background(), task, "new", found[0].Path, dest2, func(string, ...any) {}, nil); err == nil {
		t.Fatal("damaged archive accepted")
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 1 {
		t.Fatalf("left behind: %v", ents)
	}
	// An unsigned one is refused.
	if _, err := fetchSysBackup(context.Background(), task, "new", root+"/nas-2026-12-13_04-30-00", dest2, func(string, ...any) {}, nil); err == nil {
		t.Fatal("unsigned backup accepted")
	}
}

func TestResticTasksForRescue(t *testing.T) {
	st := &store.State{Backups: []*store.BackupTask{
		{ID: "a", Kind: "restic", DestType: "s3"},
		{ID: "b", Kind: "rsync", DestType: "ssh"},
		{ID: "c", Kind: "restic", DestType: "s3", SourceType: "ssh"},
	}}
	got := resticTasks(st)
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("tasks %+v", got)
	}
}
