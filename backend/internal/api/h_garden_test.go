package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/garden"
	"strataos/internal/store"
)

func gardenServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.gardenRoutes()
	oldG, oldL, oldN := gardenGroupsOf, gardenGroups, gardenNow
	gardenGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	gardenGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { gardenGroupsOf, gardenGroups, gardenNow = oldG, oldL, oldN })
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

func gardenRaw(c *jarClient, path string, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://"+c.host+path, strings.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

// A tiny PNG (signature and header are enough for the type check).
const gardenPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"

func TestGardenAccess(t *testing.T) {
	_, c := gardenServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, p := alice.do("POST", "/api/garden/plants", map[string]any{"name": "Monstera <b>", "place": "Salon", "waterEvery": 7})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, p)
	}
	id := p["id"].(string)
	if p["mine"] != true || p["name"] != "Monstera <b>" || p["water"].(map[string]any)["next"] == "" {
		t.Fatalf("view: %v", p)
	}
	if w := gardenRaw(alice, "/api/garden/plants/"+id+"/photos", gardenPNG); w.Code != http.StatusOK {
		t.Fatalf("photo: %d %s", w.Code, w.Body)
	}
	if w := gardenRaw(alice, "/api/garden/plants/"+id+"/photos", "<svg onload=alert(1)>"); w.Code != http.StatusBadRequest {
		t.Fatalf("svg photo: %d", w.Code)
	}
	_, p = alice.do("GET", "/api/garden/plants/"+id, nil)
	pid := p["photos"].([]any)[0].(map[string]any)["id"].(string)
	code, e := alice.do("POST", "/api/garden/journal", map[string]any{"text": "Nouvelle feuille", "plant": id})
	if code != http.StatusOK {
		t.Fatalf("entry: %d %v", code, e)
	}
	eid := e["id"].(string)

	// Private: nobody else reads, changes, deletes or sees it — not even an
	// administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/garden/plants/" + id}, {"PUT", "/api/garden/plants/" + id}, {"DELETE", "/api/garden/plants/" + id},
			{"PUT", "/api/garden/plants/" + id + "/share"}, {"POST", "/api/garden/plants/" + id + "/done"},
			{"PUT", "/api/garden/plants/" + id + "/cover"}, {"GET", "/api/garden/plants/" + id + "/photos/" + pid},
			{"DELETE", "/api/garden/plants/" + id + "/photos/" + pid},
			{"PUT", "/api/garden/journal/" + eid}, {"DELETE", "/api/garden/journal/" + eid}, {"PUT", "/api/garden/journal/" + eid + "/share"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "text": "pwned", "users": []string{name}, "photo": pid, "care": "water"}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := gardenRaw(cl, "/api/garden/plants/"+id+"/photos", gardenPNG); w.Code != http.StatusNotFound {
			t.Errorf("%s photo upload: %d", name, w.Code)
		}
		if code, _ := cl.do("POST", "/api/garden/journal", map[string]any{"text": "x", "plant": id}); code != http.StatusNotFound {
			t.Errorf("%s writes about the plant: %d", name, code)
		}
		_, l := cl.do("GET", "/api/garden", nil)
		if n := len(l["plants"].([]any)); n != 0 {
			t.Errorf("%s sees %d plants", name, n)
		}
		_, j := cl.do("GET", "/api/garden/journal", nil)
		if n := len(j["entries"].([]any)); n != 0 {
			t.Errorf("%s reads %d entries", name, n)
		}
	}

	// Shared with the family group, to see only.
	if code, r := alice.do("PUT", "/api/garden/plants/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, r)
	}
	if code, _ := alice.do("PUT", "/api/garden/plants/"+id+"/share", map[string]any{"groups": []string{"inconnu"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/garden/plants/"+id+"/share", map[string]any{"users": []string{"mallory"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown user: %d", code)
	}
	code, rb := bob.do("GET", "/api/garden/plants/"+id, nil)
	if code != http.StatusOK || rb["canEdit"] != false || len(rb["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob reads: %d %v", code, rb)
	}
	if w := bob.req("GET", "/api/garden/plants/"+id+"/photos/"+pid+"?thumb=1", nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("bob's photo: %d %v", w.Code, w.Header())
	}
	if code, _ := bob.do("POST", "/api/garden/plants/"+id+"/done", map[string]any{"care": "water"}); code != http.StatusForbidden {
		t.Fatalf("read-only waters: %d", code)
	}
	if _, j := bob.do("GET", "/api/garden/journal", nil); len(j["entries"].([]any)) != 1 {
		t.Fatalf("bob reads the plant's journal: %v", j)
	}
	if code, _ := bob.do("PUT", "/api/garden/journal/"+eid, map[string]any{"text": "x"}); code != http.StatusForbidden {
		t.Fatalf("bob changes alice's entry: %d", code)
	}
	if code, _ := carl.do("GET", "/api/garden/plants/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl (not in the group): %d", code)
	}

	// Looked after together.
	_, _ = alice.do("PUT", "/api/garden/plants/"+id+"/share", map[string]any{"groups": []string{"famille"}, "edit": true})
	code, rb = bob.do("POST", "/api/garden/plants/"+id+"/done", map[string]any{"care": "water"})
	if code != http.StatusOK || rb["water"].(map[string]any)["lastBy"] != "bob" {
		t.Fatalf("bob waters: %d %v", code, rb)
	}
	if code, _ := bob.do("POST", "/api/garden/plants/"+id+"/done", map[string]any{"care": "water", "date": "2999-01-01"}); code != http.StatusBadRequest {
		t.Fatalf("future: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/garden/plants/"+id, map[string]any{"rev": 1, "notes": "x"}); code != http.StatusConflict {
		t.Fatalf("stale: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/garden/plants/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/garden/plants/"+id+"/share", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("bob reshares: %d", code)
	}
	if code, _ := alice.do("POST", "/api/garden/plants", map[string]any{"name": strings.Repeat("x", 101)}); code != http.StatusBadRequest {
		t.Fatalf("long name: %d", code)
	}
	if w := alice.req("POST", "/api/garden/journal", map[string]any{"text": strings.Repeat("x", garden.MaxBody)}); w.Code != http.StatusBadRequest {
		t.Fatalf("huge body: %d", w.Code)
	}
	if code, _ := alice.do("DELETE", "/api/garden/plants/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestGardenSettingsAndOff(t *testing.T) {
	s, c := gardenServer(t)
	alice, admin := c["alice"], c["admin"]
	if code, _ := alice.do("GET", "/api/garden/settings", nil); code != http.StatusForbidden {
		t.Fatalf("user reads the settings: %d", code)
	}
	if code, r := admin.do("PUT", "/api/garden/settings", map[string]any{"photoMb": 500}); code != http.StatusBadRequest {
		t.Fatalf("bad value: %d %v", code, r)
	}
	if code, r := admin.do("PUT", "/api/garden/settings", map[string]any{"off": true}); code != http.StatusOK || r["off"] != true || r["photoMb"].(float64) != 15 {
		t.Fatalf("off: %d %v", code, r)
	}
	if code, _ := alice.do("GET", "/api/garden", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if ui := s.uiInfo(false); len(ui.AppsOff) != 1 || ui.AppsOff[0] != "garden" {
		t.Fatalf("appsOff: %v", ui.AppsOff)
	}
	_, _ = admin.do("PUT", "/api/garden/settings", map[string]any{"off": false, "quotaMb": 1})
	code, p := alice.do("POST", "/api/garden/plants", map[string]any{"name": "Rose"})
	if code != http.StatusOK {
		t.Fatalf("%d", code)
	}
	big := gardenPNG + strings.Repeat("x", 1<<20)
	if w := gardenRaw(alice, "/api/garden/plants/"+p["id"].(string)+"/photos", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over quota: %d %s", w.Code, w.Body)
	}
	// Preferences.
	code, pr := alice.do("PUT", "/api/garden/prefs", map[string]any{"veggies": []string{"tomato", "carrot"}, "noRemind": true})
	if code != http.StatusOK || len(pr["veggies"].([]any)) != 2 {
		t.Fatalf("prefs: %d %v", code, pr)
	}
	_, g := alice.do("GET", "/api/garden", nil)
	if g["prefs"].(map[string]any)["noRemind"] != true {
		t.Fatalf("prefs read: %v", g["prefs"])
	}
	if code, _ := alice.do("PUT", "/api/garden/prefs", map[string]any{"veggies": []string{"../x"}}); code != http.StatusBadRequest {
		t.Fatalf("bad veggie: %d", code)
	}
}

func TestGardenReminders(t *testing.T) {
	s, c := gardenServer(t)
	alice := c["alice"]
	if code, _ := alice.do("POST", "/api/garden/plants", map[string]any{"name": "Basilic", "waterEvery": 2, "waterLast": "2026-06-01"}); code != http.StatusOK {
		t.Fatal(code)
	}
	at := func(s string) time.Time { t, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return t }
	if rm := s.gardenRemind(at("2026-06-10 07:00")); len(rm) != 0 {
		t.Fatalf("before 9: %v", rm)
	}
	rm := s.gardenRemind(at("2026-06-10 09:10"))
	if len(rm) != 1 || rm[0].User != "alice" {
		t.Fatalf("reminders: %+v", rm)
	}
	if got := gardenReminderText("en", rm[0]); got != "To water: Basilic" {
		t.Fatalf("text: %q", got)
	}
	if rm := s.gardenRemind(at("2026-06-10 15:00")); len(rm) != 0 {
		t.Fatalf("twice: %v", rm)
	}
	many := garden.Reminder{User: "x"}
	for _, n := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		many.Items = append(many.Items, garden.ReminderItem{Name: n, Cares: []garden.CareKind{garden.Water, garden.Repot}})
	}
	if got := gardenReminderText("en", many); got != "To water: a, b, c, d, e, 2 more · To repot: a, b, c, d, e, 2 more" {
		t.Fatalf("text: %q", got)
	}
}

func TestGardenConfigBackup(t *testing.T) {
	s, c := gardenServer(t)
	alice := c["alice"]
	_, p := alice.do("POST", "/api/garden/plants", map[string]any{"name": "Olivier", "repotEvery": 24})
	_, _ = alice.do("POST", "/api/garden/journal", map[string]any{"text": "Taillé", "plant": p["id"]})
	b := s.gardenBackup()
	if b == nil || len(b.Plants) != 1 || len(b.Entries) != 1 {
		t.Fatalf("backup: %+v", b)
	}
	sec := s.gardenPlan(b, &confbackup.Config{})
	if len(sec.Items) != 2 || sec.Items[0].Action != confbackup.Same {
		t.Fatalf("plan: %+v", sec)
	}
	b.Plants[0].Owner = "ghost"
	b.Plants[0].ID = "0123456789abcdef"
	if sec := s.gardenPlan(b, &confbackup.Config{}); sec.Items[0].Action != confbackup.Skip {
		t.Fatalf("unknown owner: %+v", sec.Items[0])
	}
}
