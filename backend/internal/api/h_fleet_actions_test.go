package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestFleetAllowedActions(t *testing.T) {
	if err := fleetAllowed(store.FleetManager{}, ""); err != nil {
		t.Errorf("read must always be allowed: %v", err)
	}
	if err := fleetAllowed(store.FleetManager{}, "actions"); err == nil {
		t.Error("actions allowed without the permission")
	}
	if err := fleetAllowed(store.FleetManager{AllowActions: true}, "actions"); err != nil {
		t.Errorf("actions denied with the permission: %v", err)
	}
}

func TestFleetActionsLocal(t *testing.T) {
	s := newTestServer(t)
	fired := time.Now().Add(-time.Hour)
	ran := time.Now().Add(-2 * time.Hour)
	_ = s.store.Update(func(st *store.State) error {
		st.Routines = []*store.Routine{{ID: "r1", Name: "Cleanup", Enabled: true, LastFired: fired}}
		st.Backups = []*store.BackupTask{{
			ID: "b1", Name: "Nightly",
			History: []store.ScheduleRun{{Started: ran, Duration: 12, Status: "success", Message: "ok"}},
		}}
		return nil
	})
	items := s.fleetActionsLocal()
	if len(items) != 2 {
		t.Fatalf("2 items expected: %+v", items)
	}
	if items[0].Kind != "routine" || items[0].ID != "r1" || !items[0].Enabled || items[0].LastAt == nil || !items[0].LastAt.Equal(fired) {
		t.Errorf("routine item: %+v", items[0])
	}
	if items[1].Kind != "backup" || items[1].ID != "b1" || items[1].LastStatus != "success" || items[1].LastAt == nil || !items[1].LastAt.Equal(ran) || items[1].Running {
		t.Errorf("backup item: %+v", items[1])
	}
	// A running backup is reported as such.
	running.Store("backup-b1", true)
	t.Cleanup(func() { running.Delete("backup-b1") })
	for _, it := range s.fleetActionsLocal() {
		if it.Kind == "backup" && (!it.Running || it.LastStatus != "running") {
			t.Errorf("running backup: %+v", it)
		}
	}
}

