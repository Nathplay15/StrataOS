package api

import (
	"net/http"
	"testing"

	"strataos/internal/accounts"
	"strataos/internal/store"
)

func mealsServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.mealsRoutes()
	s.recipesRoutes()
	oldOf, oldAll, oldR := mealsGroupsOf, mealsAllGroups, recipesGroupsOf
	groups := func(u string) []string {
		switch u {
		case "alice", "marie":
			return []string{"famille"}
		}
		return []string{}
	}
	mealsGroupsOf, recipesGroupsOf = groups, groups
	mealsAllGroups = func() ([]accounts.Group, error) {
		return []accounts.Group{{Name: "famille", Members: []string{"alice", "marie"}}, {Name: "travail", Members: []string{"bob"}}}, nil
	}
	t.Cleanup(func() { mealsGroupsOf, mealsAllGroups, recipesGroupsOf = oldOf, oldAll, oldR })
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		for _, u := range []string{"alice", "marie", "bob"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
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

func mustDo(t *testing.T, c *jarClient, method, path string, body any, want int) map[string]any {
	t.Helper()
	code, out := c.do(method, path, body)
	if code != want {
		t.Fatalf("%s %s: %d (want %d) %v", method, path, code, want, out)
	}
	return out
}

func TestMealsAccess(t *testing.T) {
	_, c := mealsServer(t)
	alice, marie, bob, admin := c["alice"], c["marie"], c["bob"], c["admin"]

	p := mustDo(t, alice, "POST", "/api/meals", map[string]any{"name": "Famille"}, http.StatusOK)
	id := p["id"].(string)
	if p["servings"].(float64) != 4 || len(p["slots"].([]any)) != 2 || p["share"].(map[string]any)["mode"] != "private" {
		t.Fatalf("new plan %v", p)
	}
	m := mustDo(t, alice, "POST", "/api/meals/"+id+"/meals", map[string]any{"day": "2026-12-24", "slot": "dinner", "title": "Dinde"}, http.StatusOK)
	mid := m["id"].(string)

	// Private: nobody else, administrators included, even knows it exists.
	for _, who := range []*jarClient{marie, bob, admin} {
		mustDo(t, who, "GET", "/api/meals/"+id, nil, http.StatusNotFound)
		mustDo(t, who, "PUT", "/api/meals/"+id+"/meals/"+mid, map[string]any{"day": "2026-12-25"}, http.StatusNotFound)
		mustDo(t, who, "DELETE", "/api/meals/"+id+"/meals/"+mid, nil, http.StatusNotFound)
		mustDo(t, who, "POST", "/api/meals/"+id+"/meals", map[string]any{"day": "2026-12-24", "slot": "lunch", "title": "X"}, http.StatusNotFound)
		mustDo(t, who, "GET", "/api/meals/"+id+"/ingredients?from=2026-12-21", nil, http.StatusNotFound)
		mustDo(t, who, "POST", "/api/meals/"+id+"/copy", map[string]any{"from": "2026-12-21", "to": "2026-12-28", "days": 7}, http.StatusNotFound)
		mustDo(t, who, "POST", "/api/meals/"+id+"/clear?from=2026-12-21", nil, http.StatusNotFound)
		mustDo(t, who, "DELETE", "/api/meals/"+id, nil, http.StatusNotFound)
		if out := mustDo(t, who, "GET", "/api/meals", nil, http.StatusOK); len(out["plans"].([]any)) != 0 {
			t.Fatalf("plan listed for another account: %v", out)
		}
	}

	// A group alice is not in is refused; her group is accepted.
	mustDo(t, alice, "PUT", "/api/meals/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "travail"}}, http.StatusBadRequest)
	mustDo(t, alice, "PUT", "/api/meals/"+id, map[string]any{"share": map[string]any{"mode": "group", "group": "famille"}}, http.StatusOK)
	out := mustDo(t, marie, "GET", "/api/meals/"+id+"?from=2026-12-21", nil, http.StatusOK)
	if ms := out["meals"].([]any); len(ms) != 1 || out["plan"].(map[string]any)["mine"] != false {
		t.Fatalf("marie's view %v", out)
	}
	// Marie moves the meal (drag and drop) but cannot rename, share or delete the plan.
	mv := mustDo(t, marie, "PUT", "/api/meals/"+id+"/meals/"+mid, map[string]any{"day": "2026-12-25", "slot": "lunch", "servings": 8}, http.StatusOK)
	if mv["day"] != "2026-12-25" || mv["slot"] != "lunch" || mv["servings"].(float64) != 8 {
		t.Fatalf("moved %v", mv)
	}
	mustDo(t, marie, "PUT", "/api/meals/"+id, map[string]any{"name": "À moi"}, http.StatusForbidden)
	mustDo(t, marie, "DELETE", "/api/meals/"+id, nil, http.StatusForbidden)
	mustDo(t, bob, "GET", "/api/meals/"+id, nil, http.StatusNotFound)

	// Bad values.
	for _, body := range []map[string]any{
		{"day": "2026-13-01", "slot": "lunch", "title": "A"},
		{"day": "2026-12-24", "slot": "brunch", "title": "A"},
		{"day": "2026-12-24", "slot": "lunch", "title": "  "},
		{"day": "2026-12-24", "slot": "lunch", "title": "A", "servings": 99},
		{"day": "2026-12-24", "slot": "lunch", "recipe": "nope"},
	} {
		mustDo(t, alice, "POST", "/api/meals/"+id+"/meals", body, http.StatusBadRequest)
	}
	mustDo(t, alice, "GET", "/api/meals/"+id+"?from=yesterday", nil, http.StatusBadRequest)
	mustDo(t, alice, "GET", "/api/meals/"+id+"?days=90", nil, http.StatusBadRequest)

	// Copy the week onto the next one, then clear it.
	if out := mustDo(t, alice, "POST", "/api/meals/"+id+"/copy", map[string]any{"from": "2026-12-21", "to": "2026-12-28", "days": 7}, http.StatusOK); out["copied"].(float64) != 1 {
		t.Fatalf("copy %v", out)
	}
	if out := mustDo(t, alice, "GET", "/api/meals/"+id+"?from=2027-01-01", nil, http.StatusOK); len(out["meals"].([]any)) != 1 {
		t.Fatalf("copied week %v", out)
	}
	if out := mustDo(t, marie, "POST", "/api/meals/"+id+"/clear?from=2026-12-28", nil, http.StatusOK); out["removed"].(float64) != 1 {
		t.Fatalf("clear %v", out)
	}

	// Owner deletes.
	mustDo(t, alice, "DELETE", "/api/meals/"+id+"/meals/"+mid, nil, http.StatusOK)
	mustDo(t, alice, "DELETE", "/api/meals/"+id+"/meals/"+mid, nil, http.StatusNotFound)
	mustDo(t, alice, "DELETE", "/api/meals/"+id, nil, http.StatusOK)
	mustDo(t, marie, "GET", "/api/meals/"+id, nil, http.StatusNotFound)
}

func TestMealsRecipes(t *testing.T) {
	s, c := mealsServer(t)
	alice, marie, bob := c["alice"], c["marie"], c["bob"]

	rc := mustDo(t, alice, "POST", "/api/recipes", map[string]any{"title": "Gratin dauphinois", "servings": 4, "ingredients": []string{"1 kg pommes de terre", "50 cl crème", "sel"}}, http.StatusOK)
	rid := rc["id"].(string)
	p := mustDo(t, alice, "POST", "/api/meals", map[string]any{"name": "Semaine", "servings": 6, "share": map[string]any{"mode": "people", "users": []string{"marie", "bob"}}}, http.StatusOK)
	id := p["id"].(string)

	// Bob cannot plan a recipe he cannot read.
	mustDo(t, bob, "POST", "/api/meals/"+id+"/meals", map[string]any{"day": "2026-12-22", "slot": "dinner", "recipe": rid}, http.StatusBadRequest)
	m := mustDo(t, alice, "POST", "/api/meals/"+id+"/meals", map[string]any{"day": "2026-12-22", "slot": "dinner", "recipe": rid, "title": "ignored"}, http.StatusOK)
	if m["title"] != "Gratin dauphinois" || m["recipeOk"] != true || m["servings"].(float64) != 6 || m["recipeServings"].(float64) != 4 {
		t.Fatalf("recipe meal %v", m)
	}
	mustDo(t, alice, "POST", "/api/meals/"+id+"/meals", map[string]any{"day": "2026-12-23", "slot": "lunch", "title": "Restes"}, http.StatusOK)

	// Alice sees the ingredients; marie, who cannot read the recipe, sees
	// only its title and no ingredient.
	ing := mustDo(t, alice, "GET", "/api/meals/"+id+"/ingredients?from=2026-12-21", nil, http.StatusOK)
	ms := ing["meals"].([]any)
	if len(ms) != 1 || len(ms[0].(map[string]any)["ingredients"].([]any)) != 3 || len(ing["others"].([]any)) != 1 {
		t.Fatalf("alice ingredients %v", ing)
	}
	ing = mustDo(t, marie, "GET", "/api/meals/"+id+"/ingredients?from=2026-12-21", nil, http.StatusOK)
	if len(ing["meals"].([]any)) != 0 || len(ing["others"].([]any)) != 2 || ing["others"].([]any)[0].(map[string]any)["why"] != "hidden" {
		t.Fatalf("marie ingredients %v", ing)
	}
	week := mustDo(t, marie, "GET", "/api/meals/"+id+"?from=2026-12-21", nil, http.StatusOK)
	first := week["meals"].([]any)[0].(map[string]any)
	if first["title"] != "Gratin dauphinois" || first["recipeOk"] != false || first["cover"] != "" {
		t.Fatalf("marie week %v", first)
	}
	// Marie cannot change the text of a recipe she cannot read... nor
	// replace its recipe by a text without saying so: the title stays.
	mustDo(t, marie, "PUT", "/api/meals/"+id+"/meals/"+m["id"].(string), map[string]any{"title": "Autre"}, http.StatusOK)
	week = mustDo(t, alice, "GET", "/api/meals/"+id+"?from=2026-12-21", nil, http.StatusOK)
	if week["meals"].([]any)[0].(map[string]any)["title"] != "Gratin dauphinois" {
		t.Fatalf("recipe title changed %v", week)
	}
	// Shared with marie, the recipe is readable.
	mustDo(t, alice, "PUT", "/api/recipes/"+rid+"/share", map[string]any{"users": []string{"marie"}}, http.StatusOK)
	ing = mustDo(t, marie, "GET", "/api/meals/"+id+"/ingredients?from=2026-12-21", nil, http.StatusOK)
	if len(ing["meals"].([]any)) != 1 {
		t.Fatalf("marie after share %v", ing)
	}
	// Bob is only on the plan: who else has it is hidden from him.
	if p := mustDo(t, bob, "GET", "/api/meals/"+id, nil, http.StatusOK)["plan"].(map[string]any); p["share"].(map[string]any)["users"] != nil {
		t.Fatalf("share shown to bob %v", p)
	}

	// Recipes app off: meals keep their titles, no ingredient.
	_ = s.store.Update(func(st *store.State) error { st.RecipesApp.Off = true; return nil })
	ing = mustDo(t, alice, "GET", "/api/meals/"+id+"/ingredients?from=2026-12-21", nil, http.StatusOK)
	if len(ing["meals"].([]any)) != 0 || len(ing["others"].([]any)) != 2 {
		t.Fatalf("recipes off %v", ing)
	}
}

func TestMealsSettingsAndUserGone(t *testing.T) {
	s, c := mealsServer(t)
	alice, marie, admin := c["alice"], c["marie"], c["admin"]
	id := mustDo(t, alice, "POST", "/api/meals", map[string]any{"name": "A", "share": map[string]any{"mode": "people", "users": []string{"marie"}}}, http.StatusOK)["id"].(string)
	mustDo(t, marie, "POST", "/api/meals", map[string]any{"name": "M"}, http.StatusOK)

	mustDo(t, alice, "PUT", "/api/meals/settings", map[string]any{"off": true}, http.StatusForbidden)
	if out := mustDo(t, admin, "PUT", "/api/meals/settings", map[string]any{"off": true}, http.StatusOK); out["off"] != true || out["count"].(float64) != 2 {
		t.Fatalf("settings %v", out)
	}
	mustDo(t, alice, "GET", "/api/meals", nil, http.StatusForbidden)
	var off []string
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if len(off) == 0 || off[len(off)-1] != "meals" {
		t.Fatalf("appsOff %v", off)
	}
	mustDo(t, admin, "PUT", "/api/meals/settings", map[string]any{"off": false}, http.StatusOK)

	// Marie's account is deleted: her plan goes, alice's is private again.
	s.mealsUserGone("marie")
	if n := s.meals().Count(); n != 1 {
		t.Fatalf("plans left %d", n)
	}
	if p := mustDo(t, alice, "GET", "/api/meals/"+id, nil, http.StatusOK)["plan"].(map[string]any); p["share"].(map[string]any)["mode"] != "private" {
		t.Fatalf("share after user gone %v", p)
	}

	// Configuration backup: exported, and an import adds only what is missing.
	plans := s.mealsBackup()
	if len(plans) != 1 {
		t.Fatalf("backup %v", plans)
	}
	sec := s.mealsPlan(plans, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != "same" {
		t.Fatalf("plan %+v", sec)
	}
}
