package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/i18n"
	"strataos/internal/store"
	"strataos/internal/upkeep"
)

func upkeepServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.upkeepRoutes()
	oldG, oldL := upkeepGroupsOf, upkeepGroups
	upkeepGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	upkeepGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { upkeepGroupsOf, upkeepGroups = oldG, oldL })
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

func upkeepUpload(c *jarClient, path, body string) *httptest.ResponseRecorder {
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

func TestUpkeepAccess(t *testing.T) {
	_, c := upkeepServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, a := alice.do("POST", "/api/upkeep/assets", map[string]any{"kind": "car", "name": "Clio", "plate": "AB-123-CD"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, a)
	}
	id := a["id"].(string)
	code, a = alice.do("POST", "/api/upkeep/assets/"+id+"/tasks", map[string]any{"title": "Révision", "months": 12, "km": 15000})
	if code != http.StatusOK {
		t.Fatalf("task: %d %v", code, a)
	}
	tid := a["tasks"].([]any)[0].(map[string]any)["id"].(string)
	code, a = alice.do("POST", "/api/upkeep/assets/"+id+"/events", map[string]any{"date": "2026-01-10", "task": tid, "cost": 24990, "km": 42000, "provider": "Garage"})
	if code != http.StatusOK {
		t.Fatalf("event: %d %v", code, a)
	}
	eid := a["events"].([]any)[0].(map[string]any)["id"].(string)
	if a["mileage"].(map[string]any)["km"].(float64) != 42000 {
		t.Fatalf("mileage: %v", a["mileage"])
	}
	w := upkeepUpload(alice, "/api/upkeep/assets/"+id+"/files?name=facture.pdf&event="+eid, "%PDF-1.4 facture")
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	fid := strings.Split(strings.Split(w.Body.String(), `"id":"`)[1], `"`)[0]

	// Private: nobody else reads, changes, deletes or lists it — not even
	// an administrator.
	routes := []struct{ m, p string }{
		{"GET", "/api/upkeep/assets/" + id}, {"PUT", "/api/upkeep/assets/" + id}, {"DELETE", "/api/upkeep/assets/" + id},
		{"PUT", "/api/upkeep/assets/" + id + "/share"}, {"POST", "/api/upkeep/assets/" + id + "/events"},
		{"PUT", "/api/upkeep/assets/" + id + "/events/" + eid}, {"DELETE", "/api/upkeep/assets/" + id + "/events/" + eid},
		{"POST", "/api/upkeep/assets/" + id + "/tasks"}, {"DELETE", "/api/upkeep/assets/" + id + "/tasks/" + tid},
		{"POST", "/api/upkeep/assets/" + id + "/readings"}, {"GET", "/api/upkeep/assets/" + id + "/files/" + fid},
		{"DELETE", "/api/upkeep/assets/" + id + "/files/" + fid}, {"GET", "/api/upkeep/assets/" + id + "/export.csv"},
	}
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range routes {
			if w := cl.req(rq.m, rq.p, map[string]any{"kind": "car", "name": "x", "title": "x", "date": "2026-01-01", "months": 1, "km": 1, "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := upkeepUpload(cl, "/api/upkeep/assets/"+id+"/files?name=x", "x"); w.Code != http.StatusNotFound {
			t.Errorf("%s upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/upkeep", nil)
		if as, _ := l["assets"].([]any); len(as) != 0 {
			t.Errorf("%s lists alice's asset: %v", name, as)
		}
	}

	// Shared read only with the group: bob reads, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/upkeep/assets/"+id, nil); code != http.StatusOK || out["canEdit"] != false {
		t.Fatalf("bob reads: %d %v", code, out)
	} else if sh := out["share"].(map[string]any); len(sh["groups"].([]any)) != 0 {
		t.Fatalf("bob sees who else has it: %v", sh)
	}
	if w := bob.req("GET", "/api/upkeep/assets/"+id+"/files/"+fid, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/pdf" {
		t.Fatalf("bob opens the invoice: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if code, _ := bob.do("POST", "/api/upkeep/assets/"+id+"/events", map[string]any{"date": "2026-02-01", "title": "x"}); code != http.StatusForbidden {
		t.Fatalf("bob adds read only: %d", code)
	}
	if code, _ := carl.do("GET", "/api/upkeep/assets/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl reads: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"users": []string{"typo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"groups": []string{"sudo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}

	// With editing: bob adds a reading, cannot share or delete.
	alice.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"users": []string{"bob"}, "edit": true})
	if code, out := bob.do("POST", "/api/upkeep/assets/"+id+"/readings", map[string]any{"date": "2026-03-01", "km": 45000}); code != http.StatusOK {
		t.Fatalf("bob reading: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("bob reshares: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/upkeep/assets/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}

	// The export is a spreadsheet without formulas.
	alice.do("POST", "/api/upkeep/assets/"+id+"/events", map[string]any{"date": "2026-02-01", "title": "=HYPERLINK(\"x\")"})
	w = alice.req("GET", "/api/upkeep/assets/"+id+"/export.csv?lang=fr", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "'=HYPERLINK") || !strings.Contains(w.Body.String(), "249.90") || !strings.Contains(w.Body.String(), "facture.pdf") {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}

	// Turned off: the API refuses, the menus hide it; users cannot change it.
	if code, _ := alice.do("PUT", "/api/upkeep/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes the settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/upkeep/settings", map[string]any{"off": true, "currency": "chf"}); code != http.StatusOK || out["currency"] != "CHF" {
		t.Fatalf("settings: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/upkeep", nil); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/upkeep/settings", map[string]any{"currency": "euros"}); code != http.StatusBadRequest {
		t.Fatalf("bad currency: %d", code)
	}
	admin.do("PUT", "/api/upkeep/settings", map[string]any{"off": false})

	if code, _ := alice.do("DELETE", "/api/upkeep/assets/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestUpkeepFiles(t *testing.T) {
	_, c := upkeepServer(t)
	alice := c["alice"]
	_, a := alice.do("POST", "/api/upkeep/assets", map[string]any{"kind": "boiler", "name": "Chaudière"})
	id := a["id"].(string)
	// HTML is never shown in the browser.
	w := upkeepUpload(alice, "/api/upkeep/assets/"+id+"/files?name=page.html", "<html><script>alert(1)</script>")
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d", w.Code)
	}
	fid := strings.Split(strings.Split(w.Body.String(), `"id":"`)[1], `"`)[0]
	g := alice.req("GET", "/api/upkeep/assets/"+id+"/files/"+fid, nil)
	if g.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(g.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("html served as %q %q", g.Header().Get("Content-Type"), g.Header().Get("Content-Disposition"))
	}
	// Too large for the settings.
	c["admin"].do("PUT", "/api/upkeep/settings", map[string]any{"fileMb": 1})
	if w := upkeepUpload(alice, "/api/upkeep/assets/"+id+"/files?name=big", strings.Repeat("x", 1<<20+10)); w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("too large: %d", w.Code)
	}
	// An unknown event refuses the file.
	if w := upkeepUpload(alice, "/api/upkeep/assets/"+id+"/files?name=x&event=0123456789abcdef", "x"); w.Code != http.StatusNotFound {
		t.Fatalf("unknown event: %d", w.Code)
	}
	if code, _ := alice.do("POST", "/api/upkeep/assets/"+id+"/readings", map[string]any{"date": "2026-03-01", "km": 4}); code != http.StatusBadRequest {
		t.Fatalf("mileage on a boiler: %d", code)
	}
}

func TestUpkeepReminders(t *testing.T) {
	s, c := upkeepServer(t)
	alice := c["alice"]
	_, a := alice.do("POST", "/api/upkeep/assets", map[string]any{"kind": "chimney", "name": "Cheminée"})
	id := a["id"].(string)
	last := time.Now().AddDate(-1, 0, 10).Format(time.DateOnly) // due in about 10 days
	if code, out := alice.do("POST", "/api/upkeep/assets/"+id+"/tasks", map[string]any{"title": "Ramonage", "months": 12, "lastDate": last}); code != http.StatusOK {
		t.Fatalf("task: %d %v", code, out)
	}
	alice.do("PUT", "/api/upkeep/assets/"+id+"/share", map[string]any{"groups": []string{"famille"}})
	_, l := alice.do("GET", "/api/upkeep", nil)
	if due := l["due"].([]any); len(due) != 1 || due[0].(map[string]any)["status"] != "soon" {
		t.Fatalf("coming up: %v", l["due"])
	}
	told := map[string]string{}
	send := func(u store.User, key string, args []string) { told[u.Username] = key + "|" + strings.Join(args, "|") }
	if n := s.upkeepRemind(time.Now(), send); n != 1 {
		t.Fatalf("reminders: %d", n)
	}
	if len(told) != 2 || told["alice"] == "" || told["bob"] == "" || !strings.HasPrefix(told["alice"], upkeepKeyDate+"|Cheminée|Ramonage|") {
		t.Fatalf("told: %v", told)
	}
	told = map[string]string{}
	if n := s.upkeepRemind(time.Now(), send); n != 0 || len(told) != 0 {
		t.Fatalf("reminded twice: %v", told)
	}
	// Turned off: no reminders.
	_ = s.store.Update(func(st *store.State) error { st.UpkeepApp.Off = true; return nil })
	if n := s.upkeepRemind(time.Now().AddDate(1, 0, 0), send); n != 0 {
		t.Fatalf("off: %d", n)
	}
	// Deleting the account deletes its assets.
	_ = s.store.Update(func(st *store.State) error { st.UpkeepApp.Off = false; return nil })
	s.upkeepUserGone("alice")
	db, _ := s.upkeepDB()
	if db.Has(id) {
		t.Fatal("asset of a deleted account kept")
	}
}

func TestUpkeepMessage(t *testing.T) {
	a := &upkeep.Asset{Name: "Clio", Kind: "car"}
	left := 600
	key, args := upkeepMessage(a, upkeep.Due{Title: "Vidange", Date: "2027-01-01", Km: 65000, KmLeft: &left, Status: upkeep.StatusSoon})
	if key != upkeepKeyKm || args[2] != "65000" || args[3] != "600" {
		t.Fatalf("%s %v", key, args)
	}
	key, _ = upkeepMessage(a, upkeep.Due{Title: "CT", Date: "2026-01-01", Status: upkeep.StatusOverdue})
	if key != upkeepKeyLate {
		t.Fatal(key)
	}
	if upkeepDate("2026-06-20", "fr") != "20/06/2026" || upkeepDate("2026-06-20", "de") != "20.06.2026" || upkeepDate("2026-06-20", "en") != "2026-06-20" {
		t.Fatal("dates")
	}
	if got := i18n.Key("fr", upkeepKeyDate, "Clio", "Vidange", "20/06/2026"); got != "Clio : Vidange est à faire le 20/06/2026." {
		t.Fatalf("translated reminder: %q", got)
	}
}
