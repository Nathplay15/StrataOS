package loans

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testStore(t *testing.T, now time.Time) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "loans"))
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	return s
}

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	carl  = Who{User: "carl"}
)

func at(d string) time.Time {
	t, _ := ParseDay(d)
	return t.Add(10 * time.Hour)
}

func TestCreateValidate(t *testing.T) {
	s := testStore(t, at("2026-12-22"))
	bad := []Input{
		{Dir: "given", What: "Livre", Person: "Paul"},
		{Dir: Lent, What: "  ", Person: "Paul"},
		{Dir: Lent, What: "Livre", Person: ""},
		{Dir: Lent, What: "Livre", Person: "Paul", Since: "2026-13-01"},
		{Dir: Lent, What: "Livre", Person: "Paul", Since: "2026-12-30"},
		{Dir: Lent, What: "Livre", Person: "Paul", Since: "2026-12-10", Due: "2026-12-01"},
		{Dir: Lent, What: "Livre", Person: "Paul", RemindDays: -2},
		{Dir: Lent, What: string(bytes.Repeat([]byte("a"), MaxWhat+1)), Person: "Paul"},
	}
	for i, in := range bad {
		var ve *ValidationError
		if _, err := s.Create(alice, in); !errors.As(err, &ve) {
			t.Errorf("%d: want a validation error, got %v", i, err)
		}
	}
	l, err := s.Create(alice, Input{Dir: Lent, What: " Le  Petit\tPrince ", Kind: "spaceship", Person: "Paul", Notes: "a\x00b"})
	if err != nil {
		t.Fatal(err)
	}
	if l.What != "Le Petit Prince" || l.Kind != "other" || l.Since != "2026-12-22" || l.Notes != "ab" || l.Rev != 1 || !l.Out() {
		t.Fatalf("created: %+v", l)
	}
	// Kept on disk, readable by root only.
	fi, err := os.Stat(filepath.Join(s.Dir(), l.ID, "loan.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	s2, _ := Open(s.Dir())
	if !s2.Has(l.ID) {
		t.Fatal("not reloaded")
	}
}

func TestAccess(t *testing.T) {
	s := testStore(t, at("2026-12-22"))
	l, _ := s.Create(alice, Input{Dir: Lent, What: "Perceuse", Kind: "tool", Person: "Voisin"})
	if _, err := s.Get(bob, l.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("private loan seen by bob: %v", err)
	}
	if len(s.List(bob)) != 0 {
		t.Fatal("bob lists alice's loan")
	}
	if _, err := s.Update(bob, l.ID, 0, Input{Dir: Lent, What: "x", Person: "y"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob changed it: %v", err)
	}
	if err := s.Delete(bob, l.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob deleted it: %v", err)
	}
	// Shared with the group, read only.
	if _, err := s.SetShare(alice, l.ID, Share{Groups: []string{"famille"}, Users: []string{"alice"}}); err != nil {
		t.Fatal(err)
	}
	g, err := s.Get(bob, l.ID)
	if err != nil || g.CanEdit(bob) || len(g.Share.Users) != 0 {
		t.Fatalf("shared: %+v %v", g, err)
	}
	if _, err := s.Get(carl, l.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("carl is not in the group")
	}
	if _, err := s.Return(bob, l.ID, "", ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only bob returned it: %v", err)
	}
	if _, err := s.SetShare(bob, l.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob changed the sharing: %v", err)
	}
	// With editing.
	if _, err := s.SetShare(alice, l.ID, Share{Users: []string{"bob"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	r, err := s.Return(bob, l.ID, "", "Rendue propre")
	if err != nil || r.Returned != "2026-12-22" || r.UpdatedBy != "bob" {
		t.Fatalf("return: %+v %v", r, err)
	}
	if err := s.Delete(bob, l.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deleted it: %v", err)
	}
	// Conflict: a form from an older revision.
	if _, err := s.Update(alice, l.ID, 1, Input{Dir: Lent, What: "Perceuse", Person: "Voisin"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale update: %v", err)
	}
	if err := s.Delete(alice, l.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), l.ID)); !os.IsNotExist(err) {
		t.Fatal("folder left")
	}
}

func TestReturnAndSort(t *testing.T) {
	s := testStore(t, at("2026-12-22"))
	a, _ := s.Create(alice, Input{Dir: Lent, What: "A", Person: "P", Since: "2026-12-01", Due: "2027-01-10"})
	b, _ := s.Create(alice, Input{Dir: Borrowed, What: "B", Person: "P", Since: "2026-12-01", Due: "2026-12-20"})
	c, _ := s.Create(alice, Input{Dir: Lent, What: "C", Person: "P", Since: "2026-11-01"})
	d, _ := s.Create(alice, Input{Dir: Lent, What: "D", Person: "P", Since: "2026-10-01"})
	if _, err := s.Return(alice, d.ID, "2026-09-01", ""); err == nil {
		t.Fatal("returned before lent")
	}
	if _, err := s.Return(alice, d.ID, "2027-01-01", ""); err == nil {
		t.Fatal("returned in the future")
	}
	if _, err := s.Return(alice, d.ID, "2026-12-15", "ok"); err != nil {
		t.Fatal(err)
	}
	got := ""
	for _, l := range s.List(alice) {
		got += l.What
	}
	if got != "BACD" {
		t.Fatalf("order %q", got)
	}
	if n, ok := b.DaysLeft(at("2026-12-22")); !ok || n != -2 {
		t.Fatalf("days left %d %v", n, ok)
	}
	if _, ok := c.DaysLeft(at("2026-12-22")); ok {
		t.Fatal("no date, no days left")
	}
	r, err := s.Reopen(alice, d.ID)
	if err != nil || !r.Out() || r.ReturnNote != "" {
		t.Fatalf("reopen: %+v %v", r, err)
	}
	_ = a
}

func TestDaysBetweenDST(t *testing.T) {
	if n := DaysBetween("2026-03-28", "2026-03-30"); n != 2 {
		t.Fatalf("got %d", n)
	}
	if n := DaysBetween("2026-10-30", "2026-10-24"); n != -6 {
		t.Fatalf("got %d", n)
	}
}

func TestReminders(t *testing.T) {
	now := at("2026-12-01")
	s := testStore(t, now)
	set := func(d string) { now = at(d); s.now = func() time.Time { return now } }
	// Due in 10 days, reminded 3 days before.
	l, _ := s.Create(alice, Input{Dir: Lent, What: "Jeu", Person: "Léa", Due: "2026-12-11", RemindDays: 3})
	// No reminder asked.
	s.Create(alice, Input{Dir: Lent, What: "Livre", Person: "Léa", Due: "2026-12-05", RemindDays: -1})
	// Already late when it is recorded: no message right away.
	old, _ := s.Create(alice, Input{Dir: Borrowed, What: "Scie", Person: "Max", Since: "2026-10-01", Due: "2026-11-01"})
	if len(s.Reminders(now)) != 0 {
		t.Fatalf("reminders at once: %+v", s.Reminders(now))
	}
	set("2026-12-07")
	if r := s.Reminders(now); len(r) != 0 {
		t.Fatalf("too early: %+v", r)
	}
	set("2026-12-08")
	r := s.Reminders(now)
	if len(r) != 1 || r[0].Loan.ID != l.ID || r[0].Late() || r[0].Key != "due:2026-12-11" {
		t.Fatalf("due reminder: %+v", r)
	}
	s.MarkReminded(l.ID, r[0].Key)
	if len(s.Reminders(now)) != 0 {
		t.Fatal("sent twice")
	}
	set("2026-12-18")
	r = s.Reminders(now)
	if len(r) != 1 || !r[0].Late() {
		t.Fatalf("late reminder: %+v", r)
	}
	s.MarkReminded(l.ID, r[0].Key)
	// A new date: reminders again; returned: none.
	if _, err := s.Update(alice, l.ID, 0, Input{Dir: Lent, What: "Jeu", Person: "Léa", Since: "2026-12-01", Due: "2026-12-20", RemindDays: 0}); err != nil {
		t.Fatal(err)
	}
	set("2026-12-20")
	if r := s.Reminders(now); len(r) != 1 || r[0].Key != "due:2026-12-20" {
		t.Fatalf("new date: %+v", r)
	}
	s.Return(alice, l.ID, "", "")
	if r := s.Reminders(now); len(r) != 0 {
		t.Fatalf("returned: %+v", r)
	}
	// Reloaded from disk, the sent reminders stay sent.
	s2, _ := Open(s.Dir())
	if r := s2.Reminders(now); len(r) != 0 {
		t.Fatalf("after reload: %+v (old %s)", r, old.ID)
	}
}

func testJPEG(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}

func TestPhoto(t *testing.T) {
	if _, _, err := MakePhoto([]byte("<svg onload=alert(1)>")); !errors.Is(err, ErrPhotoFormat) {
		t.Fatalf("svg: %v", err)
	}
	ph, th, err := MakePhoto(testJPEG(2000, 1000))
	if err != nil {
		t.Fatal(err)
	}
	c, _, _ := image.DecodeConfig(bytes.NewReader(ph))
	ct, _, _ := image.DecodeConfig(bytes.NewReader(th))
	if c.Width != PhotoSize || c.Height != PhotoSize/2 || ct.Width != ThumbSize {
		t.Fatalf("sizes %v %v", c, ct)
	}
	// A transparent PNG goes on white.
	var pb bytes.Buffer
	_ = png.Encode(&pb, image.NewNRGBA(image.Rect(0, 0, 10, 10)))
	ph2, _, err := MakePhoto(pb.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	img, _ := jpeg.Decode(bytes.NewReader(ph2))
	if r, _, _, _ := img.At(5, 5).RGBA(); r>>8 < 250 {
		t.Fatalf("not white: %d", r>>8)
	}

	s := testStore(t, at("2026-12-22"))
	l, _ := s.Create(alice, Input{Dir: Lent, What: "Vélo", Person: "Tom"})
	if _, _, err := s.Photo(alice, l.ID, false); !errors.Is(err, ErrNotFound) {
		t.Fatal("photo before any")
	}
	quotaErr := func(int64) error { return ErrQuota }
	if _, err := s.SetPhoto(alice, l.ID, ph, th, quotaErr); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
	if _, err := s.SetPhoto(bob, l.ID, ph, th, nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob set a photo: %v", err)
	}
	if _, err := s.SetPhoto(alice, l.ID, ph, th, nil); err != nil {
		t.Fatal(err)
	}
	if u := s.Usage("alice"); u != int64(len(ph)+len(th)) {
		t.Fatalf("usage %d", u)
	}
	if b, _, err := s.Photo(alice, l.ID, true); err != nil || !bytes.Equal(b, th) {
		t.Fatalf("thumb: %v", err)
	}
	if _, _, err := s.Photo(bob, l.ID, true); !errors.Is(err, ErrNotFound) {
		t.Fatal("bob saw the photo")
	}
	if _, err := s.RemovePhoto(alice, l.ID); err != nil {
		t.Fatal(err)
	}
	if s.Usage("alice") != 0 {
		t.Fatal("space left after removal")
	}
}

func TestForgetImportPeople(t *testing.T) {
	s := testStore(t, at("2026-12-22"))
	a, _ := s.Create(alice, Input{Dir: Lent, What: "A", Person: "Élise"})
	s.Create(alice, Input{Dir: Lent, What: "B", Person: "elise"})
	s.Create(alice, Input{Dir: Borrowed, What: "C", Person: "Marc"})
	b, _ := s.Create(bob, Input{Dir: Lent, What: "D", Person: "Zoé"})
	s.SetShare(bob, b.ID, Share{Users: []string{"alice"}, Edit: true})
	if p := s.People(alice); len(p) != 3 || p[0] != "Élise" {
		t.Fatalf("people %v", p)
	}
	all := s.All()
	s.ForgetUser("alice")
	if s.Has(a.ID) {
		t.Fatal("alice's loan kept")
	}
	g, _ := s.Get(bob, b.ID)
	if g.Shared() || g.Share.Edit {
		t.Fatalf("share kept: %+v", g.Share)
	}
	// Import puts back the missing ones, leaves the others.
	for _, l := range all {
		if err := s.Import(l); err != nil {
			t.Fatal(err)
		}
	}
	if s.Count() != 4 {
		t.Fatalf("count %d", s.Count())
	}
	if err := s.Import(Loan{ID: "../../etc", Owner: "x"}); err == nil {
		t.Fatal("bad id imported")
	}
	if !a.Matches("elise a") || a.Matches("marc") {
		t.Fatal("matches")
	}
}
