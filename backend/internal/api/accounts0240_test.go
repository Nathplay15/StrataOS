package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/gate"
	"strataos/internal/invites"
	"strataos/internal/passpolicy"
	"strataos/internal/store"
)

// accountsServer: users, password policy and invitation routes, with the
// system side stubbed (no real account is created).
func accountsServer(t *testing.T) (*Server, *jarClient, *[]string) {
	t.Helper()
	s := newTestServer(t)
	s.authRoutes()
	s.userRoutes()
	s.passPolicyRoutes()
	s.inviteRoutes()
	s.mux.Handle("GET /api/test/private", s.authenticate(s.wrap(func(r *http.Request) (any, error) { return "ok", nil }), false))
	created := &[]string{}
	oldC, oldD, oldL, oldQ, oldA, oldG := inviteCreateSystem, inviteDeleteSystem, inviteLinuxExists, inviteSetQuotas, inviteApplied, inviteGroupsCheck
	oldR, oldM, oldS, oldDir := inviteReads, inviteMisses, inviteSubmits, invites.Dir
	oldSP, oldLU := setPassword, linuxUserExists
	inviteCreateSystem = func(name, full, pw string, groups []string, ssh bool) error {
		*created = append(*created, name+":"+strings.Join(groups, ","))
		return nil
	}
	inviteDeleteSystem = func(string) error { return nil }
	inviteLinuxExists = func(n string) bool { return n == "postgres" }
	inviteSetQuotas = func(*Server, string, float64) {}
	inviteApplied = func(*Server) {}
	inviteGroupsCheck = func(g []string) error {
		for _, x := range g {
			if x == "docker" || x == "sudo" {
				return badRequest("group " + x + " cannot be given through an invitation")
			}
		}
		return nil
	}
	inviteReads = &gate.RateLimiter{Burst: 1000, Every: time.Millisecond}
	inviteMisses = &gate.RateLimiter{Burst: 1000, Every: time.Millisecond}
	inviteSubmits = &gate.RateLimiter{Burst: 1000, Every: time.Millisecond}
	invites.Dir = t.TempDir()
	setPassword = func(string, string) error { return nil }
	linuxUserExists = func(string) bool { return true }
	t.Cleanup(func() {
		inviteCreateSystem, inviteDeleteSystem, inviteLinuxExists, inviteSetQuotas, inviteApplied, inviteGroupsCheck = oldC, oldD, oldL, oldQ, oldA, oldG
		inviteReads, inviteMisses, inviteSubmits, invites.Dir = oldR, oldM, oldS, oldDir
		setPassword, linuxUserExists = oldSP, oldLU
	})
	hash, _ := hashPassword("Strata-Test-2026")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin", PasswordHash: hash})
		return nil
	})
	return s, albumClient(t, s, "admin", "admin"), created
}

func anon(s *Server, method, path string, body any) (int, map[string]any) {
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, "https://"+testHost+path, strings.NewReader(string(b)))
	r.RemoteAddr = "192.0.2.50:40000"
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestPasswordPolicyEnforced(t *testing.T) {
	s, admin, _ := accountsServer(t)
	// The zero policy is the old rule: a weak but long password passes the check
	// (the system account is not made in tests, so only refusals are checked).
	code, out := admin.do("PUT", "/api/accounts/password-policy", map[string]any{"minLength": 12, "mixed": true, "noName": true, "noCommon": true})
	if code != 200 {
		t.Fatalf("policy: %d %v", code, out)
	}
	for pw, want := range map[string]string{
		"short-1A":        "at least 12",
		"alllowercase-xx": "three kinds",
		"Zoe-Secret-2026": "login name",
		"Password123!":    "too common",
	} {
		// POST /api/users: what the CSV import sends, line by line.
		code, out := admin.do("POST", "/api/users", map[string]any{"username": "zoe", "password": pw, "role": "user"})
		if code != 400 || !strings.Contains(out["error"].(string), want) {
			t.Errorf("%q: %d %v, want %q", pw, code, out, want)
		}
	}
	// A reset by an administrator goes through the same rules.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "zoe", Role: "user", PasswordHash: "x"})
		return nil
	})
	if code, out := admin.do("PUT", "/api/users/zoe", map[string]any{"role": "user", "password": "abc"}); code != 400 || !strings.Contains(out["error"].(string), "at least 12") {
		t.Fatalf("reset: %d %v", code, out)
	}
	// Every signed-in person reads the rules (hints).
	zoe := albumClient(t, s, "zoe", "user")
	if code, out := zoe.do("GET", "/api/password-policy", nil); code != 200 || out["minLength"].(float64) != 12 || out["mixed"] != true {
		t.Fatalf("view: %d %v", code, out)
	}
	// Out of range.
	if code, _ := admin.do("PUT", "/api/accounts/password-policy", map[string]any{"minLength": 4}); code != 400 {
		t.Fatalf("min 4 accepted: %d", code)
	}
	var p passpolicy.Policy
	s.store.Read(func(st *store.State) { p = st.Settings.PasswordPolicy })
	if p.MinLength != 12 {
		t.Fatalf("policy lost: %+v", p)
	}
}

