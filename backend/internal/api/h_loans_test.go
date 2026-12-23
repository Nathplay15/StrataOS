package api

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/loans"
	"strataos/internal/store"
)

func loansServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.loansRoutes()
	oldG, oldL := loansGroupsOf, loansGroups
	loansGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	loansGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { loansGroupsOf, loansGroups = oldG, oldL })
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

func loansUpload(c *jarClient, path string, body []byte) *httptest.ResponseRecorder {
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

func loansJPEG() []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil)
	return b.Bytes()
}

func TestLoansAccess(t *testing.T) {
	_, c := loansServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]
	due := time.Now().AddDate(0, 0, 10).Format(time.DateOnly)

	code, l := alice.do("POST", "/api/loans", map[string]any{"dir": "lent", "what": "Le Petit Prince", "kind": "book", "person": "Paul", "due": due, "remindDays": 3})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, l)
	}
	id := l["id"].(string)
	if l["mine"] != true || l["daysLeft"].(float64) != 10 || l["photo"] != "" {
		t.Fatalf("created view: %v", l)
	}
	if code, out := alice.do("POST", "/api/loans", map[string]any{"dir": "lent", "what": "", "person": "x"}); code != http.StatusBadRequest {
		t.Fatalf("empty: %d %v", code, out)
	}
	if code, _ := alice.do("POST", "/api/loans", map[string]any{"dir": "lent", "what": strings.Repeat("x", 100<<10), "person": "x"}); code != http.StatusBadRequest && code != http.StatusRequestEntityTooLarge {
		t.Fatalf("huge body: %d", code)
	}

	// Photo: re-encoded JPEG; an SVG or HTML file is refused.
	if w := loansUpload(alice, "/api/loans/"+id+"/photo", []byte("<svg xmlns='http://www.w3.org/2000/svg' onload='alert(1)'/>")); w.Code != http.StatusBadRequest {
		t.Fatalf("svg photo: %d %s", w.Code, w.Body)
	}
	if w := loansUpload(alice, "/api/loans/"+id+"/photo", loansJPEG()); w.Code != http.StatusOK {
		t.Fatalf("photo: %d %s", w.Code, w.Body)
	}
	w := alice.req("GET", "/api/loans/"+id+"/photo?thumb=1", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("get photo: %d %v", w.Code, w.Header())
	}

	// Another account (even an administrator) does not see a private loan.
	for _, who := range []*jarClient{bob, carl, admin} {
		for _, rq := range [][2]string{
			{"GET", "/api/loans/" + id}, {"PUT", "/api/loans/" + id}, {"DELETE", "/api/loans/" + id},
			{"POST", "/api/loans/" + id + "/return"}, {"POST", "/api/loans/" + id + "/reopen"}, {"PUT", "/api/loans/" + id + "/share"},
			{"GET", "/api/loans/" + id + "/photo"}, {"DELETE", "/api/loans/" + id + "/photo"},
		} {
			body := map[string]any{"dir": "lent", "what": "x", "person": "y", "users": []string{who.jar["u"]}}
			if code, out := who.do(rq[0], rq[1], body); code != http.StatusNotFound {
				t.Fatalf("%s %s by another account: %d %v", rq[0], rq[1], code, out)
			}
		}
		if w := loansUpload(who, "/api/loans/"+id+"/photo", loansJPEG()); w.Code != http.StatusNotFound {
			t.Fatalf("photo upload by another account: %d", w.Code)
		}
		_, list := who.do("GET", "/api/loans", nil)
		if n := len(list["loans"].([]any)); n != 0 {
			t.Fatalf("another account lists %d loans", n)
		}
	}

	// Shared with the group, read only: bob and alice are in it, not carl.
	if code, out := alice.do("PUT", "/api/loans/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/loans/"+id+"/share", map[string]any{"groups": []string{"nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/loans/"+id+"/share", map[string]any{"users": []string{"ghost"}}); code == http.StatusOK {
		t.Fatalf("unknown user: %d %v", code, out)
	}
	code, g := bob.do("GET", "/api/loans/"+id, nil)
	if code != http.StatusOK || g["canEdit"] != false || len(g["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob view: %d %v", code, g)
	}
	if code, _ := carl.do("GET", "/api/loans/"+id, nil); code != http.StatusNotFound {
		t.Fatal("carl sees it")
	}
	if code, _ := bob.do("POST", "/api/loans/"+id+"/return", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("read-only return: %d", code)
	}
	if w := loansUpload(bob, "/api/loans/"+id+"/photo", loansJPEG()); w.Code != http.StatusForbidden {
		t.Fatalf("read-only photo: %d", w.Code)
	}
	if code, _ := bob.do("PUT", "/api/loans/"+id+"/share", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("bob shares: %d", code)
	}
	// With editing: bob marks it returned; he cannot delete it.
	alice.do("PUT", "/api/loans/"+id+"/share", map[string]any{"users": []string{"bob"}, "edit": true})
	code, r := bob.do("POST", "/api/loans/"+id+"/return", map[string]any{"note": "Comme neuf"})
	if code != http.StatusOK || r["returned"] == "" || r["daysLeft"] != nil {
		t.Fatalf("return: %d %v", code, r)
	}
	if code, _ := bob.do("DELETE", "/api/loans/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	// A stale form is refused.
	if code, _ := alice.do("PUT", "/api/loans/"+id, map[string]any{"rev": 1, "dir": "lent", "what": "x", "person": "y"}); code != http.StatusConflict {
		t.Fatalf("stale: %d", code)
	}
	if code, _ := alice.do("DELETE", "/api/loans/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestLoansSettings(t *testing.T) {
	s, c := loansServer(t)
	if code, _ := c["alice"].do("GET", "/api/loans/settings", nil); code != http.StatusForbidden {
		t.Fatalf("user reads the settings: %d", code)
	}
	if code, _ := c["admin"].do("PUT", "/api/loans/settings", map[string]any{"fileMb": -1}); code != http.StatusBadRequest {
		t.Fatalf("bad value: %d", code)
	}
	code, set := c["admin"].do("PUT", "/api/loans/settings", map[string]any{"off": true})
	if code != http.StatusOK || set["off"] != true || set["quotaMb"].(float64) != loansDefaultQuotaMB {
		t.Fatalf("settings: %d %v", code, set)
	}
	if code, _ := c["alice"].do("GET", "/api/loans", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if got := s.uiInfo(false).AppsOff; len(got) != 1 || got[0] != "loans" {
		t.Fatalf("appsOff %v", got)
	}
	c["admin"].do("PUT", "/api/loans/settings", map[string]any{"off": false, "quotaMb": 1, "fileMb": 1})
	_, l := c["alice"].do("POST", "/api/loans", map[string]any{"dir": "borrowed", "what": "Tente", "person": "Max"})
	big := bytes.Repeat([]byte{0xff}, 2<<20)
	if w := loansUpload(c["alice"], "/api/loans/"+l["id"].(string)+"/photo", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", w.Code)
	}
}

func TestLoansReminderAndBackup(t *testing.T) {
	s, c := loansServer(t)
	due := time.Now().AddDate(0, 0, 10).Format(time.DateOnly)
	_, l := c["alice"].do("POST", "/api/loans", map[string]any{"dir": "lent", "what": "Perceuse", "person": "Voisin", "due": due, "remindDays": 3})
	c["alice"].do("PUT", "/api/loans/"+l["id"].(string)+"/share", map[string]any{"groups": []string{"famille"}})
	c["carl"].do("POST", "/api/loans", map[string]any{"dir": "borrowed", "what": "Livre", "person": "Médiathèque", "due": due, "remindDays": -1})
	c["admin"].do("POST", "/api/loans", map[string]any{"dir": "borrowed", "what": "Échelle", "person": "Jean", "due": due})

	sent := map[string][]string{}
	send := func(u store.User, key string, args []string) { sent[u.Username] = append(sent[u.Username], key) }
	if n := s.loansRemind(time.Now(), send); n != 0 {
		t.Fatalf("too early: %d", n)
	}
	later := time.Now().AddDate(0, 0, 8)
	if n := s.loansRemind(later, send); n != 1 {
		t.Fatalf("reminders: %d %v", n, sent)
	}
	if len(sent["alice"]) != 1 || len(sent["bob"]) != 1 || len(sent["carl"]) != 0 || sent["alice"][0] != loansKeyLent {
		t.Fatalf("sent %v", sent)
	}
	if n := s.loansRemind(later, send); n != 0 {
		t.Fatalf("reminded twice: %d", n)
	}
	if n := s.loansRemind(time.Now().AddDate(0, 0, 10), send); n != 1 || sent["admin"][0] != loansKeyBorrow {
		t.Fatalf("on the day: %d %v", n, sent)
	}
	if n := s.loansRemind(time.Now().AddDate(0, 0, 18), send); n != 2 || sent["admin"][1] != loansKeyBorrowLate {
		t.Fatalf("late: %d %v", n, sent)
	}
	_ = s.store.Update(func(st *store.State) error { st.LoansApp.Off = true; return nil })
	if s.loansRemind(time.Now().AddDate(0, 1, 0), send) != 0 {
		t.Fatal("reminder while off")
	}
	if loansDate("2026-12-24", "fr") != "24/12/2026" || loansDate("2026-12-24", "en") != "2026-12-24" {
		t.Fatal("loansDate")
	}

	// Configuration backup: in the encrypted part; an import adds what is missing.
	list := s.loansBackup()
	if len(list) != 3 {
		t.Fatalf("backup: %d", len(list))
	}
	s2, _ := loansServer(t)
	list = append(list, loans.Loan{ID: "0123456789abcdef", Owner: "ghost", Dir: "lent", What: "x", Person: "y", Since: "2026-01-01"})
	sec := s2.loansPlan(list, nil)
	var create, skip int
	for _, it := range sec.Items {
		switch it.Action {
		case confbackup.Create:
			create++
		case confbackup.Skip:
			skip++
		}
	}
	if create != 3 || skip != 1 {
		t.Fatalf("plan: %+v", sec.Items)
	}
	db, _ := s2.loansDB()
	for _, l := range list[:3] {
		if err := db.Import(l); err != nil {
			t.Fatal(err)
		}
	}
	if db.Count() != 3 {
		t.Fatalf("imported %d", db.Count())
	}
	s2.loansUserGone("alice")
	if db.Count() != 2 {
		t.Fatalf("after user deleted: %d", db.Count())
	}
}
