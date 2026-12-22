package api

import (
	"net/http"
	"testing"

	"strataos/internal/store"
)

func kittyServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.kittyRoutes()
	oldG, oldL := kittyGroupsOf, kittyGroups
	kittyGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	kittyGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { kittyGroupsOf, kittyGroups = oldG, oldL })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users[len(st.Users)-3].FullName = "Alice Martin"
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

func TestKittyAccess(t *testing.T) {
	_, c := kittyServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, g := alice.do("POST", "/api/kitty", map[string]any{"name": "Vacances", "currency": "EUR", "members": []map[string]any{{"name": "Zoé"}}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, g)
	}
	id := g["id"].(string)
	members := g["members"].([]any)
	if len(members) != 2 || members[0].(map[string]any)["name"] != "Alice Martin" || g["me"] != "m1" {
		t.Fatalf("members: %v me %v", members, g["me"])
	}
	add := map[string]any{"title": "Courses", "date": "2026-07-01", "paidBy": "m1", "amount": 4000, "for": []map[string]any{{"member": "m1"}, {"member": "m2"}}}
	if code, out := alice.do("POST", "/api/kitty/"+id+"/expenses", add); code != http.StatusOK {
		t.Fatalf("expense: %d %v", code, out)
	} else if out["myBalance"].(float64) != 2000 || len(out["settle"].([]any)) != 1 {
		t.Fatalf("balance: %v settle %v", out["myBalance"], out["settle"])
	}

	// Private: nobody else reads, changes, deletes or lists it — not even
	// an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/kitty/" + id}, {"PUT", "/api/kitty/" + id}, {"DELETE", "/api/kitty/" + id},
			{"PUT", "/api/kitty/" + id + "/share"}, {"PUT", "/api/kitty/" + id + "/closed"},
			{"POST", "/api/kitty/" + id + "/members"}, {"PUT", "/api/kitty/" + id + "/members/m2"}, {"DELETE", "/api/kitty/" + id + "/members/m2"},
			{"POST", "/api/kitty/" + id + "/expenses"}, {"PUT", "/api/kitty/" + id + "/expenses/e3"}, {"DELETE", "/api/kitty/" + id + "/expenses/e3"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "users": []string{name}, "user": name}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		_, l := cl.do("GET", "/api/kitty", nil)
		if gs, _ := l["groups"].([]any); len(gs) != 0 {
			t.Errorf("%s lists alice's kitty: %v", name, gs)
		}
	}

	// Shared read only with the group: bob reads, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/kitty/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/kitty/"+id, nil); code != http.StatusOK || out["canEdit"] != false {
		t.Fatalf("bob reads: %d %v", code, out)
	} else if sh := out["share"].(map[string]any); len(sh["groups"].([]any)) != 0 {
		t.Fatalf("bob sees who else has the kitty: %v", sh)
	}
	if code, _ := bob.do("POST", "/api/kitty/"+id+"/expenses", add); code != http.StatusForbidden {
		t.Fatalf("bob adds read only: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/kitty/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := carl.do("GET", "/api/kitty/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl reads: %d", code)
	}
	// Unknown accounts or groups are refused.
	if code, _ := alice.do("PUT", "/api/kitty/"+id+"/share", map[string]any{"users": []string{"typo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/kitty/"+id+"/share", map[string]any{"groups": []string{"sudo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}
	if code, _ := alice.do("POST", "/api/kitty/"+id+"/members", map[string]any{"name": "X", "user": "typo"}); code != http.StatusBadRequest {
		t.Fatalf("unknown participant account: %d", code)
	}

	// Carl joins as a participant: he adds expenses, cannot share or delete.
	code, out := alice.do("POST", "/api/kitty/"+id+"/members", map[string]any{"name": "Carl", "user": "carl"})
	if code != http.StatusOK {
		t.Fatalf("add carl: %d %v", code, out)
	}
	cm := out["members"].([]any)[2].(map[string]any)["id"]
	add["paidBy"] = cm
	if code, out := carl.do("POST", "/api/kitty/"+id+"/expenses", add); code != http.StatusOK || out["canEdit"] != true || out["me"] != cm {
		t.Fatalf("carl adds: %d %v", code, out)
	}
	if code, _ := carl.do("PUT", "/api/kitty/"+id+"/share", map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("carl shares: %d", code)
	}
	if code, _ := carl.do("DELETE", "/api/kitty/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("carl deletes: %d", code)
	}
	if code, _ := carl.do("PUT", "/api/kitty/"+id+"/closed", map[string]any{"closed": true}); code != http.StatusForbidden {
		t.Fatalf("carl closes: %d", code)
	}

	// Bad input is refused with a reason.
	for _, bad := range []map[string]any{
		{"title": "x", "date": "2026-07-01", "paidBy": "m1", "amount": -5, "for": []map[string]any{{"member": "m1"}}},
		{"title": "x", "date": "2026-07-01", "paidBy": "m1", "amount": 5, "currency": "USD", "for": []map[string]any{{"member": "m1"}}},
		{"title": "x", "date": "demain", "paidBy": "m1", "amount": 5, "for": []map[string]any{{"member": "m1"}}},
	} {
		if code, _ := alice.do("POST", "/api/kitty/"+id+"/expenses", bad); code != http.StatusBadRequest {
			t.Errorf("bad expense %v: %d", bad, code)
		}
	}

	// The owner deletes.
	if code, _ := alice.do("DELETE", "/api/kitty/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := carl.do("GET", "/api/kitty/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("after delete: %d", code)
	}
}

func TestKittySettings(t *testing.T) {
	s, c := kittyServer(t)
	alice, admin := c["alice"], c["admin"]
	if code, _ := alice.do("GET", "/api/kitty/settings", nil); code != http.StatusForbidden {
		t.Fatalf("a user reads the settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/kitty/settings", map[string]any{"off": true}); code != http.StatusOK || out["off"] != true {
		t.Fatalf("turn off: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/kitty", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	var off []string
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if len(off) != 1 || off[0] != "kitty" {
		t.Fatalf("appsOff %v", off)
	}
	if code, _ := admin.do("PUT", "/api/kitty/settings", map[string]any{"off": false}); code != http.StatusOK {
		t.Fatal("turn on")
	}
	if code, _ := alice.do("GET", "/api/kitty", nil); code != http.StatusOK {
		t.Fatalf("app on: %d", code)
	}
}

func TestKittyConfigBackup(t *testing.T) {
	s, c := kittyServer(t)
	alice := c["alice"]
	_, g := alice.do("POST", "/api/kitty", map[string]any{"name": "Coloc", "currency": "CHF"})
	list := s.kittyBackup()
	if len(list) != 1 || list[0].ID != g["id"] {
		t.Fatalf("backup: %+v", list)
	}
	sec := s.kittyPlan(list, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != "same" {
		t.Fatalf("plan: %+v", sec)
	}
	list[0].Owner = "ghost"
	if sec := s.kittyPlan(list, nil); sec.Items[0].Action != "skip" {
		t.Fatalf("unknown owner: %+v", sec)
	}
}
