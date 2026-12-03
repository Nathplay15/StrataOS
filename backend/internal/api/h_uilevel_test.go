package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// Simple mode: an upgraded NAS (no record) shows everything, a new one is
// simple; the features in use are reported to administrators; only an
// administrator switches the level.
func TestUILevel(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.uiRoutes()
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
	inUse := func(m map[string]any) []string {
		var out []string
		for _, x := range m["inUse"].([]any) {
			out = append(out, x.(string))
		}
		return out
	}
	// Upgrade: nothing recorded, every feature shown.
	if _, m := call(adm, "GET", "/api/ui", ""); m["level"] != "advanced" || m["assistant"] != false {
		t.Fatalf("upgraded NAS: %v", m)
	}
	if _, m := call(adm, "GET", "/api/me", ""); m["ui"] == nil || m["ui"].(map[string]any)["level"] != "advanced" {
		t.Fatalf("level missing from /api/me: %v", m)
	}
	// New NAS (set by POST /api/setup): simple; the wizard's maintenance
	// plan does not count as scheduled tasks in use, a task made by hand does.
	_ = s.store.Update(func(st *store.State) error {
		st.UI.Level = store.UILevelSimple
		st.Schedules = append(st.Schedules, &store.Schedule{ID: "a", Type: "smart", Recommended: true})
		st.ISCSI.Targets = append(st.ISCSI.Targets, &store.ISCSITarget{ID: "t", Name: "t"})
		return nil
	})
	forgetFeaturesInUse()
	_, m := call(adm, "GET", "/api/ui", "")
	if m["level"] != "simple" || slices.Contains(inUse(m), "schedules") || !slices.Contains(inUse(m), "iscsi") {
		t.Fatalf("new NAS: %v", m)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Schedules = append(st.Schedules, &store.Schedule{ID: "b", Type: "snapshot"})
		return nil
	})
	forgetFeaturesInUse()
	if _, m := call(adm, "GET", "/api/ui", ""); !slices.Contains(inUse(m), "schedules") {
		t.Errorf("task made by hand not in use: %v", m)
	}
	// Users see the level, not what the NAS runs.
	if _, m := call(usr, "GET", "/api/ui", ""); m["level"] != "simple" || len(inUse(m)) != 0 {
		t.Errorf("user: %v", m)
	}
	if code, _ := call(usr, "PUT", "/api/ui/level", `{"level":"advanced"}`); code != http.StatusForbidden {
		t.Errorf("user switched the level: %d", code)
	}
	if code, _ := call(adm, "PUT", "/api/ui/level", `{"level":"expert"}`); code != http.StatusBadRequest {
		t.Errorf("bad level accepted: %d", code)
	}
	if code, m := call(adm, "PUT", "/api/ui/level", `{"level":"advanced"}`); code != 200 || m["level"] != "advanced" {
		t.Fatalf("switch: %d %v", code, m)
	}
	st2, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	st2.Read(func(st *store.State) {
		if st.UI.Level != store.UILevelAdvanced {
			t.Errorf("level not persisted: %+v", st.UI)
		}
	})
	// The Assistant counts once a provider is ready.
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.AssistantProviders = []store.AssistantProvider{{ID: "p", Kind: "openai", URL: "http://192.0.2.1/v1", Model: "m"}}
		return nil
	})
	if _, m := call(usr, "GET", "/api/ui", ""); m["assistant"] != true {
		t.Errorf("assistant not reported ready: %v", m)
	}
}
