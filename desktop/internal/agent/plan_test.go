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

func TestApplyPlan(t *testing.T) {
	home := t.TempDir()
	for _, n := range []string{"Documents", "Desktop", "Pictures", "Projects"} {
		_ = os.MkdirAll(filepath.Join(home, n), 0o755)
	}
	known := func(k string) string {
		switch k {
		case "documents":
			return filepath.Join(home, "Documents")
		case "desktop":
			return filepath.Join(home, "Desktop")
		case "pictures":
			return filepath.Join(home, "Pictures")
		case "music":
			return filepath.Join(home, "Music") // missing here
		case "~/Projects":
			return filepath.Join(home, "Projects")
		}
		return ""
	}
	ok := func(string) error { return nil }
	p := &backup.Policy{ID: "p1", Rev: "r1", Name: "Office", Folders: []string{"documents", "desktop", "music"}, EveryMin: 1440}

	// A computer without a backup: the plan's folders, turned on, the dest given.
	var b backup.Config
	forget, changed := applyPlan(&b, p, "/srv/a/Backups/PC", known, ok)
	if !changed || len(forget) != 0 || !b.Enabled || b.Dest != "/srv/a/Backups/PC" || len(b.Folders) != 2 || !b.Folders[0].Policy || b.Policy.ID != "p1" {
		t.Fatalf("new plan: %+v", b)
	}
	// The user turns it off and removes Desktop: kept while the plan is the same.
	b.Enabled = false
	b.Folders = b.Folders[:1]
	if _, changed := applyPlan(&b, p, "", known, ok); changed || b.Enabled || len(b.Folders) != 1 {
		t.Fatalf("same plan again: %+v", b)
	}
	// The plan changes: Pictures replaces Desktop, Documents stays, the
	// user's own folder stays, the backup is on again.
	own := backup.Folder{ID: "own", Local: filepath.Join(home, "Projects"), Name: "Projects"}
	b.Folders = append(b.Folders, own)
	p2 := *p
	p2.Rev, p2.Folders = "r2", []string{"pictures"}
	forget, _ = applyPlan(&b, &p2, "", known, ok)
	if len(forget) != 1 || !b.Enabled || len(b.Folders) != 2 || b.Folders[0].ID != "own" || filepath.Base(b.Folders[1].Local) != "Pictures" {
		t.Fatalf("changed plan: %v %+v", forget, b.Folders)
	}
	// A locked plan puts its folders back at every report.
	p3 := p2
	p3.Locked = true
	_, _ = applyPlan(&b, &p3, "", known, ok)
	b.Folders = b.Folders[:1]
	if _, changed := applyPlan(&b, &p3, "", known, ok); !changed || len(b.Folders) != 2 {
		t.Fatalf("locked: %+v", b.Folders)
	}
	// A folder of the plan inside one backed up already is not added twice.
	var c backup.Config
	c.Folders = []backup.Folder{{ID: "h", Local: home, Name: "home"}}
	_, _ = applyPlan(&c, p, "", known, ok)
	if len(c.Folders) != 1 {
		t.Fatalf("nested: %+v", c.Folders)
	}
	// No plan any more: everything stays, the computer's own.
	_, _ = applyPlan(&b, nil, "", known, ok)
	if b.Policy != nil || b.Folders[1].Policy || !b.Enabled {
		t.Fatalf("plan removed: %+v", b)
	}
}

