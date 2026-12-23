package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/gate"
	"strataos/internal/guests"
	"strataos/internal/network"
	"strataos/internal/store"
)

func guestsServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.guestsRoutes()
	s.authRoutes()
	oldG, oldL, oldR, oldM := guestsGroupsOf, guestsGroups, guestReads, guestMisses
	guestsGroupsOf = func(u string) []string {
		if u == "carl" {
			return []string{"famille"}
		}
		return nil
	}
	guestsGroups = func() []string { return []string{"famille"} }
	guestReads = &gate.RateLimiter{Burst: 1000, Every: time.Millisecond}
	guestMisses = &gate.RateLimiter{Burst: 10, Every: time.Hour}
	guestSeen.Lock()
	guestSeen.m = nil
	guestSeen.Unlock()
	t.Cleanup(func() { guestsGroupsOf, guestsGroups, guestReads, guestMisses = oldG, oldL, oldR, oldM })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c
}

// guestGet opens a guest page without any account, from ip.
func guestGet(s *Server, token, ip string, hdr map[string]string) (int, map[string]any) {
	r := httptest.NewRequest("GET", "https://"+testHost+"/api/g/"+token, nil)
	r.RemoteAddr = ip + ":40000"
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func aliceBook(t *testing.T, alice *jarClient) {
	t.Helper()
	code, out := alice.do("PUT", "/api/guests/homes/alice", map[string]any{
		"title": "Chez Alice", "instructions": "Coucher à 20 h.\nPas de bonbons.",
		"contacts": []map[string]string{{"name": "Alice", "phone": "+33 6 00 00 00 01"}, {"name": "Pédiatre", "phone": "01 23 45 67 89", "note": "Dr Martin"}},
		"wifi":     map[string]any{"mode": "manual", "ssid": "Maison", "password": "motdepasse-wifi"},
	})
	if code != http.StatusOK {
		t.Fatalf("book: %d %v", code, out)
	}
}

func givePass(t *testing.T, c *jarClient, body map[string]any) map[string]any {
	t.Helper()
	if _, ok := body["expires"]; !ok {
		body["expires"] = time.Now().Add(6 * time.Hour).Format(time.RFC3339)
	}
	code, out := c.do("POST", "/api/guests/passes", body)
	if code != http.StatusOK {
		t.Fatalf("pass: %d %v", code, out)
	}
	return out
}

func TestGuestPassFlow(t *testing.T) {
	s, c := guestsServer(t)
	alice, bob, admin := c["alice"], c["bob"], c["admin"]

	// No book yet: a pass cannot be given.
	if code, _ := alice.do("POST", "/api/guests/passes", map[string]any{"name": "Julie", "wifi": true, "expires": time.Now().Add(time.Hour)}); code != http.StatusBadRequest {
		t.Fatalf("pass without a book: %d", code)
	}
	aliceBook(t, alice)
	p := givePass(t, alice, map[string]any{"name": "Julie (babysitter)", "wifi": true, "contacts": true, "note": "Merci !"})
	tok, id := p["token"].(string), p["id"].(string)
	if !guests.ValidToken(tok) || id == "" || p["state"] != "active" || p["manage"] != true {
		t.Fatalf("pass view: %v", p)
	}

	// The guest sees what the pass shows, nothing else.
	code, g := guestGet(s, tok, "192.0.2.50", nil)
	if code != http.StatusOK {
		t.Fatalf("guest page: %d %v", code, g)
	}
	wifi, _ := g["wifi"].(map[string]any)
	if wifi == nil || wifi["ssid"] != "Maison" || wifi["password"] != "motdepasse-wifi" || !strings.HasPrefix(wifi["qr"].(string), "WIFI:T:WPA;S:Maison;") {
		t.Fatalf("wifi: %v", g)
	}
	if g["instructions"] != nil || len(g["contacts"].([]any)) != 2 || g["note"] != "Merci !" || g["title"] != "Chez Alice" {
		t.Fatalf("sections: %v", g)
	}
	for _, k := range []string{"token", "owner", "users", "groups", "id", "home", "visits", "createdBy"} {
		if _, ok := g[k]; ok {
			t.Errorf("guest view leaks %q: %v", k, g)
		}
	}

	// The opening is recorded on the pass and in the log, once per
	// address every 30 minutes.
	guestGet(s, tok, "192.0.2.50", nil)
	guestGet(s, tok, "192.0.2.51", nil)
	_, list := alice.do("GET", "/api/guests", nil)
	lp := list["passes"].([]any)[0].(map[string]any)
	if lp["opens"].(float64) != 2 || len(lp["visits"].([]any)) != 2 {
		t.Fatalf("visits: %v", lp)
	}
	logged := 0
	s.store.Read(func(st *store.State) {
		for _, e := range st.Events {
			if e.Category == "guests" && strings.Contains(e.Message, "opened from 192.0.2.5") {
				logged++
			}
		}
	})
	if logged != 2 {
		t.Fatalf("%d openings logged, want 2", logged)
	}

	// The token is not a NAS credential: it opens no other route.
	for _, h := range []map[string]string{{"Authorization": "Bearer " + tok}, {"Cookie": cookieName + "=" + tok}} {
		for _, path := range []string{"/api/guests", "/api/guests/settings", "/api/me"} {
			r := httptest.NewRequest("GET", "https://"+testHost+path, nil)
			for k, v := range h {
				r.Header.Set(k, v)
			}
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != http.StatusUnauthorized && w.Code != http.StatusNotFound {
				t.Errorf("%s with the guest token %v: %d", path, h, w.Code)
			}
		}
	}
	// Nor another pass's sub-routes or a modified token.
	if code, _ := guestGet(s, tok+"x", "192.0.2.60", nil); code != http.StatusGone {
		t.Fatalf("longer token: %d", code)
	}
	if code, _ := guestGet(s, strings.ToUpper(tok[:1])+strings.ToLower(tok[1:]), "192.0.2.60", nil); code == http.StatusOK && strings.ToUpper(tok[:1])+strings.ToLower(tok[1:]) != tok {
		t.Fatal("case-changed token accepted")
	}

	// Another account sees nothing of it and cannot change or revoke it.
	_, bl := bob.do("GET", "/api/guests", nil)
	if n := len(bl["passes"].([]any)); n != 0 {
		t.Fatalf("bob sees %d passes", n)
	}
	for _, h := range bl["homes"].([]any) {
		if h.(map[string]any)["owner"] != "bob" {
			t.Fatalf("bob sees the book of %v", h)
		}
	}
	for _, rq := range []struct{ m, p string }{
		{"PUT", "/api/guests/passes/" + id}, {"DELETE", "/api/guests/passes/" + id},
		{"PUT", "/api/guests/homes/alice"}, {"POST", "/api/guests/homes/alice/revoke"},
	} {
		body := map[string]any{"name": "pwned", "wifi": true, "expires": time.Now().Add(time.Hour)}
		if strings.Contains(rq.p, "/homes/") {
			body = map[string]any{"title": "pwned"}
		}
		if w := bob.req(rq.m, rq.p, body); w.Code != http.StatusNotFound {
			t.Errorf("bob %s %s: %d, want 404", rq.m, rq.p, w.Code)
		}
	}
	if code, _ := bob.do("POST", "/api/guests/passes", map[string]any{"home": "alice", "name": "x", "wifi": true, "expires": time.Now().Add(time.Hour)}); code != http.StatusNotFound {
		t.Fatalf("bob gives a pass on alice's book: %d", code)
	}

	// An administrator sees every pass, without its address, and may
	// revoke it.
	_, al := admin.do("GET", "/api/guests?all=1", nil)
	ap := al["passes"].([]any)[0].(map[string]any)
	if ap["token"] != "" || ap["manage"] != false || ap["name"] != "Julie (babysitter)" {
		t.Fatalf("admin view: %v", ap)
	}
	if code, _ := admin.do("DELETE", "/api/guests/passes/"+id, nil); code != http.StatusOK {
		t.Fatalf("admin revoke: %d", code)
	}
	if code, g := guestGet(s, tok, "192.0.2.50", nil); code != http.StatusGone || g["wifi"] != nil {
		t.Fatalf("revoked pass: %d %v", code, g)
	}
	// A revoked pass is not brought back by a change.
	if code, _ := alice.do("PUT", "/api/guests/passes/"+id, map[string]any{"name": "Julie", "wifi": true, "expires": time.Now().Add(time.Hour)}); code != http.StatusBadRequest {
		t.Fatalf("change a revoked pass: %d", code)
	}
}

func TestGuestPassEnds(t *testing.T) {
	s, c := guestsServer(t)
	alice := c["alice"]
	aliceBook(t, alice)
	p := givePass(t, alice, map[string]any{"name": "Papy", "instructions": true})
	tok, id := p["token"].(string), p["id"].(string)
	if code, g := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusOK || g["wifi"] != nil || g["instructions"] == "" {
		t.Fatalf("instructions only: %d %v", code, g)
	}
	// Expired.
	_ = s.store.Update(func(st *store.State) error { findPass(st, id).Expires = time.Now().Add(-time.Second); return nil })
	if code, _ := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusGone {
		t.Fatalf("expired: %d", code)
	}
	// Extended again by its giver: it works.
	if code, out := alice.do("PUT", "/api/guests/passes/"+id, map[string]any{"name": "Papy", "instructions": true, "expires": time.Now().Add(48 * time.Hour)}); code != http.StatusOK {
		t.Fatalf("extend: %d %v", code, out)
	}
	if code, _ := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusOK {
		t.Fatalf("extended: %d", code)
	}
	// Longer than allowed: refused.
	if code, _ := alice.do("PUT", "/api/guests/passes/"+id, map[string]any{"name": "Papy", "instructions": true, "expires": time.Now().Add(40 * 24 * time.Hour)}); code != http.StatusBadRequest {
		t.Fatalf("40 days: %d", code)
	}
	// Owner disabled: stops.
	_ = s.store.Update(func(st *store.State) error { st.User("alice").Disabled = true; return nil })
	if code, _ := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusGone {
		t.Fatalf("owner disabled: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error { st.User("alice").Disabled = false; return nil })
	// App turned off: stops, and the API refuses.
	if code, _ := c["admin"].do("PUT", "/api/guests/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("turn off")
	}
	if code, _ := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusGone {
		t.Fatalf("app off: %d", code)
	}
	if code, _ := alice.do("GET", "/api/guests", nil); code != http.StatusForbidden {
		t.Fatalf("app off, API: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/guests/settings", map[string]any{"off": false}); code != http.StatusForbidden {
		t.Fatalf("user changes the settings: %d", code)
	}
	_, _ = c["admin"].do("PUT", "/api/guests/settings", map[string]any{"off": false})
	// Revoke all.
	givePass(t, alice, map[string]any{"name": "Voisin", "contacts": true})
	if code, out := alice.do("POST", "/api/guests/homes/alice/revoke", nil); code != http.StatusOK || out["revoked"].(float64) != 2 {
		t.Fatalf("revoke all: %d %v", code, out)
	}
	if code, _ := guestGet(s, tok, "192.0.2.70", nil); code != http.StatusGone {
		t.Fatalf("after revoke all: %d", code)
	}
	// Account deleted: its book and passes go.
	s.guestsUserGone("alice")
	s.store.Read(func(st *store.State) {
		if len(st.GuestsApp.Homes) != 0 || len(st.GuestsApp.Passes) != 0 {
			t.Fatalf("left: %d books, %d passes", len(st.GuestsApp.Homes), len(st.GuestsApp.Passes))
		}
	})
}

func TestGuestTokenGuessing(t *testing.T) {
	s, _ := guestsServer(t)
	ip := "192.0.2.80"
	for i := 0; i < 10; i++ {
		if code, _ := guestGet(s, guests.NewToken(), ip, nil); code != http.StatusGone {
			t.Fatalf("miss %d: %d", i, code)
		}
	}
	if code, _ := guestGet(s, guests.NewToken(), ip, nil); code != http.StatusTooManyRequests {
		t.Fatalf("after 10 misses: %d", code)
	}
	// Another address is not affected; garbage never reaches a lookup.
	for _, bad := range []string{"..%2f..%2fetc", "a", strings.Repeat("A", 200)} {
		if code, _ := guestGet(s, bad, "192.0.2.81", nil); code != http.StatusGone {
			t.Fatalf("%q: %d", bad, code)
		}
	}
	// Page loads are rate limited per address.
	guestReads = &gate.RateLimiter{Burst: 3, Every: time.Hour}
	for i := 0; i < 3; i++ {
		guestGet(s, "x", "192.0.2.82", nil)
	}
	if code, _ := guestGet(s, "x", "192.0.2.82", nil); code != http.StatusTooManyRequests {
		t.Fatalf("rate limit: %d", code)
	}
}

func TestGuestBookRules(t *testing.T) {
	s, c := guestsServer(t)
	alice, carl, admin := c["alice"], c["carl"], c["admin"]
	// A user cannot give the NAS's hotspot.
	if code, _ := alice.do("PUT", "/api/guests/homes/alice", map[string]any{"wifi": map[string]any{"mode": "hotspot"}}); code != http.StatusBadRequest {
		t.Fatalf("user hotspot: %d", code)
	}
	// Sizes are bounded.
	if code, _ := alice.do("PUT", "/api/guests/homes/alice", map[string]any{"instructions": strings.Repeat("x", guests.MaxInstructions+1)}); code != http.StatusBadRequest {
		t.Fatalf("long instructions: %d", code)
	}
	// Nobody saves the book of another account.
	if code, _ := carl.do("PUT", "/api/guests/homes/alice", map[string]any{"title": "pwned"}); code != http.StatusNotFound {
		t.Fatalf("carl on alice: %d", code)
	}
	// Shared with the group "famille": carl may change it and give
	// passes, not change who it is shared with.
	aliceBook(t, alice)
	if code, out := alice.do("PUT", "/api/guests/homes/alice", map[string]any{"title": "Chez Alice", "groups": []string{"famille"}, "wifi": map[string]any{"mode": "manual", "ssid": "Maison", "password": "motdepasse-wifi"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/guests/homes/alice", map[string]any{"groups": []string{"inconnu"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}
	if code, out := carl.do("PUT", "/api/guests/homes/alice", map[string]any{"title": "Chez Alice et Carl", "users": []string{"bob"}, "groups": []string{}}); code != http.StatusOK || len(out["groups"].([]any)) != 1 || len(out["users"].([]any)) != 0 || out["mine"] != false {
		t.Fatalf("carl edits: %d %v", code, out)
	}
	p := givePass(t, carl, map[string]any{"home": "alice", "name": "Mamie", "contacts": true})
	if p["home"] != "alice" || p["createdBy"] != "carl" {
		t.Fatalf("carl's pass: %v", p)
	}
	// Only administrators give passes when the administrator says so
	// (revoking stays possible).
	_, _ = admin.do("PUT", "/api/guests/settings", map[string]any{"adminsOnly": true})
	if code, _ := alice.do("POST", "/api/guests/passes", map[string]any{"name": "x", "contacts": true, "expires": time.Now().Add(time.Hour)}); code != http.StatusForbidden {
		t.Fatalf("admins only: %d", code)
	}
	if code, _ := alice.do("DELETE", "/api/guests/passes/"+p["id"].(string), nil); code != http.StatusOK {
		t.Fatalf("revoke while admins only: %d", code)
	}
	_, _ = admin.do("PUT", "/api/guests/settings", map[string]any{"adminsOnly": false, "maxDays": 2})
	if code, _ := alice.do("POST", "/api/guests/passes", map[string]any{"name": "x", "contacts": true, "expires": time.Now().Add(3 * 24 * time.Hour)}); code != http.StatusBadRequest {
		t.Fatalf("over the max days: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/guests/settings", map[string]any{"maxDays": 9999}); code != http.StatusBadRequest {
		t.Fatalf("max days 9999: %d", code)
	}

	// The administrator's book gives the hotspot, read live (never stored
	// in the book), and only while it is on.
	_ = s.store.Update(func(st *store.State) error {
		st.Network = &network.Config{AP: &network.AP{Enabled: true, Iface: "wlan0", SSID: "Strata-Invites", PSK: "hotspot-secret", Guest: true}}
		return nil
	})
	if code, out := admin.do("PUT", "/api/guests/homes/admin", map[string]any{"title": "Maison", "wifi": map[string]any{"mode": "hotspot", "ssid": "x", "password": "stored?"}}); code != http.StatusOK {
		t.Fatalf("admin hotspot: %d %v", code, out)
	}
	s.store.Read(func(st *store.State) {
		if w := findHome(st, "admin").WiFi; w.Password != "" || w.SSID != "" {
			t.Fatalf("hotspot stored in the book: %+v", w)
		}
	})
	hp := givePass(t, admin, map[string]any{"name": "Invités", "wifi": true})
	code, g := guestGet(s, hp["token"].(string), "192.0.2.90", nil)
	if w, _ := g["wifi"].(map[string]any); code != http.StatusOK || w == nil || w["ssid"] != "Strata-Invites" || w["password"] != "hotspot-secret" {
		t.Fatalf("hotspot pass: %d %v", code, g)
	}
	_, al := admin.do("GET", "/api/guests", nil)
	if hs := al["hotspot"].(map[string]any); hs["ssid"] != "Strata-Invites" || hs["password"] != nil || hs["psk"] != nil {
		t.Fatalf("hotspot info: %v", hs)
	}
	_ = s.store.Update(func(st *store.State) error { st.Network.AP.Enabled = false; return nil })
	if _, g := guestGet(s, hp["token"].(string), "192.0.2.90", nil); g["wifi"] != nil {
		t.Fatalf("hotspot off still shown: %v", g)
	}
	// The users' view of /api/guests has no hotspot information.
	if _, ul := alice.do("GET", "/api/guests", nil); ul["hotspot"] != nil {
		t.Fatalf("user sees the hotspot: %v", ul["hotspot"])
	}
}

func TestGuestsConfigBackup(t *testing.T) {
	s, c := guestsServer(t)
	aliceBook(t, c["alice"])
	givePass(t, c["alice"], map[string]any{"name": "Julie", "wifi": true})
	books := s.guestsBackup()
	if len(books) != 1 || books[0].WiFi.Password != "motdepasse-wifi" {
		t.Fatalf("backup: %+v", books)
	}
	sec := s.guestsPlan(books, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != "same" {
		t.Fatalf("plan on the same NAS: %+v", sec)
	}
	s.guestsUserGone("alice")
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	if sec := s.guestsPlan(books, nil); sec.Items[0].Action != "create" {
		t.Fatalf("plan after: %+v", sec)
	}
	if sec := s.guestsPlan([]guests.Home{{Owner: "ghost"}}, nil); sec.Items[0].Action != "skip" {
		t.Fatalf("unknown account: %+v", sec)
	}
}
