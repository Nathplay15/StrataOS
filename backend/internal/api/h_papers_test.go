package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/papers"
	"strataos/internal/store"
)

func papersServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.papersRoutes()
	oldG, oldL, oldM, oldR := papersGroupsOf, papersGroups, papersFreeMargin, papersRecognize
	papersGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	papersGroups = func() []string { return []string{"famille"} }
	papersFreeMargin = 0
	papersRecognize = func(string) (string, error) {
		return "RÉPUBLIQUE FRANÇAISE PASSEPORT\nDate de délivrance 12/03/2021\nDate d'expiration 12/03/2031", nil
	}
	t.Cleanup(func() { papersGroupsOf, papersGroups, papersFreeMargin, papersRecognize = oldG, oldL, oldM, oldR })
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

func papersJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// papersPost sends a multipart form: parts are (field, file name, content).
func papersPost(c *jarClient, parts [][3]string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for _, p := range parts {
		if p[1] == "" {
			_ = mw.WriteField(p[0], p[2])
			continue
		}
		fw, _ := mw.CreateFormFile(p[0], p[1])
		_, _ = fw.Write([]byte(p[2]))
	}
	_ = mw.Close()
	r := httptest.NewRequest("POST", "https://"+c.host+"/api/papers", &body)
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", mw.FormDataContentType())
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func decodeMap(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	return out
}

func TestPapersScanAndAccess(t *testing.T) {
	s, c := papersServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	page := string(papersJPEG(t, 120, 170))
	w := papersPost(alice, [][3]string{{"title", "", "Passeport de Léa"}, {"page", "p1.jpg", page}, {"page", "p2.jpg", page}, {"thumb", "t.jpg", string(papersJPEG(t, 60, 80))}})
	if w.Code != http.StatusOK {
		t.Fatalf("scan: %d %s", w.Code, w.Body.String())
	}
	d := decodeMap(t, w)
	id := d["id"].(string)
	if d["type"] != "application/pdf" || d["pages"].(float64) != 2 || d["scan"] != true || d["thumb"] != true || d["mine"] != true || d["ocr"] != "pending" {
		t.Fatalf("scan view: %v", d)
	}

	// The text reader files it and finds its end of validity.
	s.papersReadPending()
	_, d = alice.do("GET", "/api/papers/"+id, nil)
	if d["category"] != "id" || d["expiry"] != "2031-03-12" || d["ocr"] != "done" {
		t.Fatalf("after reading: %v", d)
	}
	_, l := alice.do("GET", "/api/papers?q=passeport", nil)
	if ps := l["papers"].([]any); len(ps) != 1 || !strings.Contains(ps[0].(map[string]any)["snippet"].(string), "PASSEPORT") {
		t.Fatalf("search: %v", l)
	}
	if w := alice.req("GET", "/api/papers/"+id+"/file", nil); w.Code != http.StatusOK || !strings.HasPrefix(w.Body.String(), "%PDF-") ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("file: %d %v", w.Code, w.Header())
	}

	// Private: nobody else reads, changes, deletes or lists it — not even
	// an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/papers/" + id}, {"PUT", "/api/papers/" + id}, {"DELETE", "/api/papers/" + id},
			{"GET", "/api/papers/" + id + "/text"}, {"GET", "/api/papers/" + id + "/file"}, {"GET", "/api/papers/" + id + "/thumb"},
			{"PUT", "/api/papers/" + id + "/share"}, {"POST", "/api/papers/" + id + "/read"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"title": "pwned", "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		_, l := cl.do("GET", "/api/papers", nil)
		if ps := l["papers"].([]any); len(ps) != 0 {
			t.Errorf("%s lists alice's paper", name)
		}
		_, l = cl.do("GET", "/api/papers?q=passeport", nil)
		if ps := l["papers"].([]any); len(ps) != 0 {
			t.Errorf("%s finds alice's paper", name)
		}
	}

	// Shared with bob: he reads it, read only, and does not see with whom.
	if code, out := alice.do("PUT", "/api/papers/"+id+"/share", map[string]any{"users": []string{"bob"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}
	code, d := bob.do("GET", "/api/papers/"+id, nil)
	if code != http.StatusOK || d["mine"] != false || d["sharedVia"] != "paper" || len(d["share"].(map[string]any)["users"].([]any)) != 0 {
		t.Fatalf("bob reads: %d %v", code, d)
	}
	if w := bob.req("GET", "/api/papers/"+id+"/file", nil); w.Code != http.StatusOK {
		t.Errorf("bob file: %d", w.Code)
	}
	for _, rq := range []struct{ m, p string }{{"PUT", "/api/papers/" + id}, {"DELETE", "/api/papers/" + id}, {"PUT", "/api/papers/" + id + "/share"}} {
		if w := bob.req(rq.m, rq.p, map[string]any{"title": "x"}); w.Code != http.StatusForbidden {
			t.Errorf("bob %s %s: %d, want 403", rq.m, rq.p, w.Code)
		}
	}
	if w := carl.req("GET", "/api/papers/"+id, nil); w.Code != http.StatusNotFound {
		t.Errorf("carl: %d", w.Code)
	}
	// A typo shares with nobody: refused.
	if w := alice.req("PUT", "/api/papers/"+id+"/share", map[string]any{"users": []string{"bobb"}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown account: %d", w.Code)
	}
	if w := alice.req("PUT", "/api/papers/"+id+"/share", map[string]any{"groups": []string{"voisins"}}); w.Code != http.StatusBadRequest {
		t.Errorf("unknown group: %d", w.Code)
	}

	// Shared by category with the family group: bob reads every paper of it.
	_, _ = alice.do("PUT", "/api/papers/"+id+"/share", map[string]any{"users": []string{}})
	if w := bob.req("GET", "/api/papers/"+id, nil); w.Code != http.StatusNotFound {
		t.Fatalf("made private: %d", w.Code)
	}
	if code, out := alice.do("PUT", "/api/papers/categories", map[string]any{"id": "id", "share": map[string]any{"groups": []string{"famille"}}, "keywords": []string{"CNI"}}); code != http.StatusOK {
		t.Fatalf("category share: %d %v", code, out)
	}
	if _, d := bob.do("GET", "/api/papers/"+id, nil); d["sharedVia"] != "category" {
		t.Errorf("bob by category: %v", d)
	}
	if w := carl.req("GET", "/api/papers/"+id, nil); w.Code != http.StatusNotFound {
		t.Errorf("carl by category: %d", w.Code)
	}
	if w := alice.req("PUT", "/api/papers/categories", map[string]any{"id": "nope"}); w.Code != http.StatusNotFound {
		t.Errorf("unknown category: %d", w.Code)
	}

	// The owner changes it; an impossible date is refused.
	if code, d := alice.do("PUT", "/api/papers/"+id, map[string]any{"title": "Passeport", "expiry": "2031-03-13", "remindDays": 120}); code != http.StatusOK || d["expiry"] != "2031-03-13" {
		t.Fatalf("update: %d %v", code, d)
	}
	if w := alice.req("PUT", "/api/papers/"+id, map[string]any{"due": "2027-13-01"}); w.Code != http.StatusBadRequest {
		t.Errorf("bad date: %d", w.Code)
	}
	if w := alice.req("PUT", "/api/papers/"+id, map[string]any{"category": "<script>"}); w.Code != http.StatusBadRequest {
		t.Errorf("bad category: %d", w.Code)
	}

	// Deleted with its files.
	if w := alice.req("DELETE", "/api/papers/"+id, nil); w.Code != http.StatusOK {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := alice.req("GET", "/api/papers/"+id, nil); w.Code != http.StatusNotFound {
		t.Errorf("deleted: %d", w.Code)
	}
}

func TestPapersUploadChecks(t *testing.T) {
	s, c := papersServer(t)
	alice := c["alice"]
	// A web page renamed .pdf is not a paper.
	if w := papersPost(alice, [][3]string{{"file", "facture.pdf", "<html><script>alert(1)</script></html>"}}); w.Code != http.StatusBadRequest {
		t.Errorf("html: %d %s", w.Code, w.Body.String())
	}
	if w := papersPost(alice, [][3]string{{"page", "p.jpg", "not a jpeg"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad page: %d", w.Code)
	}
	if w := papersPost(alice, nil); w.Code != http.StatusBadRequest {
		t.Errorf("empty: %d", w.Code)
	}
	// A PDF file is kept as it is, its name gives a title and a category.
	w := papersPost(alice, [][3]string{{"file", "facture_edf_decembre.pdf", "%PDF-1.4\n%test\n"}})
	if w.Code != http.StatusOK {
		t.Fatalf("pdf: %d %s", w.Code, w.Body.String())
	}
	d := decodeMap(t, w)
	if d["title"] != "facture_edf_decembre" || d["category"] != "bills" || d["fileName"] != "facture_edf_decembre.pdf" {
		t.Errorf("pdf view: %v", d)
	}
	// The size limit and the quota of the account.
	_ = s.store.Update(func(st *store.State) error { st.PapersApp.FileMB = 1; return nil })
	big := "%PDF-" + strings.Repeat("x", 1<<20)
	if w := papersPost(alice, [][3]string{{"file", "big.pdf", big}}); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("too large: %d", w.Code)
	}
	_ = s.store.Update(func(st *store.State) error { st.PapersApp.FileMB, st.PapersApp.QuotaMB = 0, 1; return nil })
	if w := papersPost(alice, [][3]string{{"file", "big.pdf", big}}); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("quota: %d", w.Code)
	}
	// Turned off: refused to everyone, and listed in GET /api/ui.
	if code, _ := c["admin"].do("PUT", "/api/papers/settings", map[string]any{"off": true}); code != http.StatusOK {
		t.Fatalf("settings: %d", code)
	}
	if w := alice.req("GET", "/api/papers", nil); w.Code != http.StatusForbidden {
		t.Errorf("off: %d", w.Code)
	}
	var off []string
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if len(off) != 1 || off[0] != "papers" {
		t.Errorf("appsOff: %v", off)
	}
	if w := alice.req("PUT", "/api/papers/settings", map[string]any{"off": false}); w.Code != http.StatusForbidden {
		t.Errorf("user changes settings: %d", w.Code)
	}
}

func TestPapersReminders(t *testing.T) {
	s, c := papersServer(t)
	w := papersPost(c["alice"], [][3]string{{"page", "p.jpg", string(papersJPEG(t, 50, 70))}})
	if w.Code != http.StatusOK {
		t.Fatalf("scan: %d", w.Code)
	}
	id := decodeMap(t, w)["id"].(string)
	s.papersReadPending()
	var sent []string
	send := func(user, subject, msg string) { sent = append(sent, user+": "+subject+": "+msg) }
	if n := s.papersRemindPass(time.Date(2030, 6, 1, 10, 0, 0, 0, time.Local), send); n != 0 {
		t.Fatalf("too early: %v", sent)
	}
	// 90 days before 2031-03-12.
	at := time.Date(2030, 12, 12, 10, 0, 0, 0, time.Local)
	if n := s.papersRemindPass(at, send); n != 1 || !strings.HasPrefix(sent[0], "alice: ") || !strings.Contains(sent[0], "90") {
		t.Fatalf("reminder: %v", sent)
	}
	if n := s.papersRemindPass(at.Add(time.Hour), send); n != 0 {
		t.Errorf("sent twice: %v", sent)
	}
	_, l := c["alice"].do("GET", "/api/papers", nil)
	if r := l["reminders"].([]any); len(r) != 0 {
		// Today the passport is years away: nothing coming.
		t.Errorf("upcoming now: %v", r)
	}
	db, _ := s.papersDB()
	d, _ := db.Get(papers.Who{User: "alice"}, id)
	if len(d.Reminded) == 0 {
		t.Error("reminder not recorded")
	}
}

func TestPapersText(t *testing.T) {
	subject, msg := papersRemindText("en", papers.Reminder{Kind: "expiry", Title: "Passport", DaysLeft: 30})
	if subject != "My papers" || msg != "Ends in 30 days: Passport" {
		t.Errorf("%q %q", subject, msg)
	}
	if _, msg := papersRemindText("en", papers.Reminder{Kind: "due", Title: "Bill", DaysLeft: 0}); msg != "To pay or answer today: Bill" {
		t.Errorf("%q", msg)
	}
}

// On a NAS without a data volume yet, looking at the papers does not choose
// their folder for good; storing a paper does.
func TestPapersFolderChosenWhenUsed(t *testing.T) {
	s, c := papersServer(t)
	dir := func() string {
		var d string
		s.store.Read(func(st *store.State) { d = st.PapersApp.Dir })
		return d
	}
	if code, _ := c["alice"].do("GET", "/api/papers", nil); code != http.StatusOK || dir() != "" {
		t.Fatalf("listed: %d, folder %q", code, dir())
	}
	if w := papersPost(c["alice"], [][3]string{{"page", "p.jpg", string(papersJPEG(t, 50, 70))}}); w.Code != http.StatusOK {
		t.Fatalf("scan: %d", w.Code)
	}
	if !s.papersUsed() {
		t.Fatal("papers stored but not used")
	}
	_, _ = s.papersDB()
	if dir() == "" {
		t.Fatal("folder not kept once a paper is stored")
	}
}
