package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/cinema"
	"strataos/internal/hdmi"
	"strataos/internal/store"
)

// kioskClient calls the API as the TV menu (kiosk token, from the loopback).
type kioskClient struct {
	t   *testing.T
	s   *Server
	tok string
}

func (k kioskClient) do(method, path string, body any) (int, map[string]any) {
	k.t.Helper()
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	r := httptest.NewRequest(method, "https://127.0.0.1:7443"+path, strings.NewReader(string(b)))
	r.RemoteAddr = "127.0.0.1:5000"
	r.Header.Set("Authorization", "Bearer hdmi:"+k.tok)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Strata", "1")
	w := httptest.NewRecorder()
	k.s.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// tvProfilesFixture: a TV account reading a share with a film for all, a
// film for 16 and one with no certification; the TV menu's token.
func tvProfilesFixture(t *testing.T) (*Server, *jarClient, kioskClient) {
	t.Helper()
	tvSess = &tvSession{}
	t.Cleanup(func() { tvSess = &tvSession{} })
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "tv", Role: "user"}, &store.User{Username: "bob", Role: "user"}, &store.User{Username: "root", Role: "admin"})
		st.Shares = append(st.Shares, &store.Share{Name: "Family", Path: "/srv/strata/main/Family", Permissions: map[string]string{"tv": "ro"}})
		st.HDMI.Account = "tv"
		return nil
	})
	statePath, _, _ := s.cinemaPaths()
	if err := cinema.SaveState(statePath, cinema.State{Items: []cinema.Item{
		{Path: "/srv/strata/main/Family/Up.mkv", Title: "Up", Rated: true, Age: 0},
		{Path: "/srv/strata/main/Family/Heat.mkv", Title: "Heat", Rated: true, Age: 16},
		{Path: "/srv/strata/main/Family/Home.mkv", Title: "Home video"},
	}}); err != nil {
		t.Fatal(err)
	}
	s.cinemaRoutes()
	s.hdmiRoutes()
	tok, err := hdmi.EnsureToken(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return s, albumClient(t, s, "root", "admin"), kioskClient{t: t, s: s, tok: tok}
}

func titles(out map[string]any) string {
	var t []string
	items, _ := out["items"].([]any)
	for _, it := range items {
		t = append(t, it.(map[string]any)["title"].(string))
	}
	return strings.Join(t, ",")
}

