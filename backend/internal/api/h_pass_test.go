package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/docker"
	"strataos/internal/pass"
	"strataos/internal/store"
)

// fakeVault answers the Vaultwarden admin API.
type fakeVault struct {
	mu       sync.Mutex
	accounts []pass.Account
	logins   int
}

func (f *fakeVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/admin" && r.Method == "POST" {
		_ = r.ParseForm()
		if r.Form.Get("token") == passTestToken {
			f.logins++
			http.SetCookie(w, &http.Cookie{Name: "VW_ADMIN", Value: "jwt"})
		}
		return
	}
	if c, err := r.Cookie("VW_ADMIN"); err != nil || c.Value != "jwt" {
		w.WriteHeader(401)
		return
	}
	switch {
	case r.URL.Path == "/admin/users":
		_ = json.NewEncoder(w).Encode(f.accounts)
	case r.URL.Path == "/admin/invite":
		var b struct{ Email string }
		_ = json.NewDecoder(r.Body).Decode(&b)
		for _, a := range f.accounts {
			if a.Email == b.Email {
				w.WriteHeader(409)
				return
			}
		}
		a := pass.Account{ID: "id-" + strconv.Itoa(len(f.accounts)+1), Email: b.Email, Status: 1, Enabled: true}
		f.accounts = append(f.accounts, a)
		_ = json.NewEncoder(w).Encode(a)
	case strings.HasSuffix(r.URL.Path, "/delete"):
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/admin/users/"), "/delete")
		for i, a := range f.accounts {
			if a.ID == id {
				f.accounts = append(f.accounts[:i], f.accounts[i+1:]...)
				return
			}
		}
		w.WriteHeader(404)
	default:
		w.WriteHeader(404)
	}
}

const passTestToken = "tok-0123456789abcdef0123456789abcdef"

func passTestServer(t *testing.T) (*Server, *fakeVault, string) {
	t.Helper()
	s := newTestServer(t)
	s.passRoutes()
	fv := &fakeVault{accounts: []pass.Account{{ID: "id-0", Email: "admin@example.com", Status: 0, Enabled: true}}}
	vs := httptest.NewServer(fv)
	t.Cleanup(vs.Close)
	port, _ := strconv.Atoi(vs.URL[strings.LastIndex(vs.URL, ":")+1:])
	old := docker.StacksDir
	docker.StacksDir = t.TempDir()
	oldRunning := passRunning
	passRunning = func(context.Context) bool { return true }
	t.Cleanup(func() { docker.StacksDir, passRunning = old, oldRunning; passForget() })
	passForget()
	data := filepath.Join(t.TempDir(), "srv", "strata", "main", "apps", "vaultwarden")
	env := pass.Env{WebPort: port, DataDir: data, Domain: "https://nas.local:7446", Token: passTestToken, TokenHash: pass.HashToken(passTestToken)}
	text, err := env.Render()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(docker.StacksDir, pass.Stack)
	_ = os.MkdirAll(dir, 0o750)
	_ = os.WriteFile(filepath.Join(dir, "compose.yaml"), []byte(pass.Compose(pass.Image)), 0o640)
	_ = os.WriteFile(filepath.Join(dir, ".env"), []byte(text), 0o600)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users,
			&store.User{Username: "admin", Role: "admin", Email: "admin@example.com"},
			&store.User{Username: "alice", Role: "user"},
			&store.User{Username: "bob", Role: "user", Email: "bob@example.com"})
		st.Backups = append(st.Backups,
			&store.BackupTask{ID: "b1", Name: "Daily", Kind: "rsync", DestType: "local", Sources: []string{"/srv/strata/main/photos"}},
			&store.BackupTask{ID: "b2", Name: "Pull", Kind: "rsync", SourceType: "ssh", DestType: "local", Sources: []string{"/remote"}})
		return nil
	})
	return s, fv, data
}

