package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos-sync/internal/api"
	"strataos-sync/internal/backup"
	"strataos-sync/internal/removable"
)

func jsonText(s string) string {
	b, _ := json.Marshal(s)
	return strings.Trim(string(b), `"`)
}

func TestDefaultDestinations(t *testing.T) {
	yes, no := true, false
	shares := []api.Share{{Name: "Media", Path: "/srv/strata/main/Media", Private: &no},
		{Name: "Family", Path: "/srv/strata/main/Family", Writable: true, Private: &no},
		{Name: "Home", Path: "/srv/strata/main/Home", Writable: true, Private: &no},
		{Name: "Projects", Path: "/srv/strata/main/Projects", Writable: true, Private: &yes},
		{Name: "alice-backups", Path: "/srv/strata/main/alice-backups", Writable: true, Private: &yes},
		{Name: "Alice", Path: "/srv/strata/main/Alice", Writable: true, Private: &yes}}
	if s, _ := homeShare(shares, "alice"); s.Name != "Alice" {
		t.Fatalf("own share: %v", s)
	}
	if s, _ := homeShare(shares[:5], "alice"); s.Name != "alice-backups" {
		t.Fatalf("<user>-backups: %v", s)
	}
	if s, _ := homeShare(shares[:4], "alice"); s.Name != "Projects" {
		t.Fatalf("another private share: %v", s)
	}
	// Shares others read are never picked, whatever their name.
	if s, ok := homeShare(shares[:3], "home"); ok {
		t.Fatalf("shared folder picked: %v", s)
	}
	// An older NAS does not say which shares are private: nothing is picked.
	old := []api.Share{{Name: "Alice", Path: "/srv/strata/main/Alice", Writable: true}}
	if s, ok := homeShare(old, "alice"); ok {
		t.Fatalf("older NAS: %v", s)
	}
	if d := photoDest(shares, "alice"); d != "/srv/strata/main/Alice/Photos" {
		t.Fatal(d)
	}
	if d := photoDest(append(shares, api.Share{Name: "Photos", Path: "/srv/strata/main/Photos", Writable: true}), "alice"); d != "/srv/strata/main/Photos" {
		t.Fatal(d)
	}
}