func TestPasswordChangeForced(t *testing.T) {
	s, admin, _ := accountsServer(t)
	hash, _ := hashPassword("Alice-Pass-1")
	long := time.Now().Add(-400 * 24 * time.Hour)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", PasswordHash: hash, PasswordChanged: long})
		return nil
	})
	alice := albumClient(t, s, "alice", "user")
	if code, _ := alice.do("GET", "/api/test/private", nil); code != 200 {
		t.Fatalf("no expiry: %d", code)
	}
	// Expiry on: counted from when it was turned on, so not yet due.
	if code, out := admin.do("PUT", "/api/accounts/password-policy", map[string]any{"expiryDays": 30, "warnDays": 7}); code != 200 {
		t.Fatalf("policy: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/test/private", nil); code != 200 {
		t.Fatalf("expiry just turned on: %d", code)
	}
	// 40 days later (moved back in the state).
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.PasswordPolicy.ExpirySince = time.Now().Add(-40 * 24 * time.Hour)
		st.User("admin").PasswordChanged = time.Now()
		return nil
	})
	code, out := alice.do("GET", "/api/test/private", nil)
	if code != 403 || out["passwordChange"] != "expired" {
		t.Fatalf("expired password let through: %d %v", code, out)
	}
	if code, out := alice.do("GET", "/api/me", nil); code != 200 || out["passwordChange"] != "expired" {
		t.Fatalf("me: %d %v", code, out)
	}
	// The users list shows it to administrators.
	w := admin.req("GET", "/api/users", nil)
	if !strings.Contains(w.Body.String(), `"passwordState":"expired"`) {
		t.Fatalf("list: %s", w.Body.String())
	}
	// The new password follows the rules, then everything opens again.
	if code, _ := alice.do("POST", "/api/me/password", map[string]any{"current": "Alice-Pass-1", "new": "short"}); code != 400 {
		t.Fatalf("short accepted: %d", code)
	}
	if code, out := alice.do("POST", "/api/me/password", map[string]any{"current": "Alice-Pass-1", "new": "Alice-Pass-2026"}); code != 200 {
		t.Fatalf("change: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/test/private", nil); code != 200 {
		t.Fatalf("after the change: %d", code)
	}
	// Near the end of the period: a warning only.
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").PasswordChanged = time.Now().Add(-25 * 24 * time.Hour)
		return nil
	})
	if code, out := alice.do("GET", "/api/me", nil); code != 200 || out["passwordChange"] != nil || out["passwordExpires"] == nil {
		t.Fatalf("warning: %d %v", code, out)
	}
	// Asked by an administrator (PUT /api/users with a reset and
	// mustChange; the system side of that route is not run in tests).
	if err := s.changePassword("alice", "Given-Pass-2026"); err != nil {
		t.Fatal(err)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").MustChangePassword = true
		return nil
	})
	alice = albumClient(t, s, "alice", "user")
	if code, out := alice.do("GET", "/api/test/private", nil); code != 403 || out["passwordChange"] != "required" {
		t.Fatalf("must change: %d %v", code, out)
	}
	if code, _ := alice.do("POST", "/api/me/password", map[string]any{"current": "Given-Pass-2026", "new": "Own-Pass-2026"}); code != 200 {
		t.Fatalf("own: %d", code)
	}
	if code, _ := alice.do("GET", "/api/test/private", nil); code != 200 {
		t.Fatalf("after own: %d", code)
	}
	// Directory accounts are never asked.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "dir", Role: "user", Source: "ldap", MustChangePassword: true})
		return nil
	})
	if code, _ := albumClient(t, s, "dir", "user").do("GET", "/api/test/private", nil); code != 200 {
		t.Fatalf("directory account: %d", code)
	}
}

