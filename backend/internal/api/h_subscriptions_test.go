package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/store"
	"strataos/internal/subscriptions"
)

func subsServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.subscriptionsRoutes()
	oldG, oldL := subsGroupsOf, subsGroups
	subsGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	subsGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { subsGroupsOf, subsGroups = oldG, oldL })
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

func TestSubscriptionsAccess(t *testing.T) {
	_, c := subsServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	renewal := time.Now().AddDate(0, 0, 10).Format(time.DateOnly)
	code, it := alice.do("POST", "/api/subscriptions", map[string]any{"name": "Netflix famille", "category": "video", "price": 1999, "currency": "EUR",
		"period": "month", "renewal": renewal, "paidWith": "SUB-CARD-42"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, it)
	}
	id := it["id"].(string)
	if it["mine"] != true || it["daysToRenewal"].(float64) != 10 || it["yearly"].(float64) != 23988 || it["monthly"].(float64) != 1999 || it["active"] != true {
		t.Fatalf("created view: %v", it)
	}
	for _, bad := range []map[string]any{{"name": ""}, {"name": "x", "period": "daily"}, {"name": "x", "url": "javascript:alert(1)"}, {"name": strings.Repeat("x", 200)}} {
		if code, out := alice.do("POST", "/api/subscriptions", bad); code != http.StatusBadRequest {
			t.Fatalf("%v: %d %v", bad, code, out)
		}
	}

	// Private: nobody else sees, changes, deletes or exports it — not even
	// an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/subscriptions/" + id}, {"PUT", "/api/subscriptions/" + id}, {"DELETE", "/api/subscriptions/" + id},
			{"PUT", "/api/subscriptions/" + id + "/share"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		_, l := cl.do("GET", "/api/subscriptions", nil)
		if items, _ := l["items"].([]any); len(items) != 0 {
			t.Errorf("%s lists alice's private subscription: %v", name, items)
		}
		if tot, _ := l["totals"].([]any); len(tot) != 0 {
			t.Errorf("%s totals count alice's subscription: %v", name, tot)
		}
		if w := cl.req("GET", "/api/subscriptions/export.csv", nil); strings.Contains(w.Body.String(), "SUB-CARD-42") {
			t.Errorf("%s exports alice's private subscription", name)
		}
	}
	_, l := alice.do("GET", "/api/subscriptions", nil)
	if tot := l["totals"].([]any); len(tot) != 1 || tot[0].(map[string]any)["monthly"].(float64) != 1999 {
		t.Fatalf("totals: %v", l["totals"])
	}

	// Shared read only with the group: bob sees, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/subscriptions/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/subscriptions/"+id+"/share", map[string]any{"users": []string{"nobody"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/subscriptions/"+id+"/share", map[string]any{"groups": []string{"wheel"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	code, out := bob.do("GET", "/api/subscriptions/"+id, nil)
	if code != http.StatusOK || out["canEdit"] != false || out["mine"] != false || len(out["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob read: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/subscriptions/"+id, map[string]any{"price": 1}); code != http.StatusForbidden {
		t.Fatalf("bob edit read-only: %d", code)
	}
	if code, _ := carl.do("GET", "/api/subscriptions/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl read: %d", code)
	}
	if w := bob.req("GET", "/api/subscriptions/export.csv", nil); !strings.Contains(w.Body.String(), "SUB-CARD-42") {
		t.Fatal("bob's export misses the shared subscription")
	}

	// With editing: bob changes it, not its sharing, nor deletes it.
	_, _ = alice.do("PUT", "/api/subscriptions/"+id+"/share", map[string]any{"groups": []string{"famille"}, "edit": true})
	code, out = bob.do("PUT", "/api/subscriptions/"+id, map[string]any{"price": 2199, "rev": 0})
	if code != http.StatusOK || out["price"].(float64) != 2199 || out["updatedBy"] != "bob" {
		t.Fatalf("bob edit: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/subscriptions/"+id, map[string]any{"price": 1, "rev": 1}); code != http.StatusConflict {
		t.Fatalf("stale revision: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/subscriptions/"+id+"/share", map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("bob share: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/subscriptions/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob delete: %d", code)
	}

	// The spreadsheet in French.
	w := alice.req("GET", "/api/subscriptions/export.csv?lang=fr", nil)
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/csv") || !strings.Contains(w.Body.String(), "21.99,EUR") {
		t.Fatalf("csv: %d %q %s", w.Code, w.Header().Get("Content-Type"), w.Body)
	}

	// Turned off by an administrator: hidden and refused.
	if code, _ := alice.do("PUT", "/api/subscriptions/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/subscriptions/settings", map[string]any{"off": true}); code != http.StatusOK || out["count"].(float64) != 1 || out["off"] != true {
		t.Fatalf("settings: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/subscriptions", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if w := alice.req("GET", "/api/subscriptions/export.csv", nil); w.Code != http.StatusForbidden {
		t.Fatalf("app off, export: %d", w.Code)
	}
	_, _ = admin.do("PUT", "/api/subscriptions/settings", map[string]any{"off": false})

	// Owner deletes.
	if code, _ := alice.do("DELETE", "/api/subscriptions/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := bob.do("GET", "/api/subscriptions/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("deleted: %d", code)
	}
}

func TestSubscriptionsReminderAndBackup(t *testing.T) {
	s, c := subsServer(t)
	soon := time.Now().AddDate(-1, 0, 5).Format(time.DateOnly) // renewed every year, in 5 days
	_, _ = c["alice"].do("POST", "/api/subscriptions", map[string]any{"name": "Assurance auto", "period": "year", "price": 48000, "renewal": soon})
	_, _ = c["admin"].do("POST", "/api/subscriptions", map[string]any{"name": "Box", "period": "month", "price": 3999, "renewal": soon,
		"commitmentEnd": time.Now().AddDate(0, 0, 20).Format(time.DateOnly)})
	_, _ = c["admin"].do("POST", "/api/subscriptions", map[string]any{"name": "Muet", "period": "year", "renewal": soon, "remindDays": -1})
	if n := s.subsRemind(time.Now()); n != 2 {
		t.Fatalf("reminders: %d", n)
	}
	if n := s.subsRemind(time.Now()); n != 0 {
		t.Fatalf("reminded twice: %d", n)
	}
	_ = s.store.Update(func(st *store.State) error { st.SubscriptionsApp.Off = true; return nil })
	if s.subsRemind(time.Now().AddDate(1, 0, 0)) != 0 {
		t.Fatal("reminder while off")
	}
	_ = s.store.Update(func(st *store.State) error { st.SubscriptionsApp.Off = false; return nil })

	// Configuration backup: in the encrypted part; an import adds what is missing.
	list := s.subsBackup()
	if len(list) != 3 {
		t.Fatalf("backup: %d", len(list))
	}
	s2, _ := subsServer(t)
	list = append(list, subscriptions.Sub{ID: "0123456789abcdef", Owner: "ghost", Name: "x", Period: "month"})
	sec := s2.subsPlan(list, nil)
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
	db, _ := s2.subsDB()
	for _, x := range list[:3] {
		if err := db.Import(x); err != nil {
			t.Fatal(err)
		}
	}
	if db.Count() != 3 {
		t.Fatalf("imported %d", db.Count())
	}
	// User deleted: their subscriptions go.
	s2.subsUserGone("alice")
	if db.Count() != 2 {
		t.Fatalf("after user deleted: %d", db.Count())
	}
	if got := appsOff(&store.State{SubscriptionsApp: store.SubscriptionsApp{Off: true}}); len(got) != 1 || got[0] != "subscriptions" {
		t.Fatalf("appsOff %v", got)
	}
}
