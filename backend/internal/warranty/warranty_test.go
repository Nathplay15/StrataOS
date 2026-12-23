package warranty

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

var (
	alice = Who{User: "alice", Groups: []string{"family"}}
	bob   = Who{User: "bob", Groups: []string{"family"}}
	carol = Who{User: "carol"}
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCreateValidateAndReload(t *testing.T) {
	s := open(t)
	if _, err := s.Create(alice, Input{}); err == nil {
		t.Fatal("an item without a name was accepted")
	}
	for _, in := range []Input{
		{Name: ptr("x"), Purchased: ptr("2026-02-30")},
		{Name: ptr("x"), WarrantyEnd: ptr("tomorrow")},
		{Name: ptr("x"), Price: ptr(int64(-1))},
		{Name: ptr("x"), Currency: ptr("euro")},
		{Name: ptr("x"), RemindDays: ptr(1000)},
		{Name: ptr(strings.Repeat("a", MaxName+1))},
		{Name: ptr("x"), Purchased: ptr("2026-05-01"), WarrantyEnd: ptr("2025-05-01")},
	} {
		var ve *ValidationError
		if _, err := s.Create(alice, in); !errors.As(err, &ve) {
			t.Fatalf("%+v: got %v, want a validation error", in, err)
		}
	}
	it, err := s.Create(alice, Input{Name: ptr("  Fridge\x00 "), Brand: ptr("Bosch"), Room: ptr("Kitchen"), Purchased: ptr("2025-03-10"),
		Price: ptr(int64(89900)), Currency: ptr("eur"), WarrantyEnd: ptr("2027-03-10"), Serial: ptr("SN-1"), Notes: ptr("line 1\r\nline 2")})
	if err != nil {
		t.Fatal(err)
	}
	if it.Name != "Fridge" || it.Currency != "EUR" || it.Notes != "line 1\nline 2" || it.Rev != 1 {
		t.Fatalf("item not cleaned: %+v", it)
	}
	s2, err := Open(s.Dir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get(alice, it.ID)
	if err != nil || got.Serial != "SN-1" || got.Price != 89900 {
		t.Fatalf("reload: %+v %v", got, err)
	}
	fi, err := os.Stat(s.Dir())
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("data folder mode %v", fi.Mode())
	}
}

func TestSharingAndPermissions(t *testing.T) {
	s := open(t)
	it, _ := s.Create(alice, Input{Name: ptr("Bike")})
	if _, err := s.Get(bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private item seen by another account: %v", err)
	}
	if _, err := s.Update(bob, it.ID, 0, Input{Name: ptr("Mine")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private item changed by another account: %v", err)
	}
	if err := s.Delete(bob, it.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private item deleted by another account: %v", err)
	}
	if _, err := s.SetShare(bob, it.ID, Share{Users: []string{"bob"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("share by another account: %v", err)
	}
	// Shared with the group, read only.
	it, err := s.SetShare(alice, it.ID, Share{Groups: []string{"family"}, Users: []string{"alice", "carol", "carol"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(it.Share.Users) != 1 || it.Share.Users[0] != "carol" {
		t.Fatalf("share users %v", it.Share.Users)
	}
	if _, err := s.Get(bob, it.ID); err != nil {
		t.Fatal("group member does not see the shared item")
	}
	if _, err := s.Update(bob, it.ID, 0, Input{Name: ptr("x")}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only share changed: %v", err)
	}
	if _, err := s.AddFile(bob, it.ID, KindPhoto, "a.jpg", "image/jpeg", strings.NewReader("x"), 10, nil); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only share got a file: %v", err)
	}
	if len(s.List(carol)) != 1 || len(s.List(Who{User: "dave"})) != 0 {
		t.Fatal("list does not follow the sharing")
	}
	// With editing.
	it, _ = s.SetShare(alice, it.ID, Share{Groups: []string{"family"}, Edit: true})
	up, err := s.Update(bob, it.ID, it.Rev, Input{Room: ptr("Garage")})
	if err != nil || up.Room != "Garage" || up.UpdatedBy != "bob" {
		t.Fatalf("edit by a share: %+v %v", up, err)
	}
	if _, err := s.Update(alice, it.ID, it.Rev, Input{Room: ptr("Cellar")}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if err := s.Delete(bob, it.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("deleted by a share: %v", err)
	}
	if _, err := s.SetShare(bob, it.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("share changed by a share: %v", err)
	}
	// Private again: edit drops.
	it, _ = s.SetShare(alice, it.ID, Share{Edit: true})
	if it.Share.Edit || it.Shared() {
		t.Fatalf("private item keeps edit: %+v", it.Share)
	}
}

func TestFilesThumbAndQuota(t *testing.T) {
	s := open(t)
	it, _ := s.Create(alice, Input{Name: ptr("TV")})
	if _, err := s.AddFile(alice, it.ID, "script", "a", "", strings.NewReader("x"), 10, nil); err == nil {
		t.Fatal("unknown kind accepted")
	}
	if _, err := s.AddFile(alice, it.ID, KindInvoice, "big.pdf", "application/pdf", strings.NewReader("0123456789AB"), 10, nil); err == nil {
		t.Fatal("too large file accepted")
	}
	quota := func(int64) error { return ErrQuota }
	if _, err := s.AddFile(alice, it.ID, KindInvoice, "a.pdf", "application/pdf", strings.NewReader("%PDF"), 10, quota); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
	if ents, _ := os.ReadDir(filepath.Join(s.Dir(), "tmp")); len(ents) != 0 {
		t.Fatal("refused file left behind")
	}
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 1200, 600))
	for x := 0; x < 1200; x++ {
		img.Set(x, 10, color.RGBA{255, 0, 0, 255})
	}
	_ = png.Encode(&buf, img)
	f, err := s.AddFile(alice, it.ID, KindPhoto, "../../etc/passwd.png", "image/png", bytes.NewReader(buf.Bytes()), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "passwd.png" {
		t.Fatalf("file name not cleaned: %q", f.Name)
	}
	th, err := MakeThumb(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(th))
	if err != nil || cfg.Width != ThumbSize || cfg.Height != ThumbSize/2 {
		t.Fatalf("thumb %+v %v", cfg, err)
	}
	if err := s.SetThumb(it.ID, f.ID, th); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(alice, it.ID)
	if c := s.Cover(alice, &got); !bytes.Equal(c, th) {
		t.Fatal("no cover")
	}
	if _, err := s.Thumb(bob, it.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("thumb of a private item served to another account")
	}
	if u := s.Usage("alice"); u < int64(buf.Len()+len(th)) {
		t.Fatalf("usage %d", u)
	}
	if s.Usage("bob") != 0 {
		t.Fatal("usage of another account")
	}
	fh, meta, err := s.OpenFile(alice, it.ID, f.ID)
	if err != nil || meta.Kind != KindPhoto {
		t.Fatal(err)
	}
	fh.Close()
	if err := s.RemoveFile(alice, it.ID, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.thumbPath(it.ID, f.ID)); !os.IsNotExist(err) {
		t.Fatal("thumb left after the photo was removed")
	}
}

func TestRemindersDue(t *testing.T) {
	s := open(t)
	today := time.Date(2026, 12, 22, 15, 0, 0, 0, time.Local)
	soon, _ := s.Create(alice, Input{Name: ptr("Soon"), WarrantyEnd: ptr("2027-01-10")})                 // 19 days
	_, _ = s.Create(alice, Input{Name: ptr("Later"), WarrantyEnd: ptr("2027-06-10")})                    // too far
	_, _ = s.Create(alice, Input{Name: ptr("Over"), WarrantyEnd: ptr("2026-12-01")})                     // over
	_, _ = s.Create(alice, Input{Name: ptr("Off"), WarrantyEnd: ptr("2027-01-01"), RemindDays: ptr(-1)}) // no reminder
	long, _ := s.Create(alice, Input{Name: ptr("Long"), WarrantyEnd: ptr("2027-02-20"), RemindDays: ptr(90)})
	_, _ = s.Create(alice, Input{Name: ptr("None")})
	due := s.Due(today)
	if len(due) != 2 {
		t.Fatalf("due: %d", len(due))
	}
	if d, _ := soon.DaysLeft(today); d != 19 {
		t.Fatalf("days left %d", d)
	}
	s.MarkReminded(soon.ID, soon.WarrantyEnd)
	s.MarkReminded(long.ID, "2000-01-01") // another end: ignored
	if due := s.Due(today); len(due) != 1 || due[0].ID != long.ID {
		t.Fatalf("after reminder: %+v", due)
	}
	// A new end date gets a new reminder.
	_, _ = s.Update(alice, soon.ID, 0, Input{WarrantyEnd: ptr("2027-01-15")})
	if len(s.Due(today)) != 2 {
		t.Fatal("new end not reminded")
	}
}

func TestForgetUserImportAndSort(t *testing.T) {
	s := open(t)
	a, _ := s.Create(alice, Input{Name: ptr("Zeta"), Room: ptr("Salon")})
	b, _ := s.Create(bob, Input{Name: ptr("alpha"), Room: ptr("Salon")})
	c, _ := s.Create(bob, Input{Name: ptr("Écran"), Room: ptr("Bureau")})
	d, _ := s.Create(bob, Input{Name: ptr("Aaa")})
	_, _ = s.SetShare(bob, b.ID, Share{Users: []string{"alice"}})
	all := s.All()
	order := []string{c.ID, b.ID, a.ID, d.ID}
	for i, it := range all {
		if it.ID != order[i] {
			t.Fatalf("sort: %d is %s", i, it.Name)
		}
	}
	if rooms := s.Rooms(bob); len(rooms) != 2 || rooms[0] != "Bureau" {
		t.Fatalf("rooms %v", rooms)
	}
	s.ForgetUser("alice")
	if s.Has(a.ID) {
		t.Fatal("item of a deleted account kept")
	}
	if got, _ := s.Get(bob, b.ID); got.Shared() {
		t.Fatal("deleted account still in a share")
	}
	t2 := open(t)
	if err := t2.Import(all[1]); err != nil {
		t.Fatal(err)
	}
	if err := t2.Import(Item{ID: "../x", Owner: "bob", Name: "x"}); err == nil {
		t.Fatal("bad identifier imported")
	}
	if err := t2.Import(all[1]); err != nil || t2.Count() != 1 {
		t.Fatal("import twice")
	}
	if !Matches(&all[0], "ecran bureau") || Matches(&all[0], "salon") {
		t.Fatal("search")
	}
}

func TestFormatting(t *testing.T) {
	cases := []struct {
		cents        int64
		cur, lang, w string
	}{
		{123456, "EUR", "fr", "1\u00a0234,56\u00a0€"},
		{123456, "EUR", "en", "€1,234.56"},
		{5, "USD", "de", "0,05\u00a0$"},
		{100000000, "SEK", "en", "SEK 1,000,000.00"},
	}
	for _, c := range cases {
		if got := FormatMoney(c.cents, c.cur, c.lang); got != c.w {
			t.Errorf("FormatMoney(%d,%s,%s) = %q, want %q", c.cents, c.cur, c.lang, got, c.w)
		}
	}
	if FormatDate("2027-03-10", "fr") != "10/03/2027" || FormatDate("2027-03-10", "de") != "10.03.2027" || FormatDate("2027-03-10", "en") != "2027-03-10" {
		t.Error("FormatDate")
	}
	items := []Item{{Price: 100, Currency: "EUR"}, {Price: 250}, {Price: 300, Currency: "USD"}}
	if got := TotalsText(items, "en"); got != "€3.50 + $3.00" {
		t.Errorf("totals %q", got)
	}
}

func TestExports(t *testing.T) {
	th, err := MakeThumb(func() []byte {
		var b bytes.Buffer
		_ = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 40, 80)), nil)
		return b.Bytes()
	}())
	if err != nil {
		t.Fatal(err)
	}
	var items []Item
	for i := range 25 {
		items = append(items, Item{ID: "x", Name: "Machine à laver (n°" + string(rune('A'+i)) + ")", Room: []string{"Cuisine", "Salon", ""}[i%3], Brand: "Bosch",
			Serial: "=cmd|' /C calc'!A0", Price: 49900, Purchased: "2024-01-02", WarrantyEnd: "2026-01-02", Notes: "Garantie étendue chez le vendeur (5 ans) ; facture dans le classeur"})
	}
	Sort(items)
	var pdf bytes.Buffer
	err = WritePDF(&pdf, items, ExportOptions{Title: "Inventaire — Maison", Lines: []string{"Alice, 22/12/2026"}, Lang: "fr", Today: time.Now(),
		Cover: func(it *Item) []byte {
			if it.Room == "Salon" {
				return th
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	out := pdf.String()
	if !strings.HasPrefix(out, "%PDF-1.4") || !strings.HasSuffix(out, "%%EOF\n") || !strings.Contains(out, "/DCTDecode") {
		t.Fatal("not a PDF with pictures")
	}
	if strings.Count(out, "/Type /Page ") < 3 {
		t.Fatalf("25 items on %d pages", strings.Count(out, "/Type /Page "))
	}
	// French accents in Windows-1252, the euro sign included.
	if !strings.Contains(out, "Machine \xe0 laver") || !strings.Contains(out, "499,00\xa0\x80") {
		t.Fatal("text not encoded for the standard fonts")
	}
	// The cross-reference table points at the objects.
	xref := strings.LastIndex(out, "xref\n")
	lines := strings.Split(out[xref:], "\n")
	for i, l := range lines[3:] {
		if !strings.HasSuffix(l, " n ") {
			break
		}
		var off int
		_, _ = fmt.Sscan(l, &off)
		if !strings.HasPrefix(out[off:], strconv.Itoa(i+1)+" 0 obj") {
			t.Fatalf("xref entry %d points at %q", i+1, out[off:off+10])
		}
	}
	var buf bytes.Buffer
	if err := WriteCSV(&buf, items[:2], ExportOptions{}); err != nil {
		t.Fatal(err)
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(buf.String(), "\ufeff")))
	rows, err := r.ReadAll()
	if err != nil || len(rows) != 3 {
		t.Fatalf("csv %v %d", err, len(rows))
	}
	if rows[1][3] != "'=cmd|' /C calc'!A0" || rows[1][6] != "499.00" || rows[1][7] != "EUR" {
		t.Fatalf("csv row %q", rows[1])
	}
	if Encodable("你好") || !Encodable("Gärten €") {
		t.Fatal("Encodable")
	}
}
