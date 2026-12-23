package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

func recipesServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.recipesRoutes()
	oldG, oldL, oldH := recipesGroupsOf, recipesGroups, recipesHTTP
	recipesGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	recipesGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { recipesGroupsOf, recipesGroups, recipesHTTP = oldG, oldL, oldH })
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

func rawPost(c *jarClient, path string, body string) *httptest.ResponseRecorder {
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
const pngBytes = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"

func TestRecipesAccess(t *testing.T) {
	_, c := recipesServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, rc := alice.do("POST", "/api/recipes", map[string]any{"title": "Crêpes", "servings": 4, "ingredients": []string{"250 g farine", "4 oeufs"}, "steps": []string{"Mélanger", "Cuire"}, "tags": []string{"dessert"}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, rc)
	}
	id := rc["id"].(string)
	if rc["mine"] != true || rc["ingredientCount"].(float64) != 2 {
		t.Fatalf("view: %v", rc)
	}
	if w := rawPost(alice, "/api/recipes/"+id+"/photos", pngBytes); w.Code != http.StatusOK {
		t.Fatalf("photo: %d %s", w.Code, w.Body)
	}
	if w := rawPost(alice, "/api/recipes/"+id+"/photos", "<svg onload=alert(1)>"); w.Code != http.StatusBadRequest {
		t.Fatalf("svg photo: %d", w.Code)
	}
	_, rc = alice.do("GET", "/api/recipes/"+id, nil)
	pid := rc["photos"].([]any)[0].(map[string]any)["id"].(string)

	// Private: nobody else reads, changes, deletes or sees it — not even an
	// administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/recipes/" + id}, {"PUT", "/api/recipes/" + id}, {"DELETE", "/api/recipes/" + id},
			{"PUT", "/api/recipes/" + id + "/share"}, {"PUT", "/api/recipes/" + id + "/favorite"},
			{"PUT", "/api/recipes/" + id + "/cover"}, {"GET", "/api/recipes/" + id + "/photos/" + pid},
			{"DELETE", "/api/recipes/" + id + "/photos/" + pid},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"title": "pwned", "users": []string{name}, "photo": pid}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := rawPost(cl, "/api/recipes/"+id+"/photos", pngBytes); w.Code != http.StatusNotFound {
			t.Errorf("%s photo upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/recipes", nil)
		if n := len(l["recipes"].([]any)); n != 0 {
			t.Errorf("%s sees %d recipes", name, n)
		}
	}

	// Shared with the family group, read only.
	if code, r := alice.do("PUT", "/api/recipes/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, r)
	}
	if code, _ := alice.do("PUT", "/api/recipes/"+id+"/share", map[string]any{"groups": []string{"inconnu"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/recipes/"+id+"/share", map[string]any{"users": []string{"mallory"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown user: %d", code)
	}
	code, rb := bob.do("GET", "/api/recipes/"+id, nil)
	if code != http.StatusOK || rb["canEdit"] != false || len(rb["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob reads: %d %v", code, rb)
	}
	if w := bob.req("GET", "/api/recipes/"+id+"/photos/"+pid, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("bob's photo: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if code, _ := bob.do("PUT", "/api/recipes/"+id, map[string]any{"title": "x"}); code != http.StatusForbidden {
		t.Fatalf("read-only edit: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/recipes/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/recipes/"+id+"/share", map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("bob reshares: %d", code)
	}
	if code, r := bob.do("PUT", "/api/recipes/"+id+"/favorite", map[string]any{"favorite": true}); code != http.StatusOK || r["favorite"] != true {
		t.Fatalf("favourite: %d %v", code, r)
	}
	if w := carl.req("GET", "/api/recipes/"+id, nil); w.Code != http.StatusNotFound {
		t.Fatalf("carl: %d", w.Code)
	}

	// With editing: bob changes it; a stale revision is refused.
	alice.do("PUT", "/api/recipes/"+id+"/share", map[string]any{"groups": []string{"famille"}, "edit": true})
	code, rb = bob.do("PUT", "/api/recipes/"+id, map[string]any{"rev": rb["rev"], "servings": 6})
	if code != http.StatusOK || rb["servings"].(float64) != 6 {
		t.Fatalf("bob edits: %d %v", code, rb)
	}
	if code, _ := alice.do("PUT", "/api/recipes/"+id, map[string]any{"rev": 1, "servings": 2}); code != http.StatusConflict {
		t.Fatalf("stale: %d", code)
	}

	// Search and tags.
	_, l := bob.do("GET", "/api/recipes?q=farine", nil)
	if len(l["recipes"].([]any)) != 1 || l["tags"].([]any)[0] != "dessert" {
		t.Fatalf("search: %v", l)
	}
	_, l = bob.do("GET", "/api/recipes?q=poulet", nil)
	if len(l["recipes"].([]any)) != 0 {
		t.Fatal("search matches")
	}

	// Turned off by the administrator: refused, and out of the menus.
	if code, _ := alice.do("PUT", "/api/recipes/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, r := admin.do("PUT", "/api/recipes/settings", map[string]any{"off": true}); code != http.StatusOK || r["off"] != true || r["count"].(float64) != 1 {
		t.Fatalf("off: %d %v", code, r)
	}
	if code, _ := alice.do("GET", "/api/recipes", nil); code != http.StatusForbidden {
		t.Fatalf("off list: %d", code)
	}
	admin.do("PUT", "/api/recipes/settings", map[string]any{"off": false})

	if code, _ := alice.do("DELETE", "/api/recipes/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestRecipesLimits(t *testing.T) {
	s, c := recipesServer(t)
	alice := c["alice"]
	big := strings.Repeat("x", 2<<20)
	if code, _ := alice.do("POST", "/api/recipes", map[string]any{"title": "x", "notes": big}); code != http.StatusBadRequest {
		t.Fatalf("huge body: %d", code)
	}
	_ = s.store.Update(func(st *store.State) error { st.RecipesApp.QuotaMB = 1; st.RecipesApp.PhotoMB = 1; return nil })
	_, rc := alice.do("POST", "/api/recipes", map[string]any{"title": "x"})
	id := rc["id"].(string)
	if w := rawPost(alice, "/api/recipes/"+id+"/photos", pngBytes+strings.Repeat("x", 2<<20)); w.Code != http.StatusBadRequest && w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("large photo: %d", w.Code)
	}
}

const recipePage = `<html><head><script type="application/ld+json">{"@type":"Recipe","name":"Soupe <i>verte</i>","recipeYield":"4",
"image":"https://img.example.com/soupe.png","recipeIngredient":["1 poireau","500 ml d'eau"],"recipeInstructions":"Couper.\nCuire."}</script></head></html>`

func TestRecipesImport(t *testing.T) {
	_, c := recipesServer(t)
	alice, admin := c["alice"], c["admin"]
	var asked []string
	recipesHTTP = func(_ context.Context, raw string) (*http.Response, error) {
		asked = append(asked, raw)
		h := http.Header{}
		body := recipePage
		if strings.HasSuffix(raw, ".png") {
			body = pngBytes
			h.Set("Content-Type", "image/png")
		} else {
			h.Set("Content-Type", "text/html; charset=utf-8")
		}
		return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(body)), ContentLength: int64(len(body))}, nil
	}
	code, rc := alice.do("POST", "/api/recipes/import", map[string]any{"url": "https://cuisine.example.com/soupe#top"})
	if code != http.StatusOK {
		t.Fatalf("import: %d %v", code, rc)
	}
	if rc["title"] != "Soupe verte" || rc["servings"].(float64) != 4 || len(rc["steps"].([]any)) != 2 || rc["source"] != "https://cuisine.example.com/soupe" || len(rc["photos"].([]any)) != 1 {
		t.Fatalf("imported: %v", rc)
	}

	// Never an internal address, nor another scheme: refused before any fetch.
	asked = nil
	for _, u := range []string{"http://127.0.0.1/", "http://192.168.1.1/x", "http://[::1]/", "file:///etc/passwd", "ftp://example.com/", "http://169.254.169.254/latest", "", "https://user:pw@example.com/"} {
		if code, _ := alice.do("POST", "/api/recipes/import", map[string]any{"url": u}); code != http.StatusBadRequest {
			t.Errorf("%q: %d", u, code)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("fetched %v", asked)
	}

	// A page without a recipe.
	recipesHTTP = func(_ context.Context, raw string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/html"}}, Body: io.NopCloser(strings.NewReader("<html>rien</html>"))}, nil
	}
	if code, _ := alice.do("POST", "/api/recipes/import", map[string]any{"url": "https://example.com/"}); code != http.StatusBadRequest {
		t.Fatalf("no recipe: %d", code)
	}
	// Turned off by the administrator.
	admin.do("PUT", "/api/recipes/settings", map[string]any{"noImport": true})
	if code, _ := alice.do("POST", "/api/recipes/import", map[string]any{"url": "https://example.com/"}); code != http.StatusForbidden {
		t.Fatalf("import off: %d", code)
	}
	_, l := alice.do("GET", "/api/recipes", nil)
	if l["canImport"] != false {
		t.Fatalf("canImport: %v", l["canImport"])
	}
}

func TestRecipesUserGoneAndAppsOff(t *testing.T) {
	s, c := recipesServer(t)
	c["carl"].do("POST", "/api/recipes", map[string]any{"title": "x"})
	db, _ := s.recipesDB()
	n := db.Count()
	s.recipesUserGone("carl")
	if db.Count() != n-1 {
		t.Fatal("recipes of a deleted account kept")
	}
	var off []string
	_ = s.store.Update(func(st *store.State) error { st.RecipesApp.Off = true; return nil })
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if len(off) != 1 || off[0] != "recipes" {
		t.Fatalf("appsOff: %v", off)
	}
}