// The backup goes by default only to a private shared folder; without one
// the destination stays empty, and an administrator can create one.
func TestBackupPrivateDestination(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	nas.shares = `[{"name":"Shared","path":"/srv/strata/main/Shared","writable":true,"private":false}]`
	a, base := newTestAgent(t, nas, nil)
	view := func() BackupView {
		t.Helper()
		var v BackupView
		resp := do(t, "GET", base+"/v1/accounts/main/backup", "", true)
		defer resp.Body.Close()
		if err := json.NewDecoder(resp.Body).Decode(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	if v := view(); v.Config.Dest != "" {
		t.Fatalf("shared folder picked: %q", v.Config.Dest)
	}
	// An older NAS (no "private"): nothing is picked either.
	nas.mu.Lock()
	nas.shares = `[{"name":"alice","path":"/srv/strata/main/alice","writable":true}]`
	nas.mu.Unlock()
	if v := view(); v.Config.Dest != "" {
		t.Fatalf("older NAS: %q", v.Config.Dest)
	}
	// Creating the private folder on an older NAS: a clear message.
	resp := do(t, "POST", base+"/v1/accounts/main/backup/private-folder", "", true)
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == 200 || !strings.Contains(string(b), jsonText(a.T("backup.oldnas"))) {
		t.Fatalf("older NAS: %d %s", resp.StatusCode, b)
	}
	// Chosen by hand there: kept, with the warning.
	dest := "/srv/strata/main/alice/Backups/PC"
	x := a.accounts["main"]
	if err := a.setBackup(x, BackupSettings{Dest: &dest}); err != nil {
		t.Fatal(err)
	}
	if v := view(); v.Config.Dest != dest || !v.Shared || v.Share != "alice" {
		t.Fatalf("chosen on an older NAS: %+v", v)
	}
	// Created by the NAS: the destination moves there, without the warning.
	nas.mu.Lock()
	nas.private = `{"name":"alice-backups","path":"/srv/strata/main/alice-backups"}`
	nas.shares = `[{"name":"alice-backups","path":"/srv/strata/main/alice-backups","writable":true,"private":true}]`
	nas.mu.Unlock()
	resp = do(t, "POST", base+"/v1/accounts/main/backup/private-folder", "", true)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("create: %d", resp.StatusCode)
	}
	v := view()
	if v.Config.Dest != "/srv/strata/main/alice-backups/Backups/"+v.Computer || v.Shared || v.Share != "alice-backups" {
		t.Fatalf("created: %+v", v)
	}
	// A private share appearing later does not move a chosen destination.
	nas.mu.Lock()
	nas.shares = `[{"name":"alice","path":"/srv/strata/main/alice","writable":true,"private":true},{"name":"alice-backups","path":"/srv/strata/main/alice-backups","writable":true,"private":true}]`
	nas.mu.Unlock()
	if v2 := view(); v2.Config.Dest != v.Config.Dest {
		t.Fatalf("destination moved: %q", v2.Config.Dest)
	}
}

func TestRestorePlan(t *testing.T) {
	f := backup.Folder{ID: "d", Local: filepath.FromSlash("/home/a/Documents"), Name: "Documents"}
	items := []backup.Item{{Rel: "a.txt", NAS: "Documents/a.txt"}, {Rel: "sub/b.txt", NAS: "Documents/sub/b.txt"}, {Rel: "sub/c/d.txt", NAS: "Documents/sub/c/d.txt"}}
	got := func(l []restoreFile) string {
		var s []string
		for _, p := range l {
			s = append(s, filepath.ToSlash(p.local))
		}
		return strings.Join(s, " ")
	}
	if g := got(restorePlan(items, f, []string{"sub"}, "")); g != "/home/a/Documents/sub/b.txt /home/a/Documents/sub/c/d.txt" {
		t.Fatal(g)
	}
	to := filepath.FromSlash("/tmp/r")
	if g := got(restorePlan(items, f, []string{"sub/c"}, to)); g != "/tmp/r/c/d.txt" {
		t.Fatal(g)
	}
	if g := got(restorePlan(items, f, []string{"a.txt", "a.txt"}, to)); g != "/tmp/r/a.txt" {
		t.Fatal(g)
	}
	if g := got(restorePlan(items, f, nil, to)); g != "/tmp/r/Documents/a.txt /tmp/r/Documents/sub/b.txt /tmp/r/Documents/sub/c/d.txt" {
		t.Fatal(g)
	}
	day := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	taken := map[string]bool{filepath.FromSlash("/x/r (restored 2026-12-09).docx"): true}
	if n := keepBothName(filepath.FromSlash("/x/r.docx"), day, func(p string) bool { return taken[p] }); filepath.ToSlash(n) != "/x/r (restored 2026-12-09, 2).docx" {
		t.Fatal(n)
	}
}

// The settings of the backup through the agent's API.
func TestBackupSettings(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, base := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	home := t.TempDir()
	docs, pics, sub := filepath.Join(home, "Documents"), filepath.Join(home, "Pictures"), filepath.Join(home, "Documents", "Work")
	for _, d := range []string{docs, pics, sub} {
		os.MkdirAll(d, 0o755)
	}
	put := func(body string) (int, string) {
		r, _ := http.NewRequest("PUT", base+"/v1/accounts/main/backup", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	js := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	if c, b := put(`{"enabled":true,"folders":[]}`); c != 400 || !strings.Contains(b, jsonText(a.T("backup.dest"))) {
		t.Fatalf("enabled without a destination: %d %s", c, b)
	}
	if c, b := put(js(map[string]any{"dest": "/srv/strata/main/Alice/Backups/PC", "folders": []string{docs, sub}})); c != 400 || !strings.Contains(b, jsonText(a.T("backup.nested", docs, sub))) && !strings.Contains(b, jsonText(a.T("backup.nested", sub, docs))) {
		t.Fatalf("nested folders: %d %s", c, b)
	}
	if c, b := put(js(map[string]any{"folders": []string{filepath.Join(home, "missing")}})); c != 400 {
		t.Fatalf("missing folder: %d %s", c, b)
	}
	if c, b := put(js(map[string]any{"enabled": true, "dest": "/srv/strata/main/Alice/Backups/PC", "folders": []string{docs, pics}, "keepDays": 0})); c != 200 {
		t.Fatalf("save: %d %s", c, b)
	}
	cfg := x.app.Config().Backup
	if cfg == nil || !cfg.Enabled || len(cfg.Folders) != 2 || cfg.Folders[0].Name != "Documents" || cfg.Folders[1].Name != "Pictures" || cfg.KeepDays != 1 {
		t.Fatalf("saved: %+v", cfg)
	}
	id := cfg.Folders[0].ID
	// Another folder named Documents: its own name on the NAS; the first keeps its ID.
	other := filepath.Join(t.TempDir(), "Documents")
	os.MkdirAll(other, 0o755)
	if c, b := put(js(map[string]any{"folders": []string{docs, other}})); c != 200 {
		t.Fatalf("save 2: %d %s", c, b)
	}
	cfg = x.app.Config().Backup
	if cfg.Folders[0].ID != id || cfg.Folders[1].Name != "Documents (2)" {
		t.Fatalf("names: %+v", cfg.Folders)
	}
	r := do(t, "GET", base+"/v1/accounts/main/backup", "", true)
	var v BackupView
	if err := json.NewDecoder(r.Body).Decode(&v); err != nil || len(v.Folders) != 2 || v.Computer == "" {
		t.Fatalf("view: %+v %v", v, err)
	}
	// Paused: the backup waits and says why.
	paused := true
	if err := a.setBackup(x, BackupSettings{Paused: &paused}); err != nil {
		t.Fatal(err)
	}
	a.backupOnce(context.Background(), x, a.backupOf(x))
	if st := a.backupOf(x).runner.Status(); st.Waiting != "paused" || st.Running {
		t.Fatalf("paused: %+v", st)
	}
	// On battery without the permission: waits.
	paused = false
	a.setBackup(x, BackupSettings{Paused: &paused})
	onBattery = func() bool { return true }
	defer func() { onBattery = func() bool { return false } }()
	a.backupOnce(context.Background(), x, a.backupOf(x))
	if st := a.backupOf(x).runner.Status(); st.Waiting != "battery" {
		t.Fatalf("battery: %+v", st)
	}
}

// photoNAS answers the uploads and the dedupe check of a NAS.
type photoNAS struct {
	*httptest.Server
	mu    sync.Mutex
	files map[string]int64 // folder/name -> size
	ups   map[string]string
	n     int
}

func newPhotoNAS(t *testing.T) *photoNAS {
	p := &photoNAS{files: map[string]int64{}, ups: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/mobile/exists", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Folder string
			Files  []struct {
				Name string
				Size int64
			}
		}
		json.NewDecoder(r.Body).Decode(&req)
		type res struct {
			Exists bool `json:"exists"`
		}
		out := []res{}
		p.mu.Lock()
		for _, f := range req.Files {
			s, ok := p.files[req.Folder+"/"+f.Name]
			out = append(out, res{ok && s == f.Size})
		}
		p.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"files": out})
	})
	mux.HandleFunc("POST /api/mobile/uploads", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Folder, Name, IfMatch string
			Size                  int64
		}
		json.NewDecoder(r.Body).Decode(&req)
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.files[req.Folder+"/"+req.Name]; ok && req.IfMatch == "" {
			w.WriteHeader(412)
			json.NewEncoder(w).Encode(map[string]any{"error": "the file exists", "conflict": true})
			return
		}
		p.n++
		id := strconv.Itoa(p.n)
		p.ups[id] = req.Folder + "/" + req.Name
		if req.Size == 0 {
			p.files[p.ups[id]] = 0
			json.NewEncoder(w).Encode(map[string]any{"id": id, "done": true})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"id": id, "offset": 0})
	})
	mux.HandleFunc("PATCH /api/mobile/uploads/{id}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.files[p.ups[r.PathValue("id")]] = int64(len(b))
		p.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"offset": len(b), "done": true, "entry": map[string]any{"size": len(b)}})
	})
	p.Server = httptest.NewTLSServer(mux)
	t.Cleanup(p.Close)
	return p
}

