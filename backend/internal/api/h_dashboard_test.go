package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/dashboard"
	"strataos/internal/hdmi"
	"strataos/internal/lists"
	"strataos/internal/store"
)

// dashboardServer: the lists fixture (alice and marie in "famille", bob
// alone, an administrator) with passwords, the dashboard and three lists
// shown on the TV: alice's private one, marie's shared with the family,
// bob's private one.
func dashboardServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s, c := listsServer(t)
	s.dashboardRoutes()
	hash, _ := hashPassword("Alice-Pass-1")
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range st.Users {
			u.PasswordHash = hash
		}
		return nil
	})
	now := time.Now()
	day := now.Format(lists.DateLayout)
	err := s.lists().Update(func(d *lists.Data) ([]string, error) {
		d.Lists = append(d.Lists,
			&lists.List{ID: "la", Name: "Courses Alice", Kind: lists.KindShopping, Owner: "alice", TV: true, Share: lists.Share{Mode: lists.SharePrivate}, Items: []*lists.Item{{ID: "1", Text: "Pain"}}},
			&lists.List{ID: "lm", Name: "Maison", Kind: lists.KindTasks, Owner: "marie", TV: true, Share: lists.Share{Mode: lists.ShareGroup, Group: "famille"}, Items: []*lists.Item{{ID: "2", Text: "Poubelles", Due: day}}},
			&lists.List{ID: "lb", Name: "Courses Bob", Kind: lists.KindShopping, Owner: "bob", TV: true, Share: lists.Share{Mode: lists.SharePrivate}, Items: []*lists.Item{{ID: "3", Text: "Bière"}}},
			&lists.List{ID: "ln", Name: "Pas sur la TV", Kind: lists.KindShopping, Owner: "alice", Share: lists.Share{Mode: lists.SharePrivate}, Items: []*lists.Item{{ID: "4", Text: "Cadeau"}}},
		)
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}

type dashOut struct {
	Sections []string             `json:"sections"`
	Kids     bool                 `json:"kids"`
	Wall     bool                 `json:"wall"`
	User     string               `json:"user"`
	Shopping []dashboard.ShopList `json:"shopping"`
	Tasks    []dashboard.Task     `json:"tasks"`
	Status   string               `json:"status"`
}

func decodeDash(t *testing.T, code int, body []byte) dashOut {
	t.Helper()
	if code != http.StatusOK {
		t.Fatalf("dashboard: %d %s", code, body)
	}
	var d dashOut
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func shopNames(d dashOut) string {
	var n []string
	for _, l := range d.Shopping {
		n = append(n, l.Name)
	}
	return strings.Join(n, ",")
}

func TestDashboardShowsOnlyWhatTheAccountMaySee(t *testing.T) {
	_, c := dashboardServer(t)
	w := c["alice"].req("GET", "/api/tv/dashboard", nil)
	d := decodeDash(t, w.Code, w.Body.Bytes())
	if shopNames(d) != "Courses Alice" || len(d.Tasks) != 1 || d.Tasks[0].Text != "Poubelles" || d.User != "alice" || d.Kids || d.Wall {
		t.Fatalf("alice: %+v", d)
	}
	if strings.Contains(w.Body.String(), "Cadeau") || strings.Contains(w.Body.String(), "Bière") {
		t.Fatalf("alice sees too much: %s", w.Body)
	}
	w = c["bob"].req("GET", "/api/tv/dashboard", nil)
	d = decodeDash(t, w.Code, w.Body.Bytes())
	if shopNames(d) != "Courses Bob" || len(d.Tasks) != 0 {
		t.Fatalf("bob: %+v", d)
	}
	// An administrator does not see the others' private lists either.
	w = c["admin"].req("GET", "/api/tv/dashboard", nil)
	if d = decodeDash(t, w.Code, w.Body.Bytes()); len(d.Shopping) != 0 || len(d.Tasks) != 0 {
		t.Fatalf("admin: %+v", d)
	}
}

func TestDashboardSettings(t *testing.T) {
	_, c := dashboardServer(t)
	if code, out := c["alice"].do("GET", "/api/dashboard/settings", nil); code != http.StatusOK || out["off"] != false {
		t.Fatalf("read: %d %v", code, out)
	}
	if code, _ := c["alice"].do("PUT", "/api/dashboard/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("a user changed the settings: %d", code)
	}
	if code, _ := c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"hidden": []string{"nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown part accepted: %d", code)
	}
	if code, out := c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"hidden": []string{"weather", "lists"}}); code != http.StatusOK {
		t.Fatalf("save: %d %v", code, out)
	}
	w := c["alice"].req("GET", "/api/tv/dashboard", nil)
	d := decodeDash(t, w.Code, w.Body.Bytes())
	if slices.Contains(d.Sections, "lists") || slices.Contains(d.Sections, "weather") || len(d.Shopping) != 0 {
		t.Fatalf("hidden parts still shown: %+v", d)
	}
	if code, _ := c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("turn off")
	}
	if code, _ := c["alice"].do("GET", "/api/tv/dashboard", nil); code != http.StatusForbidden {
		t.Fatalf("app off still answers: %d", code)
	}
	if code, out := c["alice"].do("GET", "/api/ui", nil); code == http.StatusOK && out["appsOff"] != nil && !strings.Contains(strings.Join(toStrings(out["appsOff"]), ","), "dashboard") {
		t.Fatalf("appsOff: %v", out["appsOff"])
	}
}