// The peer routes a console calls: read for everyone, run only with the
// "actions" permission, and only known routines/backups.
func TestFleetActionPeerRoutes(t *testing.T) {
	s := newTestServer(t)
	s.fleetRoutes()
	fleetLimits = fleetRate{}
	_ = s.store.Update(func(st *store.State) error {
		st.Fleet.Managers = []store.FleetManager{
			{ID: "ro", Name: "ro", TokenHash: hashToken("tok-ro")},
			{ID: "act", Name: "act", TokenHash: hashToken("tok-act"), AllowActions: true},
		}
		st.Routines = []*store.Routine{
			{ID: "r1", Name: "Cleanup", Enabled: true, Actions: []store.RoutineAction{{Kind: "notify", Message: "cleaned"}}},
			{ID: "r2", Name: "Off", Enabled: false},
		}
		return nil
	})
	call := func(method, path, tok, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:1234"
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	// Read: any console, no permission needed; the access it sees is its own.
	rec := call("GET", "/api/fleet/peer/actions", "tok-ro", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"kind":"routine"`) || !strings.Contains(rec.Body.String(), `"actions":false`) {
		t.Fatalf("read: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("GET", "/api/fleet/peer/actions", "tok-act", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"actions":true`) {
		t.Fatalf("read with actions permission: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("GET", "/api/fleet/peer/actions", "", ""); rec.Code != 401 {
		t.Errorf("no token: %d", rec.Code)
	}
	// Run without the permission: 403, whatever the payload.
	if rec := call("POST", "/api/fleet/peer/actions/run", "tok-ro", `{"kind":"routine","id":"r1"}`); rec.Code != 403 {
		t.Errorf("no permission: %d %s", rec.Code, rec.Body.String())
	}
	// With the permission: validation first.
	for _, c := range []struct {
		name, body string
		want       int
	}{
		{"bad kind", `{"kind":"rm -rf /","id":"r1"}`, 400},
		{"unknown routine", `{"kind":"routine","id":"nope"}`, 404},
		{"disabled routine", `{"kind":"routine","id":"r2"}`, 409},
		{"unknown backup", `{"kind":"backup","id":"nope"}`, 404},
	} {
		if rec := call("POST", "/api/fleet/peer/actions/run", "tok-act", c.body); rec.Code != c.want {
			t.Errorf("%s: got %d %s, want %d", c.name, rec.Code, rec.Body.String(), c.want)
		}
	}
	// A routine runs.
	rec = call("POST", "/api/fleet/peer/actions/run", "tok-act", `{"kind":"routine","id":"r1"}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"started":true`) || !strings.Contains(rec.Body.String(), `"name":"Cleanup"`) {
		t.Errorf("run routine: %d %s", rec.Code, rec.Body.String())
	}
}

// The console side, against a fake watched NAS over TLS with a pinned cert.
func TestFleetActionConsoleRoutes(t *testing.T) {
	s := newTestServer(t)
	s.fleetRoutes()
	fleetLimits = fleetRate{}

	// Fake watched NAS: it answers the peer routes.
	fake := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-nas" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/fleet/peer/actions":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"actions": []map[string]any{{"id": "r9", "kind": "routine", "name": "Remote cleanup", "enabled": true}},
				"access":  map[string]any{"actions": true},
			})
		case r.Method == "POST" && r.URL.Path == "/api/fleet/peer/actions/run":
			_ = json.NewEncoder(w).Encode(map[string]any{"started": true, "kind": "routine", "id": "r9", "name": "Remote cleanup"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(fake.Close)
	sum := sha256.Sum256(fake.Certificate().Raw)
	fp := hex.EncodeToString(sum[:])
	oldURL := fleetURL
	fleetURL = func(m store.FleetMember) string { return fake.URL }
	t.Cleanup(func() { fleetURL = oldURL })

	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		st.Routines = []*store.Routine{{ID: "r1", Name: "Cleanup", Enabled: true}}
		st.Fleet.Members = []store.FleetMember{{ID: "m1", Name: "nas1", Host: "fake", Cert: fp, Token: "tok-nas", Added: time.Now()}}
		return nil
	})
	tok := s.sessions.create("admin", "admin", "127.0.0.1", time.Hour)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		req.Header.Set("X-Strata", "1")
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		return rec
	}

	// Aggregated report: the local NAS first, then the watched one.
	rec := do("GET", "/api/fleet/actions", "")
	var rows []fleetActionRow
	if rec.Code != 200 || json.NewDecoder(rec.Body).Decode(&rows) != nil {
		t.Fatalf("report: %d %s", rec.Code, rec.Body.String())
	}
	if len(rows) != 2 || rows[0].ID != "local" || !rows[0].Online || len(rows[0].Actions) != 1 || rows[0].Actions[0].ID != "r1" {
		t.Fatalf("local row: %+v", rows)
	}
	if rows[1].ID != "m1" || !rows[1].Online || rows[1].Access == nil || !rows[1].Access.Actions || len(rows[1].Actions) != 1 || rows[1].Actions[0].ID != "r9" {
		t.Fatalf("member row: %+v", rows[1])
	}

	// Run on the watched NAS (targets carry each NAS's own action id).
	rec = do("POST", "/api/fleet/actions/run", `{"targets":[{"member":"m1","kind":"routine","id":"r9"}]}`)
	var out struct {
		Results []fleetActionResult `json:"results"`
		Started int                 `json:"started"`
		Failed  int                 `json:"failed"`
	}
	if rec.Code != 200 || json.NewDecoder(rec.Body).Decode(&out) != nil || out.Started != 1 || out.Failed != 0 || !out.Results[0].OK || out.Results[0].Item != "Remote cleanup" {
		t.Fatalf("run: %d %s", rec.Code, rec.Body.String())
	}

	// Validation.
	for _, body := range []string{
		`{"targets":[{"member":"m1","kind":"rm","id":"r9"}]}`,
		`{"targets":[{"member":"nope","kind":"routine","id":"r9"}]}`,
		`{"targets":[{"member":"m1","kind":"routine","id":""}]}`,
		`{"targets":[]}`,
		`{}`,
	} {
		if rec := do("POST", "/api/fleet/actions/run", body); rec.Code != 400 {
			t.Errorf("%s: got %d %s, want 400", body, rec.Code, rec.Body.String())
		}
	}
}
