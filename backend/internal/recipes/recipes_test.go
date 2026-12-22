package recipes

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func ptr[T any](v T) *T { return &v }

func TestAccessAndSharing(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alice, bob, carl := Who{User: "alice"}, Who{User: "bob", Groups: []string{"famille"}}, Who{User: "carl"}
	r, err := s.Create(alice, Input{Title: ptr(" Tarte  aux pommes "), Ingredients: ptr([]string{"200 g farine", "", "3 pommes"}), Tags: ptr([]string{"Dessert", "#dessert", "facile"})}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Title != "Tarte  aux pommes" || len(r.Ingredients) != 2 || !slices.Equal(r.Tags, []string{"Dessert", "facile"}) {
		t.Fatalf("created: %+v", r)
	}
	if _, err := s.Get(bob, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private recipe read by bob: %v", err)
	}
	if _, err := s.SetShare(bob, r.ID, Share{Users: []string{"bob"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob shares alice's recipe: %v", err)
	}
	if _, err := s.SetShare(alice, r.ID, Share{Groups: []string{"famille"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, r.ID); err != nil {
		t.Fatalf("group member: %v", err)
	}
	if _, err := s.Get(carl, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl: %v", err)
	}
	if _, err := s.Update(bob, r.ID, 0, Input{Title: ptr("x")}, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only update: %v", err)
	}
	if err := s.Delete(bob, r.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}
	if _, err := s.SetShare(alice, r.ID, Share{Groups: []string{"famille"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	u, err := s.Update(bob, r.ID, r.Rev, Input{Servings: ptr(6)}, nil)
	if err != nil || u.Servings != 6 || u.UpdatedBy != "bob" {
		t.Fatalf("edit by bob: %v %+v", err, u)
	}
	if _, err := s.Update(alice, r.ID, r.Rev, Input{Servings: ptr(4)}, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale rev: %v", err)
	}
	if _, err := s.SetShare(bob, r.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("editor changes sharing: %v", err)
	}
	if _, err := s.SetFavorite(bob, r.ID, true); err != nil {
		t.Fatal(err)
	}
	if l := s.List(bob); len(l) != 1 || !l[0].Favorite("bob") || l[0].Favorite("alice") {
		t.Fatalf("bob's list: %+v", l)
	}
	if len(s.List(carl)) != 0 {
		t.Fatal("carl sees a recipe")
	}

	// Reopened from disk.
	s2, _ := Open(s.Dir())
	if g, err := s2.Get(bob, r.ID); err != nil || g.Servings != 6 {
		t.Fatalf("reopen: %v %+v", err, g)
	}

	s.ForgetUser("alice")
	if s.Count() != 0 {
		t.Fatal("alice's recipe kept after her account was deleted")
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), r.ID)); !os.IsNotExist(err) {
		t.Fatal("folder kept")
	}
}

func TestValidation(t *testing.T) {
	s, _ := Open(t.TempDir())
	w := Who{User: "a"}
	cases := []Input{
		{},
		{Title: ptr("   ")},
		{Title: ptr(strings.Repeat("x", MaxTitle+1))},
		{Title: ptr("x"), Servings: ptr(-1)},
		{Title: ptr("x"), PrepMin: ptr(MaxMinutes + 1)},
		{Title: ptr("x"), Source: ptr("javascript:alert(1)")},
		{Title: ptr("x"), Source: ptr("file:///etc/passwd")},
		{Title: ptr("x"), Ingredients: ptr(make([]string, 0))},
		{Title: ptr("x"), Tags: ptr([]string{strings.Repeat("t", MaxTag+1)})},
	}
	for i, in := range cases {
		_, err := s.Create(w, in, nil)
		var ve *ValidationError
		if i == 7 {
			if err != nil {
				t.Errorf("case %d: %v", i, err)
			}
			continue
		}
		if !errors.As(err, &ve) {
			t.Errorf("case %d accepted: %v", i, err)
		}
	}
	many := make([]string, MaxIngredients+1)
	for i := range many {
		many[i] = "x"
	}
	if _, err := s.Create(w, Input{Title: ptr("x"), Ingredients: &many}, nil); err == nil {
		t.Error("too many ingredients accepted")
	}
	r, err := s.Create(w, Input{Title: ptr("a\x00b‮c"), Steps: ptr([]string{"line 1\r\nline 2", "  "}), Source: ptr("https://user:pw@example.com/r")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(r.Title, 0) || len(r.Steps) != 1 || r.Steps[0] != "line 1\nline 2" || strings.Contains(r.Source, "pw") {
		t.Fatalf("cleaned: %q %q %q", r.Title, r.Steps, r.Source)
	}
	// A quota that reads the usage (as the API does) does not lock up.
	usage := func(int64) error { _ = s.Usage("a"); return nil }
	r2, err := s.Create(w, Input{Title: ptr("u")}, usage)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(w, r2.ID, r2.Rev, Input{Notes: ptr("longer text")}, usage); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Create(w, Input{Title: ptr("q")}, func(int64) error { return ErrQuota }); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
}

func TestPhotos(t *testing.T) {
	s, _ := Open(t.TempDir())
	alice, bob := Who{User: "alice"}, Who{User: "bob"}
	r, _ := s.Create(alice, Input{Title: ptr("Soupe")}, nil)
	if _, err := s.AddPhoto(alice, r.ID, "image/svg+xml", strings.NewReader("<svg/>"), 1<<20, nil); !errors.Is(err, ErrNotImage) {
		t.Fatalf("svg: %v", err)
	}
	if _, err := s.AddPhoto(bob, r.ID, "image/png", strings.NewReader("x"), 1<<20, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob adds: %v", err)
	}
	if _, err := s.AddPhoto(alice, r.ID, "image/png", strings.NewReader(strings.Repeat("x", 100)), 10, nil); err == nil {
		t.Fatal("too large accepted")
	}
	p1, err := s.AddPhoto(alice, r.ID, "image/png", strings.NewReader("one"), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	p2, _ := s.AddPhoto(alice, r.ID, "image/jpeg", strings.NewReader("two"), 1<<20, nil)
	if got, _ := s.SetCover(alice, r.ID, p2.ID); got.Photos[0].ID != p2.ID {
		t.Fatal("cover")
	}
	if _, _, err := s.OpenPhoto(bob, r.ID, p1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob opens: %v", err)
	}
	f, _, err := s.OpenPhoto(alice, r.ID, p1.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if s.Usage("alice") < 6 {
		t.Fatal("usage without photos")
	}
	if err := s.RemovePhoto(alice, r.ID, p1.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.OpenPhoto(alice, r.ID, p1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("removed photo still opens")
	}
	if all := s.All(); len(all) != 1 || len(all[0].Photos) != 0 {
		t.Fatal("All keeps photos")
	}
}

func TestImport(t *testing.T) {
	s, _ := Open(t.TempDir())
	r := Recipe{ID: "0123456789abcdef", Owner: "alice", Title: "<b>Gâteau</b>", Ingredients: []string{"1 oeuf"}, Share: Share{Users: []string{"bob", "bob"}}}
	if err := s.Import(r); err != nil {
		t.Fatal(err)
	}
	if err := s.Import(Recipe{ID: "../../etc", Owner: "x", Title: "y"}); err == nil {
		t.Fatal("bad id imported")
	}
	r.Title = "other"
	_ = s.Import(r) // never overwrites
	g, err := s.Get(Who{User: "bob"}, r.ID)
	if err != nil || g.Title != "<b>Gâteau</b>" || len(g.Share.Users) != 1 {
		t.Fatalf("import: %v %+v", err, g)
	}
}

func TestSearch(t *testing.T) {
	r := &Recipe{Title: "Crème brûlée", Tags: []string{"Dessert"}, Ingredients: []string{"4 jaunes d'œufs"}}
	for q, want := range map[string]bool{"creme": true, "BRULEE dessert": true, "jaunes": true, "poulet": false, "": true} {
		if Matches(r, q) != want {
			t.Errorf("%q: %v", q, !want)
		}
	}
}

func TestMinutes(t *testing.T) {
	for in, want := range map[string]int{"PT1H30M": 90, "PT90M": 90, "P0DT0H20M": 20, "PT0H35M0.000S": 35, "P1D": 1440, "PT45S": 1, "P0Y0M0DT0H15M0S": 15, "45 min": 0, "": 0, "P": 0, "PT2,5H": 150} {
		if got := Minutes(in); got != want {
			t.Errorf("%q: %d, want %d", in, got, want)
		}
	}
}

const page = `<!doctype html><html><head>
<script type="application/ld+json">{"@context":"https://schema.org","@type":"WebSite","name":"Site"}</script>
<script type="application/ld+json">
{"@context":"https://schema.org","@graph":[{"@type":"Organization","name":"x"},
{"@type":["Recipe","Thing"],"name":"Tarte &amp;amp; <b>pommes</b>","description":"<p>Une tarte</p><img src=x onerror=alert(1)>",
"image":[{"@type":"ImageObject","url":"/img/tarte.jpg"},"javascript:alert(1)"],
"recipeYield":["6","6 parts"],"prepTime":"PT20M","cookTime":"PT45M",
"recipeIngredient":["200 g de farine","3 pommes <a href=x>golden</a>","&lt;img src=x onerror=alert(1)&gt;"],
"recipeCategory":"Dessert","keywords":"tarte, pommes, facile",
"recipeInstructions":[{"@type":"HowToSection","name":"La pâte","itemListElement":[{"@type":"HowToStep","text":"Mélanger.<br>Pétrir."}]},
{"@type":"HowToStep","name":"Cuire","text":"Cuire 45 min."}]}]}
</script></head><body>x</body></html>`

func TestParsePage(t *testing.T) {
	base, _ := url.Parse("https://cuisine.example.com/recettes/tarte")
	im, err := ParsePage([]byte(page), base)
	if err != nil {
		t.Fatal(err)
	}
	if im.Title != "Tarte & pommes" || im.Servings != 6 || im.PrepMin != 20 || im.CookMin != 45 {
		t.Fatalf("parsed: %+v", im)
	}
	if strings.Contains(im.Description, "<") || !strings.HasPrefix(im.Description, "Une tarte") {
		t.Fatalf("description: %q", im.Description)
	}
	if !slices.Equal(im.Ingredients[:2], []string{"200 g de farine", "3 pommes golden"}) {
		t.Fatalf("ingredients: %q", im.Ingredients)
	}
	for _, l := range append(im.Ingredients, im.Steps...) {
		if strings.ContainsAny(l, "<>") {
			t.Fatalf("markup left: %q", l)
		}
	}
	if !slices.Equal(im.Steps, []string{"# La pâte", "Mélanger.\nPétrir.", "Cuire 45 min."}) {
		t.Fatalf("steps: %q", im.Steps)
	}
	if !slices.Equal(im.Tags, []string{"Dessert", "tarte", "pommes", "facile"}) {
		t.Fatalf("tags: %q", im.Tags)
	}
	if !slices.Equal(im.Images, []string{"https://cuisine.example.com/img/tarte.jpg"}) {
		t.Fatalf("images: %q", im.Images)
	}
	// Goes through the checks of a recipe.
	s, _ := Open(t.TempDir())
	if _, err := s.Create(Who{User: "a"}, im.Input("https://cuisine.example.com/recettes/tarte"), nil); err != nil {
		t.Fatal(err)
	}

	if _, err := ParsePage([]byte(`<html><script type="application/ld+json">{bad</script></html>`), base); !errors.Is(err, ErrNoRecipe) {
		t.Fatalf("no recipe: %v", err)
	}
	// Plain text instructions and a single string yield.
	im, err = ParsePage([]byte(`<script type=application/ld+json>{"@type":"Recipe","name":"Soupe","recipeYield":"4 bols","totalTime":"PT1H","recipeInstructions":"Couper.\nCuire."}</script>`), base)
	if err != nil || im.Servings != 4 || im.PrepMin != 60 || len(im.Steps) != 2 {
		t.Fatalf("simple: %v %+v", err, im)
	}
}

func FuzzParsePage(f *testing.F) {
	f.Add([]byte(page))
	f.Add([]byte(`<script type="application/ld+json">[{"@type":"Recipe","recipeInstructions":[[[[{"itemListElement":[]}]]]]}]</script>`))
	f.Fuzz(func(t *testing.T, b []byte) {
		im, err := ParsePage(b, nil)
		if err != nil {
			return
		}
		if len(im.Ingredients) > MaxIngredients || len(im.Steps) > MaxSteps || len(im.Tags) > MaxTags {
			t.Fatal("limits")
		}
	})
}
