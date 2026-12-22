package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"strataos/internal/store"
)

func notesServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.notesAppRoutes()
	oldG, oldL := notesGroupsOf, notesGroups
	notesGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	notesGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { notesGroupsOf, notesGroups = oldG, oldL })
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

func rawUpload(c *jarClient, path string, body string) *httptest.ResponseRecorder {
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

func TestNotesAppAccess(t *testing.T) {
	_, c := notesServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, n := alice.do("POST", "/api/notes", map[string]any{"title": "Courses", "body": "- [ ] lait\n- [x] pain", "tags": []string{"maison"}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, n)
	}
	id := n["id"].(string)
	if n["tasks"].(float64) != 2 || n["tasksDone"].(float64) != 1 || n["mine"] != true {
		t.Fatalf("created view: %v", n)
	}

	// Private: nobody else reads, changes, deletes or sees it in the list —
	// not even an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/notes/" + id}, {"PUT", "/api/notes/" + id}, {"DELETE", "/api/notes/" + id},
			{"GET", "/api/notes/" + id + "/versions"}, {"PUT", "/api/notes/" + id + "/share"},
			{"GET", "/api/notes/" + id + "/export.md"}, {"PUT", "/api/notes/" + id + "/pin"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"body": "pwned", "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := rawUpload(cl, "/api/notes/"+id+"/files?name=x", "x"); w.Code != http.StatusNotFound {
			t.Errorf("%s upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/notes", nil)
		if ns, _ := l["notes"].([]any); len(ns) != 0 {
			t.Errorf("%s lists alice's private note: %v", name, ns)
		}
	}

	// Shared read only with the group: bob reads, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/notes/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/notes/"+id, nil); code != http.StatusOK || out["canEdit"] != false {
		t.Fatalf("bob reads: %d %v", code, out)
	} else if sh := out["share"].(map[string]any); len(sh["groups"].([]any)) != 0 {
		t.Fatalf("bob sees who else has the note: %v", sh)
	}
	if code, _ := bob.do("PUT", "/api/notes/"+id, map[string]any{"body": "x"}); code != http.StatusForbidden {
		t.Fatalf("bob edits read only: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/notes/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := carl.do("GET", "/api/notes/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl reads: %d", code)
	}
	// Unknown accounts or groups refuse the whole share.
	if code, _ := alice.do("PUT", "/api/notes/"+id+"/share", map[string]any{"users": []string{"typo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d", code)
	}
	if code, _ := alice.do("PUT", "/api/notes/"+id+"/share", map[string]any{"groups": []string{"sudo"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}

	// With editing for carl: carl saves, a stale save is refused.
	if code, _ := alice.do("PUT", "/api/notes/"+id+"/share", map[string]any{"users": []string{"carl"}, "edit": true}); code != http.StatusOK {
		t.Fatal("share with carl")
	}
	_, cur := carl.do("GET", "/api/notes/"+id, nil)
	rev := cur["rev"].(float64)
	if code, out := carl.do("PUT", "/api/notes/"+id, map[string]any{"rev": rev, "body": "- [x] lait"}); code != http.StatusOK {
		t.Fatalf("carl edits: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/notes/"+id, map[string]any{"rev": rev, "body": "old"}); code != http.StatusConflict {
		t.Fatalf("stale save: %d, want 409", code)
	}
	if code, vs := alice.req("GET", "/api/notes/"+id+"/versions", nil), 0; code.Code != http.StatusOK || !strings.Contains(code.Body.String(), "lait") {
		t.Fatalf("versions: %d %s %d", code.Code, code.Body.String(), vs)
	}

	// Attachments: the type comes from the content; HTML is never inline.
	w := rawUpload(carl, "/api/notes/"+id+"/files?name=x.html", "<html><script>alert(1)</script>")
	if w.Code != http.StatusOK {
		t.Fatalf("upload: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"type":"text/html"`) {
		t.Fatalf("detected type: %s", w.Body.String())
	}
	fid := strings.Split(strings.Split(w.Body.String(), `"id":"`)[1], `"`)[0]
	g := alice.req("GET", "/api/notes/"+id+"/files/"+fid, nil)
	if g.Code != http.StatusOK || g.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(g.Header().Get("Content-Disposition"), "attachment") || g.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("download headers: %d %v", g.Code, g.Header())
	}
	if g := bob.req("GET", "/api/notes/"+id+"/files/"+fid, nil); g.Code != http.StatusNotFound {
		t.Fatalf("bob downloads after the share changed: %d", g.Code)
	}

	// Export.
	e := alice.req("GET", "/api/notes/"+id+"/export.md", nil)
	if e.Code != http.StatusOK || !strings.HasPrefix(e.Body.String(), "# Courses\n\n#maison\n\n- [x] lait") {
		t.Fatalf("export: %d %q", e.Code, e.Body.String())
	}

	// Search.
	_, l := alice.do("GET", "/api/notes?q=LAIT", nil)
	if ns := l["notes"].([]any); len(ns) != 1 {
		t.Fatalf("search: %v", ns)
	}
}

func TestNotesAppSettings(t *testing.T) {
	_, c := notesServer(t)
	alice, admin := c["alice"], c["admin"]
	if code, _ := alice.do("PUT", "/api/notes/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("a user changes the settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/notes/settings", map[string]any{"quotaMb": 1, "fileMb": 1}); code != http.StatusOK || out["quotaMb"].(float64) != 1 {
		t.Fatalf("settings: %d %v", code, out)
	}
	_, n := alice.do("POST", "/api/notes", map[string]any{"title": "Big"})
	id := n["id"].(string)
	big := strings.Repeat("x", 1<<20+1)
	if w := rawUpload(alice, "/api/notes/"+id+"/files?name=big", big); w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
		t.Fatalf("file over the limit: %d", w.Code)
	}
	half := strings.Repeat("x", 600<<10)
	if w := rawUpload(alice, "/api/notes/"+id+"/files?name=a", half); w.Code != http.StatusOK {
		t.Fatalf("first file: %d %s", w.Code, w.Body.String())
	}
	if w := rawUpload(alice, "/api/notes/"+id+"/files?name=b", half); w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "space") {
		t.Fatalf("over the account's space: %d", w.Code)
	}

	if code, _ := admin.do("PUT", "/api/notes/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatal("turn off")
	}
	if code, _ := alice.do("GET", "/api/notes", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if code, _ := admin.do("PUT", "/api/notes/settings", map[string]any{"versions": 500}); code != http.StatusBadRequest {
		t.Fatalf("invalid versions: %d", code)
	}
}

func TestNotesConfigBackup(t *testing.T) {
	s, c := notesServer(t)
	_, n := c["alice"].do("POST", "/api/notes", map[string]any{"title": "Wifi", "body": "code"})
	id := n["id"].(string)
	// Only in the encrypted part.
	plain, err := s.exportConfig(false, "")
	if err != nil || plain.Secrets != nil {
		t.Fatalf("plain export: %v", err)
	}
	list := s.notesBackup()
	if len(list) != 1 || list[0].ID != id {
		t.Fatalf("backup: %+v", list)
	}
	sec := s.notesPlan(list, nil)
	if len(sec.Items) != 1 || sec.Items[0].Action != "same" {
		t.Fatalf("plan, note here: %+v", sec)
	}
	list[0].ID = "0123456789abcdef"
	list = append(list, list[0])
	list[1].ID, list[1].Owner = "fedcba9876543210", "ghost"
	sec = s.notesPlan(list, nil)
	if sec.Items[0].Action != "create" || sec.Items[1].Action != "skip" {
		t.Fatalf("plan: %+v", sec.Items)
	}
}
