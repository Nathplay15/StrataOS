// Universal search, apps part: the global search of the interface (and the
// apps) also finds what the user keeps in the StrataOS apps (notes, recipes,
// papers, library…). Each app is asked through its own list route, in
// process and with the caller's credentials, so its access rules (app turned
// off, private items, shares) apply unchanged; the answer is matched here and
// cut into a short extract around the words found.

package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// appSource is an app whose items the search looks through.
type appSource struct {
	app   string   // id of the app in the interface
	route string   // its list route
	query bool     // the route filters by ?q= itself (also through texts the list does not show)
	key   string   // field of the answer holding the list ("": the answer is the list)
	title []string // fields giving the title (the first not empty)
	text  []string // other fields searched, and shown around the words found
}

var appSources = []appSource{
	{"notes", "/api/notes", true, "notes", []string{"title"}, []string{"excerpt", "folder", "tags"}},
	{"recipes", "/api/recipes", true, "recipes", []string{"title"}, []string{"description", "tags"}},
	{"papers", "/api/papers", true, "papers", []string{"title", "fileName"}, []string{"snippet", "note", "fileName"}},
	{"library", "/api/library", true, "items", []string{"title"}, []string{"creators", "series", "publisher", "shelf", "notes"}},
	{"loans", "/api/loans", true, "loans", []string{"what"}, []string{"person", "notes"}},
	{"journal", "/api/journal/entries", true, "entries", []string{"title", "day"}, []string{"text"}},
	{"warranty", "/api/warranty", false, "items", []string{"name"}, []string{"brand", "model", "serial", "room", "shop", "notes"}},
	{"upkeep", "/api/upkeep", false, "assets", []string{"name"}, []string{"kind", "brand", "model", "notes"}},
	{"subscriptions", "/api/subscriptions", false, "items", []string{"name"}, []string{"category", "paidWith", "notes"}},
	{"lists", "/api/lists", false, "", []string{"name"}, nil},
	{"pets", "/api/pets", false, "", []string{"name"}, []string{"species", "breed"}},
}

// appHit is an item found in an app.
type appHit struct {
	App     string `json:"app"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Snippet string `json:"snippet"`
}

// getAs calls a GET route of the API in process, as the caller of r.
func (s *Server) getAs(r *http.Request, path string) (json.RawMessage, bool) {
	u, err := url.Parse(path)
	if err != nil {
		return nil, false
	}
	sub := r.Clone(r.Context())
	sub.Method, sub.URL, sub.RequestURI = http.MethodGet, u, u.RequestURI()
	sub.Body, sub.ContentLength = http.NoBody, 0
	rec := &recorder{}
	s.mux.ServeHTTP(rec, sub)
	if rec.status != http.StatusOK && rec.status != 0 {
		return nil, false
	}
	return rec.body.Bytes(), true
}

// fold lowers s and removes its accents, rune by rune: at[i] is the byte
// offset in s of the rune that gave byte i of the result.
func fold(s string) (string, []int) {
	var b strings.Builder
	at := make([]int, 0, len(s))
	for i, r := range s {
		start := b.Len()
		for _, d := range norm.NFD.String(string(r)) {
			if unicode.Is(unicode.Mn, d) {
				continue
			}
			b.WriteString(strings.ToLower(string(d)))
		}
		for range b.Len() - start {
			at = append(at, i)
		}
	}
	return b.String(), at
}

// searchWords splits a query into the folded words looked for.
func searchWords(q string) []string {
	f, _ := fold(q)
	return strings.FieldsFunc(f, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// searchExcerpt cuts text around the first of the words found in it, about width
// characters, on whole words; "" when none is there.
func searchExcerpt(text string, words []string, width int) string {
	text = strings.Join(strings.Fields(text), " ")
	f, at := fold(text)
	best := -1
	for _, w := range words {
		if i := strings.Index(f, w); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	pos := at[best]
	start := max(0, pos-width/3)
	for start > 0 && !utf8.RuneStart(text[start]) {
		start--
	}
	if start > 0 {
		if sp := strings.IndexByte(text[start:pos], ' '); sp >= 0 {
			start += sp + 1
		}
	}
	end := min(len(text), start+width)
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end++
	}
	if end < len(text) {
		if sp := strings.LastIndexByte(text[pos:end], ' '); sp > 0 {
			end = pos + sp
		}
	}
	out := text[start:end]
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

// fieldText reads a field as text: a string, or a list of strings joined.
func fieldText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		var parts []string
		for _, x := range v {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	}
	return ""
}

// matchItems picks the items of an app answer holding every word (in the
// title or the other fields; anywhere for an app that searched itself).
func matchItems(src appSource, body json.RawMessage, words []string, limit int) []appHit {
	var list []map[string]any
	if src.key == "" {
		if json.Unmarshal(body, &list) != nil {
			return nil
		}
	} else {
		var m map[string]json.RawMessage
		if json.Unmarshal(body, &m) != nil || json.Unmarshal(m[src.key], &list) != nil {
			return nil
		}
	}
	var out []appHit
	for _, it := range list {
		id, _ := it["id"].(string)
		if id == "" {
			continue
		}
		title := ""
		for _, f := range src.title {
			if title = strings.TrimSpace(fieldText(it[f])); title != "" {
				break
			}
		}
		texts := []string{title}
		for _, f := range src.text {
			texts = append(texts, fieldText(it[f]))
		}
		all, _ := fold(strings.Join(texts, "\n"))
		missing := false
		for _, w := range words {
			if !strings.Contains(all, w) {
				missing = true
				break
			}
		}
		if missing && !src.query {
			continue
		}
		snippet := ""
		for _, t := range texts[1:] {
			if snippet = searchExcerpt(t, words, 140); snippet != "" {
				break
			}
		}
		if snippet == "" && searchExcerpt(title, words, 140) == "" {
			// Found by the app in a text the list does not carry (the body
			// of a note): its start says what it is.
			for _, t := range texts[1:] {
				if t = strings.Join(strings.Fields(t), " "); t != "" {
					snippet = truncateRunes(t, 140)
					break
				}
			}
		}
		out = append(out, appHit{App: src.app, ID: id, Title: title, Snippet: snippet})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func truncateRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}

func (s *Server) searchRoutes() {
	s.user("GET /api/search/apps", func(r *http.Request) (any, error) {
		q := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(q)) < 2 || len(q) > 200 {
			return nil, badRequest("search for at least 2 characters")
		}
		words := searchWords(q)
		if len(words) == 0 {
			return nil, badRequest("search for at least 2 characters")
		}
		limit := qInt(r, "limit", 5)
		if limit < 1 || limit > 50 {
			limit = 5
		}
		results := make([][]appHit, len(appSources))
		var wg sync.WaitGroup
		for i, src := range appSources {
			wg.Add(1)
			go func() {
				defer wg.Done()
				path := src.route
				if src.query {
					path += "?q=" + url.QueryEscape(q)
				}
				// An app turned off, not allowed or failing is skipped.
				if body, ok := s.getAs(r, path); ok {
					results[i] = matchItems(src, body, words, limit)
				}
			}()
		}
		wg.Wait()
		out := []appHit{}
		for _, hs := range results {
			out = append(out, hs...)
		}
		return map[string]any{"query": q, "words": words, "hits": out}, nil
	})
}
