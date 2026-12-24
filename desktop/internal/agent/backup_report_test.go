package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos-sync/internal/backup"
)

func TestNASRestoreTarget(t *testing.T) {
	cfg := backup.Config{Dest: "/srv/strata/main/Alice/Backups/PC", Folders: []backup.Folder{{ID: "d", Name: "Documents", Local: "/home/a/Documents"}, {ID: "p", Name: "Pictures (2)", Local: "/home/a/Pictures"}}}
	for _, c := range []struct {
		path, id, rel string
		ok            bool
	}{
		{"/srv/strata/main/Alice/Backups/PC/Documents/taxes/2026.pdf", "d", "taxes/2026.pdf", true},
		{"/srv/strata/main/Alice/Backups/PC/Pictures (2)", "p", "", true},
		{"/srv/strata/main/Alice/Backups/PC/Documents/../../PC2/x", "", "", false},
		{"/srv/strata/main/Alice/Backups/PC/StrataOS versions/Documents/a", "", "", false},
		{"/srv/strata/main/Alice/Backups/PC/Music/a.mp3", "", "", false},
		{"/srv/strata/main/Bob/x", "", "", false},
	} {
		f, rel, ok := nasRestoreTarget(cfg, c.path)
		if ok != c.ok || f.ID != c.id || rel != c.rel {
			t.Errorf("%s: %q %q %v", c.path, f.ID, rel, ok)
		}
	}
	if _, _, ok := nasRestoreTarget(backup.Config{}, "/srv/strata/x"); ok {
		t.Error("no destination")
	}
}

func TestMakeReport(t *testing.T) {
	now := time.Now()
	r := makeReport("PC", "0.16.0", "Linux", backup.Config{Enabled: true, Dest: "/srv/strata/x", Folders: []backup.Folder{{Name: "Documents"}}}, backup.Status{LastOK: now, Files: 3, Bytes: 10, Error: "e"})
	if r.Name != "PC" || r.App != "0.16.0" || !r.Enabled || r.Folders[0] != "Documents" || !r.LastOK.Equal(now) || r.Files != 3 || r.Bytes != 10 || r.Error != "e" || !r.Restore {
		t.Fatalf("%+v", r)
	}
	if r.OS != "Linux" || !r.Plans || !r.Restores || r.EveryMin != 60 || r.KeepDays != 30 {
		t.Fatalf("0.21 fields: %+v", r)
	}
	b, _ := json.Marshal(makeReport("PC", "x", "", backup.Config{}, backup.Status{}))
	if !strings.Contains(string(b), `"folders":[]`) || strings.Contains(string(b), "lastOk") {
		t.Errorf("empty report: %s", b)
	}
}

// The report reaches the NAS; a NAS without the route is asked again much later.
func TestReportOnce(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, base := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	// Reported without a backup too (the NAS may have a plan for it).
	if d := a.reportOnce(a.ctx, x); d != reportEvery || nas.lastTo("/api/sync/backup-report") == nil {
		t.Fatalf("not reported without a backup: %v", d)
	}
	docs := filepath.Join(t.TempDir(), "Documents")
	_ = os.MkdirAll(docs, 0o755)
	body, _ := json.Marshal(map[string]any{"enabled": true, "dest": "/srv/strata/main/Alice/Backups/PC", "folders": []string{docs}})
	r, _ := http.NewRequest("PUT", base+"/v1/accounts/main/backup", strings.NewReader(string(body)))
	r.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("backup settings: %d %s", resp.StatusCode, b)
	}
	if d := a.reportOnce(a.ctx, x); d != reportEvery {
		t.Fatalf("next report in %v", d)
	}
	req := nas.lastTo("/api/sync/backup-report")
	if req == nil || req.Method != "POST" {
		t.Fatal("no report sent")
	}
}
