package api

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestPlanFor(t *testing.T) {
	all := &store.ComputerPlan{ID: "all"}
	office := &store.ComputerPlan{ID: "office", Groups: []string{"office"}}
	bob := &store.ComputerPlan{ID: "bob", Users: []string{"bob"}}
	plans := []*store.ComputerPlan{all, office, bob}
	if p := planFor(plans, "bob", nil); p != bob {
		t.Errorf("named user: %v", p)
	}
	if p := planFor(plans, "carol", []string{"users", "office"}); p != office {
		t.Errorf("group: %v", p)
	}
	if p := planFor(plans, "dave", nil); p != all {
		t.Errorf("everyone: %v", p)
	}
	if p := planFor(plans[1:], "dave", nil); p != nil {
		t.Errorf("no plan: %v", p)
	}
	for in, want := range map[string]string{"documents": "documents", "~/Projects/": "~/Projects", `~\Work\2026`: "~/Work/2026", "~/../etc": "", "/etc": "", "~/": "", "music": "music"} {
		got, ok := cleanPlanFolder(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	p := store.ComputerPlan{Name: " Office ", Folders: []string{"documents", "documents"}, Exclude: []string{"*.iso", "", "*.iso"}}
	if err := validPlan(&p, nil); err != nil || p.EveryMin != 60 || p.KeepDays != 30 || len(p.Folders) != 1 || len(p.Exclude) != 1 || p.Rev == "" || p.ID == "" || p.Name != "Office" {
		t.Fatalf("defaults: %+v %v", p, err)
	}
	rev := p.Rev
	p.KeepVersions = 3
	_ = validPlan(&p, nil)
	if p.Rev == rev {
		t.Error("the revision must change with the plan")
	}
	for _, bad := range []store.ComputerPlan{
		{Folders: []string{"documents"}},
		{Name: "x"},
		{Name: "x", Folders: []string{"/etc"}},
		{Name: "x", Folders: []string{"documents"}, EveryMin: 5},
		{Name: "x", Folders: []string{"documents"}, FromHour: 24},
		{Name: "x", Folders: []string{"documents"}, Exclude: []string{"["}},
		{Name: "x", Folders: []string{"documents"}, Users: []string{"nobody"}},
		{Name: "x", ID: "../x", Folders: []string{"documents"}},
	} {
		if err := validPlan(&bad, map[string]bool{"alice": true}); err == nil {
			t.Errorf("accepted: %+v", bad)
		}
	}
}

func TestComputerPlansReportAndRestores(t *testing.T) {
	s, _ := mobileTestServer(t)
	root := t.TempDir()
	old, oldGroups := computerRoot, userGroups
	computerRoot, userGroups = root, func(string) []string { return nil }
	t.Cleanup(func() { computerRoot, userGroups = old, oldGroups })
	share := filepath.Join(root, "alice")
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "alice", Path: share, Permissions: map[string]string{"alice": "rw"}})
		return nil
	})
	laptop := filepath.Join(share, "Backups", "Laptop")
	oldPC := filepath.Join(share, "Backups", "Old PC")
	for _, d := range []string{filepath.Join(laptop, "Documents"), filepath.Join(oldPC, "Documents"), filepath.Join(laptop, computerHistoryDir, "Documents", "a.txt")} {
		_ = os.MkdirAll(d, 0o755)
	}
	for _, n := range []string{"20261201T100000Z a.txt", "20261202T100000Z deleted a.txt", "notastamp a.txt"} {
		_ = os.WriteFile(filepath.Join(laptop, computerHistoryDir, "Documents", "a.txt", n), []byte("x"), 0o644)
	}
	tok, dev, err := s.addDeviceKind("alice", "Laptop", "", "0.17.0", "desktop", "Windows 11", "192.0.2.20")
	if err != nil {
		t.Fatal(err)
	}
	oldTok, oldDev, _ := s.addDeviceKind("alice", "Old PC", "", "0.16.0", "desktop", "Windows 10", "192.0.2.21")
	adminTok, _, _ := s.addDeviceKind("root1", "Admin laptop", "", "0.17.0", "desktop", "Linux", "192.0.2.20")
	s.computerRoutes()
	s.computerPlanRoutes()
	call := func(bearer, method, p, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, p, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.20:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Strata", "1")
		req.Header.Set("Authorization", "Bearer "+bearer)
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		if out == nil {
			out = map[string]any{"raw": w.Body.String()}
		}
		return w.Code, out
	}
	if code, _ := call(tok, "PUT", "/api/computers/plans", `[]`); code != 403 {
		t.Errorf("a regular account saves plans: %d", code)
	}
	if code, out := call(adminTok, "PUT", "/api/computers/plans", `[{"name":"x","folders":["/etc"]}]`); code != 400 {
		t.Errorf("bad folder: %d %v", code, out)
	}
	plans := `[{"name":"Office","users":["alice"],"folders":["documents","~/Projects"],"exclude":["*.iso"],"everyMin":1440,"fromHour":22,"toHour":6,"keepDays":90,"keepVersions":5,"locked":true},{"name":"Everyone","folders":["documents"]}]`
	if code, out := call(adminTok, "PUT", "/api/computers/plans", plans); code != 200 {
		t.Fatalf("save plans: %d %v", code, out)
	}
	var saved []store.ComputerPlan
	s.store.Read(func(st *store.State) {
		for _, p := range st.Protection.ComputerPlans {
			saved = append(saved, *p)
		}
	})
	if len(saved) != 2 || saved[0].Rev == "" || saved[0].ID == "" {
		t.Fatalf("saved: %+v", saved)
	}

	// A new app without a backup: its plan and the folder to back up to.
	code, out := call(tok, "POST", "/api/sync/backup-report", `{"name":"Laptop","dest":"","folders":[],"plans":true,"restores":true,"restore":true}`)
	if code != 200 || out["plans"] != true || out["dest"] != laptop {
		t.Fatalf("first report: %d %v", code, out)
	}
	plan, _ := out["plan"].(map[string]any)
	if plan["id"] != saved[0].ID || plan["locked"] != true || plan["everyMin"] != 1440.0 || plan["rev"] != saved[0].Rev {
		t.Fatalf("plan sent: %v", plan)
	}
	_, out = call(adminTok, "GET", "/api/computers", "")
	if o := out["other"].([]any); len(o) != 3 || out["computers"] == nil || len(out["computers"].([]any)) != 0 {
		t.Errorf("a computer without its backup set up is with the others: %v", o)
	}
	// It follows it and backs up.
	rep := `{"name":"Laptop","dest":"` + laptop + `","folders":["Documents"],"enabled":true,"lastOk":"` + time.Now().UTC().Format(time.RFC3339) + `","files":3,"bytes":30,"restore":true,"plans":true,"restores":true,"policy":"` + saved[0].ID + `","rev":"` + saved[0].Rev + `","waiting":"window","failed":2,"inUse":1,"cloud":4,"everyMin":1440,"keepDays":90}`
	if code, out := call(tok, "POST", "/api/sync/backup-report", rep); code != 200 || out["dest"] != "" {
		t.Fatalf("report: %d %v", code, out)
	}
	_, out = call(adminTok, "GET", "/api/computers", "")
	c := out["computers"].([]any)[0].(map[string]any)
	if c["plan"] != "Office" || c["applied"] != true || c["waiting"] != "window" || c["inUse"] != 1.0 || c["cloud"] != 4.0 || c["failed"] != 2.0 || len(out["plans"].([]any)) != 2 {
		t.Fatalf("computer: %v", c)
	}
	id := appComputerID(dev.ID)

	// Back up now: given once at the next report.
	if code, _ := call(adminTok, "POST", "/api/computers/"+id+"/run", ""); code != 200 {
		t.Fatal("run")
	}
	if _, out = call(tok, "POST", "/api/sync/backup-report", rep); out["run"] != true {
		t.Fatalf("run not given: %v", out)
	}
	if _, out = call(tok, "POST", "/api/sync/backup-report", rep); out["run"] != false {
		t.Fatalf("run given twice: %v", out)
	}

	// The whole computer at a date, and the old computer's files to this one.
	if code, out := call(adminTok, "POST", "/api/computers/"+id+"/restore", `{"path":"","at":"2026-12-01T12:00:00Z"}`); code != 200 {
		t.Fatalf("whole computer: %d %v", code, out)
	}
	oldRep := `{"name":"Old PC","dest":"` + oldPC + `","folders":["Documents"],"enabled":true,"restore":true}`
	if code, out := call(oldTok, "POST", "/api/sync/backup-report", oldRep); code != 200 {
		t.Fatalf("old report: %d %v", code, out)
	}
	oldID := appComputerID(oldDev.ID)
	if code, out := call(adminTok, "POST", "/api/computers/"+id+"/restore", `{"path":"Documents","from":"`+oldID+`"}`); code != 200 {
		t.Fatalf("from the old computer: %d %v", code, out)
	}
	_, out = call(tok, "POST", "/api/sync/backup-report", rep)
	rs := out["restores"].([]any)
	if len(rs) != 2 {
		t.Fatalf("restores: %v", rs)
	}
	r0, r1 := rs[0].(map[string]any), rs[1].(map[string]any)
	if r0["path"] != laptop || r0["at"] != "2026-12-01T12:00:00Z" || r0["source"] != nil {
		t.Errorf("whole computer sent: %v", r0)
	}
	if r1["path"] != oldPC+"/Documents" || r1["source"] != oldPC {
		t.Errorf("old computer sent: %v", r1)
	}
	// An app of 0.16 restores one file or folder as it is now.
	if code, _ := call(adminTok, "POST", "/api/computers/"+oldID+"/restore", `{"path":""}`); code != 400 {
		t.Errorf("whole computer on an old app: %d", code)
	}
	if code, _ := call(adminTok, "POST", "/api/computers/"+oldID+"/run", ""); code != 400 {
		t.Errorf("run on an old app: %d", code)
	}
	// Another account's computer is not a source.
	bobTok, _, _ := s.addDeviceKind("root1", "Bob PC", "", "0.17.0", "desktop", "Linux", "192.0.2.22")
	bobDest := filepath.Join(root, "root1", "Backups", "Bob PC")
	_ = os.MkdirAll(bobDest, 0o755)
	_, _ = call(bobTok, "POST", "/api/sync/backup-report", `{"name":"Bob PC","dest":"`+bobDest+`","folders":[],"enabled":true,"restore":true,"plans":true,"restores":true}`)
	var bobID string
	s.store.Read(func(st *store.State) {
		for _, c := range st.Protection.Computers {
			if c.Name == "Bob PC" {
				bobID = appComputerID(c.Device)
			}
		}
	})
	if code, _ := call(adminTok, "POST", "/api/computers/"+id+"/restore", `{"path":"","from":"`+bobID+`"}`); code != 400 {
		t.Errorf("another account's backup: %d", code)
	}

	// The dates of the history, newest first.
	req := httptest.NewRequest("GET", "/api/computers/"+id+"/moments", nil)
	req.RemoteAddr = "192.0.2.20:5555"
	req.Header.Set("Authorization", "Bearer "+adminTok)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	var ms []time.Time
	_ = json.Unmarshal(w.Body.Bytes(), &ms)
	if len(ms) != 2 || ms[0].Day() != 2 || ms[1].Day() != 1 {
		t.Errorf("moments: %s", w.Body.String())
	}
}