func makeInvite(t *testing.T, admin *jarClient, body map[string]any) (string, string) {
	t.Helper()
	body["password"] = "Strata-Test-2026"
	code, out := admin.do("POST", "/api/accounts/invites", body)
	if code != 200 {
		t.Fatalf("invite: %d %v", code, out)
	}
	return out["token"].(string), out["invite"].(map[string]any)["id"].(string)
}

func TestInviteCreatesAccount(t *testing.T) {
	s, admin, created := accountsServer(t)
	// The administrator confirms the password; a privileged group is refused.
	if code, _ := admin.do("POST", "/api/accounts/invites", map[string]any{"days": 3, "uses": 1, "password": "wrong"}); code != 400 {
		t.Fatalf("no password check: %d", code)
	}
	if code, _ := admin.do("POST", "/api/accounts/invites", map[string]any{"days": 3, "uses": 1, "groups": []string{"docker"}, "password": "Strata-Test-2026"}); code != 400 {
		t.Fatalf("docker group accepted: %d", code)
	}
	token, id := makeInvite(t, admin, map[string]any{"days": 3, "uses": 2, "groups": []string{"family"}, "quotaGb": 10, "note": "Cousins"})
	// Only the hash is stored.
	raw, _ := os.ReadFile(filepath.Join(s.dataDir, "state.json"))
	if strings.Contains(string(raw), token) || !strings.Contains(string(raw), invites.Hash(token)) {
		t.Fatal("token stored in clear (or not at all)")
	}
	// The page shows the rules, nothing about the invitation itself.
	code, out := anon(s, "GET", "/api/invite/"+token, nil)
	if code != 200 || out["approval"] != false || out["policy"] == nil || out["note"] != nil || out["groups"] != nil {
		t.Fatalf("page: %d %v", code, out)
	}
	// A weak password, a taken or system name are refused without using the link.
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.PasswordPolicy = passpolicy.Policy{Mixed: true}
		return nil
	})
	if code, out := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "lea", "password": "lowercaseonly"}); code != 400 || !strings.Contains(out["error"].(string), "three kinds") {
		t.Fatalf("weak: %d %v", code, out)
	}
	for _, n := range []string{"admin", "postgres", "root", "Bad Name"} {
		if code, _ := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": n, "password": "Lea-Pass-2026"}); code != 400 {
			t.Errorf("name %q accepted: %d", n, code)
		}
	}
	if code, out := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "Lea", "password": "Lea-Pass-2026", "fullName": "Léa"}); code != 200 || out["status"] != "created" {
		t.Fatalf("created: %d %v", code, out)
	}
	if len(*created) != 1 || (*created)[0] != "lea:family" {
		t.Fatalf("system account: %v", *created)
	}
	var u store.User
	var uses int
	s.store.Read(func(st *store.State) {
		u = *st.User("lea")
		uses = st.Invites[0].Uses
	})
	if u.Role != "user" || u.SSH || u.FullName != "Léa" || !checkPassword(u.PasswordHash, "Lea-Pass-2026") || u.PasswordChanged.IsZero() || uses != 1 {
		t.Fatalf("account: %+v uses %d", u, uses)
	}
	// Second use, then the link is used up.
	if code, _ := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "max", "password": "Max-Pass-2026"}); code != 200 {
		t.Fatalf("second use: %d", code)
	}
	if code, _ := anon(s, "GET", "/api/invite/"+token, nil); code != http.StatusGone {
		t.Fatalf("used-up link still opens: %d", code)
	}
	if code, _ := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "tom", "password": "Tom-Pass-2026"}); code != http.StatusGone {
		t.Fatalf("used-up link still works: %d", code)
	}
	// Listed as used, without its hash.
	w := admin.req("GET", "/api/accounts/invites", nil)
	if strings.Contains(w.Body.String(), invites.Hash(token)) || !strings.Contains(w.Body.String(), `"state":"used"`) || !strings.Contains(w.Body.String(), id) {
		t.Fatalf("list: %s", w.Body.String())
	}
}

