package backup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/mediasrv"
)

func fakeMediaDef(t *testing.T) (*mediasrv.Def, string) {
	t.Helper()
	root := t.TempDir()
	d := &mediasrv.Def{ID: "jellyfin", Name: "Jellyfin", Service: "jellyfin", User: "jellyfin",
		Data: []string{filepath.Join(root, "var/lib/jellyfin"), filepath.Join(root, "etc/jellyfin")}}
	for _, p := range d.Data {
		_ = os.MkdirAll(p, 0o755)
		_ = os.WriteFile(filepath.Join(p, "current.txt"), []byte("now"), 0o600)
	}
	return d, root
}

func writeMediaBackup(t *testing.T, d *mediasrv.Def, folders map[string]string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mediaservers", d.ID)
	m := mediaServerManifest{ID: d.ID, Name: d.Name, Service: d.Service, Folders: folders}
	for name := range folders {
		_ = os.MkdirAll(filepath.Join(dir, name), 0o700)
		_ = os.WriteFile(filepath.Join(dir, name, "restored.txt"), []byte("old"), 0o600)
	}
	b, _ := json.Marshal(m)
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600)
	return dir
}

func stubMediaRestore(t *testing.T, startErr error) *[]string {
	t.Helper()
	r, c, o := mediaServerRun, mediaServerCopy, mediaServerChown
	t.Cleanup(func() { mediaServerRun, mediaServerCopy, mediaServerChown = r, c, o })
	calls := &[]string{}
	starts := 0
	mediaServerRun = func(ctx context.Context, args ...string) error {
		*calls = append(*calls, args[0])
		if args[0] == "start" {
			starts++
			if starts == 1 {
				return startErr
			}
		}
		return nil
	}
	mediaServerCopy = func(ctx context.Context, from, to string) error {
		b, err := os.ReadFile(filepath.Join(from, "restored.txt"))
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, "restored.txt"), b, 0o600)
	}
	mediaServerChown = func(ctx context.Context, path, ref, user string) error { return nil }
	return calls
}

func TestRestoreMediaServer(t *testing.T) {
	d, _ := fakeMediaDef(t)
	folders := map[string]string{}
	for _, p := range d.Data {
		folders[MediaServerFolder(p)] = p
	}
	dir := writeMediaBackup(t, d, folders)
	calls := stubMediaRestore(t, nil)
	if err := RestoreMediaServer(context.Background(), d, dir, func(string, ...any) {}); err != nil {
		t.Fatal(err)
	}
	for _, p := range d.Data {
		if _, err := os.Stat(filepath.Join(p, "restored.txt")); err != nil {
			t.Fatalf("%s not restored", p)
		}
		if _, err := os.Stat(filepath.Join(p, "current.txt")); err == nil {
			t.Fatalf("%s kept the current files", p)
		}
		if m, _ := filepath.Glob(p + ".strataos-before-restore-*"); len(m) != 0 {
			t.Fatalf("folders set aside left: %v", m)
		}
	}
	if len(*calls) != 2 || (*calls)[0] != "stop" || (*calls)[1] != "start" {
		t.Fatalf("service calls %v", *calls)
	}
}

func TestRestoreMediaServerRollsBack(t *testing.T) {
	d, _ := fakeMediaDef(t)
	folders := map[string]string{MediaServerFolder(d.Data[0]): d.Data[0]}
	dir := writeMediaBackup(t, d, folders)
	stubMediaRestore(t, errors.New("failed to start"))
	if err := RestoreMediaServer(context.Background(), d, dir, func(string, ...any) {}); err == nil {
		t.Fatal("a server that does not start was accepted")
	}
	if _, err := os.Stat(filepath.Join(d.Data[0], "current.txt")); err != nil {
		t.Fatal("the previous folder was not put back")
	}
	if _, err := os.Stat(filepath.Join(d.Data[0], "restored.txt")); err == nil {
		t.Fatal("the restored files stayed")
	}
}

func TestReadMediaServerBackupRefuses(t *testing.T) {
	d, _ := fakeMediaDef(t)
	// A manifest pointing outside the server's folders.
	dir := writeMediaBackup(t, d, map[string]string{"etc": "/etc"})
	if _, err := ReadMediaServerBackup(dir, d); err == nil {
		t.Fatal("foreign target accepted")
	}
	// A name that does not match its target.
	dir = writeMediaBackup(t, d, map[string]string{"x": d.Data[0]})
	if _, err := ReadMediaServerBackup(dir, d); err == nil {
		t.Fatal("mismatched name accepted")
	}
	// The backup of another server.
	plex := &mediasrv.Def{ID: "plex", Name: "Plex", Data: d.Data}
	dir = writeMediaBackup(t, d, map[string]string{MediaServerFolder(d.Data[0]): d.Data[0]})
	if _, err := ReadMediaServerBackup(dir, plex); err == nil {
		t.Fatal("other server's backup accepted")
	}
	if got := MediaServerStaged([]string{"/srv/strata/main/Photos", "/srv/strata/main/.strata-vmbackup/t1/mediaservers"}, "t1"); got != "/srv/strata/main/.strata-vmbackup/t1/mediaservers" {
		t.Fatalf("staged %q", got)
	}
	if MediaServerStaged([]string{"/srv/strata/main/.strata-vmbackup/t2/mediaservers"}, "t1") != "" {
		t.Fatal("other task's folder")
	}
}
