package api

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/healthbook"
	"strataos/internal/store"
)

func healthServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.healthbookRoutes()
	oldG, oldL := healthGroupsOf, healthGroups
	healthGroupsOf = func(u string) []string {
		switch u {
		case "bob", "alice", "gran":
			return []string{"famille"}
		case "admin":
			return []string{"famille", "admins"}
		}
		return nil
	}
	healthGroups = func() []string { return []string{"famille", "admins"} }
	t.Cleanup(func() { healthGroupsOf, healthGroups = oldG, oldL })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl", "gran", "kid"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl", "gran", "kid"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c
}

func healthUpload(c *jarClient, path string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://"+c.host+path, bytes.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func TestHealthbookPrivateByDefault(t *testing.T) {
	_, c := healthServer(t)
	alice, bob, carl, gran, kid, admin := c["alice"], c["bob"], c["carl"], c["gran"], c["kid"], c["admin"]

	code, rec := alice.do("POST", "/api/healthbook", map[string]any{"name": "Léa", "birth": "2019-05-04", "bloodType": "A+"})
	if code != http.StatusOK || rec["mine"] != true || rec["canEdit"] != true {
		t.Fatalf("create: %d %v", code, rec)
	}
	id := rec["id"].(string)
	code, e := alice.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "allergy", "title": "Arachides", "severity": "severe"})
	if code != http.StatusOK {
		t.Fatalf("entry: %d %v", code, e)
	}
	eid := e["id"].(string)
	w := healthUpload(alice, "/api/healthbook/"+id+"/files?entry="+eid+"&name=ordonnance.pdf", []byte("%PDF-1.4 scan"))
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body)
	}
	if w := healthUpload(alice, "/api/healthbook/"+id+"/files?entry=0000000000000000&name=x.pdf", []byte("x")); w.Code != http.StatusNotFound {
		t.Fatalf("upload to an unknown entry: %d", w.Code)
	}
	w = healthUpload(alice, "/api/healthbook/"+id+"/files?name=page.html", []byte("<html><script>alert(1)</script>"))
	if w.Code != http.StatusOK {
		t.Fatalf("html upload: %d", w.Code)
	}
	_, rec = alice.do("GET", "/api/healthbook/"+id, nil)
	files := rec["files"].([]any)
	pdf, html := files[0].(map[string]any)["id"].(string), files[1].(map[string]any)["id"].(string)
	if w := alice.req("GET", "/api/healthbook/"+id+"/files/"+pdf, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/pdf" || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("pdf: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := alice.req("GET", "/api/healthbook/"+id+"/files/"+html, nil); w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("html served as %q", w.Header().Get("Content-Type"))
	}

	// Private: nobody else sees or touches anything — administrators
	// included, and whatever their groups.
	refusals := func(name string, cl *jarClient, want int) {
		t.Helper()
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/healthbook/" + id}, {"PUT", "/api/healthbook/" + id}, {"DELETE", "/api/healthbook/" + id},
			{"PUT", "/api/healthbook/" + id + "/access"}, {"POST", "/api/healthbook/" + id + "/transfer"},
			{"POST", "/api/healthbook/" + id + "/entries"}, {"PUT", "/api/healthbook/" + id + "/entries/" + eid},
			{"DELETE", "/api/healthbook/" + id + "/entries/" + eid},
			{"GET", "/api/healthbook/" + id + "/files/" + pdf}, {"DELETE", "/api/healthbook/" + id + "/files/" + pdf},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "title": "pwned", "kind": "vaccine", "readers": []string{name}, "to": name}); w.Code != want {
				t.Errorf("%s %s %s: %d, want %d", name, rq.m, rq.p, w.Code, want)
			}
		}
		if w := healthUpload(cl, "/api/healthbook/"+id+"/files?name=x", []byte("x")); w.Code != want {
			t.Errorf("%s upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/healthbook", nil)
		if recs, _ := l["records"].([]any); len(recs) != 0 {
			t.Errorf("%s lists alice's private record: %v", name, recs)
		}
	}
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "gran": gran, "kid": kid, "admin": admin} {
		refusals(name, cl, http.StatusNotFound)
	}
	// The administrator's settings tell how many records, not whose.
	_, set := admin.do("GET", "/api/healthbook/settings", nil)
	if set["count"].(float64) != 1 || strings.Contains(admin.req("GET", "/api/healthbook/settings", nil).Body.String(), "Léa") {
		t.Fatalf("settings: %v", set)
	}

	// Bob manages (the other parent), gran's group reads, the kid's own
	// account reads; carl and the administrator still see nothing.
	if code, out := alice.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"managers": []string{"nobody"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"groups": []string{"wheel"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"account": "ghost"}); code != http.StatusBadRequest {
		t.Fatalf("unknown person: %d %v", code, out)
	}
	code, rec = alice.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"managers": []string{"bob"}, "groups": []string{"famille"}, "account": "kid"})
	if code != http.StatusOK || rec["shared"] != true {
		t.Fatalf("access: %d %v", code, rec)
	}
	for _, rd := range []*jarClient{gran, kid} {
		code, out := rd.do("GET", "/api/healthbook/"+id, nil)
		if code != http.StatusOK || out["canEdit"] != false || len(out["access"].(map[string]any)["managers"].([]any)) != 0 {
			t.Fatalf("reader view: %d %v", code, out)
		}
		if code, _ := rd.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "vaccine", "title": "x"}); code != http.StatusForbidden {
			t.Fatalf("reader adds an entry: %d", code)
		}
		if code, _ := rd.do("PUT", "/api/healthbook/"+id+"/entries/"+eid, map[string]any{"title": "x"}); code != http.StatusForbidden {
			t.Fatalf("reader changes an entry: %d", code)
		}
		if code, _ := rd.do("PUT", "/api/healthbook/"+id, map[string]any{"name": "x"}); code != http.StatusForbidden {
			t.Fatalf("reader renames: %d", code)
		}
		if w := healthUpload(rd, "/api/healthbook/"+id+"/files?name=x", []byte("x")); w.Code != http.StatusForbidden {
			t.Fatalf("reader uploads: %d", w.Code)
		}
		if w := rd.req("DELETE", "/api/healthbook/"+id+"/files/"+pdf, nil); w.Code != http.StatusForbidden {
			t.Fatalf("reader deletes a file: %d", w.Code)
		}
		if w := rd.req("GET", "/api/healthbook/"+id+"/files/"+pdf, nil); w.Code != http.StatusOK {
			t.Fatalf("reader reads a file: %d", w.Code)
		}
	}
	if _, out := kid.do("GET", "/api/healthbook/"+id, nil); out["self"] != true {
		t.Fatalf("kid's view: %v", out)
	}
	// The administrator is in the group "famille" too in this test: the
	// group grants read, like for anyone else — but "admins" alone would not.
	healthGroupsOf = func(u string) []string {
		switch u {
		case "bob", "alice", "gran":
			return []string{"famille"}
		case "admin":
			return []string{"admins"}
		}
		return nil
	}
	refusals("carl", carl, http.StatusNotFound)
	refusals("admin", admin, http.StatusNotFound)

	code, out := bob.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "vaccine", "title": "ROR", "date": "2020-06-01", "due": "2031-06-01", "lot": "AB12"})
	if code != http.StatusOK {
		t.Fatalf("manager adds: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/healthbook/"+id+"/entries/"+eid, map[string]any{"severity": "mild", "rev": 99}); code != http.StatusConflict {
		t.Fatalf("stale entry: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"readers": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("manager changes access: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/healthbook/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("manager deletes: %d", code)
	}
	if code, _ := bob.do("POST", "/api/healthbook/"+id+"/transfer", map[string]any{"to": "bob"}); code != http.StatusForbidden {
		t.Fatalf("manager transfers: %d", code)
	}

	// The child grown up takes their record; alice stays a manager.
	code, out = alice.do("POST", "/api/healthbook/"+id+"/transfer", map[string]any{"to": "kid", "keep": true})
	if code != http.StatusOK || out["owner"] != "kid" || out["mine"] != false || out["canEdit"] != true {
		t.Fatalf("transfer: %d %v", code, out)
	}
	if code, _ := alice.do("DELETE", "/api/healthbook/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("former owner deletes: %d", code)
	}
	// Turned off: refused for all.
	if code, _ := alice.do("PUT", "/api/healthbook/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	_, _ = admin.do("PUT", "/api/healthbook/settings", map[string]any{"off": true})
	if code, _ := kid.do("GET", "/api/healthbook", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	_, _ = admin.do("PUT", "/api/healthbook/settings", map[string]any{"off": false})
	if code, _ := kid.do("DELETE", "/api/healthbook/"+id, nil); code != http.StatusOK {
		t.Fatalf("owner deletes: %d", code)
	}
	if code, _ := alice.do("GET", "/api/healthbook/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("deleted: %d", code)
	}
}

func TestHealthbookLimits(t *testing.T) {
	s, c := healthServer(t)
	alice := c["alice"]
	if code, _ := alice.do("POST", "/api/healthbook", map[string]any{"name": ""}); code != http.StatusBadRequest {
		t.Fatalf("empty name: %d", code)
	}
	if w := alice.req("POST", "/api/healthbook", map[string]any{"name": "x", "notes": strings.Repeat("a", 70<<10)}); w.Code == http.StatusOK {
		t.Fatal("huge body accepted")
	}
	_, rec := alice.do("POST", "/api/healthbook", map[string]any{"name": "Me", "account": "alice"})
	id := rec["id"].(string)
	if rec["self"] != true {
		t.Fatalf("own record: %v", rec)
	}
	if code, _ := alice.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "appointment", "title": "GP"}); code != http.StatusBadRequest {
		t.Fatalf("appointment without a day: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error { st.HealthApp.FileMB = 1; return nil })
	big := bytes.Repeat([]byte("a"), 1<<20+10)
	if w := healthUpload(alice, "/api/healthbook/"+id+"/files?name=m.pdf", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", w.Code)
	}
	_ = s.store.Update(func(st *store.State) error { st.HealthApp.FileMB, st.HealthApp.QuotaMB = 0, 1; return nil })
	if w := healthUpload(alice, "/api/healthbook/"+id+"/files?name=m.pdf", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over quota: %d %s", w.Code, w.Body)
	}
	if code, _ := c["admin"].do("PUT", "/api/healthbook/settings", map[string]any{"fileMb": 5000}); code != http.StatusBadRequest {
		t.Fatalf("bad settings: %d", code)
	}
}

func TestHealthbookRemindersAndBackup(t *testing.T) {
	s, c := healthServer(t)
	var mu sync.Mutex
	sent := map[string]string{}
	old := healthSend
	healthSend = func(_ store.Settings, to, subject, msg string) error {
		mu.Lock()
		defer mu.Unlock()
		sent[to] += subject + ": " + msg + "\n"
		return nil
	}
	t.Cleanup(func() { healthSend = old })
	_ = s.store.Update(func(st *store.State) error {
		st.Settings.SMTPHost = "192.0.2.25"
		for _, u := range st.Users {
			u.Email = u.Username + "@example.test"
			u.Lang = "en"
		}
		return nil
	})
	alice, bob := c["alice"], c["bob"]
	_, rec := alice.do("POST", "/api/healthbook", map[string]any{"name": "Léa"})
	id := rec["id"].(string)
	_, _ = alice.do("PUT", "/api/healthbook/"+id+"/access", map[string]any{"managers": []string{"bob"}, "readers": []string{"gran"}})
	soon := time.Now().AddDate(0, 0, 5).Format(time.DateOnly)
	_, _ = bob.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "vaccine", "title": "DTP booster", "due": soon})
	_, _ = bob.do("POST", "/api/healthbook/"+id+"/entries", map[string]any{"kind": "checkup", "title": "Eyes", "due": "2001-01-01"})
	_, _ = c["carl"].do("POST", "/api/healthbook", map[string]any{"name": "Carl"})
	if n := s.healthbookRemind(time.Now()); n != 1 {
		t.Fatalf("reminders: %d", n)
	}
	s.bg.Wait()
	if n := s.healthbookRemind(time.Now()); n != 0 {
		t.Fatalf("reminded twice: %d", n)
	}
	mu.Lock()
	if !strings.Contains(sent["alice@example.test"], "DTP booster") || !strings.Contains(sent["bob@example.test"], "Léa") {
		t.Errorf("managers not told: %v", sent)
	}
	if _, ok := sent["gran@example.test"]; ok {
		t.Error("a reader was told")
	}
	if _, ok := sent["admin@example.test"]; ok {
		t.Error("the administrator was told")
	}
	mu.Unlock()

	// Configuration backup: encrypted part; an import adds what is missing.
	list := s.healthBackup()
	if len(list) != 2 {
		t.Fatalf("backup: %d", len(list))
	}
	s2, _ := healthServer(t)
	list = append(list, healthbook.Record{ID: "0123456789abcdef", Owner: "ghost", Name: "x"})
	sec := s2.healthPlan(list, nil)
	var create, skip int
	for _, it := range sec.Items {
		switch it.Action {
		case confbackup.Create:
			create++
		case confbackup.Skip:
			skip++
		}
	}
	if create != 2 || skip != 1 {
		t.Fatalf("plan: %+v", sec.Items)
	}
	db, _ := s2.healthDB()
	for _, r := range list[:2] {
		if err := db.Import(r); err != nil {
			t.Fatal(err)
		}
	}
	// Alice's account deleted: Léa's record goes to bob, the other parent.
	s2.healthUserGone("alice")
	if db.Count() != 2 {
		t.Fatalf("after user deleted: %d", db.Count())
	}
	recs := db.List(healthbook.Who{User: "bob"})
	if len(recs) != 1 || recs[0].Owner != "bob" {
		t.Fatalf("handed over: %+v", recs)
	}
	if got := appsOff(&store.State{HealthApp: store.HealthApp{Off: true}}); !slices.Equal(got, []string{"health"}) {
		t.Fatalf("appsOff %v", got)
	}
}
