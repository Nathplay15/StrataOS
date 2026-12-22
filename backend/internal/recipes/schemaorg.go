package recipes

import (
	"encoding/json"
	"errors"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Importing a recipe from a web page: most recipe sites describe their
// recipe for search engines in a schema.org "Recipe" block (JSON-LD). The
// page is untrusted: only that block is read, every text is turned into
// plain text (tags removed, entities decoded) and cut to the limits of a
// recipe, and only web addresses are kept for the photo.

// ErrNoRecipe: the page holds no schema.org recipe.
var ErrNoRecipe = errors.New("no recipe found on this page")

// Imported is a recipe read from a web page.
type Imported struct {
	Title       string
	Description string
	Servings    int
	PrepMin     int
	CookMin     int
	Ingredients []string
	Steps       []string
	Tags        []string
	// Images: web addresses of its photos, best first.
	Images []string
}

// Input is the recipe as an input of Create.
func (im *Imported) Input(source string) Input {
	return Input{Title: &im.Title, Description: &im.Description, Servings: &im.Servings, PrepMin: &im.PrepMin, CookMin: &im.CookMin,
		Ingredients: &im.Ingredients, Steps: &im.Steps, Tags: &im.Tags, Source: &source}
}

var (
	ldRe    = regexp.MustCompile(`(?is)<script\b[^>]*\btype\s*=\s*["']?application/ld\+json["']?[^>]*>(.*?)</script\s*>`)
	tagsRe  = regexp.MustCompile(`(?s)<[^>]*>`)
	brRe    = regexp.MustCompile(`(?is)<br\s*/?>|</p\s*>|</li\s*>|</div\s*>`)
	wsRe    = regexp.MustCompile(`[ \t\f\v\x{a0}]+`)
	nlRe    = regexp.MustCompile(`\s*\n\s*`)
	firstRe = regexp.MustCompile(`\d+`)
	durRe   = regexp.MustCompile(`(?i)(\d+(?:[.,]\d+)?)([YMWDHS])|(T)`)
)

// ParsePage reads the schema.org recipe of an HTML page (base: the page's
// address, for relative image addresses).
func ParsePage(page []byte, base *url.URL) (*Imported, error) {
	for _, m := range ldRe.FindAllSubmatch(page, 50) {
		raw := strings.TrimSpace(string(m[1]))
		raw = strings.TrimPrefix(strings.TrimSuffix(raw, "]]>"), "<![CDATA[")
		raw = strings.TrimPrefix(strings.TrimSuffix(strings.TrimSpace(raw), "-->"), "<!--")
		var v any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			// Some pages leave raw line breaks inside their strings.
			fixed := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ").Replace(raw)
			if json.Unmarshal([]byte(fixed), &v) != nil {
				continue
			}
		}
		if r := findRecipe(v, 0); r != nil {
			return readRecipe(r, base), nil
		}
	}
	return nil, ErrNoRecipe
}

// isType tells whether a schema.org @type (a name or a list) is t.
func isType(v any, t string) bool {
	switch x := v.(type) {
	case string:
		x = strings.TrimPrefix(strings.TrimPrefix(x, "http://schema.org/"), "https://schema.org/")
		return strings.EqualFold(x, t)
	case []any:
		for _, y := range x {
			if isType(y, t) {
				return true
			}
		}
	}
	return false
}

func findRecipe(v any, depth int) map[string]any {
	if depth > 8 {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		if isType(x["@type"], "Recipe") {
			return x
		}
		for _, k := range []string{"@graph", "mainEntity", "mainEntityOfPage", "itemListElement", "item"} {
			if r := findRecipe(x[k], depth+1); r != nil {
				return r
			}
		}
	case []any:
		for _, y := range x {
			if r := findRecipe(y, depth+1); r != nil {
				return r
			}
		}
	}
	return nil
}

// PlainText turns a piece of HTML (or text) into plain text: tags removed,
// entities decoded (twice: some pages encode them twice), spaces collapsed.
// With multiline, paragraph and line breaks are kept.
func PlainText(s string, multiline bool) string {
	if multiline {
		s = brRe.ReplaceAllString(s, "\n")
	}
	s = tagsRe.ReplaceAllString(s, " ")
	s = html.UnescapeString(html.UnescapeString(s))
	// Decoded entities may have formed tags again (&lt;b&gt;): remove them too.
	s = tagsRe.ReplaceAllString(s, " ")
	s = CleanText(s, multiline)
	s = wsRe.ReplaceAllString(s, " ")
	if multiline {
		s = nlRe.ReplaceAllString(s, "\n")
	} else {
		s = strings.Join(strings.Fields(s), " ")
	}
	return strings.TrimSpace(s)
}

// cut shortens a text to n characters.
func cut(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n-1])) + "…"
}

// text is the text of a schema.org value: a string, a number, an object
// with a text or name, or the first of a list.
func text(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any:
		for _, k := range []string{"text", "name", "@value", "value"} {
			if s := text(x[k]); s != "" {
				return s
			}
		}
	case []any:
		for _, y := range x {
			if s := text(y); s != "" {
				return s
			}
		}
	}
	return ""
}

// texts is every text of a value (a list, or one value).
func texts(v any) []string {
	if l, ok := v.([]any); ok {
		var out []string
		for _, y := range l {
			out = append(out, texts(y)...)
		}
		return out
	}
	if s := text(v); s != "" {
		return []string{s}
	}
	return nil
}