func TestTVProfiles(t *testing.T) {
	s, admin, tv := tvProfilesFixture(t)

	// Checks of the settings.
	for _, bad := range []map[string]any{
		{"name": ""},
		{"name": "Léa", "kids": true, "maxAge": 30},
		{"name": "Papa", "pin": "12a4"},
		{"name": "Léa", "apps": []string{"rm -rf"}},
		{"name": "Papa", "dailyMinutes": 5000},
	} {
		if code, out := admin.do("POST", "/api/system/hdmi/profiles", bad); code != http.StatusBadRequest {
			t.Errorf("%v accepted: %d %v", bad, code, out)
		}
	}
	code, out := admin.do("POST", "/api/system/hdmi/profiles", map[string]any{"name": "Papa", "avatar": "rocket", "color": "blue", "pin": "1234", "allApps": true})
	if code != http.StatusOK {
		t.Fatalf("adult profile: %d %v", code, out)
	}
	papa := out["id"].(string)
	code, out = admin.do("POST", "/api/system/hdmi/profiles", map[string]any{"name": "Léa", "avatar": "cat", "color": "pink", "kids": true, "maxAge": 10, "pin": "9999", "apps": []string{"youtubekids"}, "dailyMinutes": 60})
	if code != http.StatusOK {
		t.Fatalf("kids profile: %d %v", code, out)
	}
	lea := out["id"].(string)
	rec := admin.req("GET", "/api/system/hdmi/profiles", nil)
	if strings.Contains(rec.Body.String(), "pinHash") || strings.Contains(rec.Body.String(), "$2a$") {
		t.Fatalf("the PIN leaks: %s", rec.Body.String())
	}
	var list struct {
		Profiles []tvProfileAdmin `json:"profiles"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list.Profiles) != 2 || !list.Profiles[0].PIN || list.Profiles[1].PIN || list.Profiles[1].MinutesLeft != 60 || list.Profiles[0].MinutesLeft != -1 {
		t.Fatalf("profiles: %+v", list.Profiles)
	}

	// The TV menu: no profile chosen yet; the films of the account.
	if code, out := tv.do("GET", "/api/tv/profiles", nil); code != http.StatusOK || out["active"] != "" || len(out["profiles"].([]any)) != 2 {
		t.Fatalf("kiosk profiles: %d %v", code, out)
	}
	if _, out := tv.do("GET", "/api/cinema", nil); titles(out) != "Up,Heat,Home video" {
		t.Fatalf("no profile: %s", titles(out))
	}
	if code, _ := tv.do("PUT", "/api/cinema/position", map[string]any{"path": "/srv/strata/main/Family/Up.mkv", "at": 10, "duration": 100}); code != http.StatusForbidden {
		t.Fatalf("position without a profile: %d", code)
	}

	// A wrong PIN, then the right one.
	if code, _ := tv.do("POST", "/api/tv/profile", map[string]any{"id": papa, "pin": "0000"}); code != http.StatusForbidden {
		t.Fatalf("wrong PIN: %d", code)
	}
	if code, out := tv.do("POST", "/api/tv/profile", map[string]any{"id": papa, "pin": "1234"}); code != http.StatusOK || out["active"] != papa {
		t.Fatalf("right PIN: %d %v", code, out)
	}
	if code, _ := tv.do("PUT", "/api/cinema/position", map[string]any{"path": "/srv/strata/main/Family/Heat.mkv", "at": 600, "duration": 6000}); code != http.StatusOK {
		t.Fatalf("Papa's position: %d", code)
	}
	if _, out := tv.do("GET", "/api/cinema", nil); titles(out) != "Up,Heat,Home video" || out["positions"].(map[string]any)["/srv/strata/main/Family/Heat.mkv"] == nil {
		t.Fatalf("Papa: %s %v", titles(out), out["positions"])
	}

	// The kids profile: no PIN (a child opens it), the films for its age,
	// its own positions, its own apps and no store.
	if code, out := tv.do("POST", "/api/tv/profile", map[string]any{"id": lea}); code != http.StatusOK {
		t.Fatalf("Léa: %d %v", code, out)
	}
	_, out = tv.do("GET", "/api/cinema", nil)
	if titles(out) != "Up" || len(out["positions"].(map[string]any)) != 0 || out["maxAge"] != float64(10) {
		t.Fatalf("Léa: %s %v %v", titles(out), out["positions"], out["maxAge"])
	}
	if code, _ := tv.do("PUT", "/api/cinema/position", map[string]any{"path": "/srv/strata/main/Family/Heat.mkv", "at": 60, "duration": 6000}); code != http.StatusNotFound {
		t.Fatalf("Léa records a film she cannot see: %d", code)
	}
	if code, _ := tv.do("PUT", "/api/cinema/position", map[string]any{"path": "/srv/strata/main/Family/Up.mkv", "at": 60, "duration": 5000}); code != http.StatusOK {
		t.Fatalf("Léa's position: %d", code)
	}
	var pos store.TVProfiles
	var accountPos map[string]store.PlayPos
	s.store.Read(func(st *store.State) { pos, accountPos = st.TVProfiles, st.Media.Positions["tv"] })
	if len(pos.Positions[lea]) != 1 || len(pos.Positions[papa]) != 1 || len(accountPos) != 0 {
		t.Fatalf("positions: %+v, account %+v", pos.Positions, accountPos)
	}
	_, out = tv.do("GET", "/api/tv/apps", nil)
	row, _ := out["row"].([]any)
	if len(row) != 1 || row[0].(map[string]any)["id"] != "youtubekids" || out["store"] != false || len(out["catalog"].([]any)) != 0 {
		t.Fatalf("Léa's apps: %v", out)
	}
	if _, err := s.tvLaunchFor("netflix", "tv", s.tvActiveProfile()); err == nil {
		t.Fatal("Léa starts an app that is not hers")
	}

	// Other accounts and the network cannot choose the profile.
	bob := albumClient(t, s, "bob", "user")
	if code, _ := bob.do("POST", "/api/tv/profile", map[string]any{"id": papa, "pin": "1234"}); code != http.StatusForbidden {
		t.Fatalf("a member chooses the TV profile: %d", code)
	}

	// Too many wrong PINs: locked for a while.
	for i := 0; i < tvPINTries; i++ {
		tv.do("POST", "/api/tv/profile", map[string]any{"id": papa, "pin": "0000"})
	}
	if code, _ := tv.do("POST", "/api/tv/profile", map[string]any{"id": papa, "pin": "1234"}); code != http.StatusTooManyRequests {
		t.Fatalf("after %d wrong PINs: %d", tvPINTries, code)
	}

	// Deleting a profile removes its positions and leaves the TV.
	if code, _ := admin.do("DELETE", "/api/system/hdmi/profiles/"+lea, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	s.store.Read(func(st *store.State) { pos = st.TVProfiles })
	if len(pos.List) != 1 || pos.Positions[lea] != nil {
		t.Fatalf("after delete: %+v", pos)
	}
	if _, out := tv.do("GET", "/api/tv/profiles", nil); out["active"] != "" {
		t.Fatalf("deleted profile still in use: %v", out)
	}
}

func TestTVProfileScreenTime(t *testing.T) {
	s, admin, tv := tvProfilesFixture(t)
	_, out := admin.do("POST", "/api/system/hdmi/profiles", map[string]any{"name": "Tom", "kids": true, "maxAge": 6, "dailyMinutes": 30})
	tom := out["id"].(string)
	if code, _ := tv.do("POST", "/api/tv/profile", map[string]any{"id": tom}); code != http.StatusOK {
		t.Fatal("Tom")
	}
	hub := hdmiRemoteHub
	hub.mu.Lock()
	oldK, oldS, oldSince := hub.kiosks, hub.state, hub.since
	hub.kiosks, hub.state, hub.since = 1, "menu", time.Now()
	hub.mu.Unlock()
	t.Cleanup(func() {
		hub.mu.Lock()
		hub.kiosks, hub.state, hub.since = oldK, oldS, oldSince
		hub.mu.Unlock()
	})
	// Today (the profile POST counts the day with the real clock), early
	// enough for the 70 minutes of ticks to stay within the day.
	y, mo, d := time.Now().Date()
	now := time.Date(y, mo, d, 0, 5, 0, 0, time.Local)
	tick := func(n int, state string) {
		hub.mu.Lock()
		if hub.state != state {
			hub.state, hub.since = state, now
		}
		hub.mu.Unlock()
		for i := 0; i < n; i++ {
			now = now.Add(20 * time.Second)
			s.tvProfileTick(now)
		}
	}
	tvSess.last = time.Time{}
	tick(1, "menu")
	// A long screen saver: "who is watching?" again.
	tick(91, "saver")
	if _, active := s.tvProfileViews(now); active != "" {
		t.Fatal("still Tom after 30 minutes of screen saver")
	}
	if code, _ := tv.do("POST", "/api/tv/profile", map[string]any{"id": tom}); code != http.StatusOK {
		t.Fatal("Tom again")
	}
	tick(1, "menu")
	// The screen saver does not count.
	tick(30, "saver")
	if l, _ := s.tvProfileViews(now); l[0].UsedMinutes != 0 {
		t.Fatalf("screen saver counted: %+v", l[0])
	}
	// 20 minutes of a film.
	tick(60, "playing")
	if l, _ := s.tvProfileViews(now); l[0].UsedMinutes != 20 || l[0].MinutesLeft != 10 {
		t.Fatalf("after 20 min: %+v", l[0])
	}
	// The time runs out: the profile closes and cannot be opened again today.
	tick(31, "playing")
	if l, active := s.tvProfileViews(now); !l[0].TimeUp || active != "" {
		t.Fatalf("time up: %+v active=%q", l[0], active)
	}
	if code, _ := tv.do("POST", "/api/tv/profile", map[string]any{"id": tom}); code != http.StatusConflict {
		t.Fatalf("Tom opens again: %d", code)
	}
	// The count is kept across a restart (a file of the data directory).
	tvSess = &tvSession{}
	if l, _ := s.tvProfileViews(now); !l[0].TimeUp {
		t.Fatalf("restart forgets the time used: %+v", l[0])
	}
	// The administrator gives the time back.
	if code, _ := admin.do("POST", "/api/system/hdmi/profiles/"+tom+"/reset-time", nil); code != http.StatusOK {
		t.Fatal("reset")
	}
	if l, _ := s.tvProfileViews(now); l[0].TimeUp || l[0].UsedMinutes != 0 {
		t.Fatalf("after reset: %+v", l[0])
	}
}

func TestTVKioskWrites(t *testing.T) {
	for _, c := range []struct {
		method, path string
		ok           bool
	}{
		{"POST", "/api/tv/profile", true},
		{"PUT", "/api/cinema/position", true},
		{"POST", "/api/hdmi/remote/play", false},
		{"DELETE", "/api/tv/profile", false},
		{"PUT", "/api/system/hdmi/profiles/x", false},
	} {
		if hdmiKioskWriteAllowed(c.method, c.path) != c.ok {
			t.Errorf("%s %s: want %v", c.method, c.path, c.ok)
		}
	}
}