func put(t *testing.T, base, path string, body any) (int, string) {
	t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("PUT", base+path, strings.NewReader(string(b)))
	r.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// The NAS's answer brings the plan, the folder and "back up now"; a locked
// plan cannot be turned off from the computer.
func TestFollowPlanFromReport(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, base := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	docs := filepath.Join(t.TempDir(), "Documents")
	_ = os.MkdirAll(docs, 0o755)
	plan := map[string]any{"id": "p1", "rev": "r1", "name": "Office", "folders": []string{"~/" + filepath.Base(docs)}, "everyMin": 1440, "fromHour": 22, "toHour": 6, "keepVersions": 10, "locked": true}
	ans, _ := json.Marshal(map[string]any{"restores": []any{}, "plans": true, "plan": plan, "dest": "/srv/strata/main/Alice/Backups/PC", "run": true})
	nas.mu.Lock()
	nas.report = string(ans)
	nas.mu.Unlock()
	t.Setenv("HOME", filepath.Dir(docs))
	t.Setenv("USERPROFILE", filepath.Dir(docs))
	a.reportOnce(a.ctx, x)
	b := x.app.Config().Backup
	if b == nil || !b.Enabled || b.Dest != "/srv/strata/main/Alice/Backups/PC" || len(b.Folders) != 1 || b.Policy == nil || !b.Locked() {
		t.Fatalf("plan not followed: %+v", b)
	}
	br := a.backupOf(x)
	br.mu.Lock()
	manual := br.manual
	br.mu.Unlock()
	if !manual {
		t.Fatal("back up now from the NAS not asked")
	}
	// Locked: not turned off, its schedule not changed.
	if code, body := put(t, base, "/v1/accounts/main/backup", map[string]any{"enabled": false}); code != 403 || !strings.Contains(body, "Office") {
		t.Fatalf("turned off: %d %s", code, body)
	}
	if code, _ := put(t, base, "/v1/accounts/main/backup", map[string]any{"everyMin": 15}); code != 403 {
		t.Fatalf("schedule changed: %d", code)
	}
	// The computer's own exclusions are allowed.
	if code, body := put(t, base, "/v1/accounts/main/backup", map[string]any{"exclude": []string{"*.iso", " "}}); code != 200 {
		t.Fatalf("exclusions: %d %s", code, body)
	}
	v, _ := a.backupView(a.ctx, x)
	if v.Effective.EveryMin != 1440 || v.Effective.KeepVersions != 10 || len(v.Config.Exclude) != 1 || !v.Effective.Windowed() {
		t.Fatalf("view: %+v", v.Effective)
	}
	// The next report says the plan is applied.
	nas.mu.Lock()
	nas.report = `{"restores":[],"plans":true,"plan":null}`
	nas.mu.Unlock()
	a.reportOnce(a.ctx, x)
	nas.mu.Lock()
	last := nas.reports[len(nas.reports)-1]
	nas.mu.Unlock()
	var rep backupReport
	_ = json.Unmarshal([]byte(last), &rep)
	if rep.Policy != "p1" || rep.Rev != "r1" || rep.EveryMin != 1440 {
		t.Fatalf("report: %s", last)
	}
	// The plan is gone on the NAS: the backup stays, the computer's own.
	if b := x.app.Config().Backup; b.Policy != nil || !b.Enabled || len(b.Folders) != 1 {
		t.Fatalf("plan removed: %+v", b)
	}
	if code, _ := put(t, base, "/v1/accounts/main/backup", map[string]any{"everyMin": 15}); code != 200 {
		t.Fatalf("own schedule: %d", code)
	}
}

// The window of the plan: the backup waits for it, "Back up now" does not.
func TestBackupWindowWait(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, _ := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	docs := filepath.Join(t.TempDir(), "Documents")
	_ = os.MkdirAll(docs, 0o755)
	now := time.Now()
	from := (now.Hour() + 2) % 24 // closed now
	if err := a.setBackup(x, BackupSettings{Dest: ptr("/srv/strata/main/Alice/Backups/PC"), Folders: &[]string{docs}, Enabled: ptr(true), OnBattery: ptr(true), FromHour: &from, ToHour: ptr((from + 1) % 24)}); err != nil {
		t.Fatal(err)
	}
	b := a.backupOf(x)
	d := a.backupOnce(a.ctx, x, b)
	if st := b.runner.Status(); st.Waiting != "window" || st.NextRun.Hour() != from || d > time.Hour {
		t.Fatalf("window: %+v %v", st, d)
	}
	b.pokeNow()
	<-b.kick
	a.backupOnce(a.ctx, x, b)
	if st := b.runner.Status(); st.Waiting == "window" || st.LastRun.IsZero() {
		t.Fatalf("back up now: %+v", st)
	}
}

func ptr[T any](v T) *T { return &v }

func TestNASRestoreWholeComputer(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, _ := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	d1, d2 := filepath.Join(t.TempDir(), "Documents"), filepath.Join(t.TempDir(), "Pictures")
	_ = os.MkdirAll(d1, 0o755)
	_ = os.MkdirAll(d2, 0o755)
	dest := "/srv/strata/main/Alice/Backups/PC"
	if err := a.setBackup(x, BackupSettings{Dest: &dest, Folders: &[]string{d1, d2}}); err != nil {
		t.Fatal(err)
	}
	reqs, err := a.nasRestoreReqs(a.ctx, x, nasRestore{ID: "r", Path: dest, At: "2026-12-01T10:00:00Z"})
	if err != nil || len(reqs) != 2 || reqs[0].At == "" || reqs[0].IfExists != "keep" || len(reqs[0].Paths) != 0 {
		t.Fatalf("whole computer: %+v %v", reqs, err)
	}
	reqs, err = a.nasRestoreReqs(a.ctx, x, nasRestore{ID: "r", Path: dest + "/Pictures/2026"})
	if err != nil || len(reqs) != 1 || reqs[0].Paths[0] != "2026" {
		t.Fatalf("one folder: %+v %v", reqs, err)
	}
	if _, err := a.nasRestoreReqs(a.ctx, x, nasRestore{ID: "r", Path: "/srv/strata/main/Bob/x", Source: "/srv/strata/main/Alice/Backups/Old"}); err == nil {
		t.Fatal("a path outside its source")
	}
}