// Minutes reads an ISO 8601 duration (PT1H30M, P0DT0H20M, PT90M) in
// minutes; 0 when it is not one.
func Minutes(s string) int {
	s = strings.TrimSpace(s)
	if len(s) < 2 || (s[0] != 'P' && s[0] != 'p') {
		return 0
	}
	var total float64
	timePart := false
	for _, m := range durRe.FindAllStringSubmatch(s[1:], 10) {
		if m[3] != "" {
			timePart = true
			continue
		}
		n, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64)
		if err != nil {
			continue
		}
		switch strings.ToUpper(m[2]) {
		case "W":
			total += n * 7 * 24 * 60
		case "D":
			total += n * 24 * 60
		case "H":
			total += n * 60
		case "M":
			if timePart {
				total += n
			} // months: not a cooking time
		case "S":
			total += n / 60
		}
	}
	if total < 0 || total > MaxMinutes {
		return 0
	}
	return int(total + 0.5)
}

// servings reads the first number of a recipe yield ("4", "4 servings",
// ["4", "4 people"]).
func servings(v any) int {
	for _, s := range texts(v) {
		if m := firstRe.FindString(s); m != "" {
			if n, err := strconv.Atoi(m); err == nil && n > 0 && n <= MaxServings {
				return n
			}
		}
	}
	return 0
}

// steps reads recipe instructions: a text (one step a line), a list of
// texts, of HowToStep, or of HowToSection (whose name becomes a heading).
func steps(v any, depth int, out *[]string) {
	if depth > 6 || len(*out) >= MaxSteps {
		return
	}
	add := func(s string) {
		if s = cut(PlainText(s, true), MaxStep); s != "" && len(*out) < MaxSteps {
			*out = append(*out, s)
		}
	}
	switch x := v.(type) {
	case string:
		t := PlainText(x, true)
		for _, l := range strings.Split(t, "\n") {
			add(l)
		}
	case []any:
		for _, y := range x {
			steps(y, depth+1, out)
		}
	case map[string]any:
		if isType(x["@type"], "HowToSection") || (x["itemListElement"] != nil && x["text"] == nil) {
			if n := PlainText(text(x["name"]), false); n != "" && len(*out) < MaxSteps {
				*out = append(*out, "# "+cut(n, MaxStep-2))
			}
			steps(x["itemListElement"], depth+1, out)
			return
		}
		s := text(x["text"])
		if s == "" {
			s = text(x["name"])
		}
		add(s)
	}
}

// image reads the addresses of the recipe's photos.
func images(v any, base *url.URL) []string {
	var raw []string
	var walk func(v any, depth int)
	walk = func(v any, depth int) {
		if depth > 4 || len(raw) >= 5 {
			return
		}
		switch x := v.(type) {
		case string:
			raw = append(raw, x)
		case []any:
			for _, y := range x {
				walk(y, depth+1)
			}
		case map[string]any:
			if s, ok := x["url"].(string); ok {
				raw = append(raw, s)
			} else if s, ok := x["contentUrl"].(string); ok {
				raw = append(raw, s)
			}
		}
	}
	walk(v, 0)
	var out []string
	for _, s := range raw {
		u, err := url.Parse(strings.TrimSpace(html.UnescapeString(s)))
		if err != nil {
			continue
		}
		if base != nil {
			u = base.ResolveReference(u)
		}
		if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || len(u.String()) > MaxSource {
			continue
		}
		out = append(out, u.String())
	}
	return out
}

func readRecipe(r map[string]any, base *url.URL) *Imported {
	im := &Imported{Ingredients: []string{}, Steps: []string{}, Tags: []string{}}
	im.Title = cut(PlainText(text(r["name"]), false), MaxTitle)
	if im.Title == "" {
		im.Title = cut(PlainText(text(r["headline"]), false), MaxTitle)
	}
	im.Description = cut(PlainText(text(r["description"]), true), MaxDescription)
	im.Servings = servings(r["recipeYield"])
	if im.Servings == 0 {
		im.Servings = servings(r["yield"])
	}
	im.PrepMin, im.CookMin = Minutes(text(r["prepTime"])), Minutes(text(r["cookTime"]))
	if im.PrepMin == 0 && im.CookMin == 0 {
		im.PrepMin = Minutes(text(r["totalTime"]))
	}
	ing := r["recipeIngredient"]
	if ing == nil {
		ing = r["ingredients"]
	}
	for _, s := range texts(ing) {
		if s = cut(PlainText(s, false), MaxIngredient); s != "" && len(im.Ingredients) < MaxIngredients {
			im.Ingredients = append(im.Ingredients, s)
		}
	}
	steps(r["recipeInstructions"], 0, &im.Steps)
	var tags []string
	for _, k := range []string{"recipeCategory", "recipeCuisine", "keywords"} {
		for _, s := range texts(r[k]) {
			for _, t := range strings.Split(PlainText(s, false), ",") {
				t = strings.TrimSpace(t)
				if t != "" && utf8.RuneCountInString(t) <= MaxTag {
					tags = append(tags, t)
				}
			}
		}
	}
	if t, err := CleanTags(tags); err == nil {
		im.Tags = t
	} else {
		// Too many: keep the first ones.
		seen := []string{}
		for _, t := range tags {
			if len(seen) == MaxTags {
				break
			}
			if c, err := CleanTags(append(slices.Clone(seen), t)); err == nil {
				seen = c
			}
		}
		im.Tags = seen
	}
	im.Images = images(r["image"], base)
	if im.Title == "" {
		im.Title = "Recipe"
	}
	return im
}
