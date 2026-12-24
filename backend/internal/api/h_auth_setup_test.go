package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strataos/internal/console"
	"strataos/internal/store"
)

// stubSetupAccounts replaces the system-account hooks of POST /api/setup, so
// the tests never create real Linux accounts. exists reports whether the
// requested name already exists as a Linux account.
func stubSetupAccounts(t *testing.T, exists bool, created, deleted *int32) {
	t.Helper()
	oldExists, oldCreate, oldDelete, oldSudo, oldDocker := linuxUserExists, setupCreate, setupDelete, setupGrantSudo, setupGrantDocker
	t.Cleanup(func() {
		linuxUserExists, setupCreate, setupDelete, setupGrantSudo, setupGrantDocker = oldExists, oldCreate, oldDelete, oldSudo, oldDocker
	})
	linuxUserExists = func(name string) bool { return exists }
	setupCreate = func(name, fullName, password string, groups []string, ssh bool) error {
		atomic.AddInt32(created, 1)
		return nil
	}
	setupDelete = func(name string) error { atomic.AddInt32(deleted, 1); return nil }
	setupGrantSudo = func(name string) error { return nil }
	setupGrantDocker = func(s *Server, name string) error { return nil }
}

func postSetup(s *Server, body string) (int, map[string]any) {
	req := httptest.NewRequest("POST", "/api/setup", strings.NewReader(body))
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	var m map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &m)
	return rec.Code, m
}

// The first setup creates the administrator once; a second request (the race
// of the first run) is refused with 409 and creates nothing on the system.
func TestSetupCreatesOneAdminThenRefuses(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	var created, deleted int32
	stubSetupAccounts(t, false, &created, &deleted)
	body := `{"username":"admin","password":"sup3r-secret","fullName":"Admin"}`
	if code, m := postSetup(s, body); code != 200 || m["username"] != "admin" {
		t.Fatalf("first setup: %d %v", code, m)
	}
	if code, m := postSetup(s, `{"username":"attacker","password":"sup3r-secret"}`); code != http.StatusConflict {
		t.Fatalf("second setup: %d %v", code, m)
	}
	if n := atomic.LoadInt32(&created); n != 1 {
		t.Fatalf("create called %d times, want 1", n)
	}
	if n := atomic.LoadInt32(&deleted); n != 0 {
		t.Fatalf("rollback ran %d times on a clean setup", n)
	}
	var users int
	var claim *store.SetupClaim
	s.store.Read(func(st *store.State) { users, claim = len(st.Users), st.SetupClaim })
	if users != 1 {
		t.Fatalf("%d users, want 1", users)
	}
	if claim != nil {
		t.Fatalf("reservation left behind: %+v", claim)
	}
}

// A name that already exists as a Linux account is refused: the setup never
// adopts (and resets the password of) a pre-existing system account.
func TestSetupRefusesExistingSystemAccount(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	var created, deleted int32
	stubSetupAccounts(t, true, &created, &deleted)
	code, m := postSetup(s, `{"username":"admin","password":"sup3r-secret"}`)
	if code != http.StatusConflict {
		t.Fatalf("adoption allowed: %d %v", code, m)
	}
	if n := atomic.LoadInt32(&created); n != 0 {
		t.Fatal("create called despite the existing system account")
	}
}

// A live reservation blocks a concurrent setup before any system call; a
// stale one (the daemon died mid-setup) lets the setup be retried.
func TestSetupClaimBlocksConcurrent(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	var created, deleted int32
	stubSetupAccounts(t, false, &created, &deleted)
	_ = s.store.Update(func(st *store.State) error {
		st.SetupClaim = &store.SetupClaim{At: time.Now(), By: "10.9.9.9"}
		return nil
	})
	if code, _ := postSetup(s, `{"username":"admin","password":"sup3r-secret"}`); code != http.StatusConflict {
		t.Fatalf("concurrent setup accepted: %d", code)
	}
	if n := atomic.LoadInt32(&created); n != 0 {
		t.Fatal("create called while the reservation was held")
	}
	_ = s.store.Update(func(st *store.State) error {
		st.SetupClaim = &store.SetupClaim{At: time.Now().Add(-store.SetupClaimTTL - time.Minute), By: "10.9.9.9"}
		return nil
	})
	if code, _ := postSetup(s, `{"username":"admin","password":"sup3r-secret"}`); code != 200 {
		t.Fatalf("setup after a stale reservation refused: %d", code)
	}
}

