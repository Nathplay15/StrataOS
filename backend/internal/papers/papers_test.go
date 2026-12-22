package papers

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	pdflib "github.com/ledongthuc/pdf"
)

func TestClassify(t *testing.T) {
	cases := []struct{ name, text, want string }{
		{"scan.pdf", "FACTURE n° 2026-114\nÉlectricité — Montant TTC : 84,20 €\nÀ payer avant le 15/01/2027", "bills"},
		{"", "RÉPUBLIQUE FRANÇAISE\nPASSEPORT / PASSPORT\nNationalité : Française\nDate d'expiration 12 MAR 2031", "id"},
		{"", "Avis d'impôt 2026 sur les revenus 2025 — impots.gouv.fr — revenu fiscal de référence", "taxes"},
		{"attestation.pdf", "Attestation d'assurance habitation multirisque, MAIF, valable du 01/01/2027 au 31/12/2027", "insurance"},
		{"", "Ordonnance du Dr Martin — pharmacie — carte vitale", "health"},
		{"", "Relevé de compte — IBAN FR76 3000 — solde créditeur", "bank"},
		{"", "Bulletin de paie décembre — salaire brut — net à payer", "work"},
		{"", "Certificat d'immatriculation (carte grise) du véhicule", "car"},
		{"", "Contrat de bail — loyer mensuel — locataire et propriétaire", "house"},
		{"", "Certificat de scolarité — école élémentaire", "school"},
		{"IMG_2041.jpg", "hello world", "other"},
		// A word inside another is not that word: "tribunal" holds no "rib".
		{"", "tribunal", "other"},
	}
	for _, c := range cases {
		if got := Classify(c.name, c.text, nil); got != c.want {
			t.Errorf("Classify(%q, %q) = %s, want %s", c.name, c.text, got, c.want)
		}
	}
	// The account's own words win.
	if got := Classify("", "Club de judo — cotisation annuelle", map[string][]string{"school": {"Judo"}}); got != "school" {
		t.Errorf("own words: %s", got)
	}
}

