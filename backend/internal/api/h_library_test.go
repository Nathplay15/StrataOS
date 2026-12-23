package api

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/library"
)

func libraryServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s, c := loansServer(t)
	s.libraryRoutes()
	oldG, oldL := libraryGroupsOf, libraryGroups
	libraryGroupsOf, libraryGroups = loansGroupsOf, loansGroups
	t.Cleanup(func() { libraryGroupsOf, libraryGroups = oldG, oldL })
	return s, c
}

func libraryJPEG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 60, 90))
	for i := range img.Pix {
		img.Pix[i] = uint8(i)
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func TestLibraryAccess(t *testing.T) {
	_, c := libraryServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	code, it := alice.do("POST", "/api/library", map[string]any{"kind": "book", "title": "Le Petit Prince", "creators": "Saint-Exupéry", "code": "978-2-07-061275-8", "shelf": "Salon"})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, it)
	}
	id := it["id"].(string)
	if it["mine"] != true || it["code"] != "9782070612758" || it["loan"] != nil || it["cover"] != "" {
		t.Fatalf("created view: %v", it)
	}
	for _, bad := range []map[string]any{{"title": ""}, {"title": "x", "code": "123"}, {"title": "x", "year": 3000}, {"title": strings.Repeat("x", 100<<10)}} {
		if code, out := alice.do("POST", "/api/library", bad); code != http.StatusBadRequest && code != http.StatusRequestEntityTooLarge {
			t.Fatalf("bad %v: %d %v", bad, code, out)
		}
	}
	// Cover: re-encoded JPEG; an SVG is refused.
	if w := loansUpload(alice, "/api/library/"+id+"/cover", []byte("<svg xmlns='http://www.w3.org/2000/svg' onload='alert(1)'/>")); w.Code != http.StatusBadRequest {
		t.Fatalf("svg cover: %d %s", w.Code, w.Body)
	}
	if w := loansUpload(alice, "/api/library/"+id+"/cover", libraryJPEG()); w.Code != http.StatusOK {
		t.Fatalf("cover: %d %s", w.Code, w.Body)
	}
	w := alice.req("GET", "/api/library/"+id+"/cover?thumb=1", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("get cover: %d %v", w.Code, w.Header())
	}

	// Another account (even an administrator) does not see a private item.
	for _, who := range []*jarClient{bob, carl, admin} {
		for _, rq := range [][2]string{
			{"GET", "/api/library/" + id}, {"PUT", "/api/library/" + id}, {"DELETE", "/api/library/" + id},
			{"PUT", "/api/library/" + id + "/share"}, {"POST", "/api/library/" + id + "/lend"}, {"POST", "/api/library/" + id + "/back"},
			{"GET", "/api/library/" + id + "/cover"}, {"DELETE", "/api/library/" + id + "/cover"},
		} {
			body := map[string]any{"title": "x", "person": "y", "users": []string{"bob"}}
			if code, out := who.do(rq[0], rq[1], body); code != http.StatusNotFound {
				t.Fatalf("%s %s by another account: %d %v", rq[0], rq[1], code, out)
			}
		}
		if w := loansUpload(who, "/api/library/"+id+"/cover", libraryJPEG()); w.Code != http.StatusNotFound {
			t.Fatalf("cover upload by another account: %d", w.Code)
		}
		_, list := who.do("GET", "/api/library", nil)
		if n := len(list["items"].([]any)); n != 0 {
			t.Fatalf("another account lists %d items", n)
		}
		// Sharing all one's library does not reach another's items.
		who.do("PUT", "/api/library/share-all", map[string]any{"users": []string{"carl"}})
		if code, _ := carl.do("GET", "/api/library/"+id, nil); code != http.StatusNotFound {
			t.Fatal("share-all reached another account's item")
		}
	}

	// Shared with the group, read only: bob and alice are in it, not carl.
	if code, out := alice.do("PUT", "/api/library/"+id+"/share", map[string]any{"groups": []string{"nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d %v", code, out)
	}
	if code, out := alice.do("PUT", "/api/library/share-all", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK || out["changed"].(float64) != 1 {
		t.Fatalf("share all: %d %v", code, out)
	}
	code, g := bob.do("GET", "/api/library/"+id, nil)
	if code != http.StatusOK || g["canEdit"] != false || len(g["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob view: %d %v", code, g)
	}
	if code, _ := carl.do("GET", "/api/library/"+id, nil); code != http.StatusNotFound {
		t.Fatal("carl sees it")
	}
	if code, _ := bob.do("PUT", "/api/library/"+id, map[string]any{"title": "x"}); code != http.StatusForbidden {
		t.Fatalf("read-only save: %d", code)
	}
	if w := loansUpload(bob, "/api/library/"+id+"/cover", libraryJPEG()); w.Code != http.StatusForbidden {
		t.Fatalf("read-only cover: %d", w.Code)
	}
	// A new item shared like the others from the start.
	code, it2 := alice.do("POST", "/api/library", map[string]any{"title": "Astérix", "share": map[string]any{"groups": []string{"famille"}}})
	if code != http.StatusOK || it2["shared"] != true {
		t.Fatalf("created shared: %d %v", code, it2)
	}
	if code, _ := alice.do("POST", "/api/library", map[string]any{"title": "x", "share": map[string]any{"users": []string{"ghost"}}}); code != http.StatusBadRequest {
		t.Fatalf("shared with a ghost: %d", code)
	}
	// With editing: bob changes it; a stale form is refused; he cannot delete it.
	alice.do("PUT", "/api/library/"+id+"/share", map[string]any{"users": []string{"bob"}, "edit": true})
	_, cur := alice.do("GET", "/api/library/"+id, nil)
	rev := cur["rev"].(float64)
	if code, out := bob.do("PUT", "/api/library/"+id, map[string]any{"rev": rev, "title": "Le Petit Prince", "shelf": "Chambre"}); code != http.StatusOK || out["updatedBy"] != "bob" {
		t.Fatalf("bob saves: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/library/"+id, map[string]any{"rev": rev, "title": "x"}); code != http.StatusConflict {
		t.Fatalf("stale: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/library/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	_, list := alice.do("GET", "/api/library?q=CHAMBRE", nil)
	if len(list["items"].([]any)) != 1 || list["shelves"].([]any)[0] != "Chambre" {
		t.Fatalf("search: %v", list)
	}
	if code, _ := alice.do("DELETE", "/api/library/"+id, nil); code != http.StatusOK {
		t.Fatalf("delete: %d", code)
	}
}

func TestLibraryLend(t *testing.T) {
	s, c := libraryServer(t)
	alice, bob, carl := c["alice"], c["bob"], c["carl"]
	_, it := alice.do("POST", "/api/library", map[string]any{"kind": "boardgame", "title": "Les Aventuriers du Rail"})
	id := it["id"].(string)
	loansUpload(alice, "/api/library/"+id+"/cover", libraryJPEG())
	alice.do("PUT", "/api/library/"+id+"/share", map[string]any{"groups": []string{"famille"}})

	due := time.Now().AddDate(0, 0, 14).Format(time.DateOnly)
	if code, out := alice.do("POST", "/api/library/"+id+"/lend", map[string]any{"person": ""}); code != http.StatusBadRequest {
		t.Fatalf("no person: %d %v", code, out)
	}
	if code, _ := bob.do("POST", "/api/library/"+id+"/lend", map[string]any{"person": "Paul"}); code != http.StatusForbidden {
		t.Fatalf("read-only lend: %d", code)
	}
	code, out := alice.do("POST", "/api/library/"+id+"/lend", map[string]any{"person": "Paul", "due": due, "remindDays": 1, "withSharing": true})
	if code != http.StatusOK {
		t.Fatalf("lend: %d %v", code, out)
	}
	ln := out["loan"].(map[string]any)
	if ln["visible"] != true || ln["person"] != "Paul" || ln["daysLeft"].(float64) != 14 || ln["canReturn"] != true {
		t.Fatalf("loan view: %v", ln)
	}
	// It is a loan of the Loans app, with the cover as its photo.
	_, l := alice.do("GET", "/api/loans/"+ln["id"].(string), nil)
	if l["what"] != "Les Aventuriers du Rail" || l["kind"] != "game" || l["photo"] == "" || l["dir"] != "lent" {
		t.Fatalf("the loan: %v", l)
	}
	// Bob sees the item and, the loan being shared with the item's people,
	// who has it; he cannot mark it back (read only). Carl sees nothing.
	_, g := bob.do("GET", "/api/library/"+id, nil)
	if bl := g["loan"].(map[string]any); bl["visible"] != true || bl["person"] != "Paul" || bl["canReturn"] != false {
		t.Fatalf("bob's view of the loan: %v", bl)
	}
	if code, _ := bob.do("POST", "/api/library/"+id+"/back", map[string]any{}); code != http.StatusForbidden {
		t.Fatalf("bob marks it back: %d", code)
	}
	if code, _ := carl.do("GET", "/api/library/"+id, nil); code != http.StatusNotFound {
		t.Fatal("carl sees it")
	}
	if code, _ := alice.do("POST", "/api/library/"+id+"/lend", map[string]any{"person": "Zoé"}); code != http.StatusConflict {
		t.Fatalf("lent twice: %d", code)
	}
	// Without sharing the loan: bob only knows it is out.
	_, it2 := alice.do("POST", "/api/library", map[string]any{"title": "Dixit", "kind": "boardgame", "share": map[string]any{"groups": []string{"famille"}}})
	alice.do("POST", "/api/library/"+it2["id"].(string)+"/lend", map[string]any{"person": "Secret"})
	_, g = bob.do("GET", "/api/library/"+it2["id"].(string), nil)
	if bl := g["loan"].(map[string]any); bl["visible"] != false || bl["person"] != nil {
		t.Fatalf("private loan shown: %v", bl)
	}
	// Back home: the loan moves to the history.
	code, out = alice.do("POST", "/api/library/"+id+"/back", map[string]any{"note": "Il manque un wagon"})
	if code != http.StatusOK || out["loan"] != nil {
		t.Fatalf("back: %d %v", code, out)
	}
	_, l = alice.do("GET", "/api/loans/"+ln["id"].(string), nil)
	if l["returned"] == "" || l["returnNote"] != "Il manque un wagon" {
		t.Fatalf("returned loan: %v", l)
	}
	if code, _ := alice.do("POST", "/api/library/"+id+"/back", map[string]any{}); code != http.StatusConflict {
		t.Fatalf("back twice: %d", code)
	}
	// Returned from the Loans app: the item is home too.
	_, it3 := alice.do("GET", "/api/library/"+it2["id"].(string), nil)
	alice.do("POST", "/api/loans/"+it3["loan"].(map[string]any)["id"].(string)+"/return", map[string]any{})
	if _, it3 = alice.do("GET", "/api/library/"+it2["id"].(string), nil); it3["loan"] != nil {
		t.Fatalf("still out: %v", it3["loan"])
	}
	// The Loans app off: no lending, no loan shown.
	alice.do("POST", "/api/library/"+id+"/lend", map[string]any{"person": "Paul"})
	c["admin"].do("PUT", "/api/loans/settings", map[string]any{"off": true})
	if code, _ := alice.do("POST", "/api/library/"+it2["id"].(string)+"/lend", map[string]any{"person": "Paul"}); code != http.StatusForbidden {
		t.Fatalf("lend with loans off: %d", code)
	}
	_, list := alice.do("GET", "/api/library", nil)
	if list["loans"] != false {
		t.Fatal("loans on")
	}
	for _, x := range list["items"].([]any) {
		if x.(map[string]any)["loan"] != nil {
			t.Fatal("loan shown while the Loans app is off")
		}
	}
	// A deleted account: its items go, its loans are forgotten on the others.
	s.libraryUserGone("alice")
	db, _ := s.libraryDB()
	if db.Count() != 0 {
		t.Fatalf("left %d", db.Count())
	}
}

func TestLibraryLookup(t *testing.T) {
	_, c := libraryServer(t)
	var calls atomic.Int32
	var ua atomic.Value
	cover := libraryJPEG()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		ua.Store(r.UserAgent())
		switch {
		case r.URL.Path == "/api/books" && r.URL.Query().Get("bibkeys") == "ISBN:9782070408504":
			fmt.Fprint(w, `{"ISBN:9782070408504": {"title": "<img src=x onerror=alert(1)>L'Étranger", "authors": [{"name": "Albert Camus"}],
			  "publishers": [{"name": "Folio"}], "publish_date": "1972", "cover": {"large": "https://covers.openlibrary.org/b/id/777-L.jpg"}}}`)
		case r.URL.Path == "/api/books":
			fmt.Fprint(w, `{}`)
		case r.URL.Path == "/b/id/777-L.jpg":
			w.Write(cover)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defer library.UseClientForTests(srv.Client(), srv.URL)()
	libraryLookup = library.NewLookup()
	alice := c["alice"]

	code, f := alice.do("GET", "/api/library/lookup?code=978-2-07-040850-4", nil)
	if code != http.StatusOK || f["found"] != true || f["title"] != "<img src=x onerror=alert(1)>L'Étranger" || f["year"].(float64) != 1972 || f["coverId"].(float64) != 777 {
		t.Fatalf("lookup: %d %v", code, f)
	}
	if !strings.HasPrefix(ua.Load().(string), "StrataOS-HomeLibrary/") {
		t.Fatal("user agent", ua.Load())
	}
	if code, _ := alice.do("GET", "/api/library/lookup?code=12345", nil); code != http.StatusBadRequest {
		t.Fatalf("bad code: %d", code)
	}
	w := alice.req("GET", "/api/library/lookup/cover/777", nil)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("cover preview: %d", w.Code)
	}
	if w := alice.req("GET", "/api/library/lookup/cover/12", nil); w.Code != http.StatusNotFound {
		t.Fatalf("missing cover: %d", w.Code)
	}
	n := calls.Load()
	code, it := alice.do("POST", "/api/library", map[string]any{"title": f["title"], "code": f["code"], "coverId": 777})
	if code != http.StatusOK || it["cover"] == "" || it["coverError"] != nil {
		t.Fatalf("created with its cover: %d %v", code, it)
	}
	if calls.Load() != n {
		t.Fatal("cover fetched twice")
	}
	// Turned off by the administrator: nothing leaves the NAS.
	c["admin"].do("PUT", "/api/library/settings", map[string]any{"lookup": false})
	n = calls.Load()
	code, f = alice.do("GET", "/api/library/lookup?code=9780306406157", nil)
	if code != http.StatusOK || f["found"] != false || calls.Load() != n {
		t.Fatalf("lookup off: %d %v %d", code, f, calls.Load()-n)
	}
	if w := alice.req("GET", "/api/library/lookup/cover/777", nil); w.Code != http.StatusNotFound {
		t.Fatalf("cover preview while off: %d", w.Code)
	}
	_, list := alice.do("GET", "/api/library", nil)
	if list["lookup"] != false {
		t.Fatal("lookup still on")
	}
	// Other settings saved without "lookup" keep it.
	c["admin"].do("PUT", "/api/library/settings", map[string]any{"quotaMb": 100})
	if _, set := c["admin"].do("GET", "/api/library/settings", nil); set["lookup"] != false || set["quotaMb"].(float64) != 100 {
		t.Fatalf("settings: %v", set)
	}
}

func TestLibrarySettingsScanBackup(t *testing.T) {
	s, c := libraryServer(t)
	if code, _ := c["alice"].do("GET", "/api/library/settings", nil); code != http.StatusForbidden {
		t.Fatalf("user reads the settings: %d", code)
	}
	if code, _ := c["admin"].do("PUT", "/api/library/settings", map[string]any{"fileMb": 500}); code != http.StatusBadRequest {
		t.Fatalf("bad value: %d", code)
	}
	code, set := c["admin"].do("PUT", "/api/library/settings", map[string]any{"off": true})
	if code != http.StatusOK || set["off"] != true || set["quotaMb"].(float64) != libraryDefaultQuotaMB || set["lookup"] != true {
		t.Fatalf("settings: %d %v", code, set)
	}
	if code, _ := c["alice"].do("GET", "/api/library", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	if got := s.uiInfo(false).AppsOff; len(got) != 1 || got[0] != "library" {
		t.Fatalf("appsOff %v", got)
	}
	c["admin"].do("PUT", "/api/library/settings", map[string]any{"off": false, "fileMb": 1})

	// Scan: a photo without a barcode, an SVG, a file too large.
	blank := image.NewGray(image.Rect(0, 0, 200, 100))
	for i := range blank.Pix {
		blank.Pix[i] = 255
	}
	blank.SetGray(10, 10, color.Gray{})
	var b bytes.Buffer
	_ = png.Encode(&b, blank)
	if w := loansUpload(c["alice"], "/api/library/scan", b.Bytes()); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no barcode") {
		t.Fatalf("blank scan: %d %s", w.Code, w.Body)
	}
	if w := loansUpload(c["alice"], "/api/library/scan", []byte("<svg/>")); w.Code != http.StatusBadRequest {
		t.Fatalf("svg scan: %d", w.Code)
	}
	if w := loansUpload(c["alice"], "/api/library/scan", bytes.Repeat([]byte{1}, 2<<20)); w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("large scan: %d", w.Code)
	}

	// Configuration backup: an import adds what is missing.
	c["alice"].do("POST", "/api/library", map[string]any{"title": "Tintin au Tibet", "series": "Tintin", "volume": "20", "kind": "comic"})
	c["carl"].do("POST", "/api/library", map[string]any{"title": "Catan", "kind": "boardgame"})
	list := s.libraryBackup()
	if len(list) != 2 {
		t.Fatalf("backup: %d", len(list))
	}
	s2, _ := libraryServer(t)
	list = append(list, library.Item{ID: "0123456789abcdef", Owner: "ghost", Title: "x"})
	sec := s2.libraryPlan(list, nil)
	var create, skip int
	for _, it := range sec.Items {
		switch it.Action {
		case confbackup.Create:
			create++
		case confbackup.Skip:
			skip++
		}
	}
	if create != 2 || skip != 1 {
		t.Fatalf("plan: %+v", sec.Items)
	}
	db, _ := s2.libraryDB()
	for _, it := range list[:2] {
		if err := db.Import(it); err != nil {
			t.Fatal(err)
		}
	}
	if db.Count() != 2 {
		t.Fatalf("imported %d", db.Count())
	}
}
