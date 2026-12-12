package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/migrate"
	"strataos/internal/store"
)

func TestValidateNASUsersPlan(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	plan := s.validateNASUsers([]migrate.NASUser{
		{Username: "alice", Password: "Secret123"},                          // exists in the store
		{Username: "bob", Password: "Secret123"},                            // ok
		{Username: "carol"},                                                 // random password
		{Username: "Bad Name!", Password: "Secret123"},                      // invalid name
		{Username: "root", Password: "Secret123"},                           // reserved
		{Username: "dave", Password: "short"},                               // weak password
		{Username: "erin", Password: "Secret123", Groups: []string{"sudo"}}, // forbidden group
	})
	if plan.Created != 2 || plan.Skipped != 1 || plan.Errors != 4 {
		t.Fatalf("plan=%+v", plan)
	}
	for i, want := range []string{"skip", "create", "create", "error", "error", "error", "error"} {
		if plan.Rows[i].Action != want {
			t.Errorf("row %d: %s want %s (%s)", i, plan.Rows[i].Action, want, plan.Rows[i].Note)
		}
	}
	// Passwords are masked in the plan rows.
	row := plan.Rows[1].Row.(migrate.NASUser)
	if row.Password != "********" {
		t.Errorf("password not masked: %q", row.Password)
	}
}

func TestValidateNASSharesPlan(t *testing.T) {
	s := newTestServer(t)
	old := pathOnVolumeFn
	pathOnVolumeFn = func(s *Server, p string) bool { return true } // no real mount in a unit test
	t.Cleanup(func() { pathOnVolumeFn = old })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Shares = append(st.Shares, &store.Share{Name: "photos", Path: "/srv/strata/photos"})
		return nil
	})
	plan := s.validateNASShares([]migrate.NASShare{
		{Name: "photos", Path: "/volume1/photos"}, // exists already
		{Name: "docs", Path: "/volume1/docs", ACL: map[string]string{"alice": "rw", "ghost": "ro"}},
		{Name: "media"},     // default path
		{Name: "homes"},     // reserved
		{Name: "bad name!"}, // invalid
	})
	if plan.Created != 2 || plan.Skipped != 1 || plan.Errors != 2 {
		t.Fatalf("plan=%+v", plan)
	}
	docs := plan.Rows[1].Row.(migrate.NASShare)
	if docs.Path != "/srv/strata/docs" {
		t.Errorf("path not mapped: %q", docs.Path)
	}
	if len(docs.ACL) != 1 || docs.ACL["alice"] != "rw" {
		t.Errorf("acl not filtered: %v (note %q)", docs.ACL, plan.Rows[1].Note)
	}
	media := plan.Rows[2].Row.(migrate.NASShare)
	if media.Path != "/srv/strata/media" {
		t.Errorf("default path: %q", media.Path)
	}
}

