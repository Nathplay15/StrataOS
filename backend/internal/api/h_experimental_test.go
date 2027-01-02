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

// Experimental features: off by default, their endpoints refuse with a
// clear message; only an administrator turns them on; the setting cannot be
// turned off while one still runs.
func TestExperimentalFeatures(t *testing.T) {
	s := newTestServer(t)
	s.authRoutes()
	s.uiRoutes()
	s.chatgptRoutes()
	s.assistantProviderRoutes()
	s.vmMoreRoutes()
	s.hdmiAppsRoutes()
	s.storageRoutes()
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
	if _, m := call(usr, "GET", "/api/ui", ""); m["experimental"] != false {
		t.Fatalf("on by default: %v", m)
	}
	refused := []struct{ method, path, body string }{
		{"GET", "/api/vms/macos", ""},
		{"POST", "/api/vms/macos", `{"name":"mac"}`},
		{"POST", "/api/assistant/chatgpt/start", `{}`},
		{"POST", "/api/assistant/chatgpt/finish", `{"url":"http://localhost:1455/auth/callback?code=x&state=y"}`},
		{"POST", "/api/assistant/chatgpt/device/start", `{}`},
		{"POST", "/api/assistant/chatgpt/device/poll", `{"id":"x"}`},
		{"PUT", "/api/assistant/providers", `{"providers":[{"id":"gpt","name":"ChatGPT","kind":"chatgpt"}]}`},
		{"PUT", "/api/system/hdmi/apps", `{"android":true}`},
		{"POST", "/api/storage/volumes", `{"name":"v5","fsType":"btrfs","devices":["/dev/vdx","/dev/vdy"],"dataProfile":"raid5"}`},
	}
	for _, r := range refused {
		code, m := call(adm, r.method, r.path, r.body)
		if code != http.StatusConflict || !strings.Contains(m["error"].(string), "Experimental features") {
			t.Errorf("%s %s while off: %d %v", r.method, r.path, code, m)
		}
	}
	// Anything else still works.
	if code, m := call(adm, "PUT", "/api/assistant/providers", `{"providers":[{"id":"local","name":"Local","kind":"endpoint","url":"http://192.0.2.5:11434/v1"}]}`); code != 200 {
		t.Errorf("an API provider refused: %d %v", code, m)
	}
	if code, _ := call(adm, "PUT", "/api/system/hdmi/apps", `{"android":false}`); code == http.StatusConflict {
		t.Errorf("turning Android off refused")
	}

	// Only an administrator switches it.
	if code, _ := call(usr, "PUT", "/api/ui/experimental", `{"enabled":true}`); code != http.StatusForbidden {
		t.Errorf("user turned it on: %d", code)
	}
	if code, _ := call(adm, "PUT", "/api/ui/experimental", `{}`); code != http.StatusBadRequest {
		t.Errorf("missing value accepted: %d", code)
	}
	if code, m := call(adm, "PUT", "/api/ui/experimental", `{"enabled":true}`); code != 200 || m["experimental"] != true {
		t.Fatalf("turn on: %d %v", code, m)
	}
	if code, m := call(adm, "GET", "/api/vms/macos", ""); code != 200 {
		t.Errorf("macOS versions while on: %d %v", code, m)
	}
	if code, m := call(adm, "PUT", "/api/assistant/providers", `{"providers":[{"id":"gpt","name":"ChatGPT","kind":"chatgpt"}]}`); code != 200 {
		t.Errorf("ChatGPT provider while on: %d %v", code, m)
	}
	if _, m := call(adm, "GET", "/api/ui/experimental", ""); m["enabled"] != true || len(m["inUse"].([]any)) != 1 {
		t.Errorf("state: %v", m)
	}
	// A ChatGPT account still set up: it cannot be hidden while it runs.
	if code, m := call(adm, "PUT", "/api/ui/experimental", `{"enabled":false}`); code != http.StatusConflict || !strings.Contains(m["error"].(string), "ChatGPT") {
		t.Errorf("turned off with a ChatGPT provider: %d %v", code, m)
	}
	call(adm, "PUT", "/api/assistant/providers", `{"providers":[]}`)
	if code, m := call(adm, "PUT", "/api/ui/experimental", `{"enabled":false}`); code != 200 || m["experimental"] != false {
		t.Errorf("turn off: %d %v", code, m)
	}
	// Persisted in the state.
	st2, err := store.Open(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	st2.Read(func(st *store.State) {
		if st.UI.Experimental || !st.UI.ExperimentalChecked {
			t.Errorf("not persisted: %+v", st.UI)
		}
	})
}