// When the final store update loses the race, the created system account is
// rolled back completely and the reservation cleared.
func TestSetupRollbackOnConflict(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	var created, deleted int32
	stubSetupAccounts(t, false, &created, &deleted)
	oldCreate := setupCreate
	setupCreate = func(name, fullName, password string, groups []string, ssh bool) error {
		atomic.AddInt32(&created, 1)
		// Another request completed the setup in between.
		_ = s.store.Update(func(st *store.State) error {
			st.Users = append(st.Users, &store.User{Username: "other", Role: "admin"})
			return nil
		})
		return nil
	}
	t.Cleanup(func() { setupCreate = oldCreate })
	code, _ := postSetup(s, `{"username":"admin","password":"sup3r-secret"}`)
	if code != http.StatusConflict {
		t.Fatalf("conflict not reported: %d", code)
	}
	if n := atomic.LoadInt32(&deleted); n != 1 {
		t.Fatalf("no rollback: deleted=%d, want 1", n)
	}
	s.store.Read(func(st *store.State) {
		if st.SetupClaim != nil {
			t.Fatal("reservation left behind after rollback")
		}
		for _, u := range st.Users {
			if u.Username == "admin" {
				t.Fatal("rolled-back account still in the store")
			}
		}
	})
}

// The public setup endpoint is rate limited like the login.
func TestSetupRateLimited(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	var created, deleted int32
	stubSetupAccounts(t, false, &created, &deleted)
	for i := 0; i < limiterMax; i++ {
		postSetup(s, `{"username":"u","password":"x"}`) // invalid password: counted, refused
	}
	code, _ := postSetup(s, `{"username":"admin","password":"sup3r-secret"}`)
	if code != http.StatusTooManyRequests {
		t.Fatalf("setup not rate limited: %d", code)
	}
	if n := atomic.LoadInt32(&created); n != 0 {
		t.Fatal("account created while rate limited")
	}
}

// Changing one's own password ends the account's other sessions, not the
// current one.
func TestPasswordChangeRevokesOtherSessions(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	oldExists, oldSet := linuxUserExists, setPassword
	linuxUserExists = func(name string) bool { return true } // the account exists on the system
	setPassword = func(name, pw string) error { return nil }
	t.Cleanup(func() { linuxUserExists, setPassword = oldExists, oldSet })
	_ = s.store.Update(func(st *store.State) error {
		h, _ := hashPassword("old-password")
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user", PasswordHash: h})
		return nil
	})
	cur := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	other := s.sessions.create("alice", "user", "10.1.1.1", time.Hour)
	req := httptest.NewRequest("POST", "/api/me/password", strings.NewReader(`{"current":"old-password","new":"new-password-1"}`))
	req.AddCookie(&http.Cookie{Name: cookieName, Value: cur})
	req.Header.Set("X-Strata", "1")
	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("password change: %d %s", rec.Code, rec.Body.String())
	}
	if s.sessions.get(other) != nil {
		t.Fatal("the other session survived the password change")
	}
	if s.sessions.get(cur) == nil {
		t.Fatal("the current session was revoked")
	}
}

// A role change in the store applies to a live session at the next request.
func TestSessionRoleFollowsAccount(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.userRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "bob", Role: "admin"})
		return nil
	})
	tok := s.sessions.create("bob", "admin", "127.0.0.1", time.Hour)
	get := func(path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get("/api/users"); code != 200 {
		t.Fatalf("admin route refused for an admin: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error { st.User("bob").Role = "user"; return nil })
	if code := get("/api/users"); code != http.StatusForbidden {
		t.Fatalf("demoted session still admin: %d", code)
	}
}

// GET /api/setup gives the language chosen in the installer while the setup
// is needed (not English, the default), and nothing once it is done.
func TestSetupInstallLang(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	old := console.LocaleFile
	t.Cleanup(func() { console.LocaleFile = old })
	console.LocaleFile = t.TempDir() + "/locale"
	t.Setenv("LANG", "")
	t.Setenv("LC_ALL", "")
	t.Setenv("LC_MESSAGES", "")
	get := func() map[string]any {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/setup", nil))
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return m
	}
	for content, want := range map[string]any{"LANG=fr_FR.UTF-8\n": "fr", "LANG=zh_CN.UTF-8\n": "zh", "LANG=en_US.UTF-8\n": nil} {
		os.WriteFile(console.LocaleFile, []byte(content), 0o644)
		if m := get(); m["needed"] != true || m["lang"] != want {
			t.Errorf("%q: %v, want lang %v", content, m, want)
		}
	}
	os.WriteFile(console.LocaleFile, []byte("LANG=fr_FR.UTF-8\n"), 0o644)
	var created, deleted int32
	stubSetupAccounts(t, false, &created, &deleted)
	if code, m := postSetup(s, `{"username":"admin","password":"sup3r-secret","fullName":"Admin"}`); code != 200 {
		t.Fatalf("setup: %d %v", code, m)
	}
	if m := get(); m["needed"] != false || m["lang"] != nil {
		t.Errorf("after the setup: %v", m)
	}
}
