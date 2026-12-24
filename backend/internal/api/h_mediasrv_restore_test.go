package api

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/backup"
	"strataos/internal/mediasrv"
	"strataos/internal/store"
)

func TestMediaBackupsListed(t *testing.T) {
	s := newTestServer(t)
	d := mediasrv.Find("jellyfin")
	dest := t.TempDir()
	dir := backup.MediaServerBackupDir(dest, "jellyfin")
	folders := map[string]string{}
	for _, p := range d.Data {
		folders[backup.MediaServerFolder(p)] = p
		_ = os.MkdirAll(filepath.Join(dir, backup.MediaServerFolder(p)), 0o700)
	}
	b, _ := json.Marshal(map[string]any{"id": "jellyfin", "name": "Jellyfin", "folders": folders, "date": time.Date(2026, 12, 1, 3, 0, 0, 0, time.UTC)})
	_ = os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600)
	old := mediaSnapshots
	t.Cleanup(func() { mediaSnapshots = old })
	mediaSnapshots = func(ctx context.Context, tk store.BackupTask) ([]backup.ResticSnapshot, error) {
		return []backup.ResticSnapshot{
			{ID: "s2", Time: time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC), Paths: []string{"/srv/strata/main/.strata-vmbackup/r/mediaservers"}},
			{ID: "s1", Time: time.Date(2026, 12, 10, 3, 0, 0, 0, time.UTC), Paths: []string{"/srv/strata/main/.strata-vmbackup/r/mediaservers"}},
		}, nil
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Backups = append(st.Backups,
			&store.BackupTask{ID: "f", Name: "USB copy", Kind: "rsync", DestType: "local", DestPath: dest, MediaServers: []string{"jellyfin"}},
			&store.BackupTask{ID: "r", Name: "Cloud", Kind: "restic", DestType: "s3", MediaServers: []string{"jellyfin"}},
			&store.BackupTask{ID: "x", Name: "Other", Kind: "restic", DestType: "s3"},
		)
		return nil
	})
	got := s.mediaBackups(context.Background(), d)
	if len(got) != 2 || got[0].Kind != "versioned" || got[0].Point != "s2" || got[0].Path != "/srv/strata/main/.strata-vmbackup/r/mediaservers/jellyfin" ||
		got[1].Kind != "folder" || got[1].Path != dir {
		t.Fatalf("backups %+v", got)
	}
}
