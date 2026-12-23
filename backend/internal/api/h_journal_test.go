package api

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"strataos/internal/photos"
	"strataos/internal/store"
)

const (
	jPhoto  = "/srv/strata/main/Photos/beach.jpg"
	jSecret = "/srv/strata/main/Secret/diary.jpg"
	jOther  = "/srv/strata/other/no.jpg"
)

// journalPhotos loads a photo index with a few pictures, and a ready
// thumbnail for jPhoto (no libvips in the tests).
func journalPhotos(t *testing.T) {
	t.Helper()
	oldDir := photos.Dir
	photos.Dir = t.TempDir()
	t.Cleanup(func() {
		photos.Dir = t.TempDir()
		_ = os.WriteFile(filepath.Join(photos.Dir, "index.json"), []byte(`{"version":2,"items":[]}`), 0o600)
		photos.Default.Load() // empty again
		photos.Dir = oldDir
	})
	now := time.Now()
	items := []photos.Item{
		{Path: jPhoto, Date: now.AddDate(-1, 0, 0).Unix(), Mtime: 1000, Lat: 43.48, Lon: -1.56},
		{Path: jSecret, Date: now.AddDate(-2, 0, 0).Unix(), Mtime: 1000},
		{Path: jOther, Date: now.Unix(), Mtime: 1000},
	}
	b, _ := json.Marshal(map[string]any{"version": 2, "items": items})
	if err := os.WriteFile(filepath.Join(photos.Dir, "index.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	photos.Default.Load()
	h := sha1.Sum([]byte(jPhoto + "\x00" + strconv.FormatInt(1000, 10) + "\x00s"))
	name := hex.EncodeToString(h[:])
	thumb := filepath.Join(photos.Dir, "thumbs", name[:2], name+".jpg")
	_ = os.MkdirAll(filepath.Dir(thumb), 0o700)
	_ = os.WriteFile(thumb, []byte("\xff\xd8\xff jpeg"), 0o600)
}

func journalServer(t *testing.T) (*Server, map[string]*jarClient) {
	s := newTestServer(t)
	s.journalRoutes()
	journalPhotos(t)
	groups := map[string][]string{"alice": {"famille"}, "bob": {"famille"}, "eve": {}}
	oldOf, oldAll := journalGroupsOf, journalGroups
	journalGroupsOf = func(u string) []string { return groups[u] }
	journalGroups = func() []string { return []string{"famille", "voisins"} }
	t.Cleanup(func() { journalGroupsOf, journalGroups = oldOf, oldAll })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "eve"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "olga", Role: "admin"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Photos", Path: "/srv/strata/main/Photos", Permissions: map[string]string{"alice": "rw", "bob": "none", "eve": "none"}},
			&store.Share{Name: "Secret", Path: "/srv/strata/main/Secret", Permissions: map[string]string{"alice": "ro", "bob": "none", "eve": "none"}})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "eve"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["olga"] = albumClient(t, s, "olga", "admin")
	return s, c
}

func TestJournalAccess(t *testing.T) {
	s, c := journalServer(t)
	alice, bob, eve := c["alice"], c["bob"], c["eve"]
	day := time.Now().AddDate(-1, 0, 0).Format(time.DateOnly)

	// A photo alice cannot read cannot be added; neither can bob add hers.
	if code, _ := alice.do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day, "photos": []string{jOther}}); code != http.StatusNotFound {
		t.Fatalf("unreadable photo: %d", code)
	}
	if code, _ := bob.do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day, "photos": []string{jPhoto}}); code != http.StatusNotFound {
		t.Fatalf("bob adds alice's photo: %d", code)
	}
	// A typo in the sharing refuses it.
	if code, _ := alice.do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day, "share": map[string]any{"users": []string{"bobb"}}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	if code, _ := alice.do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day, "share": map[string]any{"groups": []string{"nope"}}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}

	code, out := alice.do("POST", "/api/journal/entries", map[string]any{
		"title": "La plage", "text": "<script>alert(1)</script> Une belle journée", "day": day,
		"place":  map[string]any{"name": "Biarritz", "geo": true, "lat": 43.48, "lon": -1.56},
		"photos": []string{jPhoto, jSecret}, "share": map[string]any{"users": []string{"bob"}},
	})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	id, _ := out["id"].(string)
	if out["photoCount"] != float64(2) || out["mine"] != true {
		t.Fatalf("create view: %v", out)
	}
	// Text is kept as text (the page shows it as text, never as HTML).
	if !strings.Contains(out["text"].(string), "<script>") {
		t.Fatalf("text: %v", out["text"])
	}
	priv, out := alice.do("POST", "/api/journal/entries", map[string]any{"title": "Privé", "day": day})
	if priv != http.StatusOK {
		t.Fatalf("create private: %v", out)
	}
	privID, _ := out["id"].(string)

	// Bob reads the shared entry, with both photos (alice can read them),
	// but not its sharing; eve reads nothing.
	code, out = bob.do("GET", "/api/journal/entries/"+id, nil)
	if code != http.StatusOK || out["photoCount"] != float64(2) || out["share"] != nil || out["mine"] != false {
		t.Fatalf("bob get: %d %v", code, out)
	}
	if code, _ := bob.do("GET", "/api/journal/entries/"+privID, nil); code != http.StatusNotFound {
		t.Fatalf("bob reads a private entry: %d", code)
	}
	for _, path := range []string{"/api/journal/entries/" + id, "/api/journal/entries/" + privID} {
		if code, _ := eve.do("GET", path, nil); code != http.StatusNotFound {
			t.Fatalf("eve get %s: %d", path, code)
		}
	}
	code, out = eve.do("GET", "/api/journal/entries", nil)
	if l, _ := out["entries"].([]any); code != http.StatusOK || len(l) != 0 {
		t.Fatalf("eve list: %d %v", code, out)
	}
	code, out = bob.do("GET", "/api/journal/entries?who=shared", nil)
	if l, _ := out["entries"].([]any); code != http.StatusOK || len(l) != 1 {
		t.Fatalf("bob list: %d %v", code, out)
	}

	// Only the author changes, shares or deletes.
	upd := map[string]any{"title": "Changed", "day": day}
	if code, _ := bob.do("PUT", "/api/journal/entries/"+id, upd); code != http.StatusForbidden {
		t.Fatalf("bob changes: %d", code)
	}
	if code, _ := eve.do("PUT", "/api/journal/entries/"+id, upd); code != http.StatusNotFound {
		t.Fatalf("eve changes: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/journal/entries/"+id+"/share", map[string]any{"users": []string{"eve"}}); code != http.StatusForbidden {
		t.Fatalf("bob shares: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/journal/entries/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := eve.do("DELETE", "/api/journal/entries/"+privID, nil); code != http.StatusNotFound {
		t.Fatalf("eve deletes: %d", code)
	}

	// Photos: only those of the entry, for its readers.
	thumb := func(c *jarClient, id, p string) int {
		return c.req("GET", "/api/journal/entries/"+id+"/photo?path="+url.QueryEscape(p), nil).Code
	}
	if code := thumb(bob, id, jPhoto); code != http.StatusOK {
		t.Fatalf("bob photo: %d", code)
	}
	if code := thumb(bob, id, jOther); code != http.StatusNotFound {
		t.Fatalf("bob photo outside the entry: %d", code)
	}
	if code := thumb(eve, id, jPhoto); code != http.StatusNotFound {
		t.Fatalf("eve photo: %d", code)
	}
	if code := thumb(alice, privID, jPhoto); code != http.StatusNotFound {
		t.Fatalf("photo of another entry: %d", code)
	}

	// Alice loses the Secret folder: its photo leaves the entry for
	// everyone; she is told one is missing, bob is not.
	_ = s.store.Update(func(st *store.State) error {
		for _, sh := range st.Shares {
			if sh.Name == "Secret" {
				sh.Permissions["alice"] = "none"
			}
		}
		return nil
	})
	_, out = bob.do("GET", "/api/journal/entries/"+id, nil)
	if out["photoCount"] != float64(1) || out["missing"] != nil {
		t.Fatalf("bob after the loss: %v", out)
	}
	_, out = alice.do("GET", "/api/journal/entries/"+id, nil)
	if out["photoCount"] != float64(1) || out["missing"] != float64(1) {
		t.Fatalf("alice after the loss: %v", out)
	}

	// Shared with a group: eve is not in it, bob is.
	if code, _ := alice.do("PUT", "/api/journal/entries/"+privID+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share with the family: %d", code)
	}
	if code, _ := bob.do("GET", "/api/journal/entries/"+privID, nil); code != http.StatusOK {
		t.Fatalf("bob in the family: %d", code)
	}
	if code, _ := eve.do("GET", "/api/journal/entries/"+privID, nil); code != http.StatusNotFound {
		t.Fatalf("eve not in the family: %d", code)
	}

	// One year ago today.
	code, out = alice.do("GET", "/api/journal/onthisday", nil)
	if l, _ := out["entries"].([]any); code != http.StatusOK || len(l) != 2 {
		t.Fatalf("on this day: %d %v", code, out)
	}
	if p, _ := out["photos"].([]any); len(p) != 1 { // beach.jpg (Secret is closed now)
		t.Fatalf("photos on this day: %v", out["photos"])
	}

	// Too long a text is refused.
	if code, _ := alice.do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day, "text": strings.Repeat("a", 200_000)}); code != http.StatusBadRequest {
		t.Fatalf("long text: %d", code)
	}

	// The author deletes.
	if code, _ := alice.do("DELETE", "/api/journal/entries/"+id, nil); code != http.StatusOK && code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := bob.do("GET", "/api/journal/entries/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("after delete: %d", code)
	}
}