func passCall(s *Server, user, role, method, path, body string) (int, string) {
	tok := s.sessions.create(user, role, "127.0.0.1", time.Hour)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestPassUserView(t *testing.T) {
	s, _, _ := passTestServer(t)
	code, body := passCall(s, "bob", "user", "GET", "/api/pass", "")
	if code != 200 {
		t.Fatalf("%d %s", code, body)
	}
	var st passStatus
	_ = json.Unmarshal([]byte(body), &st)
	if !st.Managed || st.URL != "https://nas.local:7446" || st.Admin != nil || st.Me.State != pass.StateNone || st.Me.Email != "bob@example.com" {
		t.Errorf("user view %+v", st)
	}
	if strings.Contains(body, "admin@example.com") || strings.Contains(body, passTestToken) {
		t.Error("a user sees other accounts or the token")
	}
	// Admin-only routes refused to a user.
	for _, p := range []string{"POST /api/pass/invite", "POST /api/pass/cancel", "POST /api/pass/backup", "POST /api/pass/power", "POST /api/pass/install", "POST /api/pass/address", "POST /api/pass/copy", "GET /api/pass/admin-token"} {
		m, path, _ := strings.Cut(p, " ")
		if code, _ := passCall(s, "bob", "user", m, path, `{"username":"bob","email":"x@example.com","id":"id-0","task":"b1"}`); code != http.StatusForbidden {
			t.Errorf("%s by a user: %d", p, code)
		}
	}
	// Not signed in.
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/pass/certificate", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("certificate without session: %d", rec.Code)
	}
}

func TestPassInvite(t *testing.T) {
	s, fv, _ := passTestServer(t)
	if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/invite", `{"username":"alice"}`); code != 400 || !strings.Contains(body, "e-mail") {
		t.Errorf("no address: %d %s", code, body)
	}
	if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/invite", `{"username":"alice","email":"Alice@Example.com"}`); code != 200 || !strings.Contains(body, "alice@example.com") {
		t.Fatalf("invite alice: %d %s", code, body)
	}
	var email string
	s.store.Read(func(st *store.State) { email = st.User("alice").Email })
	if email != "alice@example.com" {
		t.Errorf("address not saved on the account: %q", email)
	}
	if code, _ := passCall(s, "admin", "admin", "POST", "/api/pass/invite", `{"username":"alice"}`); code != http.StatusConflict {
		t.Errorf("second invitation: %d", code)
	}
	if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/invite", `{"username":"bob","email":"other@example.com"}`); code != 400 || !strings.Contains(body, "another e-mail") {
		t.Errorf("other address for bob: %d %s", code, body)
	}
	if code, _ := passCall(s, "admin", "admin", "POST", "/api/pass/invite", `{"username":"nobody","email":"n@example.com"}`); code != 404 {
		t.Errorf("unknown user: %d", code)
	}
	// Alice sees her invitation; the admin sees members and states.
	_, body := passCall(s, "alice", "user", "GET", "/api/pass", "")
	var st passStatus
	_ = json.Unmarshal([]byte(body), &st)
	if st.Me.State != pass.StateInvited {
		t.Errorf("alice state %+v", st.Me)
	}
	_, body = passCall(s, "admin", "admin", "GET", "/api/pass", "")
	st = passStatus{}
	_ = json.Unmarshal([]byte(body), &st)
	states := map[string]string{}
	for _, m := range st.Admin.Members {
		states[m.Username] = m.State
	}
	if states["admin"] != pass.StateActive || states["alice"] != pass.StateInvited || states["bob"] != pass.StateNone {
		t.Errorf("members %v", states)
	}
	if strings.Contains(body, passTestToken) {
		t.Error("token in the status")
	}
	// An account in use cannot be removed from here; an invitation can.
	if code, _ := passCall(s, "admin", "admin", "POST", "/api/pass/cancel", `{"id":"id-0"}`); code != 400 {
		t.Errorf("active account cancelled: %d", code)
	}
	var aliceID string
	for _, a := range fv.accounts {
		if a.Email == "alice@example.com" {
			aliceID = a.ID
		}
	}
	if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/cancel", `{"id":"`+aliceID+`"}`); code != 200 || len(fv.accounts) != 1 {
		t.Errorf("cancel invitation: %d %s", code, body)
	}
	if fv.logins != 1 {
		t.Errorf("%d admin sign-ins: the session is not kept", fv.logins)
	}
	if code, body := passCall(s, "admin", "admin", "GET", "/api/pass/admin-token", ""); code != 200 || !strings.Contains(body, passTestToken) {
		t.Errorf("admin token: %d", code)
	}
}