func toStrings(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

func TestDashboardWallScreen(t *testing.T) {
	s, c := dashboardServer(t)
	bob := c["bob"]
	if code, _ := bob.do("POST", "/api/dashboard/screens", map[string]any{"name": "Cuisine", "password": "wrong"}); code != http.StatusBadRequest {
		t.Fatalf("wrong password accepted: %d", code)
	}
	if code, _ := bob.do("POST", "/api/dashboard/screens", map[string]any{"name": " \n ", "password": "Alice-Pass-1"}); code != http.StatusBadRequest {
		t.Fatalf("empty name accepted: %d", code)
	}
	code, out := bob.do("POST", "/api/dashboard/screens", map[string]any{"name": "Cuisine", "password": "Alice-Pass-1"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	tok, _ := out["token"].(string)
	id := out["screen"].(map[string]any)["id"].(string)
	if !dashboard.WellFormed(tok) {
		t.Fatalf("token %q", tok)
	}
	var stored string
	s.store.Read(func(st *store.State) { b, _ := json.Marshal(st.DashboardApp); stored = string(b) })
	if strings.Contains(stored, tok) {
		t.Fatal("the token itself is stored")
	}

	// The tablet sees bob's dashboard, and nothing else of the API.
	w := tokenReq(t, s, "GET", "/api/tv/dashboard", tok, nil)
	d := decodeDash(t, w.Code, w.Body.Bytes())
	if !d.Wall || d.User != "bob" || shopNames(d) != "Courses Bob" {
		t.Fatalf("wall: %+v", d)
	}
	for _, p := range []string{"/api/lists", "/api/dashboard/screens", "/api/dashboard/settings", "/api/tv/lists"} {
		if w := tokenReq(t, s, "GET", p, tok, nil); w.Code != http.StatusForbidden {
			t.Errorf("wall GET %s: %d", p, w.Code)
		}
	}
	if w := tokenReq(t, s, "POST", "/api/dashboard/screens", tok, map[string]any{"name": "x", "password": "Alice-Pass-1"}); w.Code != http.StatusForbidden {
		t.Errorf("wall made a screen: %d", w.Code)
	}
	if w := tokenReq(t, s, "PUT", "/api/dashboard/settings", tok, map[string]any{"off": true}); w.Code != http.StatusForbidden {
		t.Errorf("wall changed settings: %d", w.Code)
	}
	if w := tokenReq(t, s, "GET", "/api/tv/dashboard", dashboard.TokenPrefix+strings.Repeat("0", 64), nil); w.Code != http.StatusUnauthorized {
		t.Errorf("unknown token: %d", w.Code)
	}

	// Others neither see nor revoke it.
	if code, out := c["alice"].do("GET", "/api/dashboard/screens", nil); code != http.StatusOK || strings.Contains(c["alice"].req("GET", "/api/dashboard/screens", nil).Body.String(), id) {
		t.Fatalf("alice sees bob's screens: %d %v", code, out)
	}
	if code, _ := c["alice"].do("DELETE", "/api/dashboard/screens/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("alice revoked bob's screen: %d", code)
	}
	if code, _ := c["admin"].do("DELETE", "/api/dashboard/screens/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("admin revoked bob's screen as his own: %d", code)
	}
	if !strings.Contains(bob.req("GET", "/api/dashboard/screens", nil).Body.String(), "Cuisine") {
		t.Fatal("bob's list")
	}

	// Turned off: the link stops; on again: it works again.
	_, _ = c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"off": true})
	if w := tokenReq(t, s, "GET", "/api/tv/dashboard", tok, nil); w.Code != http.StatusUnauthorized {
		t.Errorf("app off: %d", w.Code)
	}
	_, _ = c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"off": false})

	// Revoked: refused.
	if code, _ := bob.do("DELETE", "/api/dashboard/screens/"+id, nil); code != http.StatusOK {
		t.Fatalf("revoke: %d", code)
	}
	if w := tokenReq(t, s, "GET", "/api/tv/dashboard", tok, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token: %d", w.Code)
	}
}

