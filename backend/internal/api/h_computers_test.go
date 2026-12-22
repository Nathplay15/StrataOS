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

func TestComputersReportRestoreAndAlert(t *testing.T) {
	s, phoneTok := mobileTestServer(t)
	root := t.TempDir()
	old := computerRoot
	computerRoot = root
	t.Cleanup(func() { computerRoot = old })
	dest := filepath.Join(root, "alice", "Backups", "Laptop")
	if err := os.MkdirAll(filepath.Join(dest, "Documents", "taxes"), 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(dest, computerHistoryDir), 0o755)
	_ = os.WriteFile(filepath.Join(dest, "Documents", "taxes", "2026.pdf"), []byte("pdf"), 0o644)
	tok, dev, err := s.addDeviceKind("alice", "Laptop", "", "0.16.0", "desktop", "Windows 11", "192.0.2.20")
	if err != nil {
		t.Fatal(err)
	}
	s.computerRoutes()
	call := func(bearer, method, p, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, p, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.20:5555"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Strata", "1")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, req)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	adminTok, _, err := s.addDeviceKind("root1", "Admin laptop", "", "0.16.0", "desktop", "Linux", "192.0.2.20")
	if err != nil {
		t.Fatal(err)
	}
	last := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	rep := `{"name":"Laptop","dest":"` + dest + `","folders":["Documents"],"enabled":true,"lastRun":"` + last.Format(time.RFC3339) + `","lastOk":"` + last.Format(time.RFC3339) + `","files":12,"bytes":3000,"restore":true}`
	if code, _ := call(phoneTok, "POST", "/api/sync/backup-report", rep); code != 403 {
		t.Errorf("a phone reports a computer backup: %d", code)
	}
	if code, _ := call(tok, "POST", "/api/sync/backup-report", strings.Replace(rep, dest, "/etc", 1)); code != 400 {
		t.Errorf("a folder outside the volumes: %d", code)
	}
	code, out := call(tok, "POST", "/api/sync/backup-report", rep)
	if code != 200 || len(out["restores"].([]any)) != 0 {
		t.Fatalf("report: %d %v", code, out)
	}
	code, out = call(adminTok, "GET", "/api/computers", "")
	if code != 200 {
		t.Fatalf("list: %d %v", code, out)
	}
	list := out["computers"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["health"] != "ok" || list[0].(map[string]any)["user"] != "alice" || list[0].(map[string]any)["online"] != true {
		t.Fatalf("computers: %v", list)
	}
	if other := out["other"].([]any); len(other) != 1 || other[0].(map[string]any)["name"] != "Admin laptop" {
		t.Errorf("the paired computer without a backup: %v", other)
	}
	id := appComputerID(dev.ID)
	if code, _ := call(tok, "GET", "/api/computers", ""); code != 403 {
		t.Errorf("a regular account lists the computers: %d", code)
	}

	// Browse: the history folder is hidden, no way out of the folder.
	_, out = call(adminTok, "GET", "/api/computers/"+id+"/files", "")
	if ents := out["entries"].([]any); len(ents) != 1 || ents[0].(map[string]any)["name"] != "Documents" {
		t.Errorf("root of the backup: %v", out)
	}
	_, out = call(adminTok, "GET", "/api/computers/"+id+"/files?path=../../..", "")
	if ents, _ := out["entries"].([]any); len(ents) != 1 {
		t.Errorf("../ must stay inside the folder: %v", out)
	}
	if code, _ := call(adminTok, "GET", "/api/computers/"+id+"/files?path=StrataOS%20versions", ""); code != 400 {
		t.Errorf("history folder: %d", code)
	}

	// Restore: asked from the NAS, fetched by the app at its next report, answered.
	if code, _ := call(adminTok, "POST", "/api/computers/"+id+"/restore", `{"path":"Documents/missing.txt"}`); code != 404 {
		t.Errorf("missing file: %d", code)
	}
	code, out = call(adminTok, "POST", "/api/computers/"+id+"/restore", `{"path":"Documents/taxes/2026.pdf"}`)
	if code != 200 || out["status"] != "pending" {
		t.Fatalf("restore request: %d %v", code, out)
	}
	rid := out["id"].(string)
	_, out = call(tok, "POST", "/api/sync/backup-report", rep)
	rs := out["restores"].([]any)
	if len(rs) != 1 || rs[0].(map[string]any)["path"] != dest+"/Documents/taxes/2026.pdf" {
		t.Fatalf("restores sent to the app: %v", out)
	}
	if code, _ := call(adminTok, "POST", "/api/sync/backup-restores/"+rid, `{"ok":true}`); code != 404 {
		t.Errorf("another device answers the restore: %d", code)
	}
	if code, _ := call(tok, "POST", "/api/sync/backup-restores/"+rid, `{"ok":true}`); code != 200 {
		t.Errorf("answer: %d", code)
	}
	_, out = call(adminTok, "GET", "/api/computers", "")
	if r := out["restores"].([]any); len(r) != 1 || r[0].(map[string]any)["status"] != "done" {
		t.Errorf("restore status: %v", r)
	}
	_, out = call(tok, "POST", "/api/sync/backup-report", rep)
	if len(out["restores"].([]any)) != 0 {
		t.Errorf("a done restore is sent again: %v", out)
	}

	// Download (the app cannot restore): a file only.
	req := httptest.NewRequest("GET", "/api/computers/"+id+"/download?path=Documents/taxes/2026.pdf", nil)
	req.RemoteAddr = "192.0.2.20:5555"
	req.Header.Set("Authorization", "Bearer "+adminTok)
	w := httptest.NewRecorder()
	s.mux.ServeHTTP(w, req)
	if w.Code != 200 || w.Body.String() != "pdf" || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download: %d %q", w.Code, w.Body.String())
	}

	// Alert: once after the delay, again only after a new backup.
	alerts := func() int {
		n := 0
		s.store.Read(func(st *store.State) {
			for _, c := range st.Protection.Computers {
				if c.Alerted {
					n++
				}
			}
		})
		return n
	}
	s.computerAlerts(time.Now().Add(6 * 24 * time.Hour))
	if alerts() != 0 {
		t.Error("alerted before the delay")
	}
	s.computerAlerts(time.Now().Add(8 * 24 * time.Hour))
	if alerts() != 1 {
		t.Error("not alerted after the delay")
	}
	newer := time.Now().UTC().Truncate(time.Second).Format(time.RFC3339)
	call(tok, "POST", "/api/sync/backup-report", strings.ReplaceAll(rep, last.Format(time.RFC3339), newer))
	if alerts() != 0 {
		t.Error("a new backup must reset the alert")
	}
	if code, _ := call(adminTok, "PUT", "/api/computers/settings", `{"alertDays":0}`); code != 200 {
		t.Error("turn the alert off")
	}
	s.computerAlerts(time.Now().Add(80 * 24 * time.Hour))
	if alerts() != 0 {
		t.Error("alerted while off")
	}
	if code, _ := call(adminTok, "DELETE", "/api/computers/"+id, ""); code != 200 {
		t.Error("forget")
	}
	_, out = call(adminTok, "GET", "/api/computers", "")
	if len(out["computers"].([]any)) != 0 || len(out["restores"].([]any)) != 0 {
		t.Errorf("forgotten computer still listed: %v", out)
	}
}