func TestJournalOffAndPlaces(t *testing.T) {
	s, c := journalServer(t)
	alice, olga := c["alice"], c["olga"]
	if code, out := alice.do("GET", "/api/journal/places?q=biarr", nil); code != http.StatusOK {
		t.Fatalf("places: %d %v", code, out)
	}
	w := alice.req("GET", "/api/journal/places?lat=43.48&lon=-1.56", nil)
	var near []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &near)
	if w.Code != http.StatusOK || len(near) != 1 || near[0]["country"] != "FR" {
		t.Fatalf("nearest: %d %s", w.Code, w.Body.String())
	}
	if code, _ := alice.do("GET", "/api/journal/places?lat=200&lon=0", nil); code != http.StatusBadRequest {
		t.Fatalf("bad position: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/journal/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("a user turns the app off: %d", code)
	}
	if code, _ := olga.do("PUT", "/api/journal/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatalf("admin turns off: %d", code)
	}
	if code, _ := alice.do("GET", "/api/journal/entries", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if ui := s.uiInfo(false); len(ui.AppsOff) != 1 || ui.AppsOff[0] != "journal" {
		t.Fatalf("appsOff: %v", ui.AppsOff)
	}
	if code, out := olga.do("PUT", "/api/journal/settings", map[string]any{"off": false}); code != http.StatusOK || out["off"] != false {
		t.Fatalf("admin turns on: %d %v", code, out)
	}
}

// A deleted account takes its entries with it.
func TestJournalUserGone(t *testing.T) {
	s, c := journalServer(t)
	day := time.Now().Format(time.DateOnly)
	if code, out := c["alice"].do("POST", "/api/journal/entries", map[string]any{"title": "x", "day": day}); code != http.StatusOK {
		t.Fatalf("create: %v", out)
	}
	db, _ := s.journalDB()
	if db.CountOf("alice") != 1 {
		t.Fatal("not created")
	}
	s.journalUserGone("alice")
	if db.CountOf("alice") != 0 {
		t.Fatal("entries left")
	}
	// The configuration backup holds the entries (encrypted part).
	if code, _ := c["bob"].do("POST", "/api/journal/entries", map[string]any{"title": "y", "day": day}); code != http.StatusOK {
		t.Fatal("bob create")
	}
	if got := s.journalBackup(); len(got) != 1 || got[0].Owner != "bob" {
		t.Fatalf("backup: %+v", got)
	}
}
