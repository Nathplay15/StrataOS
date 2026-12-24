package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/components"
	"strataos/internal/confbackup"
	"strataos/internal/mediasrv"
	"strataos/internal/store"
	"strataos/internal/syncthing"
)

// The component removes what the script writes, and the script pins the key.
func TestSyncthingComponentAndScript(t *testing.T) {
	c := components.Find("syncthing")
	if c == nil {
		t.Fatal("no component")
	}
	if !slices.Contains(c.Packages, syncthing.Package) || !slices.Contains(c.Services, syncthing.Service) || !slices.Contains(c.Data, syncthing.Home) ||
		!slices.Contains(c.Files, filepath.Dir(syncthing.DropIn)) {
		t.Errorf("component %+v", c)
	}
	b, err := os.ReadFile("../../../packaging/scripts/" + syncthing.Script)
	if err != nil {
		t.Fatal(err)
	}
	script := string(b)
	for _, want := range []string{"FBA2E162F2F44657B38F0309E5665F9BD5970C47", "--proto '=https'", "Components: stable-v2", "Pin: origin apt.syncthing.net", "useradd --system"} {
		if !strings.Contains(script, want) {
			t.Errorf("script lacks %q", want)
		}
	}
	for _, r := range syncthing.Repo {
		if !slices.Contains(c.Repo, r) || !strings.Contains(script, filepath.Base(r)) {
			t.Errorf("%s: not written or not removed", r)
		}
	}
}

func syncthingTestHome(t *testing.T, key string) {
	t.Helper()
	dir := t.TempDir()
	oldHome, oldInst := syncthingHome, syncthingInstalled
	syncthingHome = dir
	syncthingInstalled = func() bool { return true }
	t.Cleanup(func() { syncthingHome, syncthingInstalled = oldHome, oldInst })
	conf := `<configuration version="51"><gui enabled="true"><address>127.0.0.1:8384</address><apikey>` + key + `</apikey></gui></configuration>`
	for f, c := range map[string]string{"config.xml": conf, "cert.pem": "CERT", "key.pem": "KEY"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The web interface port: a one-time link gives a cookie of that port,
// requests reach Syncthing with its API key and without the NAS's cookies,
// for administrators only.
func TestSyncthingGUI(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "bob", Role: "user"})
		return nil
	})
	syncthingTestHome(t, "apikey-1")
	var got *http.Request
	back := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "evil"})
		http.SetCookie(w, &http.Cookie{Name: "CSRF-Token-ABCDE", Value: "csrf"})
		_, _ = w.Write([]byte("syncthing page"))
	}))
	defer back.Close()
	oldBase := syncthingBase
	syncthingBase = back.URL
	t.Cleanup(func() { syncthingBase = oldBase })
	h := s.syncthingGUIHandler()
	do := func(path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "https://nas.test:7447"+path, nil)
		req.RemoteAddr = "192.0.2.10:5555"
		for _, c := range cookies {
			req.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	// Without the link: nothing, the NAS's own session does not open it.
	if w := do("/", &http.Cookie{Name: cookieName, Value: "x"}); w.Code != 401 || got != nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	tk := syncthingGUITicket("admin")
	w := do("/strataos-open?t=" + tk)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/" {
		t.Fatalf("open: %d", w.Code)
	}
	var sc *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == syncthingGUICookie {
			sc = c
		}
	}
	if sc == nil || !sc.HttpOnly {
		t.Fatal("no cookie")
	}
	if w := do("/strataos-open?t=" + tk); w.Code != 401 {
		t.Errorf("link used twice: %d", w.Code)
	}
	w = do("/rest/system/status", sc, &http.Cookie{Name: cookieName, Value: "nas-session"}, &http.Cookie{Name: "CSRF-Token-ABCDE", Value: "csrf"})
	if w.Code != 200 || w.Body.String() != "syncthing page" || got == nil {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got.Header.Get("X-API-Key") != "apikey-1" || got.Host != strings.TrimPrefix(back.URL, "http://") {
		t.Errorf("headers %v host %s", got.Header, got.Host)
	}
	if ck := got.Header.Get("Cookie"); ck != "CSRF-Token-ABCDE=csrf" {
		t.Errorf("cookies sent on: %q", ck)
	}
	sets := w.Result().Header.Values("Set-Cookie")
	if len(sets) != 1 || !strings.HasPrefix(sets[0], "CSRF-Token-ABCDE=") {
		t.Errorf("cookies set: %v", sets)
	}
	// A user who is no longer an administrator is refused at once.
	_ = s.store.Update(func(st *store.State) error { st.User("admin").Role = "user"; return nil })
	if w := do("/", sc); w.Code != 401 {
		t.Errorf("demoted: %d", w.Code)
	}
	// An unknown token opens nothing.
	if w := do("/strataos-open?t=nope"); w.Code != 401 {
		t.Errorf("bad token: %d", w.Code)
	}
}