func TestPassBackupAndUpdate(t *testing.T) {
	s, _, data := passTestServer(t)
	if code, _ := passCall(s, "admin", "admin", "POST", "/api/pass/backup", `{"task":"b2"}`); code != 400 {
		t.Errorf("pull backup accepted: %d", code)
	}
	if code, _ := passCall(s, "admin", "admin", "POST", "/api/pass/backup", `{"task":"zz"}`); code != 404 {
		t.Errorf("unknown task: %d", code)
	}
	for range 2 {
		if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/backup", `{"task":"b1"}`); code != 200 {
			t.Fatalf("add to backup: %d %s", code, body)
		}
	}
	var src []string
	s.store.Read(func(st *store.State) { src = st.Backup("b1").Sources })
	if len(src) != 2 || src[1] != data {
		t.Errorf("sources %v", src)
	}
	_, body := passCall(s, "admin", "admin", "GET", "/api/pass", "")
	var st passStatus
	_ = json.Unmarshal([]byte(body), &st)
	if len(st.Admin.Backups) != 1 || !st.Admin.Backups[0].Covers || st.Admin.UpdateReady {
		t.Errorf("backups %+v update %v", st.Admin.Backups, st.Admin.UpdateReady)
	}
	if got := s.backupSources("backup:b1"); len(got) != 2 {
		t.Errorf("backupSources %v", got)
	}

	// Update states: the pinned image is current, any other is an update.
	if status, _, ok := passPinned(pass.Stack, pass.Image); !ok || status != updCurrent {
		t.Errorf("pinned: %s %v", status, ok)
	}
	if status, remote, ok := passPinned(pass.Stack, "vaultwarden/server:latest"); !ok || status != updAvailable || !strings.HasPrefix(remote, "sha256:") {
		t.Errorf("older: %s %s %v", status, remote, ok)
	}
	if _, _, ok := passPinned("other", pass.Image); ok {
		t.Error("another stack handled")
	}
	old, _ := pass.WithImage(pass.Compose(pass.Image), "vaultwarden/server:1.30.0")
	_ = os.WriteFile(filepath.Join(docker.StacksDir, pass.Stack, "compose.yaml"), []byte(old), 0o640)
	_, body = passCall(s, "admin", "admin", "GET", "/api/pass", "")
	st = passStatus{}
	_ = json.Unmarshal([]byte(body), &st)
	if !st.Admin.UpdateReady || st.Version != "1.30.0" {
		t.Errorf("update not offered: %v %s", st.Admin.UpdateReady, st.Version)
	}

	// Database copies listed by their time.
	_ = os.MkdirAll(filepath.Join(data, pass.SnapshotDir), 0o700)
	_ = os.WriteFile(filepath.Join(data, pass.SnapshotDir, "db_20261201_031500.sqlite3"), []byte(pass.SQLiteHeader), 0o600)
	if _, ok := passLastCopy(data); !ok {
		t.Error("copy not found")
	}
}

func TestPassNotInstalled(t *testing.T) {
	s := newTestServer(t)
	s.passRoutes()
	old := docker.StacksDir
	docker.StacksDir = t.TempDir()
	t.Cleanup(func() { docker.StacksDir = old })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	code, body := passCall(s, "admin", "admin", "GET", "/api/pass", "")
	if code != 200 || !strings.Contains(body, `"installed":false`) || !strings.Contains(body, `"defaultDataDir":"/srv/strata/apps/vaultwarden"`) {
		t.Errorf("%d %s", code, body)
	}
	for _, p := range []string{"/api/pass/invite", "/api/pass/power", "/api/pass/backup", "/api/pass/cancel"} {
		if code, _ := passCall(s, "admin", "admin", "POST", p, `{"username":"admin","task":"x","id":"x"}`); code != 404 {
			t.Errorf("%s without vault: %d", p, code)
		}
	}
	if code, body := passCall(s, "admin", "admin", "POST", "/api/pass/install", `{"dataDir":"/etc/vault"}`); code != 400 {
		t.Errorf("install outside /srv/strata: %d %s", code, body)
	}
}