func TestExtractDates(t *testing.T) {
	text := "Facture du 02/12/2026\nÀ payer avant le 15/01/2027\nDate d'expiration : 2031-03-12\nNé le 1er avril 1980\nValid until March 3, 2030"
	got := ExtractDates(text)
	want := []Found{{"issued", "2026-12-02"}, {"due", "2027-01-15"}, {"expiry", "2031-03-12"}, {"", "1980-04-01"}, {"expiry", "2030-03-03"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
	// Impossible dates are not dates.
	if got := ExtractDates("31/02/2027 99/99/2027"); len(got) != 0 {
		t.Errorf("impossible dates: %v", got)
	}
	// A period: the second date ends it.
	got = ExtractDates("Attestation valable du 01/01/2027 au 31/12/2027")
	if len(got) != 2 || got[1] != (Found{"expiry", "2027-12-31"}) {
		t.Errorf("period: %v", got)
	}
	// Passport style: "12 MAR/MAR 2031".
	got = ExtractDates("Date of expiry / Date d'expiration\n12 MAR/MAR 2031")
	if len(got) != 1 || got[0] != (Found{"expiry", "2031-03-12"}) {
		t.Errorf("passport: %v", got)
	}
}

func TestSuggest(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	// An identity paper without labels: the latest future date ends it.
	exp, due, iss := Suggest("id", []Found{{"", "1980-04-01"}, {"", "2021-03-12"}, {"", "2031-03-12"}}, now)
	if exp != "2031-03-12" || due != "" || iss != "" {
		t.Errorf("id: %s %s %s", exp, due, iss)
	}
	exp, due, iss = Suggest("bills", []Found{{"", "2026-12-02"}, {"due", "2027-01-15"}}, now)
	if exp != "" || due != "2027-01-15" || iss != "2026-12-02" {
		t.Errorf("bill: %s %s %s", exp, due, iss)
	}
	// A due date on a health paper is noise.
	if _, due, _ := Suggest("health", []Found{{"due", "2027-01-15"}}, now); due != "" {
		t.Errorf("health due: %s", due)
	}
}

func jpegPage(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := range w {
		img.Set(x, h/2, color.Black)
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestWritePDF(t *testing.T) {
	pages := [][]byte{jpegPage(t, 200, 280), jpegPage(t, 300, 200)}
	var b bytes.Buffer
	if err := WritePDF(&b, pages); err != nil {
		t.Fatal(err)
	}
	r, err := pdflib.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatalf("not a readable PDF: %v", err)
	}
	if r.NumPage() != 2 {
		t.Fatalf("pages: %d", r.NumPage())
	}
	if err := WritePDF(&b, [][]byte{[]byte("<html>")}); err == nil {
		t.Error("a page that is not a JPEG was accepted")
	}
	if err := WritePDF(&b, nil); err == nil {
		t.Error("no page accepted")
	}
	if !ThumbOK(jpegPage(t, 100, 100)) || ThumbOK([]byte("x")) || ThumbOK(jpegPage(t, 2000, 10)) {
		t.Error("ThumbOK")
	}
}

func addDoc(t *testing.T, s *Store, w Who, title string) Doc {
	t.Helper()
	f, err := s.TempFile()
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("%PDF-1.4 test")
	f.Close()
	d, err := s.Add(w, New{Title: title, Type: "application/pdf"}, f.Name(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestStoreAccess(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	alice := Who{User: "alice", Groups: []string{"famille"}}
	bob := Who{User: "bob", Groups: []string{"famille"}}
	carl := Who{User: "carl"}
	d := addDoc(t, s, alice, "Passeport")
	if d.OCR != OCRPending || d.Category != "id" {
		t.Fatalf("new paper: %+v", d)
	}
	// Private by default.
	for _, w := range []Who{bob, carl} {
		if _, err := s.Get(w, d.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s reads a private paper: %v", w.User, err)
		}
		if len(s.Search(w, "", "")) != 0 {
			t.Errorf("%s lists a private paper", w.User)
		}
		if _, err := s.Update(w, d.ID, Input{}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s changes a private paper: %v", w.User, err)
		}
		if err := s.Delete(w, d.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s deletes a private paper: %v", w.User, err)
		}
	}
	// Shared with a person: read only.
	d, err = s.SetShare(alice, d.ID, Share{Users: []string{"bob", "alice", "bob"}})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(alice, d.ID); !slices.Equal(got.Share.Users, []string{"bob"}) {
		t.Errorf("share cleaned: %v", got.Share)
	}
	if _, err := s.Get(bob, d.ID); err != nil {
		t.Errorf("bob: %v", err)
	}
	if s.SharedVia(&d, bob) != "paper" {
		t.Error("shared via paper")
	}
	title := "x"
	if _, err := s.Update(bob, d.ID, Input{Title: &title}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("reader changes: %v", err)
	}
	if _, err := s.SetShare(bob, d.ID, Share{Users: []string{"carl"}}); !errors.Is(err, ErrReadOnly) {
		t.Errorf("reader shares: %v", err)
	}
	if err := s.Delete(bob, d.ID); !errors.Is(err, ErrReadOnly) {
		t.Errorf("reader deletes: %v", err)
	}
	if _, err := s.Get(carl, d.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("carl: %v", err)
	}
	// Shared by category with a group.
	_, _ = s.SetShare(alice, d.ID, Share{})
	bill := addDoc(t, s, alice, "Facture EDF")
	if bill.Category != "bills" {
		t.Fatalf("bill category: %s", bill.Category)
	}
	if err := s.SetCategory(alice, "bills", Share{Groups: []string{"famille"}}, []string{"EDF", "edf", " "}); err != nil {
		t.Fatal(err)
	}
	if o := s.OwnerOf("alice"); !slices.Equal(o.Keywords["bills"], []string{"EDF"}) {
		t.Errorf("keywords: %v", o.Keywords)
	}
	if l := s.Search(bob, "", ""); len(l) != 1 || l[0].ID != bill.ID {
		t.Errorf("bob sees by category: %v", l)
	}
	if _, err := s.Get(bob, d.ID); err == nil {
		t.Error("bob reads a paper of another category")
	}
	if s.SharedVia(&bill, bob) != "category" {
		t.Error("shared via category")
	}
	// Moving the paper out of the category stops the sharing.
	cat := "other"
	if _, err := s.Update(alice, bill.ID, Input{Category: &cat}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, bill.ID); err == nil {
		t.Error("bob still reads a paper moved out of the category")
	}
	if err := s.SetCategory(alice, "nope", Share{}, nil); err == nil {
		t.Error("unknown category accepted")
	}
	// Reload from disk.
	s2, err := Open(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	if s2.Count() != 2 || s2.OwnerOf("alice").Shares["bills"].Groups[0] != "famille" {
		t.Errorf("reload: %d %v", s2.Count(), s2.OwnerOf("alice"))
	}
	// A deleted account takes its papers away and leaves the shares.
	_, _ = s.SetShare(alice, d.ID, Share{Users: []string{"bob"}})
	s.ForgetUser("bob")
	if got, _ := s.Get(alice, d.ID); len(got.Share.Users) != 0 {
		t.Errorf("bob still in the share: %v", got.Share)
	}
	s.ForgetUser("alice")
	if s.Count() != 0 {
		t.Errorf("alice's papers left: %d", s.Count())
	}
	if entries, _ := os.ReadDir(s.Dir()); slices.ContainsFunc(entries, func(e os.DirEntry) bool { return idRe.MatchString(e.Name()) }) {
		t.Error("folders left")
	}
}

func TestStoreTextAndSearch(t *testing.T) {
	s, _ := Open(t.TempDir())
	alice := Who{User: "alice"}
	d := addDoc(t, s, alice, "Scan du 22/12")
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	got, err := s.SetText(d.ID, "RÉPUBLIQUE FRANÇAISE — PASSEPORT\nDate de délivrance 12/03/2021\nDate d'expiration 12/03/2031", OCRDone, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.Category != "id" || got.Expiry != "2031-03-12" || got.Issued != "2021-03-12" || got.Words == 0 {
		t.Fatalf("after OCR: %+v", got)
	}
	hits := s.Search(alice, "republique passeport", "")
	if len(hits) != 1 || !strings.Contains(hits[0].Snippet, "RÉPUBLIQUE") {
		t.Fatalf("search: %+v", hits)
	}
	if len(s.Search(alice, "facture", "")) != 0 || len(s.Search(alice, "", "bills")) != 0 {
		t.Error("search matched too much")
	}
	// The owner's choices are kept when the text is read again.
	cat, exp := "other", "2030-01-01"
	if _, err := s.Update(alice, d.ID, Input{Category: &cat, Expiry: &exp}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.SetText(d.ID, "passeport 01/01/2040", OCRDone, now)
	if got.Category != "other" || got.Expiry != "2030-01-01" {
		t.Errorf("owner's choices overwritten: %+v", got)
	}
	bad := "2030-02-31"
	if _, err := s.Update(alice, d.ID, Input{Expiry: &bad}); err == nil {
		t.Error("impossible date accepted")
	}
	long := strings.Repeat("x", MaxTitle+1)
	if _, err := s.Update(alice, d.ID, Input{Title: &long}); err == nil {
		t.Error("long title accepted")
	}
	if p := s.Pending(); len(p) != 0 {
		t.Errorf("pending: %v", p)
	}
	if _, err := s.Requeue(alice, d.ID); err != nil || len(s.Pending()) != 1 {
		t.Errorf("requeue: %v", err)
	}
}

func TestQuota(t *testing.T) {
	s, _ := Open(t.TempDir())
	f, _ := s.TempFile()
	_, _ = f.WriteString("12345")
	f.Close()
	errQ := errors.New("full")
	if _, err := s.Add(Who{User: "a"}, New{Type: "application/pdf"}, f.Name(), nil, func(used, n int64) error {
		if used != 0 || n != 5 {
			t.Errorf("size %d", n)
		}
		return errQ
	}); !errors.Is(err, errQ) {
		t.Errorf("quota: %v", err)
	}
	if _, err := s.Add(Who{User: "a"}, New{Type: "text/html"}, f.Name(), nil, nil); err == nil {
		t.Error("HTML accepted")
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), ".tmp")); err != nil {
		t.Error(err)
	}
}

func TestReminders(t *testing.T) {
	d := &Doc{ID: "x", Title: "Passeport", Category: "id", Expiry: "2027-03-01"}
	at := func(s string) time.Time { tm, _ := time.Parse("2006-01-02", s); return tm }
	if r := d.ToSend(at("2026-11-01")); len(r) != 0 {
		t.Errorf("too early: %v", r)
	}
	r := d.ToSend(at("2026-12-01")) // 90 days before
	if len(r) != 1 || r[0].DaysLeft != 90 || r[0].Kind != "expiry" {
		t.Fatalf("90 days: %+v", r)
	}
	d.Reminded = r[0].Keys()
	if r := d.ToSend(at("2026-12-20")); len(r) != 0 {
		t.Errorf("sent twice: %v", r)
	}
	if r := d.ToSend(at("2027-02-22")); len(r) != 1 || r[0].DaysLeft != 7 {
		t.Errorf("a week before: %+v", r)
	}
	// Added three days before: one reminder for every step missed.
	late := &Doc{ID: "y", Category: "id", Expiry: "2027-03-01"}
	r = late.ToSend(at("2027-02-26"))
	if len(r) != 1 || len(r[0].Keys()) != 2 {
		t.Errorf("late: %+v", r)
	}
	late.Reminded = r[0].Keys()
	if len(late.ToSend(at("2027-02-27"))) != 0 {
		t.Error("late reminded again")
	}
	// Past dates and "never".
	if len(late.ToSend(at("2027-03-02"))) != 0 {
		t.Error("past date reminded")
	}
	never := &Doc{Category: "id", Expiry: "2027-03-01", RemindDays: -1}
	if len(never.ToSend(at("2027-02-28"))) != 0 || len(never.Upcoming(at("2027-02-28"), 120)) != 0 {
		t.Error("never reminded")
	}
	// Bills: a week and a day before.
	bill := &Doc{Category: "bills", Due: "2027-01-15"}
	if r := bill.ToSend(at("2027-01-08")); len(r) != 1 || r[0].Kind != "due" {
		t.Errorf("bill: %+v", r)
	}
	if u := bill.Upcoming(at("2027-01-01"), 120); len(u) != 1 {
		t.Errorf("upcoming bill: %v", u)
	}
	if u := d.Upcoming(at("2027-03-10"), 120); len(u) != 1 || u[0].DaysLeft != -9 {
		t.Errorf("expired passport still shown: %v", u)
	}
}
