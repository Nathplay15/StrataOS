package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// The wizard's place survives a reload (GET /api/me), moves on with PUT
// /api/setup/progress, and a NAS set up before it was kept sees no wizard.
func TestSetupProgress(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"}, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	adm := s.sessions.create("admin", "admin", "127.0.0.1", time.Hour)
	usr := s.sessions.create("alice", "user", "127.0.0.1", time.Hour)
	call := func(tok, method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		var m map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &m)
		return rec.Code, m
	}
	// Upgrade: no record, no wizard.
	if _, m := call(adm, "GET", "/api/me", ""); m["setup"] != nil {
		t.Fatalf("upgraded NAS shows the wizard: %v", m)
	}
	// New install: the account was just created.
	_ = s.store.Update(func(st *store.State) error {
		st.Setup = &store.SetupState{Step: store.SetupStepStorage}
		return nil
	})
	if _, m := call(adm, "GET", "/api/me", ""); m["setup"] == nil || m["setup"].(map[string]any)["step"] != float64(2) {
		t.Fatalf("wizard not resumed at the storage step: %v", m)
	}
	if _, m := call(usr, "GET", "/api/me", ""); m["setup"] != nil {
		t.Errorf("wizard shown to a user: %v", m)
	}
	if code, _ := call(usr, "PUT", "/api/setup/progress", `{"step":3}`); code != http.StatusForbidden {
		t.Errorf("user moved the wizard: %d", code)
	}
	if code, _ := call(adm, "PUT", "/api/setup/progress", `{"step":9}`); code != http.StatusBadRequest {
		t.Errorf("bad step accepted: %d", code)
	}
	if code, _ := call(adm, "PUT", "/api/setup/progress", `{"volumePath":"/etc"}`); code != http.StatusBadRequest {
		t.Errorf("bad volume path accepted: %d", code)
	}
	if code, m := call(adm, "PUT", "/api/setup/progress", `{"step":3,"volumePath":"/srv/strata/volume1"}`); code != 200 || m["volumePath"] != "/srv/strata/volume1" {
		t.Fatalf("progress: %d %v", code, m)
	}
	call(adm, "PUT", "/api/setup/progress", `{"postponed":true}`)
	if _, m := call(adm, "GET", "/api/me", ""); m["setup"] == nil || m["setup"].(map[string]any)["postponed"] != true {
		t.Errorf("postponed wizard not reported (Overview card): %v", m)
	}
	call(adm, "PUT", "/api/setup/progress", `{"postponed":false}`)
	call(adm, "PUT", "/api/setup/progress", `{"step":5,"done":true}`)
	if _, m := call(adm, "GET", "/api/me", ""); m["setup"] != nil {
		t.Errorf("finished wizard still reported: %v", m)
	}
	// Kept across a restart.
	st2, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	st2.Read(func(st *store.State) {
		if st.Setup == nil || !st.Setup.Done || st.Setup.VolumePath != "/srv/strata/volume1" {
			t.Errorf("not persisted: %+v", st.Setup)
		}
	})
}
