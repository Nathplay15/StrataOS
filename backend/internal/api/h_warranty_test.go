package api

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/store"
	"strataos/internal/warranty"
)

func warrantyServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.warrantyRoutes()
	oldG, oldL := warrantyGroupsOf, warrantyGroups
	warrantyGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	warrantyGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { warrantyGroupsOf, warrantyGroups = oldG, oldL })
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

func warrantyUpload(c *jarClient, path string, body []byte) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://"+c.host+path, bytes.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func warrantyJPEG() []byte {
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil)
	return b.Bytes()
}

func TestWarrantyAccess(t *testing.T) {
	_, c := warrantyServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, it := alice.do("POST", "/api/warranty", map[string]any{"name": "Lave-linge", "room": "Buanderie", "price": 49900, "currency": "EUR",
		"purchased": "2025-06-01", "warrantyEnd": time.Now().AddDate(0, 0, 10).Format(time.DateOnly), "serial": "WM-42"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, it)
	}
	id := it["id"].(string)
	if it["mine"] != true || it["daysLeft"].(float64) != 10 {
		t.Fatalf("created view: %v", it)
	}
	if code, out := alice.do("POST", "/api/warranty", map[string]any{"name": ""}); code != http.StatusBadRequest {
		t.Fatalf("empty name: %d %v", code, out)
	}
	w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=photo&name=front.jpg", warrantyJPEG())
	if w.Code != http.StatusOK {
		t.Fatalf("photo upload: %d %s", w.Code, w.Body)
	}
	if w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=photo&name=x.jpg", []byte("<svg onload=alert(1)>")); w.Code != http.StatusBadRequest {
		t.Fatalf("not a photo: %d", w.Code)
	}
	if w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=invoice&name=f.html", []byte("<html><script>alert(1)</script>")); w.Code != http.StatusOK {
		t.Fatalf("invoice upload: %d", w.Code)
	}
	_, it = alice.do("GET", "/api/warranty/"+id, nil)
	files := it["files"].([]any)
	photo, invoice := files[0].(map[string]any)["id"].(string), files[1].(map[string]any)["id"].(string)
	if it["cover"] != photo {
		t.Fatalf("cover %v", it["cover"])
	}
	// An HTML file is never served as HTML.
	w = alice.req("GET", "/api/warranty/"+id+"/files/"+invoice, nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("html invoice served as %q %q", w.Header().Get("Content-Type"), w.Header().Get("Content-Disposition"))
	}
	if w := alice.req("GET", "/api/warranty/"+id+"/files/"+photo+"?thumb=1", nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d", w.Code)
	}

	// Private: nobody else sees, changes, deletes or exports it — not even
	// an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/warranty/" + id}, {"PUT", "/api/warranty/" + id}, {"DELETE", "/api/warranty/" + id},
			{"PUT", "/api/warranty/" + id + "/share"}, {"GET", "/api/warranty/" + id + "/files/" + photo},
			{"GET", "/api/warranty/" + id + "/files/" + photo + "?thumb=1"}, {"DELETE", "/api/warranty/" + id + "/files/" + photo},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if w := warrantyUpload(cl, "/api/warranty/"+id+"/files?kind=other&name=x", []byte("x")); w.Code != http.StatusNotFound {
			t.Errorf("%s upload: %d", name, w.Code)
		}
		_, l := cl.do("GET", "/api/warranty", nil)
		if items, _ := l["items"].([]any); len(items) != 0 {
			t.Errorf("%s lists alice's private item: %v", name, items)
		}
		w := cl.req("GET", "/api/warranty/export.csv", nil)
		if strings.Contains(w.Body.String(), "WM-42") {
			t.Errorf("%s exports alice's private item", name)
		}
		w = cl.req("GET", "/api/warranty/export.pdf", nil)
		if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "Lave-linge") {
			t.Errorf("%s PDF: %d", name, w.Code)
		}
	}

	// Shared read only with the group: bob sees, cannot change; carl not.
	if code, out := alice.do("PUT", "/api/warranty/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/warranty/"+id+"/share", map[string]any{"users": []string{"nobody"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown account: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/warranty/"+id+"/share", map[string]any{"groups": []string{"wheel"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	code, out := bob.do("GET", "/api/warranty/"+id, nil)
	if code != http.StatusOK || out["canEdit"] != false || len(out["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob read: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/warranty/"+id, map[string]any{"name": "x"}); code != http.StatusForbidden {
		t.Fatalf("bob edit read-only: %d", code)
	}
	if w := warrantyUpload(bob, "/api/warranty/"+id+"/files?kind=other&name=x", []byte("x")); w.Code != http.StatusForbidden {
		t.Fatalf("bob upload read-only: %d", w.Code)
	}
	if code, _ := carl.do("GET", "/api/warranty/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl read: %d", code)
	}
	if w := bob.req("GET", "/api/warranty/export.csv", nil); !strings.Contains(w.Body.String(), "WM-42") {
		t.Fatal("bob's export misses the shared item")
	}

	// With editing: bob changes it, not its sharing, nor deletes it.
	_, _ = alice.do("PUT", "/api/warranty/"+id+"/share", map[string]any{"groups": []string{"famille"}, "edit": true})
	code, out = bob.do("PUT", "/api/warranty/"+id, map[string]any{"room": "Cave", "rev": 0})
	if code != http.StatusOK || out["room"] != "Cave" {
		t.Fatalf("bob edit: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/warranty/"+id, map[string]any{"room": "Garage", "rev": 1}); code != http.StatusConflict {
		t.Fatalf("stale revision: %d", code)
	}
	if code, _ := bob.do("PUT", "/api/warranty/"+id+"/share", map[string]any{"users": []string{"carl"}}); code != http.StatusForbidden {
		t.Fatalf("bob share: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/warranty/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob delete: %d", code)
	}

	// Exports.
	w = alice.req("GET", "/api/warranty/export.pdf?room=Cave", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(w.Body.Bytes(), []byte("%PDF-")) || !strings.Contains(w.Body.String(), "/DCTDecode") {
		t.Fatalf("pdf: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if w := alice.req("GET", "/api/warranty/export.csv?room=Salon", nil); strings.Contains(w.Body.String(), "WM-42") {
		t.Fatal("room filter of the export")
	}

	// Turned off by an administrator: hidden and refused.
	if code, _ := alice.do("PUT", "/api/warranty/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, out := admin.do("PUT", "/api/warranty/settings", map[string]any{"off": true}); code != http.StatusOK || out["count"].(float64) != 1 {
		t.Fatalf("settings: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/warranty", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	_, _ = admin.do("PUT", "/api/warranty/settings", map[string]any{"off": false})

	// Owner deletes.
	if code, _ := alice.do("DELETE", "/api/warranty/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
	if code, _ := bob.do("GET", "/api/warranty/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("deleted item: %d", code)
	}
}

func TestWarrantyQuotaAndFileSize(t *testing.T) {
	s, c := warrantyServer(t)
	alice := c["alice"]
	_, it := alice.do("POST", "/api/warranty", map[string]any{"name": "TV"})
	id := it["id"].(string)
	_ = s.store.Update(func(st *store.State) error { st.WarrantyApp.FileMB = 1; return nil })
	big := bytes.Repeat([]byte("a"), 1<<20+10)
	if w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=manual&name=m.pdf", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("too large: %d", w.Code)
	}
	_ = s.store.Update(func(st *store.State) error { st.WarrantyApp.FileMB, st.WarrantyApp.QuotaMB = 0, 1; return nil })
	if w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=manual&name=m.pdf", big); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over quota: %d %s", w.Code, w.Body)
	}
	if w := warrantyUpload(alice, "/api/warranty/"+id+"/files?kind=bogus&name=m.pdf", []byte("x")); w.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d", w.Code)
	}
}

func TestWarrantyReminderAndBackup(t *testing.T) {
	s, c := warrantyServer(t)
	end := time.Now().AddDate(0, 0, 5).Format(time.DateOnly)
	_, _ = c["alice"].do("POST", "/api/warranty", map[string]any{"name": "Phone", "warrantyEnd": end})
	_, _ = c["admin"].do("POST", "/api/warranty", map[string]any{"name": "NAS", "warrantyEnd": end})
	_, _ = c["admin"].do("POST", "/api/warranty", map[string]any{"name": "Old", "warrantyEnd": "2001-01-01"})
	if n := s.warrantyRemind(time.Now()); n != 2 {
		t.Fatalf("reminders: %d", n)
	}
	if n := s.warrantyRemind(time.Now()); n != 0 {
		t.Fatalf("reminded twice: %d", n)
	}
	_ = s.store.Update(func(st *store.State) error { st.WarrantyApp.Off = true; return nil })
	if s.warrantyRemind(time.Now()) != 0 {
		t.Fatal("reminder while off")
	}
	_ = s.store.Update(func(st *store.State) error { st.WarrantyApp.Off = false; return nil })

	// Configuration backup: in the encrypted part; an import adds what is missing.
	list := s.warrantyBackup()
	if len(list) != 3 {
		t.Fatalf("backup: %d", len(list))
	}
	s2, _ := warrantyServer(t)
	list = append(list, warranty.Item{ID: "0123456789abcdef", Owner: "ghost", Name: "x"})
	sec := s2.warrantyPlan(list, nil)
	var create, skip int
	for _, it := range sec.Items {
		switch it.Action {
		case confbackup.Create:
			create++
		case confbackup.Skip:
			skip++
		}
	}
	if create != 3 || skip != 1 {
		t.Fatalf("plan: %+v", sec.Items)
	}
	db, _ := s2.warrantyDB()
	for _, it := range list[:3] {
		if err := db.Import(it); err != nil {
			t.Fatal(err)
		}
	}
	if db.Count() != 3 {
		t.Fatalf("imported %d", db.Count())
	}
	// User deleted: their items go.
	s2.warrantyUserGone("alice")
	if db.Count() != 2 {
		t.Fatalf("after user deleted: %d", db.Count())
	}
	if got := appsOff(&store.State{WarrantyApp: store.WarrantyApp{Off: true}}); len(got) != 1 || got[0] != "warranty" {
		t.Fatalf("appsOff %v", got)
	}
}
