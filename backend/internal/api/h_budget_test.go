package api

import (
	"encoding/base64"
	"net/http"
	"testing"

	"strataos/internal/store"
)

func budgetServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.budgetRoutes()
	oldG, oldL := budgetGroupsOf, budgetGroups
	budgetGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	budgetGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { budgetGroupsOf, budgetGroups = oldG, oldL })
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

const budgetCSV = "Date;Libellé;Débit euros;Crédit euros;\n04/12/2026;PRLV SEPA EDF CLIENTS;82,10;;\n03/12/2026;VIR SALAIRE ACME;;2 100,00;\n02/12/2026;CB INCONNU;12,00;;\n"

func TestBudgetAccess(t *testing.T) {
	_, c := budgetServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, b := alice.do("POST", "/api/budget", map[string]any{"name": "Maison", "defaults": true, "names": map[string]string{"energy": "Énergie"}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, b)
	}
	id := b["id"].(string)
	acc := b["accountList"].([]any)[0].(map[string]any)["id"].(string)
	cats := b["categories"].([]any)
	var other string
	for _, x := range cats {
		if x.(map[string]any)["key"] == "other" {
			other = x.(map[string]any)["id"].(string)
		}
	}

	// Import: a preview adds nothing, then the import, then again (nothing new).
	data := base64.StdEncoding.EncodeToString([]byte(budgetCSV))
	code, pv := alice.do("POST", "/api/budget/"+id+"/import", map[string]any{"account": acc, "name": "releve.csv", "data": data, "preview": true})
	if code != http.StatusOK || pv["new"].(float64) != 3 || pv["format"] != "csv" || len(pv["sample"].([]any)) != 3 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if s0 := pv["sample"].([]any)[0].(map[string]any); s0["category"] != "Énergie" {
		t.Errorf("preview category: %v", s0)
	}
	code, out := alice.do("POST", "/api/budget/"+id+"/import", map[string]any{"account": acc, "name": "releve.csv", "data": data})
	if code != http.StatusOK || out["import"].(map[string]any)["added"].(float64) != 3 || out["classified"].(float64) != 2 {
		t.Fatalf("import: %d %v", code, out)
	}
	importID := out["import"].(map[string]any)["id"].(string)
	if _, out = alice.do("POST", "/api/budget/"+id+"/import", map[string]any{"account": acc, "data": data}); out["import"].(map[string]any)["added"].(float64) != 0 {
		t.Fatalf("second import: %v", out)
	}
	code, m := alice.do("GET", "/api/budget/"+id+"/month?m=2026-12", nil)
	view := m["view"].(map[string]any)
	if code != http.StatusOK || view["income"].(float64) != 210000 || view["expense"].(float64) != 9410 || view["toClassify"].(float64) != 1 || len(m["history"].([]any)) != 12 {
		t.Fatalf("month: %d %v", code, m)
	}
	var unknown string
	for _, x := range view["tx"].([]any) {
		if tx := x.(map[string]any); tx["label"] == "CB INCONNU" {
			unknown = tx["id"].(string)
		}
	}

	// Private: nobody else reads, changes or lists it — not even an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/budget/" + id}, {"PUT", "/api/budget/" + id}, {"DELETE", "/api/budget/" + id},
			{"PUT", "/api/budget/" + id + "/share"}, {"GET", "/api/budget/" + id + "/month"}, {"GET", "/api/budget/" + id + "/suggestions"},
			{"POST", "/api/budget/" + id + "/accounts"}, {"PUT", "/api/budget/" + id + "/accounts/" + acc}, {"DELETE", "/api/budget/" + id + "/accounts/" + acc},
			{"POST", "/api/budget/" + id + "/categories"}, {"DELETE", "/api/budget/" + id + "/categories/" + other},
			{"POST", "/api/budget/" + id + "/rules"}, {"POST", "/api/budget/" + id + "/rules/apply"},
			{"POST", "/api/budget/" + id + "/recurring"}, {"POST", "/api/budget/" + id + "/tx"},
			{"PUT", "/api/budget/" + id + "/tx/" + unknown}, {"PUT", "/api/budget/" + id + "/tx/" + unknown + "/category"}, {"DELETE", "/api/budget/" + id + "/tx/" + unknown},
			{"POST", "/api/budget/" + id + "/import"}, {"DELETE", "/api/budget/" + id + "/imports/" + importID},
		} {
			body := map[string]any{"name": "pwned", "users": []string{name}, "account": acc, "data": data, "label": "x", "category": other, "match": "x"}
			if w := cl.req(rq.m, rq.p, body); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		_, l := cl.do("GET", "/api/budget", nil)
		if bs, _ := l["budgets"].([]any); len(bs) != 0 {
			t.Errorf("%s lists alice's budget: %v", name, bs)
		}
	}

	// Shared read only with the group: bob reads, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/budget/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/budget/"+id, nil); code != http.StatusOK || out["canEdit"] != false {
		t.Fatalf("bob reads: %d %v", code, out)
	} else if sh := out["share"].(map[string]any); len(sh["groups"].([]any)) != 0 {
		t.Fatalf("bob sees who else has the budget: %v", sh)
	}
	if code, _ := bob.do("GET", "/api/budget/"+id+"/month?m=2026-12", nil); code != http.StatusOK {
		t.Fatal("bob reads the month")
	}
	for _, rq := range []struct{ m, p string }{
		{"PUT", "/api/budget/" + id + "/tx/" + unknown + "/category"}, {"POST", "/api/budget/" + id + "/import"},
		{"POST", "/api/budget/" + id + "/accounts"}, {"DELETE", "/api/budget/" + id + "/imports/" + importID}, {"DELETE", "/api/budget/" + id},
		{"PUT", "/api/budget/" + id + "/share"},
	} {
		if w := bob.req(rq.m, rq.p, map[string]any{"name": "x", "account": acc, "data": data, "category": other}); w.Code != http.StatusForbidden {
			t.Errorf("bob read only %s %s: %d", rq.m, rq.p, w.Code)
		}
	}
	if code, _ := carl.do("GET", "/api/budget/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl reads: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/budget/"+id+"/share", map[string]any{"users": []string{"typo"}}); code != http.StatusBadRequest {
		t.Fatal("unknown account")
	}
	if code, _ := alice.do("PUT", "/api/budget/"+id+"/share", map[string]any{"groups": []string{"sudo"}}); code != http.StatusBadRequest {
		t.Fatal("unknown group")
	}

	// With changes for carl: carl classifies and remembers; cannot delete or share.
	if code, _ := alice.do("PUT", "/api/budget/"+id+"/share", map[string]any{"users": []string{"carl"}, "edit": true}); code != http.StatusOK {
		t.Fatal("share with carl")
	}
	if code, out := carl.do("PUT", "/api/budget/"+id+"/tx/"+unknown+"/category", map[string]any{"category": other, "remember": "inconnu"}); code != http.StatusOK {
		t.Fatalf("carl classifies: %d %v", code, out)
	} else if r := out["rules"].([]any)[0].(map[string]any); r["match"] != "inconnu" || r["sign"].(float64) != -1 {
		t.Fatalf("rule remembered: %v", r)
	}
	if code, _ := carl.do("DELETE", "/api/budget/"+id, nil); code != http.StatusForbidden {
		t.Fatal("carl deletes")
	}
	if code, _ := carl.do("PUT", "/api/budget/"+id+"/share", map[string]any{"users": []string{"bob"}}); code != http.StatusForbidden {
		t.Fatal("carl shares")
	}
	// Undo the import: its three transactions go.
	if code, out := carl.do("DELETE", "/api/budget/"+id+"/imports/"+importID, nil); code != http.StatusOK || out["tx"].(float64) != 0 {
		t.Fatalf("undo: %d %v", code, out)
	}

	// Bad input.
	for _, body := range []map[string]any{
		{"account": acc, "data": "!!!"},
		{"account": "nope", "data": data},
		{"account": acc, "data": base64.StdEncoding.EncodeToString([]byte("hello"))},
	} {
		if code, _ := alice.do("POST", "/api/budget/"+id+"/import", body); code != http.StatusBadRequest {
			t.Errorf("import %v: %d", body["account"], code)
		}
	}
	if code, _ := alice.do("GET", "/api/budget/"+id+"/month?m=2026-13", nil); code != http.StatusBadRequest {
		t.Error("bad month")
	}

	// The administrator turns the app off: its API answers 403, /api/ui lists it.
	if code, _ := alice.do("PUT", "/api/budget/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatal("a user changes the settings")
	}
	if code, _ := admin.do("PUT", "/api/budget/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("admin turns off")
	}
	if code, _ := alice.do("GET", "/api/budget", nil); code != http.StatusForbidden {
		t.Fatalf("off: %d", code)
	}
	if code, out := admin.do("GET", "/api/budget/settings", nil); code != http.StatusOK || out["off"] != true || out["count"].(float64) != 1 {
		t.Fatalf("settings: %v", out)
	}
	_, _ = admin.do("PUT", "/api/budget/settings", map[string]any{"off": false})

	// The owner deletes it.
	if code, _ := alice.do("DELETE", "/api/budget/"+id, nil); code != http.StatusOK {
		t.Fatal("owner deletes")
	}
}

func TestBudgetBackupPlan(t *testing.T) {
	s, c := budgetServer(t)
	_, b := c["alice"].do("POST", "/api/budget", map[string]any{"name": "Foyer"})
	list := s.budgetBackup()
	if len(list) != 1 || list[0].ID != b["id"] {
		t.Fatalf("backup: %+v", list)
	}
	sec := s.budgetPlan(list, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != "same" {
		t.Fatalf("plan: %+v", sec)
	}
	list[0].ID, list[0].Owner = "0123456789abcdef", "ghost"
	if sec := s.budgetPlan(list, nil); sec.Items[0].Action != "skip" {
		t.Fatalf("unknown owner: %+v", sec)
	}
}