func TestSyncthingView(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "bob", Role: "user"})
		st.Shares = append(st.Shares, &store.Share{Name: "Documents", Path: "/srv/strata/v1/Documents"}, &store.Share{Name: "Coffre", Path: "/srv/strata/v1/Coffre", Encrypted: true})
		return nil
	})
	s.syncthingRoutes()
	call := func(user, method, path, body string) (int, []byte) {
		tok := s.sessions.create(user, map[string]string{"admin": "admin", "bob": "user"}[user], "192.0.2.10", time.Hour)
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:5555"
		req.Header.Set("X-Strata", "1")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}
	old := syncthingInstalled
	syncthingInstalled = func() bool { return false }
	t.Cleanup(func() { syncthingInstalled = old })
	code, body := call("admin", "GET", "/api/syncthing", "")
	var v syncthingView
	if code != 200 || json.Unmarshal(body, &v) != nil {
		t.Fatalf("%d %s", code, body)
	}
	if v.Installed || len(v.Shares) != 1 || v.Shares[0].Name != "Documents" || v.GUIPort != syncthing.GUIPort || v.Binds == nil || v.Folders == nil {
		t.Errorf("%+v", v)
	}
	if code, _ := call("bob", "GET", "/api/syncthing", ""); code != 403 {
		t.Errorf("a user: %d", code)
	}
	for _, c := range [][2]string{{"POST", "/api/syncthing/setup"}, {"PUT", "/api/syncthing/folders"}, {"POST", "/api/syncthing/update"}, {"POST", "/api/syncthing/open"}, {"POST", "/api/syncthing/devices"}, {"POST", "/api/syncthing/migrate"}} {
		if code, body := call("admin", c[0], c[1], `{"folders":[]}`); code != 400 {
			t.Errorf("%v: %d %s", c, code, body)
		}
	}
	// Installed: only shared folders can be given; a bad device ID is refused.
	syncthingInstalled = func() bool { return true }
	if code, body := call("admin", "PUT", "/api/syncthing/folders", `{"folders":[{"src":"/srv/strata/v1/apps"}]}`); code != 400 || !strings.Contains(string(body), "only shared folders") {
		t.Errorf("%d %s", code, body)
	}
	if code, body := call("admin", "POST", "/api/syncthing/devices", `{"id":"nope","name":"Phone"}`); code != 400 || !strings.Contains(string(body), "device ID") {
		t.Errorf("%d %s", code, body)
	}
}

// A configuration backup's Syncthing goes back to the shared folders of
// the same name, wherever they are on this NAS.
func TestSyncthingRestorePlan(t *testing.T) {
	b := &confbackup.SyncthingBackup{DeviceID: "AAAAAAA-B", Binds: []store.MediaBind{
		{Share: "Photos", Src: "/srv/strata/old/Photos", Dst: "/srv/strata/old/Photos", RW: true},
		{Share: "Docs", Src: "/srv/strata/v/Docs", Dst: "/srv/strata/v/Docs"},
		{Share: "Gone", Src: "/srv/strata/v/Gone", Dst: "/srv/strata/v/Gone"},
		{Src: "/srv/strata/apps/syncthing/data", Dst: "/srv/strata/apps/syncthing/data", RW: true},
		{Src: "/srv/strata/apps/missing", Dst: "/srv/strata/apps/missing"},
	}, Folders: map[string]string{"/srv/strata/old/Photos": "ph-1", "/srv/strata/v/Docs": "do-1"}}
	shares := []mediasrv.Share{{Name: "Photos", Path: "/srv/strata/new/Photos"}, {Name: "Docs", Path: "/srv/strata/v/Docs"}}
	binds, ids, paths := syncthingRestorePlan(b, shares, func(p string) bool { return p == "/srv/strata/apps/syncthing/data" })
	if len(binds) != 3 || binds[0].Src != "/srv/strata/new/Photos" || binds[0].Dst != "/srv/strata/new/Photos" || !binds[0].RW || binds[2].Share != "" {
		t.Errorf("%+v", binds)
	}
	if ids["/srv/strata/new/Photos"] != "ph-1" || ids["/srv/strata/v/Docs"] != "do-1" || len(ids) != 2 {
		t.Errorf("%v", ids)
	}
	if paths["/srv/strata/old/Photos"] != "/srv/strata/new/Photos" || len(paths) != 1 {
		t.Errorf("%v", paths)
	}
}

func TestSyncthingBackupAndPlan(t *testing.T) {
	s := newTestServer(t)
	syncthingTestHome(t, "k")
	_ = s.syncthingUpdate(func(m *store.Syncthing) { m.DeviceID = "SAMEID1-X" })
	b := s.syncthingBackup()
	if b == nil || string(b.Files["key.pem"]) != "KEY" || b.DeviceID != "SAMEID1-X" || b.Files["https-key.pem"] != nil {
		t.Fatalf("%+v", b)
	}
	if sec := s.syncthingPlan(b); len(sec.Items) != 1 || sec.Items[0].Action != confbackup.Same {
		t.Errorf("%+v", sec)
	}
	b.DeviceID = "OTHERID-X"
	if sec := s.syncthingPlan(b); sec.Items[0].Action != confbackup.Update || sec.Items[0].Name != "Syncthing (OTHERID)" {
		t.Errorf("%+v", sec)
	}
	syncthingInstalled = func() bool { return false }
	if sec := s.syncthingPlan(b); sec.Items[0].Action != confbackup.Skip {
		t.Errorf("%+v", sec)
	}
	if s.syncthingBackup() != nil {
		t.Error("backed up while not installed")
	}
	if sec := s.syncthingPlan(nil); len(sec.Items) != 0 {
		t.Error("nothing to plan")
	}
}