func TestMigrateNASRoutes(t *testing.T) {
	s := newTestServer(t)
	s.migrateNASRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	tok := s.sessions.create("admin", "admin", "127.0.0.1", time.Hour)
	do := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}
	// Parse users: 200, password masked, plaintext not in the answer.
	rec := do("/api/migrate/nas/parse", `{"kind":"users","csv":"username,password\nalice,Secret123\n"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"password":"********"`) || strings.Contains(rec.Body.String(), "Secret123") {
		t.Fatalf("parse users: %d %s", rec.Code, rec.Body.String())
	}
	// Bad kind / broken CSV / oversize.
	if rec := do("/api/migrate/nas/parse", `{"kind":"nope","csv":"x"}`); rec.Code != 400 {
		t.Errorf("bad kind: %d", rec.Code)
	}
	if rec := do("/api/migrate/nas/parse", `{"kind":"users","csv":"a,b\n1,2"}`); rec.Code != 400 {
		t.Errorf("no username column: %d %s", rec.Code, rec.Body.String())
	}
	if rec := do("/api/migrate/nas/parse", `{"kind":"users","csv":"`+strings.Repeat("x", 5<<20)+`"}`); rec.Code != 400 {
		t.Errorf("oversize: %d", rec.Code)
	}

	// Apply dry-run: plan, no job, nothing created.
	rec = do("/api/migrate/nas/apply", `{"kind":"users","csv":"username,password\nbob,Secret123\n","dryRun":true}`)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"created":1`) || strings.Contains(body, `"job"`) {
		t.Fatalf("apply dryRun: %d %s", rec.Code, body)
	}
	var exists bool
	s.store.Read(func(st *store.State) { exists = st.User("bob") != nil })
	if exists {
		t.Fatal("dry run created a user")
	}
	// Apply with only existing users: no job either.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "bob", Role: "user"})
		return nil
	})
	rec = do("/api/migrate/nas/apply", `{"kind":"users","csv":"username,password\nbob,Secret123\n"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"skipped":1`) || strings.Contains(rec.Body.String(), `"job"`) {
		t.Fatalf("apply all-skip: %d %s", rec.Code, rec.Body.String())
	}
}

func TestValidateNASSharesACLFormat(t *testing.T) {
	s := newTestServer(t)
	old := pathOnVolumeFn
	pathOnVolumeFn = func(s *Server, p string) bool { return true }
	t.Cleanup(func() { pathOnVolumeFn = old })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	plan := s.validateNASShares([]migrate.NASShare{{
		Name: "docs",
		ACL:  map[string]string{"alice": "rw", `bad"name`: "ro", "new\nline": "rw", "@nosuchgroup": "ro"},
	}})
	if plan.Errors != 0 || plan.Created != 1 {
		t.Fatalf("plan=%+v", plan)
	}
	row := plan.Rows[0].Row.(migrate.NASShare)
	if len(row.ACL) != 1 || row.ACL["alice"] != "rw" {
		t.Fatalf("acl=%v note=%q", row.ACL, plan.Rows[0].Note)
	}
	// The crafted names must be reported as dropped (invalid name / missing).
	if !strings.Contains(plan.Rows[0].Note, "invalid name") || !strings.Contains(plan.Rows[0].Note, "does not exist") {
		t.Fatalf("note=%q", plan.Rows[0].Note)
	}
}

func TestCreateNASUserSkipsExisting(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	logs := []string{}
	logf := func(f string, a ...any) { logs = append(logs, fmt.Sprintf(f, a...)) }
	// Already in the StrataOS store: skipped, no system call.
	if ok, err := s.createNASUser(logf, migrate.NASUser{Username: "alice", Password: "Secret123"}); ok || err != nil {
		t.Fatalf("store user: ok=%v err=%v", ok, err)
	}
	// A system user (root exists everywhere): skipped too.
	if ok, err := s.createNASUser(logf, migrate.NASUser{Username: "root", Password: "Secret123"}); ok || err != nil {
		t.Fatalf("system user: ok=%v err=%v", ok, err)
	}
	if len(logs) != 2 || !strings.Contains(logs[0], "skipped") {
		t.Fatalf("logs=%v", logs)
	}
	var n int
	s.store.Read(func(st *store.State) { n = len(st.Users) })
	if n != 1 {
		t.Fatalf("store changed: %d users", n)
	}
}

func TestCreateNASShareSkips(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Shares = append(st.Shares, &store.Share{Name: "photos", Path: "/srv/strata/photos"})
		return nil
	})
	logf := func(f string, a ...any) {}
	// Conflict re-checked at apply time: skipped.
	if ok, err := s.createNASShare(logf, migrate.NASShare{Name: "photos", Path: "/srv/strata/photos"}); ok || err != nil {
		t.Fatalf("conflict: ok=%v err=%v", ok, err)
	}
	// Rights failing the smb.conf-safe format check: skipped, nothing stored.
	if ok, err := s.createNASShare(logf, migrate.NASShare{Name: "evil", Path: "/srv/strata/evil", ACL: map[string]string{`bad"name`: "rw"}}); ok || err != nil {
		t.Fatalf("bad acl: ok=%v err=%v", ok, err)
	}
	var n int
	s.store.Read(func(st *store.State) { n = len(st.Shares) })
	if n != 1 {
		t.Fatalf("store changed: %d shares", n)
	}
}