// Photos of a camera: by year and month, the ones on the NAS skipped, a
// different file under a taken name kept as " (2)", nothing sent twice.
func TestPhotoImport(t *testing.T) {
	nas := newPhotoNAS(t)
	c := api.New(nas.URL, "stdev_x", api.Fingerprint(nas.Certificate().Raw))
	card := t.TempDir()
	jul := time.Date(2026, 7, 14, 12, 0, 0, 0, time.Local)
	aug := time.Date(2026, 8, 2, 12, 0, 0, 0, time.Local)
	mk := func(name string, n int, mt time.Time) {
		p := filepath.Join(card, "DCIM", "100CANON", name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(strings.Repeat("x", n)), 0o644)
		os.Chtimes(p, mt, mt)
	}
	mk("IMG_1.JPG", 10, jul)
	mk("IMG_2.JPG", 20, jul)
	mk("IMG_3.JPG", 30, aug)
	dest := "/srv/strata/main/Photos"
	nas.files[dest+"/2026/07/IMG_1.JPG"] = 10 // already on the NAS
	nas.files[dest+"/2026/08/IMG_3.JPG"] = 99 // another photo with that name
	vol, ok := removable.Check(card, "EOS")
	if !ok {
		t.Fatal("card not found")
	}
	a := &Agent{}
	done := map[string]bool{}
	var progress int64
	sent, skipped, err := a.runImport(context.Background(), c, dest, removable.List(vol), done, func(n int64) { progress = n }, func(int) {})
	if err != nil || sent != 2 || skipped != 1 {
		t.Fatalf("import: %d sent, %d skipped, %v", sent, skipped, err)
	}
	if nas.files[dest+"/2026/07/IMG_2.JPG"] != 20 || nas.files[dest+"/2026/08/IMG_3 (2).JPG"] != 30 || nas.files[dest+"/2026/08/IMG_3.JPG"] != 99 {
		t.Fatalf("NAS: %v", nas.files)
	}
	if len(done) != 3 || progress != 60 {
		t.Fatalf("done %v, progress %d", done, progress)
	}

	// The device is remembered: its keys and decision survive a restart.
	root := t.TempDir()
	var v volumes
	v.load(root)
	if added := v.diff([]removable.Volume{vol}); len(added) != 1 {
		t.Fatal("plugged")
	}
	if added := v.diff([]removable.Volume{vol}); len(added) != 0 {
		t.Fatal("still plugged is not new")
	}
	v.decide(vol, "always", "main")
	v.saveKeys(vol.ID, done)
	var w volumes
	w.load(root)
	if d := w.device(vol.ID); d.Decision != "always" || d.Account != "main" || d.Name != "EOS" {
		t.Fatalf("remembered: %+v", d)
	}
	if k := w.keys(vol.ID); len(k) != 3 {
		t.Fatalf("keys: %v", k)
	}
	if d := w.device("other"); d.Decision != "ask" {
		t.Fatal("unknown device")
	}
	w.diff(nil)
	if w.diff([]removable.Volume{vol}) == nil {
		t.Fatal("plugged again")
	}
	if vs := w.views(); len(vs) != 1 || vs[0].Decision != "always" {
		t.Fatalf("views: %+v", vs)
	}
}
