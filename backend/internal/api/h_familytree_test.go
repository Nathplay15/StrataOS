package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
)

// familyTreeServer: the Journal test server (accounts, groups, shares and
// photos) with the Family tree routes.
func familyTreeServer(t *testing.T) (*Server, map[string]*jarClient) {
	s, c := journalServer(t)
	s.familyTreeRoutes()
	oldOf, oldAll := familyTreeGroupsOf, familyTreeGroups
	familyTreeGroupsOf, familyTreeGroups = journalGroupsOf, journalGroups
	t.Cleanup(func() { familyTreeGroupsOf, familyTreeGroups = oldOf, oldAll })
	return s, c
}

// rawPost sends a body as is (a GEDCOM file).
func (c *jarClient) rawPost(path, body string) (int, map[string]any) {
	r := httptest.NewRequest("POST", "https://"+c.host+path, strings.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func personOf(t *testing.T, tree map[string]any, id string) map[string]any {
	t.Helper()
	for _, p := range tree["people"].([]any) {
		if m := p.(map[string]any); m["id"] == id {
			return m
		}
	}
	t.Fatalf("person %s not in %v", id, tree)
	return nil
}

func TestFamilyTreeAccess(t *testing.T) {
	_, c := familyTreeServer(t)
	alice, bob, eve, olga := c["alice"], c["bob"], c["eve"], c["olga"]

	code, out := alice.do("POST", "/api/familytree/trees", map[string]any{"name": "Famille Martin"})
	if code != http.StatusOK || out["mine"] != true || out["canEdit"] != true {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)
	base := "/api/familytree/trees/" + id
	code, out = alice.do("POST", base+"/people", map[string]any{"given": "Léa", "surname": "<b>Martin</b>", "birth": map[string]any{"date": map[string]any{"y": 1990, "m": 5, "d": 4}, "place": "Lyon"}})
	if code != http.StatusOK {
		t.Fatalf("add person: %d %v", code, out)
	}
	lea := out["person"].(string)
	code, out = alice.do("POST", base+"/people", map[string]any{"given": "Paul", "to": lea, "as": "parent", "photos": []string{jPhoto}})
	if code != http.StatusOK {
		t.Fatalf("add parent: %d %v", code, out)
	}
	paul := out["person"].(string)
	tree := out["tree"].(map[string]any)
	if fams := tree["families"].([]any); len(fams) != 1 {
		t.Fatalf("families: %v", fams)
	}
	if p := personOf(t, tree, lea); p["surname"] != "<b>Martin</b>" {
		t.Fatalf("names are kept as text: %v", p)
	}

	// Nobody else sees a private tree; an administrator neither.
	routes := []struct{ m, p string }{
		{"GET", base}, {"PUT", base}, {"DELETE", base}, {"PUT", base + "/share"}, {"GET", base + "/export"}, {"GET", base + "/chart"},
		{"POST", base + "/people"}, {"PUT", base + "/people/" + lea}, {"DELETE", base + "/people/" + lea},
		{"POST", base + "/people/" + lea + "/links"}, {"DELETE", base + "/people/" + lea + "/links?as=parent&other=" + paul},
		{"GET", base + "/people/" + paul + "/photo?path=" + url.QueryEscape(jPhoto)},
	}
	for _, who := range []*jarClient{bob, eve, olga} {
		for _, r := range routes {
			body := map[string]any{"name": "x", "given": "x", "as": "child", "other": lea}
			if w := who.req(r.m, r.p, body); w.Code != http.StatusNotFound && w.Code != http.StatusBadRequest {
				t.Fatalf("%s %s %s: %d", who.jar, r.m, r.p, w.Code)
			} else if w.Code == http.StatusBadRequest {
				t.Fatalf("%s %s: bad request before the access check", r.m, r.p)
			}
		}
		if code, out := who.do("GET", "/api/familytree/trees", nil); code != http.StatusOK || len(out["trees"].([]any)) != 0 {
			t.Fatalf("list: %v", out)
		}
	}

	// Read only for the family group: bob reads (and sees alice's photo),
	// but changes nothing.
	if code, _ := alice.do("PUT", base+"/share", map[string]any{"users": []string{"bobb"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	if code, out := alice.do("PUT", base+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK || out["shared"] != true {
		t.Fatalf("share: %d %v", code, out)
	}
	code, out = bob.do("GET", base, nil)
	if code != http.StatusOK || out["canEdit"] != false || out["share"] != nil {
		t.Fatalf("bob reads: %d %v", code, out)
	}
	if p := personOf(t, out, paul); len(p["photos"].([]any)) != 1 {
		t.Fatalf("bob sees the photo: %v", p)
	}
	if w := bob.req("GET", base+"/people/"+paul+"/photo?path="+url.QueryEscape(jPhoto), nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("bob photo: %d", w.Code)
	}
	if w := bob.req("GET", base+"/people/"+paul+"/photo?path="+url.QueryEscape(jSecret), nil); w.Code != http.StatusNotFound {
		t.Fatalf("a photo not in the tree: %d", w.Code)
	}
	for _, r := range []struct{ m, p string }{{"POST", base + "/people"}, {"PUT", base + "/people/" + lea}, {"DELETE", base + "/people/" + lea}, {"PUT", base}, {"PUT", base + "/share"}, {"DELETE", base}} {
		if w := bob.req(r.m, r.p, map[string]any{"name": "x", "given": "x"}); w.Code != http.StatusForbidden {
			t.Fatalf("read only %s %s: %d", r.m, r.p, w.Code)
		}
	}
	if w := bob.req("GET", base+"/export", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "0 HEAD") || !strings.Contains(w.Header().Get("Content-Disposition"), "Famille Martin.ged") {
		t.Fatalf("export: %d %v", w.Code, w.Header())
	}

	// With changes: bob adds a person, but not a photo he cannot read.
	if code, _ := alice.do("PUT", base+"/share", map[string]any{"groups": []string{"famille"}, "edit": true}); code != http.StatusOK {
		t.Fatal("share edit")
	}
	if code, _ := bob.do("POST", base+"/people", map[string]any{"given": "Tom", "photos": []string{jPhoto}}); code != http.StatusNotFound {
		t.Fatalf("bob adds alice's photo: %d", code)
	}
	if code, out := bob.do("POST", base+"/people", map[string]any{"given": "Tom", "to": lea, "as": "partner"}); code != http.StatusOK {
		t.Fatalf("bob adds: %d %v", code, out)
	}
	// Bob saves Paul again: the photo alice added stays hers.
	if code, out := bob.do("PUT", base+"/people/"+paul, map[string]any{"given": "Paul", "surname": "Martin", "photos": []string{jPhoto}}); code != http.StatusOK || len(personOf(t, out, paul)["photos"].([]any)) != 1 {
		t.Fatalf("bob edits: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", base+"/share", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("editor shares: %d", code)
	}
	if code, _ := bob.do("DELETE", base, nil); code != http.StatusForbidden {
		t.Fatalf("editor deletes: %d", code)
	}
	// Eve is not in the group.
	if code, _ := eve.do("GET", base, nil); code != http.StatusNotFound {
		t.Fatalf("eve: %d", code)
	}
	// Bad input.
	for _, body := range []map[string]any{
		{"given": ""}, {"given": strings.Repeat("x", 121)}, {"given": "x", "sex": "Q"}, {"given": "x", "birth": map[string]any{"date": map[string]any{"y": 1990, "m": 2, "d": 30}}},
		{"given": "x", "to": lea, "as": "cousin"}, {"given": "x", "journal": []string{"../../etc"}},
	} {
		if code, _ := alice.do("POST", base+"/people", body); code != http.StatusBadRequest {
			t.Fatalf("bad input %v: %d", body, code)
		}
	}
	if code, _ := alice.do("POST", base+"/people/"+lea+"/links", map[string]any{"as": "child", "other": paul}); code != http.StatusBadRequest {
		t.Fatalf("own ancestor: %d", code)
	}
	if code, _ := alice.do("POST", base+"/people", map[string]any{"given": "x", "to": "p999", "as": "child"}); code != http.StatusNotFound {
		t.Fatalf("unknown person: %d", code)
	}
	if code, _ := alice.do("DELETE", base, nil); code != http.StatusOK {
		t.Fatal("owner deletes")
	}
}

func TestFamilyTreeChart(t *testing.T) {
	_, c := familyTreeServer(t)
	alice, bob := c["alice"], c["bob"]
	_, out := alice.do("POST", "/api/familytree/trees", map[string]any{"name": "Famille Martin"})
	base := "/api/familytree/trees/" + out["id"].(string)
	_, out = alice.do("POST", base+"/people", map[string]any{"given": "Léa", "surname": "Martin", "birth": map[string]any{"date": map[string]any{"y": 1990}, "place": "Lyon"}})
	lea := out["person"].(string)
	_, out = alice.do("POST", base+"/people", map[string]any{"given": "Paul", "surname": "Martin", "sex": "M", "to": lea, "as": "parent", "photos": []string{jPhoto}, "dead": true})
	paul := out["person"].(string)
	_, out = alice.do("POST", base+"/people", map[string]any{"given": "Jean", "surname": "Martin", "sex": "M", "to": paul, "as": "parent", "birth": map[string]any{"date": map[string]any{"y": 1900}}})
	jean := out["person"].(string)

	nodes := func(out map[string]any) map[string]map[string]any {
		m := map[string]map[string]any{}
		for _, n := range out["chart"].(map[string]any)["nodes"].([]any) {
			m[n.(map[string]any)["id"].(string)] = n.(map[string]any)
		}
		return m
	}
	code, out := alice.do("GET", base+"/chart?up=1", nil)
	if code != http.StatusOK {
		t.Fatalf("chart: %d %v", code, out)
	}
	ns := nodes(out)
	if len(ns) != 2 || ns[lea]["given"] != "Léa" || ns[paul]["more"] != true || ns[jean] != nil {
		t.Fatalf("one generation up: %v", ns)
	}
	if out["photos"].(map[string]any)[paul] != jPhoto {
		t.Fatalf("photos: %v", out["photos"])
	}
	// From Jean, two generations down; to share, Léa (born 1990) keeps only her surname.
	_, out = alice.do("GET", base+"/chart?root="+jean+"&down=5&living=hide", nil)
	ns = nodes(out)
	if l := ns[lea]; l["given"] != "" || l["living"] != true || l["surname"] != "Martin" || l["birth"] != nil {
		t.Fatalf("hidden: %v", l)
	}
	if ns[jean]["given"] != "Jean" || ns[paul]["given"] != "Paul" || out["chart"].(map[string]any)["hidden"].(float64) != 1 {
		t.Fatalf("shown: %v", ns)
	}
	// Bad numbers fall back to the default; another account gets 404.
	if code, _ := alice.do("GET", base+"/chart?up=x&down=-3", nil); code != http.StatusOK {
		t.Fatalf("bad numbers: %d", code)
	}
	if code, _ := bob.do("GET", base+"/chart", nil); code != http.StatusNotFound {
		t.Fatalf("bob: %d", code)
	}
}

func TestFamilyTreeJournal(t *testing.T) {
	_, c := familyTreeServer(t)
	alice, bob := c["alice"], c["bob"]
	day := time.Now().AddDate(-1, 0, 0).Format(time.DateOnly)
	_, out := alice.do("POST", "/api/journal/entries", map[string]any{"title": "Mariage de Léa", "day": day})
	memo := out["id"].(string)
	_, out = bob.do("POST", "/api/journal/entries", map[string]any{"title": "Secret de Bob", "day": day})
	bobMemo := out["id"].(string)

	_, out = alice.do("POST", "/api/familytree/trees", map[string]any{"name": "T", "share": map[string]any{"users": []string{"bob"}, "edit": true}})
	base := "/api/familytree/trees/" + out["id"].(string)
	// Alice links her memory; she cannot link bob's private one.
	if code, _ := alice.do("POST", base+"/people", map[string]any{"given": "Léa", "journal": []string{bobMemo}}); code != http.StatusNotFound {
		t.Fatalf("someone else's memory: %d", code)
	}
	code, out := alice.do("POST", base+"/people", map[string]any{"given": "Léa", "journal": []string{memo}})
	if code != http.StatusOK {
		t.Fatalf("link memory: %d %v", code, out)
	}
	lea := out["person"].(string)
	if m := personOf(t, out["tree"].(map[string]any), lea)["memories"].([]any); len(m) != 1 || m[0].(map[string]any)["title"] != "Mariage de Léa" {
		t.Fatalf("memories: %v", m)
	}
	if code, out := alice.do("GET", "/api/familytree/memories?q=mariage", nil); code != http.StatusOK || len(out["memories"].([]any)) != 1 || out["journal"] != true {
		t.Fatalf("memories search: %v", out)
	}
	// Bob reads the tree, not alice's private memory; saving the person
	// keeps it; once alice shares the memory, he sees it.
	_, out = bob.do("GET", base, nil)
	if m := personOf(t, out, lea)["memories"].([]any); len(m) != 0 {
		t.Fatalf("bob sees a private memory: %v", m)
	}
	if code, _ := bob.do("PUT", base+"/people/"+lea, map[string]any{"given": "Léa", "journal": []string{bobMemo}}); code != http.StatusOK {
		t.Fatal("bob edits")
	}
	_, out = alice.do("GET", base, nil)
	if m := personOf(t, out, lea)["memories"].([]any); len(m) != 1 {
		t.Fatalf("alice's memory dropped by bob's change: %v", m)
	}
	alice.do("PUT", "/api/journal/entries/"+memo+"/share", map[string]any{"users": []string{"bob"}})
	_, out = bob.do("GET", base, nil)
	if m := personOf(t, out, lea)["memories"].([]any); len(m) != 2 {
		t.Fatalf("bob's view: %v", m)
	}
	// Alice sees only her shared memory, not bob's private one.
	_, out = alice.do("GET", base, nil)
	if m := personOf(t, out, lea)["memories"].([]any); len(m) != 1 {
		t.Fatalf("alice sees bob's private memory: %v", m)
	}
}

func TestFamilyTreeImport(t *testing.T) {
	s, c := familyTreeServer(t)
	alice, bob, olga := c["alice"], c["bob"], c["olga"]
	ged := "0 HEAD\n1 CHAR UTF-8\n0 @I1@ INDI\n1 NAME Jean /Martin/\n1 BIRT\n2 DATE 1850\n1 FAMS @F1@\n0 @I2@ INDI\n1 NAME Zoé /Martin/\n1 BIRT\n2 DATE 2001\n1 FAMC @F1@\n0 @F1@ FAM\n1 HUSB @I1@\n1 CHIL @I2@\n0 TRLR\n"
	code, out := alice.rawPost("/api/familytree/import?name=Martin", ged)
	if code != http.StatusOK {
		t.Fatalf("import: %d %v", code, out)
	}
	rep := out["report"].(map[string]any)
	if rep["people"] != float64(2) || rep["families"] != float64(1) {
		t.Fatalf("report: %v", rep)
	}
	id := out["tree"].(map[string]any)["id"].(string)
	if code, _ := bob.do("GET", "/api/familytree/trees/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("an import is private: %d", code)
	}
	w := alice.req("GET", "/api/familytree/trees/"+id+"/export?living=hide", nil)
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Zoé") || !strings.Contains(w.Body.String(), "Jean /Martin/") {
		t.Fatalf("export without the living: %s", w.Body.String())
	}
	for _, bad := range []string{"", "hello", "<html>"} {
		if code, _ := alice.rawPost("/api/familytree/import?name=x", bad); code != http.StatusBadRequest {
			t.Fatalf("bad file %q: %d", bad[:min(len(bad), 10)], code)
		}
	}
	if code, _ := alice.rawPost("/api/familytree/import?name=", ged); code != http.StatusBadRequest {
		t.Fatalf("no name: %d", code)
	}
	if code, _ := alice.rawPost("/api/familytree/import?name=big", "0 HEAD\n1 NOTE "+strings.Repeat("x", 17<<20)); code != http.StatusBadRequest {
		t.Fatalf("too big: %d", code)
	}

	// Settings: off for everyone, in the users' interface too.
	if code, _ := alice.do("PUT", "/api/familytree/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("a user turns the app off: %d", code)
	}
	if code, out := olga.do("GET", "/api/familytree/settings", nil); code != http.StatusOK || out["trees"] != float64(1) || out["people"] != float64(2) {
		t.Fatalf("settings: %v", out)
	}
	olga.do("PUT", "/api/familytree/settings", map[string]any{"off": true})
	if code, _ := alice.do("GET", "/api/familytree/trees", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if ui := s.uiInfo(false); len(ui.AppsOff) != 1 || ui.AppsOff[0] != "familytree" {
		t.Fatalf("appsOff: %v", ui.AppsOff)
	}
	olga.do("PUT", "/api/familytree/settings", map[string]any{"off": false})

	// The configuration backup holds the trees; a deleted account takes its own.
	if got := s.familyTreeBackup(); len(got) != 1 || got[0].Owner != "alice" {
		t.Fatalf("backup: %+v", got)
	}
	saved := s.familyTreeBackup()
	s.familyTreeUserGone("alice")
	if got := s.familyTreeBackup(); len(got) != 0 {
		t.Fatalf("trees left: %d", len(got))
	}
	sec := s.familyTreePlan(saved, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != confbackup.Create {
		t.Fatalf("plan: %+v", sec)
	}
	db, _ := s.familyTreeDB()
	if err := db.Import(saved[0]); err != nil || !db.Has(saved[0].ID) {
		t.Fatalf("restore: %v", err)
	}
}
