package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/pets"
	"strataos/internal/store"
)

func petsServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.petsRoutes()
	oldOf, oldAll := petGroupsOf, petAllGroups
	petGroupsOf = func(u string) []string {
		switch u {
		case "alice", "marie":
			return []string{"famille"}
		}
		return []string{}
	}
	petAllGroups = func() ([]accounts.Group, error) {
		return []accounts.Group{{Name: "famille", Members: []string{"alice", "marie"}}, {Name: "travail", Members: []string{"bob"}}}, nil
	}
	t.Cleanup(func() { petGroupsOf, petAllGroups = oldOf, oldAll })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		for _, u := range []string{"alice", "marie", "bob"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user", FullName: strings.ToUpper(u[:1]) + u[1:] + " Martin"})
		}
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"admin", "alice", "marie", "bob"} {
		role := "user"
		if u == "admin" {
			role = "admin"
		}
		c[u] = albumClient(t, s, u, role)
	}
	return s, c
}

func petList(t *testing.T, c *jarClient) []map[string]any {
	t.Helper()
	w := c.req("GET", "/api/pets", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/pets: %d %s", w.Code, w.Body)
	}
	var out []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func newPet(t *testing.T, c *jarClient, body map[string]any) string {
	t.Helper()
	code, out := c.do("POST", "/api/pets", body)
	if code != http.StatusOK {
		t.Fatalf("create pet: %d %v", code, out)
	}
	return out["id"].(string)
}

func TestPetsAuthorization(t *testing.T) {
	_, c := petsServer(t)
	alice, marie, bob, admin := c["alice"], c["marie"], c["bob"], c["admin"]
	id := newPet(t, alice, map[string]any{"name": "Rex", "species": "dog"})
	code, out := alice.do("POST", "/api/pets/"+id+"/vaccines", map[string]any{"name": "Rage", "date": "2026-03-01", "next": "2027-03-01"})
	if code != http.StatusOK {
		t.Fatalf("vaccine: %d %v", code, out)
	}
	vid := out["id"].(string)

	// Private: nobody else sees it, not even an administrator; every route
	// answers "not found".
	calls := [][2]string{
		{"GET", "/api/pets/" + id}, {"PUT", "/api/pets/" + id}, {"DELETE", "/api/pets/" + id},
		{"POST", "/api/pets/" + id + "/vaccines"}, {"PUT", "/api/pets/" + id + "/vaccines/" + vid}, {"DELETE", "/api/pets/" + id + "/vaccines/" + vid},
		{"POST", "/api/pets/" + id + "/visits"}, {"POST", "/api/pets/" + id + "/treatments"}, {"POST", "/api/pets/" + id + "/reminders"},
		{"POST", "/api/pets/" + id + "/weights"}, {"POST", "/api/pets/" + id + "/link"}, {"DELETE", "/api/pets/" + id + "/link"},
		{"GET", "/api/pets/" + id + "/sheet"}, {"GET", "/api/pets/" + id + "/photo"}, {"POST", "/api/pets/" + id + "/photo"},
		{"DELETE", "/api/pets/" + id + "/photo"}, {"DELETE", "/api/pets/" + id + "/weights/2026-01-01"},
	}
	body := map[string]any{"name": "x", "date": "2026-01-01", "kg": 3, "days": 3, "text": "x", "due": "2026-01-01", "purpose": "x"}
	for _, who := range []*jarClient{marie, bob, admin} {
		if l := petList(t, who); len(l) != 0 {
			t.Fatalf("private pet seen: %v", l)
		}
		for _, call := range calls {
			if code, _ := who.do(call[0], call[1], body); code != http.StatusNotFound {
				t.Fatalf("%s %s by another account: %d, want 404", call[0], call[1], code)
			}
		}
	}
	if up := petUpcomingOf(t, bob); len(up) != 0 {
		t.Fatalf("upcoming of another account: %v", up)
	}

	// Shared with the group: marie writes in the record but neither
	// shares, makes the guest link nor deletes; bob still sees nothing.
	if code, out := alice.do("PUT", "/api/pets/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if l := petList(t, marie); len(l) != 1 || l[0]["mine"] != false {
		t.Fatalf("marie's pets: %v", l)
	}
	if code, out := marie.do("POST", "/api/pets/"+id+"/weights", map[string]any{"date": "2026-06-01", "kg": 12.5}); code != http.StatusOK {
		t.Fatalf("marie weighs: %d %v", code, out)
	}
	for _, call := range [][3]string{{"PUT", "/api/pets/" + id, `{"share":{"mode":"all"}}`}, {"POST", "/api/pets/" + id + "/link", `{"days":3}`}, {"DELETE", "/api/pets/" + id, ``}} {
		var b any
		_ = json.Unmarshal([]byte(call[2]), &b)
		if code, _ := marie.do(call[0], call[1], b); code != http.StatusForbidden {
			t.Fatalf("%s %s by a member: %d, want 403", call[0], call[1], code)
		}
	}
	if code, out := marie.do("GET", "/api/pets/"+id, nil); code != http.StatusOK || out["link"] != nil {
		t.Fatalf("marie reads: %d %v", code, out)
	}
	if l := petList(t, bob); len(l) != 0 {
		t.Fatal("bob sees a pet of the group famille")
	}
	// A group the owner is not in cannot be chosen; unknown people neither.
	if code, _ := alice.do("PUT", "/api/pets/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "travail"}}); code != http.StatusBadRequest {
		t.Fatalf("group travail: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/pets/"+id, map[string]any{"share": map[string]any{"mode": "people", "users": []string{"ghost"}}}); code != http.StatusBadRequest {
		t.Fatalf("unknown person: %d", code)
	}
}

func petUpcomingOf(t *testing.T, c *jarClient) []map[string]any {
	t.Helper()
	w := c.req("GET", "/api/pets/upcoming?days=400", nil)
	var out []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestPetsRecords(t *testing.T) {
	_, c := petsServer(t)
	alice := c["alice"]
	id := newPet(t, alice, map[string]any{"name": " Mimi ", "species": "cat", "birth": "2020-04-01",
		"food": map[string]any{"what": "Croquettes", "amount": "40 g", "times": []string{"19:00", "08:00", "08:00"}}})

	// Refusals: bad values never reach the file.
	for _, bad := range []struct {
		path string
		body map[string]any
	}{
		{"/api/pets", map[string]any{"name": "X", "species": "dragon"}},
		{"/api/pets", map[string]any{"name": "", "species": "cat"}},
		{"/api/pets", map[string]any{"name": strings.Repeat("a", 61)}},
		{"/api/pets/" + id + "/vaccines", map[string]any{"name": "Typhus", "date": "2026-05-01", "next": "2026-04-01"}},
		{"/api/pets/" + id + "/treatments", map[string]any{"name": "Pill", "repeat": map[string]any{"every": 2, "unit": "year"}}},
		{"/api/pets/" + id + "/weights", map[string]any{"date": "2026-01-01", "kg": -2}},
		{"/api/pets/" + id + "/weights", map[string]any{"date": "2999-01-01", "kg": 2}},
		{"/api/pets/" + id + "/reminders", map[string]any{"text": "x", "due": "nope"}},
		{"/api/pets/" + id + "/link", map[string]any{"days": 365}},
	} {
		if code, out := alice.do("POST", bad.path, bad.body); code != http.StatusBadRequest {
			t.Fatalf("POST %s %v: %d %v, want 400", bad.path, bad.body, code, out)
		}
	}

	today := time.Now().Format(pets.DateLayout)
	code, out := alice.do("POST", "/api/pets/"+id+"/treatments", map[string]any{"name": "Vermifuge", "dose": "1 cp", "repeat": map[string]any{"every": 3, "unit": "month"}, "next": today})
	if code != http.StatusOK {
		t.Fatalf("treatment: %d %v", code, out)
	}
	tid := out["id"].(string)
	if code, out := alice.do("POST", "/api/pets/"+id+"/treatments/"+tid+"/given", nil); code != http.StatusOK || out["next"] == today || out["last"] != today || out["lastBy"] != "alice" {
		t.Fatalf("given: %d %v", code, out)
	}
	code, out = alice.do("POST", "/api/pets/"+id+"/visits", map[string]any{"date": "2026-02-01", "purpose": "Checkup", "notes": "<script>alert(1)</script>", "cost": "45 €"})
	if code != http.StatusOK || out["purpose"] != "Checkup" {
		t.Fatalf("visit: %d %v", code, out)
	}
	visit := out["id"].(string)
	if code, _ := alice.do("PUT", "/api/pets/"+id+"/visits/"+visit, map[string]any{"date": "2026-02-02", "purpose": "Vaccine"}); code != http.StatusOK {
		t.Fatalf("visit change: %d", code)
	}
	for _, w := range []map[string]any{{"date": "2026-01-01", "kg": 4}, {"date": "2026-03-01", "kg": 4.4}, {"date": "2026-01-01", "kg": 4.1}} {
		if code, out := alice.do("POST", "/api/pets/"+id+"/weights", w); code != http.StatusOK {
			t.Fatalf("weight: %d %v", code, out)
		}
	}
	code, out = alice.do("POST", "/api/pets/"+id+"/reminders", map[string]any{"text": "Toilettage", "due": "2026-01-10"})
	if code != http.StatusOK {
		t.Fatalf("reminder: %d %v", code, out)
	}
	rid := out["id"].(string)
	if code, out := alice.do("POST", "/api/pets/"+id+"/reminders/"+rid+"/done", nil); code != http.StatusOK || out["done"] != true {
		t.Fatalf("done: %d %v", code, out)
	}

	code, out = alice.do("GET", "/api/pets/"+id, nil)
	if code != http.StatusOK {
		t.Fatalf("read: %d", code)
	}
	if out["name"] != "Mimi" || len(out["weights"].([]any)) != 2 || len(out["visits"].([]any)) != 1 {
		t.Fatalf("pet: %v", out)
	}
	if v := out["visits"].([]any)[0].(map[string]any); v["notes"] != nil || v["date"] != "2026-02-02" {
		t.Fatalf("visit replaced: %v", v)
	}
	if f := out["food"].(map[string]any); len(f["times"].([]any)) != 2 || f["times"].([]any)[0] != "08:00" {
		t.Fatalf("food: %v", f)
	}
	if code, _ := alice.do("DELETE", "/api/pets/"+id+"/weights/2026-01-01", nil); code != http.StatusOK {
		t.Fatal("weight delete")
	}
	if code, _ := alice.do("DELETE", "/api/pets/"+id+"/visits/"+visit, nil); code != http.StatusOK {
		t.Fatal("visit delete")
	}
	if code, _ := alice.do("DELETE", "/api/pets/"+id+"/visits/"+visit, nil); code != http.StatusNotFound {
		t.Fatal("visit deleted twice")
	}
	if up := petUpcomingOf(t, alice); len(up) != 1 || up[0]["petName"] != "Mimi" {
		t.Fatalf("upcoming: %v", up)
	}
}

func TestPetsGuestLink(t *testing.T) {
	s, c := petsServer(t)
	alice, marie := c["alice"], c["marie"]
	id := newPet(t, alice, map[string]any{"name": "Rex", "species": "dog", "notes": "private notes", "allergies": "chicken",
		"share":  map[string]any{"mode": "people", "users": []string{"marie"}},
		"sitter": map[string]any{"instructions": "Walk at 8:00\nNo chocolate", "contacts": "Alice 06 00 00 00 00"}})
	_, _ = alice.do("POST", "/api/pets/"+id+"/visits", map[string]any{"date": "2026-02-01", "purpose": "Private visit"})

	code, out := alice.do("POST", "/api/pets/"+id+"/link", map[string]any{"days": 7})
	if code != http.StatusOK {
		t.Fatalf("link: %d %v", code, out)
	}
	token := out["token"].(string)
	if _, out := marie.do("GET", "/api/pets/"+id, nil); out["link"].(map[string]any)["token"] != nil {
		t.Fatal("a member sees the token")
	}

	guest := func(tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://"+testHost+"/api/pet-sheet/"+tok, nil)
		r.RemoteAddr = "192.0.2.50:1234"
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	w := guest(token)
	if w.Code != http.StatusOK {
		t.Fatalf("sheet: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{"Rex", "No chocolate", "chicken", "Alice Martin"} {
		if !strings.Contains(body, want) {
			t.Fatalf("sheet lacks %q: %s", want, body)
		}
	}
	for _, never := range []string{"private notes", "Private visit", "marie", token} {
		if strings.Contains(body, never) {
			t.Fatalf("sheet shows %q: %s", never, body)
		}
	}
	// Change the first character to another one (replacing it with a fixed
	// "x" gave the same token whenever it already started with "x").
	wrong := "y"
	if token[0] == 'y' {
		wrong = "z"
	}
	if w := guest(wrong + token[1:]); w.Code != http.StatusGone {
		t.Fatalf("wrong token: %d", w.Code)
	}
	// A new link replaces the old one.
	_, out = alice.do("POST", "/api/pets/"+id+"/link", map[string]any{"days": 1})
	token2 := out["token"].(string)
	if guest(token).Code != http.StatusGone || guest(token2).Code != http.StatusOK {
		t.Fatal("old link still works")
	}
	// Expired.
	_ = s.pets().Update(func(d *pets.Data) ([]string, error) {
		d.Pets[0].Sitter.Link.Expires = time.Now().Add(-time.Minute)
		return nil, nil
	})
	if guest(token2).Code != http.StatusGone {
		t.Fatal("expired link works")
	}
	_, out = alice.do("POST", "/api/pets/"+id+"/link", map[string]any{"days": 1})
	token3 := out["token"].(string)
	// App off: the link stops too; on again, it works.
	admin := c["admin"]
	if code, _ := admin.do("PUT", "/api/pets/settings", map[string]any{"enabled": false}); code != http.StatusOK {
		t.Fatal("off")
	}
	if guest(token3).Code != http.StatusGone {
		t.Fatal("link works while the app is off")
	}
	if code, _ := alice.do("GET", "/api/pets", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	_, _ = admin.do("PUT", "/api/pets/settings", map[string]any{"enabled": true})
	if guest(token3).Code != http.StatusOK {
		t.Fatal("link after on")
	}
	// Owner disabled: the link stops.
	_ = s.store.Update(func(st *store.State) error { st.User("alice").Disabled = true; return nil })
	if guest(token3).Code != http.StatusGone {
		t.Fatal("link of a disabled owner works")
	}
	_ = s.store.Update(func(st *store.State) error { st.User("alice").Disabled = false; return nil })
	// Removed.
	if code, _ := alice.do("DELETE", "/api/pets/"+id+"/link", nil); code != http.StatusOK || guest(token3).Code != http.StatusGone {
		t.Fatal("removed link works")
	}
}

func TestPetsPhoto(t *testing.T) {
	s, c := petsServer(t)
	alice, bob := c["alice"], c["bob"]
	id := newPet(t, alice, map[string]any{"name": "Rex"})
	upload := func(cl *jarClient, b []byte) int {
		r := httptest.NewRequest("POST", "https://"+testHost+"/api/pets/"+id+"/photo", bytes.NewReader(b))
		r.Header.Set("Origin", "https://"+testHost)
		r.Header.Set("Content-Type", "application/octet-stream")
		for k, v := range cl.jar {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w.Code
	}
	if code := upload(alice, []byte("<svg onload=alert(1)>")); code != http.StatusBadRequest {
		t.Fatalf("svg: %d", code)
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	if code := upload(bob, buf.Bytes()); code != http.StatusNotFound {
		t.Fatalf("bob uploads: %d", code)
	}
	if code := upload(alice, buf.Bytes()); code != http.StatusOK {
		t.Fatalf("png: %d", code)
	}
	w := alice.req("GET", "/api/pets/"+id+"/photo", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("photo: %d %v", w.Code, w.Header())
	}
	if w := bob.req("GET", "/api/pets/"+id+"/photo", nil); w.Code != http.StatusNotFound {
		t.Fatalf("bob reads the photo: %d", w.Code)
	}
	// Account deleted: its pets and photos go.
	s.petsForgetUser("alice")
	s.pets().Read(func(d *pets.Data) {
		if len(d.Pets) != 0 {
			t.Fatal("pets of a deleted account kept")
		}
	})
}

func TestPetsReminders(t *testing.T) {
	s, c := petsServer(t)
	alice := c["alice"]
	id := newPet(t, alice, map[string]any{"name": "Rex", "share": map[string]any{"mode": "people", "users": []string{"marie"}}})
	day := time.Now().AddDate(0, 0, 1).Format(pets.DateLayout)
	_, _ = alice.do("POST", "/api/pets/"+id+"/treatments", map[string]any{"name": "Pill", "dose": "1/2", "repeat": map[string]any{"every": 1, "unit": "day"}, "next": day})
	d, _ := pets.ParseDay(day)
	at := d.Add(10 * time.Hour)
	sent := s.petsRemind(at)
	if len(sent) != 1 || len(sent[0].to) != 2 || sent[0].name != "Rex" {
		t.Fatalf("sent: %+v", sent)
	}
	if again := s.petsRemind(at.Add(time.Minute)); len(again) != 0 {
		t.Fatalf("sent twice: %+v", again)
	}
	if msg := petReminderText("en", sent[0]); msg != "Today for Rex: Pill (1/2)" {
		t.Fatalf("message: %q", msg)
	}
}
