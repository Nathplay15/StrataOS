package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var (
	alice = Who{User: "alice", Groups: []string{"family"}}
	bob   = Who{User: "bob"}
	carol = Who{User: "carol", Groups: []string{"family"}}
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "library"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateValidate(t *testing.T) {
	s := open(t)
	it, err := s.Create(alice, Input{Kind: "comic", Title: "  Astérix\tle Gaulois ", Creators: "Goscinny, Uderzo", Year: 1961, Series: "Astérix", Volume: "1", Code: "978-2-01-210001-5", Shelf: "Salon"})
	if err != nil {
		t.Fatal(err)
	}
	if it.Title != "Astérix le Gaulois" || it.Code != "9782012100015" || it.Kind != "comic" || it.Rev != 1 || it.Owner != "alice" {
		t.Fatalf("%+v", it)
	}
	if fi, err := os.Stat(s.Dir()); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v %v", fi.Mode(), err)
	}
	bad := []Input{
		{Title: ""},
		{Title: strings.Repeat("x", MaxTitle+1)},
		{Title: "x", Year: 999},
		{Title: "x", Year: time.Now().Year() + 2},
		{Title: "x", Code: "9782012100014"}, // wrong check digit
		{Title: "x", Code: "abc"},
		{Title: "x", Shelf: strings.Repeat("é", MaxShelf+1)},
		{Title: "x", Notes: strings.Repeat("n", MaxNotes+1)},
	}
	for _, in := range bad {
		var ve *ValidationError
		if _, err := s.Create(alice, in); !errors.As(err, &ve) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	it, _ = s.Create(alice, Input{Kind: "spaceship", Title: "x"})
	if it.Kind != "other" {
		t.Fatal(it.Kind)
	}
	// Reloaded from disk.
	s2, err := Open(s.Dir())
	if err != nil || s2.Count() != 2 {
		t.Fatal(s2.Count(), err)
	}
}

func TestAccessAndSharing(t *testing.T) {
	s := open(t)
	it, _ := s.Create(alice, Input{Title: "Le Petit Prince", Kind: "book"})
	if _, err := s.Get(bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if _, err := s.Update(bob, it.ID, 0, Input{Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if err := s.Delete(bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	if len(s.List(bob)) != 0 {
		t.Fatal("bob sees it")
	}
	if _, err := s.SetShare(alice, it.ID, Share{Groups: []string{"family"}, Users: []string{"alice", "bob", "bob"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(carol, it.ID)
	if err != nil || got.Share.Users[0] != "bob" || len(got.Share.Users) != 1 {
		t.Fatal(got.Share, err)
	}
	if _, err := s.Update(bob, it.ID, 0, Input{Title: "x"}); !errors.Is(err, ErrReadOnly) {
		t.Fatal(err)
	}
	if _, err := s.SetShare(bob, it.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	s.SetShare(alice, it.ID, Share{Users: []string{"bob"}, Edit: true})
	if _, err := s.Get(carol, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("carol still sees it")
	}
	up, err := s.Update(bob, it.ID, 3, Input{Title: "Le Petit Prince", Shelf: "Chambre"})
	if err != nil || up.UpdatedBy != "bob" || up.Rev != 4 {
		t.Fatal(up, err)
	}
	if _, err := s.Update(alice, it.ID, 3, Input{Title: "y"}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := s.Delete(bob, it.ID); !errors.Is(err, ErrOwner) {
		t.Fatal(err)
	}
	if _, err := s.SetShare(alice, it.ID, Share{Edit: true}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Get(alice, it.ID)
	if got.Share.Edit || got.Shared() {
		t.Fatal("private item keeps edit", got.Share)
	}
	// Share many: only the caller's own items.
	other, _ := s.Create(bob, Input{Title: "Bob's"})
	n, err := s.ShareMany(alice, []string{it.ID, other.ID, "0000000000000000"}, Share{Groups: []string{"family"}})
	if err != nil || n != 1 {
		t.Fatal(n, err)
	}
	if err := s.Delete(alice, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), it.ID)); !os.IsNotExist(err) {
		t.Fatal("folder left")
	}
}

func TestSortAndSearch(t *testing.T) {
	s := open(t)
	for _, in := range []Input{
		{Title: "Zazie dans le métro"},
		{Title: "Le Grand Meaulnes"},
		{Title: "Astérix aux Jeux olympiques", Series: "Astérix", Volume: "12"},
		{Title: "Astérix le Gaulois", Series: "Astérix", Volume: "1"},
		{Title: "Astérix et Cléopâtre", Series: "Astérix", Volume: "2"},
		{Title: "The Hobbit", Creators: "J. R. R. Tolkien", Shelf: "Bureau"},
	} {
		if _, err := s.Create(alice, in); err != nil {
			t.Fatal(err)
		}
	}
	var titles []string
	for _, it := range s.List(alice) {
		titles = append(titles, it.Title)
	}
	want := "Astérix le Gaulois|Astérix et Cléopâtre|Astérix aux Jeux olympiques|Le Grand Meaulnes|The Hobbit|Zazie dans le métro"
	if got := strings.Join(titles, "|"); got != want {
		t.Fatalf("\n%s\n%s", got, want)
	}
	it := s.List(alice)[4]
	if !it.Matches("tolkien BUREAU") || !it.Matches("hobbit") || it.Matches("asterix") {
		t.Fatal("matches")
	}
	if !s.List(alice)[1].Matches("cleopatre") {
		t.Fatal("accents")
	}
}

func TestShelvesForgetImport(t *testing.T) {
	s := open(t)
	a1, _ := s.Create(alice, Input{Title: "a", Shelf: "Salon"})
	s.Create(alice, Input{Title: "b", Shelf: "salon"})
	s.Create(alice, Input{Title: "c", Shelf: "Grenier"})
	b1, _ := s.Create(bob, Input{Title: "d", Shelf: "Cave"})
	if got := strings.Join(s.Shelves(alice), ","); got != "Salon,Grenier" && got != "salon,Grenier" {
		t.Fatal(got)
	}
	s.SetShare(bob, b1.ID, Share{Users: []string{"alice"}})
	s.SetLoan(alice, a1.ID, "0123456789abcdef", "alice")
	if _, err := s.SetLoan(alice, a1.ID, "../x", "alice"); err == nil {
		t.Fatal("bad loan id accepted")
	}
	all := s.All()
	if len(all) != 4 {
		t.Fatal(len(all))
	}
	s.ForgetUser("alice")
	if s.Count() != 1 {
		t.Fatal(s.Count())
	}
	got, _ := s.Get(bob, b1.ID)
	if got.Shared() {
		t.Fatal("alice kept in sharing")
	}
	// Import into a new store: added once, an existing ID left alone.
	s2 := open(t)
	for _, it := range all {
		if err := s2.Import(it); err != nil {
			t.Fatal(err)
		}
	}
	if err := s2.Import(all[0]); err != nil || s2.Count() != 4 {
		t.Fatal(s2.Count(), err)
	}
	imp, _ := s2.Get(alice, a1.ID)
	if imp.LoanID != "0123456789abcdef" || imp.Shelf != "Salon" {
		t.Fatalf("%+v", imp)
	}
	if err := s2.Import(Item{ID: "../../etc", Owner: "x", Title: "x"}); err == nil {
		t.Fatal("bad id imported")
	}
}

func TestCoverQuota(t *testing.T) {
	s := open(t)
	it, _ := s.Create(alice, Input{Title: "x"})
	quota := func(limit int64) func(int64) error {
		return func(add int64) error {
			if s.Usage("alice")+add > limit {
				return ErrQuota
			}
			return nil
		}
	}
	if _, err := s.SetCover(alice, it.ID, make([]byte, 100), make([]byte, 10), quota(50)); !errors.Is(err, ErrQuota) {
		t.Fatal(err)
	}
	got, err := s.SetCover(alice, it.ID, make([]byte, 100), make([]byte, 10), quota(1000))
	if err != nil || got.Cover.IsZero() || s.Usage("alice") != 110 {
		t.Fatal(err, s.Usage("alice"))
	}
	if _, _, err := s.Cover(bob, it.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	b, _, err := s.Cover(alice, it.ID, true)
	if err != nil || len(b) != 10 {
		t.Fatal(err)
	}
	s.RemoveCover(alice, it.ID)
	if s.Usage("alice") != 0 {
		t.Fatal("cover left")
	}
}

func TestNormalizeCode(t *testing.T) {
	for in, want := range map[string]string{
		"978-2-07-061275-8": "9782070612758",
		"2-07-061275-9":     "9782070612758", // ISBN-10
		"0-306-40615-2":     "9780306406157",
		"080442957X":        "9780804429573",
		"036000291452":      "0036000291452", // UPC-A
		"96385074":          "96385074",      // EAN-8
		"3 760052 140003":   "",              // wrong check digit
		"978207061275":      "",
		"97820706127589":    "",
		"X802070612":        "",
		"<script>":          "",
	} {
		got, ok := NormalizeCode(in)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", in, got, ok, want)
		}
	}
	if ISBN10("9782070612758") != "2070612759" || ISBN10("9790000000001") != "" || ISBN10("9780804429573") != "080442957X" {
		t.Fatal("isbn10")
	}
	if !IsISBN("9782070612758") || IsISBN("0036000291452") {
		t.Fatal("isbn")
	}
}

/* ---------- Barcodes ---------- */

// eanModules draws the modules (true: bar) of an EAN-13 or EAN-8.
func eanModules(code string) []bool {
	var m []bool
	put := func(s string) {
		for _, c := range s {
			m = append(m, c == '1')
		}
	}
	l := func(d int, g bool) string {
		w := lWidths[d]
		if g {
			w = [4]float64{w[3], w[2], w[1], w[0]}
		}
		var b strings.Builder
		bar := false
		for _, n := range w {
			b.WriteString(strings.Repeat(map[bool]string{true: "1", false: "0"}[bar], int(n)))
			bar = !bar
		}
		return b.String()
	}
	r := func(d int) string {
		s := l(d, false)
		return strings.Map(func(c rune) rune { return map[rune]rune{'0': '1', '1': '0'}[c] }, s)
	}
	put("101")
	if len(code) == 8 {
		for i := range 4 {
			put(l(int(code[i]-'0'), false))
		}
		put("01010")
		for i := 4; i < 8; i++ {
			put(r(int(code[i] - '0')))
		}
		put("101")
		return m
	}
	var parity int
	for p, d := range firstDigit {
		if d == int(code[0]-'0') {
			parity = p
		}
	}
	for i := range 6 {
		put(l(int(code[1+i]-'0'), parity&(1<<(5-i)) != 0))
	}
	put("01010")
	for i := 7; i < 13; i++ {
		put(r(int(code[i] - '0')))
	}
	put("101")
	return m
}

// drawBarcode renders a barcode on a noisy photo-like picture.
func drawBarcode(code string, module float64, vertical, flip bool, light func(x int) float64) image.Image {
	mods := eanModules(code)
	bw := int(float64(len(mods)+20) * module)
	W, H := bw+200, 400
	img := image.NewGray(image.Rect(0, 0, W, H))
	rng := rand.New(rand.NewSource(1))
	for y := range H {
		for x := range W {
			v := 230.0
			if y >= 120 && y < 300 && x >= 100 && x < 100+bw {
				// Supersampled module coverage (non-integer module widths).
				var cover float64
				for k := range 4 {
					p := (float64(x-100)+float64(k)/4)/module - 10
					if i := int(p); p >= 0 && i < len(mods) && mods[i] {
						cover += 0.25
					}
				}
				v = 230 - cover*200
			}
			v = v*light(x) + rng.Float64()*20 - 10
			img.SetGray(x, y, color.Gray{uint8(max(0, min(255, v)))})
		}
	}
	var out image.Image = img
	if vertical {
		r := image.NewGray(image.Rect(0, 0, H, W))
		for y := range H {
			for x := range W {
				r.SetGray(y, x, img.GrayAt(x, y))
			}
		}
		out = r
	}
	if flip {
		b := out.Bounds()
		f := image.NewGray(b)
		for y := range b.Dy() {
			for x := range b.Dx() {
				f.Set(b.Dx()-1-x, b.Dy()-1-y, out.At(x, y))
			}
		}
		out = f
	}
	return out
}

func TestReadBarcode(t *testing.T) {
	even := func(int) float64 { return 1 }
	shade := func(x int) float64 { return 0.55 + 0.45*float64(x%900)/900 }
	cases := []struct {
		code           string
		module         float64
		vertical, flip bool
		light          func(int) float64
	}{
		{"9782070612758", 3, false, false, even},
		{"9782012100015", 2.4, false, true, even},
		{"0036000291452", 3.7, true, false, shade},
		{"4006381333931", 2.2, true, true, shade},
		{"96385074", 3, false, false, even},
	}
	for _, c := range cases {
		img := drawBarcode(c.code, c.module, c.vertical, c.flip, c.light)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 70}); err != nil {
			t.Fatal(err)
		}
		got, err := ReadBarcode(buf.Bytes())
		if err != nil || got != c.code {
			t.Errorf("%s (module %.1f vertical %v flip %v): %q %v", c.code, c.module, c.vertical, c.flip, got, err)
		}
	}
	// Nothing to read.
	blank := image.NewGray(image.Rect(0, 0, 300, 200))
	var buf bytes.Buffer
	png.Encode(&buf, blank)
	if _, err := ReadBarcode(buf.Bytes()); !errors.Is(err, ErrNoBarcode) {
		t.Fatal(err)
	}
	if _, err := ReadBarcode([]byte("<svg/>")); err == nil {
		t.Fatal("svg read")
	}
	// Random noise does not make up a code.
	rng := rand.New(rand.NewSource(7))
	noise := image.NewGray(image.Rect(0, 0, 800, 600))
	for i := range noise.Pix {
		noise.Pix[i] = uint8(rng.Intn(2) * 255)
	}
	if c := DecodeImage(noise); c != "" {
		t.Fatal("noise read as", c)
	}
}

/* ---------- Open Library ---------- */

const olAnswer = `{"ISBN:9782070612758": {"title": "Le Petit Prince", "subtitle": "avec des aquarelles de l'auteur",
 "authors": [{"name": "Antoine de Saint-Exupéry"}], "publishers": [{"name": "Gallimard"}], "publish_date": "avril 2007",
 "subjects": [{"name": "Fiction"}], "cover": {"medium": "https://covers.openlibrary.org/b/id/123456-M.jpg", "large": "https://covers.openlibrary.org/b/id/123456-L.jpg"}},
 "ISBN:9782012100015x": {}}`

func testLookup(t *testing.T, h http.HandlerFunc) *Lookup {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	oldC, oldU, oldCov := lookupClient, OpenLibraryURL, CoversURL
	lookupClient, OpenLibraryURL, CoversURL = srv.Client(), srv.URL, srv.URL
	t.Cleanup(func() { lookupClient, OpenLibraryURL, CoversURL = oldC, oldU, oldCov })
	l := NewLookup()
	l.interval = time.Millisecond
	return l
}

func TestLookup(t *testing.T) {
	var calls atomic.Int32
	var ua atomic.Value
	l := testLookup(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		ua.Store(r.UserAgent())
		switch {
		case r.URL.Path == "/api/books" && r.URL.Query().Get("bibkeys") == "ISBN:9782070612758":
			fmt.Fprint(w, olAnswer)
		case r.URL.Path == "/api/books":
			fmt.Fprint(w, `{}`)
		case r.URL.Path == "/b/id/123456-L.jpg":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write([]byte("jpegbytes"))
		default:
			http.NotFound(w, r)
		}
	})
	ctx := context.Background()
	f, err := l.Find(ctx, "alice", "9782070612758")
	if err != nil || !f.Found || f.Title != "Le Petit Prince : avec des aquarelles de l'auteur" || f.Creators != "Antoine de Saint-Exupéry" ||
		f.Publisher != "Gallimard" || f.Year != 2007 || f.CoverID != 123456 || f.Kind != "book" {
		t.Fatalf("%+v %v", f, err)
	}
	if ua.Load().(string) != UserAgent {
		t.Fatal("user agent", ua.Load())
	}
	// Cached: no second request.
	n := calls.Load()
	l.Find(ctx, "alice", "9782070612758")
	if calls.Load() != n {
		t.Fatal("not cached")
	}
	// Not found: the ISBN-13 then the ISBN-10 asked, then cached too.
	f, err = l.Find(ctx, "alice", "9780306406157")
	if err != nil || f.Found || calls.Load() != n+2 {
		t.Fatal(f, err, calls.Load()-n)
	}
	// A film's barcode is not looked up.
	if f, err := l.Find(ctx, "alice", "3760052140003"); err != nil || f.Found || calls.Load() != n+2 {
		t.Fatal(f, err)
	}
	b, err := l.Cover(ctx, "alice", 123456)
	if err != nil || string(b) != "jpegbytes" {
		t.Fatal(string(b), err)
	}
	if b, err := l.Cover(ctx, "alice", 99); err != nil || b != nil {
		t.Fatal("missing cover", b, err)
	}
	enc := 0
	encode := func(raw []byte) ([]byte, []byte, error) { enc++; return []byte("big"), []byte("small"), nil }
	c1, t1, ok, err := l.CoverImages(ctx, "alice", 123456, encode)
	c2, _, _, _ := l.CoverImages(ctx, "alice", 123456, encode)
	if err != nil || !ok || string(c1) != "big" || string(t1) != "small" || string(c2) != "big" || enc != 1 {
		t.Fatal("cover images", ok, err, enc)
	}
}

func TestLookupLimits(t *testing.T) {
	slow := false
	l := testLookup(t, func(w http.ResponseWriter, r *http.Request) {
		if slow {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if r.URL.Query().Get("big") != "" {
			w.Write(bytes.Repeat([]byte("x"), maxAnswer+10))
			return
		}
		fmt.Fprint(w, `{}`)
	})
	ctx := context.Background()
	// Per account per hour.
	for i := range PerUserHour {
		code := fmt.Sprintf("978%09d", i)
		code += string(rune('0' + eanCheck(code)))
		if _, err := l.Find(ctx, "bob", code); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := l.Find(ctx, "bob", "9782070612758"); !errors.Is(err, ErrLookupBusy) {
		t.Fatal("no limit", err)
	}
	if _, err := l.Find(ctx, "carol", "9782070612758"); err != nil {
		t.Fatal("another account limited", err)
	}
	// An answer too big is refused.
	if _, _, err := l.get(ctx, OpenLibraryURL+"/api/books?big=1", maxAnswer); !errors.Is(err, ErrLookupFailed) {
		t.Fatal(err)
	}
	// Asked to slow down: no request for a while.
	slow = true
	if _, err := l.Find(ctx, "dave", "9780804429573"); !errors.Is(err, ErrLookupBusy) {
		t.Fatal(err)
	}
	slow = false
	if _, err := l.Find(ctx, "dave", "9782012100015"); !errors.Is(err, ErrLookupBusy) {
		t.Fatal("no backoff", err)
	}
	// Hours later the limits are gone.
	l.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	if _, err := l.Find(ctx, "bob", "9782012100015"); err != nil {
		t.Fatal(err)
	}
}

func TestParseBookUntrusted(t *testing.T) {
	ans := `{"ISBN:1": {"title": "<b>X</b>\u0000\nY", "authors": [{"name":"a"},{"name":"b"},{"name":"c"},{"name":"d"},{"name":"e"},{"name":"f"},{"name":"g"}],
	"publish_date": "3021", "subjects": [{"name": "Bandes dessinées"}], "cover": {"large": "https://evil.example/b/id/5-L.jpg?x"}}}`
	f, ok := parseBook([]byte(ans), "ISBN:1")
	if !ok || f.Title != "<b>X</b> Y" || f.Creators != "a, b, c, d, e, f" || f.Year != 0 || f.Kind != "comic" || f.CoverID != 0 {
		t.Fatalf("%+v", f)
	}
	if _, ok := parseBook([]byte(`[1,2]`), "ISBN:1"); ok {
		t.Fatal("array parsed")
	}
	if _, ok := parseBook([]byte(`{"ISBN:1": {"title": "  "}}`), "ISBN:1"); ok {
		t.Fatal("empty title")
	}
}

func TestLoanKind(t *testing.T) {
	for k, want := range map[string]string{"book": "book", "comic": "book", "boardgame": "game", "film": "video", "videogame": "video", "music": "video", "other": "other"} {
		if LoanKind(k) != want {
			t.Error(k)
		}
	}
}
