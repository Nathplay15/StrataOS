package api

import (
	"net/http"
	"slices"
	"testing"
)

func TestExcerptAndFold(t *testing.T) {
	if f, at := fold("Élan Ça"); f != "elan ca" || len(at) != len(f) || at[5] != len("Élan ") {
		t.Fatalf("fold: %q %v", f, at)
	}
	if w := searchWords("  Éte, d'été!  "); !slices.Equal(w, []string{"ete", "d", "ete"}) {
		t.Fatalf("words: %v", w)
	}
	text := "Une longue note sur les vacances d'été à la mer, avec la liste des affaires à emporter et les horaires du train de nuit pour Biarritz."
	got := searchExcerpt(text, []string{"biarritz"}, 60)
	if !slices.Contains([]bool{true}, len([]rune(got)) <= 62) || got[:3] != "…" || !containsFold(got, "Biarritz") {
		t.Fatalf("excerpt: %q", got)
	}
	if got := searchExcerpt(text, []string{"ete"}, 400); got != text {
		t.Fatalf("whole text: %q", got)
	}
	if got := searchExcerpt(text, []string{"absent"}, 60); got != "" {
		t.Fatalf("absent: %q", got)
	}
}

func containsFold(s, sub string) bool {
	f, _ := fold(s)
	g, _ := fold(sub)
	return len(g) > 0 && len(f) >= len(g) && (func() bool {
		for i := 0; i+len(g) <= len(f); i++ {
			if f[i:i+len(g)] == g {
				return true
			}
		}
		return false
	})()
}

func TestSearchApps(t *testing.T) {
	s, c := notesServer(t)
	s.searchRoutes()
	s.recipesRoutes()
	alice, bob := c["alice"], c["bob"]
	if code, n := alice.do("POST", "/api/notes", map[string]any{"title": "Vacances", "body": "Réserver le train pour Biarritz en juillet"}); code != http.StatusOK {
		t.Fatalf("note: %d %v", code, n)
	}
	if code, n := alice.do("POST", "/api/notes", map[string]any{"title": "Courses", "body": "lait, pain"}); code != http.StatusOK {
		t.Fatalf("note: %d %v", code, n)
	}

	code, out := alice.do("GET", "/api/search/apps?q=biarritz", nil)
	if code != http.StatusOK {
		t.Fatalf("search: %d %v", code, out)
	}
	hits, _ := out["hits"].([]any)
	if len(hits) != 1 {
		t.Fatalf("alice hits: %v", out)
	}
	h := hits[0].(map[string]any)
	if h["app"] != "notes" || h["title"] != "Vacances" || h["id"] == "" || !containsFold(h["snippet"].(string), "biarritz") {
		t.Fatalf("hit: %v", h)
	}
	// Accents and case do not matter; the title is searched too.
	if _, out := alice.do("GET", "/api/search/apps?q=VACANCÉS", nil); len(out["hits"].([]any)) != 1 {
		t.Fatalf("folded: %v", out)
	}
	// A private note is never found by someone else.
	if _, out := bob.do("GET", "/api/search/apps?q=biarritz", nil); len(out["hits"].([]any)) != 0 {
		t.Fatalf("bob sees alice's note: %v", out)
	}
	if code, _ := alice.do("GET", "/api/search/apps?q=a", nil); code != http.StatusBadRequest {
		t.Fatalf("short query: %d", code)
	}
	if w := (&jarClient{t: t, s: s, host: testHost, jar: map[string]string{}}).req("GET", "/api/search/apps?q=biarritz", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", w.Code)
	}
}

func TestMatchItems(t *testing.T) {
	src := appSource{"warranty", "/api/warranty", false, "items", []string{"name"}, []string{"brand", "notes"}}
	body := []byte(`{"items":[{"id":"1","name":"Lave-linge","brand":"Bosch","notes":"garantie étendue"},{"id":"2","name":"Four","brand":"Miele"},{"name":"no id"}]}`)
	got := matchItems(src, body, searchWords("bosch"), 5)
	if len(got) != 1 || got[0].ID != "1" || got[0].Snippet != "Bosch" {
		t.Fatalf("brand: %+v", got)
	}
	if got := matchItems(src, body, searchWords("lave etendue"), 5); len(got) != 1 {
		t.Fatalf("words in two fields: %+v", got)
	}
	if got := matchItems(src, body, searchWords("four bosch"), 5); len(got) != 0 {
		t.Fatalf("every word is needed: %+v", got)
	}
	list := appSource{"lists", "/api/lists", false, "", []string{"name"}, nil}
	if got := matchItems(list, []byte(`[{"id":"a","name":"Courses du samedi"}]`), searchWords("samedi"), 5); len(got) != 1 || got[0].Title != "Courses du samedi" {
		t.Fatalf("list answer: %+v", got)
	}
}