func TestDashboardWallAdminActsAsUser(t *testing.T) {
	s, c := dashboardServer(t)
	code, out := c["admin"].do("POST", "/api/dashboard/screens", map[string]any{"name": "Salon", "password": "Alice-Pass-1"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	tok := out["token"].(string)
	if w := tokenReq(t, s, "PUT", "/api/dashboard/settings", tok, map[string]any{"off": true}); w.Code != http.StatusForbidden {
		t.Fatalf("admin wall reached an admin route: %d", w.Code)
	}
	s.dashboardUserGone("admin")
	if w := tokenReq(t, s, "GET", "/api/tv/dashboard", tok, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("deleted account's screen: %d", w.Code)
	}
}

func TestDashboardWallDisabledAccount(t *testing.T) {
	s, c := dashboardServer(t)
	_, out := c["bob"].do("POST", "/api/dashboard/screens", map[string]any{"name": "Cuisine", "password": "Alice-Pass-1"})
	tok := out["token"].(string)
	_ = s.store.Update(func(st *store.State) error { st.User("bob").Disabled = true; return nil })
	if w := tokenReq(t, s, "GET", "/api/tv/dashboard", tok, nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled account: %d", w.Code)
	}
}

func TestDashboardWallLimit(t *testing.T) {
	_, c := dashboardServer(t)
	for i := range dashboard.MaxScreens {
		if code, out := c["marie"].do("POST", "/api/dashboard/screens", map[string]any{"name": "S" + string(rune('a'+i)), "password": "Alice-Pass-1"}); code != http.StatusOK {
			t.Fatalf("screen %d: %d %v", i, code, out)
		}
	}
	if code, _ := c["marie"].do("POST", "/api/dashboard/screens", map[string]any{"name": "one more", "password": "Alice-Pass-1"}); code != http.StatusBadRequest {
		t.Fatalf("limit: %d", code)
	}
}

// The TV: the kiosk acts as the TV's account; a kids profile (or no
// profile chosen yet) does not see the state of the NAS.
func TestDashboardTVProfiles(t *testing.T) {
	tvSess = &tvSession{}
	t.Cleanup(func() { tvSess = &tvSession{} })
	s, c := dashboardServer(t)
	s.hdmiRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "tv", Role: "user"})
		st.HDMI.Account = "tv"
		return nil
	})
	tok, err := hdmi.EnsureToken(s.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	tv := kioskClient{t: t, s: s, tok: tok}
	get := func() dashOut {
		t.Helper()
		code, out := tv.do("GET", "/api/tv/dashboard", nil)
		b, _ := json.Marshal(out)
		return decodeDash(t, code, b)
	}
	// No profiles: the whole dashboard, as the TV account (not alice's lists).
	d := get()
	if d.User != "tv" || d.Kids || !slices.Contains(d.Sections, "status") || len(d.Shopping) != 0 {
		t.Fatalf("no profiles: %+v", d)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.TVProfiles.List = []store.TVProfile{{ID: "p1", Name: "Papa"}, {ID: "k1", Name: "Léa", Kids: true, MaxAge: 10}}
		return nil
	})
	if d = get(); !d.Kids || slices.Contains(d.Sections, "status") {
		t.Fatalf("no profile chosen yet: %+v", d)
	}
	tvSess.mu.Lock()
	tvSess.active = "k1"
	tvSess.mu.Unlock()
	if d = get(); !d.Kids || slices.Contains(d.Sections, "status") || !slices.Contains(d.Sections, "agenda") {
		t.Fatalf("kids profile: %+v", d)
	}
	_, _ = c["admin"].do("PUT", "/api/dashboard/settings", map[string]any{"kidsHidden": []string{"photos", "agenda"}})
	if d = get(); !slices.Contains(d.Sections, "status") || slices.Contains(d.Sections, "photos") || slices.Contains(d.Sections, "agenda") {
		t.Fatalf("kids profile, chosen parts: %+v", d)
	}
	tvSess.mu.Lock()
	tvSess.active = "p1"
	tvSess.mu.Unlock()
	if d = get(); d.Kids || len(d.Sections) != len(dashboard.Sections) {
		t.Fatalf("adult profile: %+v", d)
	}
	// The kiosk may not make a wall screen nor change the settings.
	if code, _ := tv.do("POST", "/api/dashboard/screens", map[string]any{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("kiosk made a screen: %d", code)
	}
}