func TestInviteRevokedExpiredUnknown(t *testing.T) {
	s, admin, _ := accountsServer(t)
	token, id := makeInvite(t, admin, map[string]any{"days": 1, "uses": 5})
	if code, _ := admin.do("DELETE", "/api/accounts/invites/"+id, nil); code != 200 {
		t.Fatalf("revoke: %d", code)
	}
	if code, _ := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "lea", "password": "Lea-Pass-2026"}); code != http.StatusGone {
		t.Fatalf("revoked link works: %d", code)
	}
	token2, _ := makeInvite(t, admin, map[string]any{"days": 1, "uses": 5})
	_ = s.store.Update(func(st *store.State) error {
		st.Invites[len(st.Invites)-1].Expires = time.Now().Add(-time.Minute)
		return nil
	})
	if code, _ := anon(s, "GET", "/api/invite/"+token2, nil); code != http.StatusGone {
		t.Fatalf("expired link opens: %d", code)
	}
	for _, bad := range []string{strings.Repeat("A", 43), "short", "../../etc"} {
		if code, _ := anon(s, "GET", "/api/invite/"+bad, nil); code != http.StatusGone && code != http.StatusNotFound && code != http.StatusTemporaryRedirect {
			t.Errorf("%q: %d", bad, code)
		}
	}
	// Unknown tokens are rate limited per address.
	inviteMisses = &gate.RateLimiter{Burst: 2, Every: time.Hour}
	codes := []int{}
	for range 4 {
		c, _ := anon(s, "GET", "/api/invite/"+strings.Repeat("B", 43), nil)
		codes = append(codes, c)
	}
	if codes[3] != http.StatusTooManyRequests {
		t.Fatalf("no limit on unknown tokens: %v", codes)
	}
}

func TestInviteApproval(t *testing.T) {
	s, admin, created := accountsServer(t)
	token, _ := makeInvite(t, admin, map[string]any{"days": 7, "uses": 3, "approval": true, "groups": []string{"family"}})
	if code, out := anon(s, "GET", "/api/invite/"+token, nil); code != 200 || out["approval"] != true {
		t.Fatalf("page: %d %v", code, out)
	}
	if code, out := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "lea", "password": "Lea-Pass-2026", "email": "lea@example.org"}); code != 200 || out["status"] != "pending" {
		t.Fatalf("apply: %d %v", code, out)
	}
	if code, out := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "max", "password": "Max-Pass-2026"}); code != 200 || out["status"] != "pending" {
		t.Fatalf("apply 2: %d %v", code, out)
	}
	// The same name cannot be asked twice, nor taken by an administrator meanwhile.
	if code, _ := anon(s, "POST", "/api/invite/"+token, map[string]any{"username": "lea", "password": "Lea-Pass-2026"}); code != 400 {
		t.Fatalf("name asked twice: %d", code)
	}
	if code, _ := admin.do("POST", "/api/users", map[string]any{"username": "lea", "password": "Lea-Pass-2026"}); code != 400 {
		t.Fatalf("pending name taken: %d", code)
	}
	if len(*created) != 0 {
		t.Fatalf("created before approval: %v", *created)
	}
	// The password is sealed in the state.
	raw, _ := os.ReadFile(filepath.Join(s.dataDir, "state.json"))
	if strings.Contains(string(raw), "Lea-Pass-2026") {
		t.Fatal("password in clear in the state")
	}
	var list struct {
		Applications []map[string]any `json:"applications"`
	}
	w := admin.req("GET", "/api/accounts/invites", nil)
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list.Applications) != 2 || list.Applications[0]["sealed"] != nil || list.Applications[0]["username"] != "lea" {
		t.Fatalf("applications: %s", w.Body.String())
	}
	lea, mx := list.Applications[0]["id"].(string), list.Applications[1]["id"].(string)
	if code, out := admin.do("POST", "/api/accounts/applications/"+lea+"/approve", nil); code != 200 {
		t.Fatalf("approve: %d %v", code, out)
	}
	if code, _ := admin.do("DELETE", "/api/accounts/applications/"+mx, nil); code != 200 {
		t.Fatalf("refuse: %d", code)
	}
	var u *store.User
	var left int
	s.store.Read(func(st *store.State) {
		if x := st.User("lea"); x != nil {
			c := *x
			u = &c
		}
		left = len(st.Applications)
		if st.User("max") != nil {
			t.Error("refused account created")
		}
	})
	if u == nil || !checkPassword(u.PasswordHash, "Lea-Pass-2026") || u.Email != "lea@example.org" || left != 0 || len(*created) != 1 || (*created)[0] != "lea:family" {
		t.Fatalf("after approval: %+v left %d created %v", u, left, *created)
	}
	if code, _ := admin.do("POST", "/api/accounts/applications/"+lea+"/approve", nil); code != 404 {
		t.Fatalf("approved twice: %d", code)
	}
	// Users cannot see or make invitations.
	user := albumClient(t, s, "lea", "user")
	if code, _ := user.do("GET", "/api/accounts/invites", nil); code != 403 {
		t.Fatalf("user lists invitations: %d", code)
	}
}