// A slideshow photo of an album the caller does not see is "not found".
func TestDashboardPhotoRefused(t *testing.T) {
	s, c := dashboardServer(t)
	s.albumRoutes()
	oldG := albumUserGroups
	albumUserGroups = listGroupsOf
	t.Cleanup(func() { albumUserGroups = oldG })
	_ = s.store.Update(func(st *store.State) error {
		st.Photos.Albums = append(st.Photos.Albums,
			&store.Album{ID: "fam", Name: "Vacances", Owner: "alice", Items: []string{"/srv/a.jpg"}, Members: []store.AlbumMember{{Name: "famille", Group: true, Role: store.AlbumView}}},
			&store.Album{ID: "own", Name: "Privé", Owner: "alice", Items: []string{"/srv/b.jpg"}},
		)
		return nil
	})
	if got := s.dashboardAlbums("marie"); len(got) != 1 || got[0].ID != "fam" {
		t.Fatalf("marie's family albums: %v", got)
	}
	if got := s.dashboardAlbums("bob"); len(got) != 0 {
		t.Fatalf("bob's family albums: %v", got)
	}
	if got := s.dashboardAlbums("alice"); len(got) != 1 {
		t.Fatalf("alice: a private album is not a family album: %v", got)
	}
	for _, q := range []string{"?album=fam&path=/srv/a.jpg", "?album=own&path=/srv/b.jpg", "?album=fam&path=/etc/passwd", "?album=nope&path=/srv/a.jpg"} {
		if w := c["bob"].req("GET", "/api/tv/dashboard/photo"+q, nil); w.Code != http.StatusNotFound {
			t.Errorf("bob %s: %d", q, w.Code)
		}
	}
	if w := c["marie"].req("GET", "/api/tv/dashboard/photo?album=own&path=/srv/b.jpg", nil); w.Code != http.StatusNotFound {
		t.Errorf("marie, private album: %d", w.Code)
	}
}
