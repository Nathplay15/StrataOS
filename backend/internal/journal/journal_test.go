package journal

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func input(title, day string, photos ...string) Input {
	in := Input{Title: title, Text: "Some words", Day: day, Photos: photos}
	if err := in.Clean(); err != nil {
		panic(err)
	}
	return in
}

func TestCleanInput(t *testing.T) {
	in := Input{Title: "  Plage‮ moc.exe\n ", Text: "Ligne 1\r\nLigne 2\x07\n\n", Day: "2025-07-14",
		Place: Place{Name: " Biarritz ", Geo: true, Lat: 43.48, Lon: -1.56}, Photos: []string{"/srv/a/../a/1.jpg", "/srv/a/1.jpg"}}
	if err := in.Clean(); err != nil {
		t.Fatal(err)
	}
	if in.Title != "Plage moc.exe" {
		t.Fatalf("title %q", in.Title)
	}
	if in.Text != "Ligne 1\nLigne 2" {
		t.Fatalf("text %q", in.Text)
	}
	if in.Place.Name != "Biarritz" || len(in.Photos) != 1 || in.Photos[0] != "/srv/a/1.jpg" {
		t.Fatalf("place/photos %+v", in)
	}
	bad := []Input{
		{Title: "x", Day: "2025-13-01"},
		{Title: "x", Day: ""},
		{Day: "2025-01-01"}, // nothing written
		{Title: "x", Day: "2025-01-01", Photos: []string{"relative.jpg"}},
		{Title: "x", Day: "2025-01-01", Place: Place{Geo: true, Lat: 91}},
		{Title: stringsRepeat("é", MaxTitle+1), Day: "2025-01-01"},
	}
	for i, b := range bad {
		var ve *ValidationError
		if err := b.Clean(); !errors.As(err, &ve) {
			t.Errorf("bad %d: %v", i, err)
		}
	}
	// Without a position, the coordinates are dropped.
	in = Input{Title: "x", Day: "2025-01-01", Place: Place{Name: "Ici", Lat: 3, Lon: 4}}
	_ = in.Clean()
	if in.Place.Lat != 0 || in.Place.Lon != 0 {
		t.Fatalf("no geo: %+v", in.Place)
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

func TestAccess(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	alice := Who{User: "alice", Groups: []string{"famille"}}
	bob := Who{User: "bob", Groups: []string{"famille"}}
	eve := Who{User: "eve"}

	priv, err := s.Create(alice, input("Privé", "2025-05-01"), Share{})
	if err != nil {
		t.Fatal(err)
	}
	fam, err := s.Create(alice, input("Famille", "2025-06-01"), Share{Groups: []string{"famille", "famille"}, Users: []string{"alice"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(fam.Share.Users) != 0 || len(fam.Share.Groups) != 1 {
		t.Fatalf("share cleaned: %+v", fam.Share)
	}
	if _, err := s.Get(bob, priv.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads a private entry: %v", err)
	}
	if _, err := s.Get(bob, fam.ID); err != nil {
		t.Fatalf("bob reads the family entry: %v", err)
	}
	if _, err := s.Get(eve, fam.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("eve reads the family entry: %v", err)
	}
	if _, err := s.Update(bob, fam.ID, input("Changed", "2025-06-01")); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob changes: %v", err)
	}
	if _, err := s.Update(eve, priv.ID, input("Changed", "2025-06-01")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("eve changes: %v", err)
	}
	if err := s.Delete(bob, fam.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}
	if _, err := s.SetShare(bob, fam.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob shares: %v", err)
	}
	if l := s.List(bob); len(l) != 1 || l[0].ID != fam.ID {
		t.Fatalf("bob list: %v", l)
	}
	if l := s.List(alice); len(l) != 2 || l[0].ID != fam.ID {
		t.Fatalf("alice list (newest day first): %v", l)
	}
	if _, err := s.SetShare(alice, priv.ID, Share{Users: []string{"eve"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(eve, priv.ID); err != nil {
		t.Fatalf("eve after share: %v", err)
	}

	// Persisted, root only.
	fi, err := os.Stat(filepath.Join(dir, priv.ID+".json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	s2, err := Open(dir)
	if err != nil || s2.Count() != 2 {
		t.Fatalf("reopen: %v %d", err, s2.Count())
	}
	if e, err := s2.Get(eve, priv.ID); err != nil || e.Title != "Privé" {
		t.Fatalf("reopen get: %v %+v", err, e)
	}

	// A deleted account: its entries go, it leaves the others' sharing.
	s2.ForgetUser("eve")
	if e, _ := s2.Get(alice, priv.ID); len(e.Share.Users) != 0 {
		t.Fatalf("eve still shared: %+v", e.Share)
	}
	s2.ForgetUser("alice")
	if s2.Count() != 0 {
		t.Fatalf("alice's entries left: %d", s2.Count())
	}
	if _, err := os.Stat(filepath.Join(dir, priv.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("file left")
	}
}

func TestOnThisDay(t *testing.T) {
	now := time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local)
	cases := []struct {
		day  string
		ago  int
		want bool
	}{
		{"2025-12-22", 1, true},
		{"2016-12-22", 10, true},
		{"2026-12-22", 0, false}, // today is not a memory
		{"2025-12-21", 0, false},
		{"2027-12-22", 0, false},
	}
	for _, c := range cases {
		ago, ok := SameDay(c.day, now)
		if ok != c.want || ago != c.ago {
			t.Errorf("%s: %d %v", c.day, ago, ok)
		}
	}
	// 29 February is remembered on the 28th when the year has none.
	if ago, ok := SameDay("2024-02-29", time.Date(2025, 2, 28, 12, 0, 0, 0, time.Local)); !ok || ago != 1 {
		t.Fatal("29 Feb on 28 Feb 2025")
	}
	if _, ok := SameDay("2024-02-29", time.Date(2028, 2, 28, 12, 0, 0, 0, time.Local)); ok {
		t.Fatal("29 Feb on 28 Feb 2028 (leap year)")
	}

	s, _ := Open(t.TempDir())
	w := Who{User: "alice"}
	_, _ = s.Create(w, input("Un an", "2025-12-22"), Share{})
	_, _ = s.Create(w, input("Autre jour", "2025-12-20"), Share{})
	_, _ = s.Create(Who{User: "bob"}, input("Bob", "2024-12-22"), Share{})
	got := s.OnThisDay(w, now)
	if len(got) != 1 || got[0].Title != "Un an" {
		t.Fatalf("on this day: %v", got)
	}
}

func TestMatchesAndImport(t *testing.T) {
	e := &Entry{Title: "Été à la plage", Text: "Château de sable", Place: Place{Name: "Saint-Malo"}}
	for _, q := range []string{"ete", "CHATEAU plage", "malo", ""} {
		if !Matches(e, q) {
			t.Errorf("%q should match", q)
		}
	}
	if Matches(e, "montagne") {
		t.Error("montagne matches")
	}

	s, _ := Open(t.TempDir())
	w := Who{User: "alice"}
	e1, _ := s.Create(w, input("A", "2025-01-02"), Share{})
	s2, _ := Open(t.TempDir())
	for _, x := range s.All() {
		if err := s2.Import(x); err != nil {
			t.Fatal(err)
		}
	}
	if !s2.Has(e1.ID) {
		t.Fatal("not imported")
	}
	// Importing again leaves it as it is.
	x := e1
	x.Title = "Changed"
	_ = s2.Import(x)
	if got, _ := s2.Get(w, e1.ID); got.Title != "A" {
		t.Fatalf("overwritten: %q", got.Title)
	}
	if err := s2.Import(Entry{ID: "../../etc", Owner: "a", Title: "x", Day: "2025-01-01"}); err == nil {
		t.Fatal("bad id imported")
	}
}

func TestLimitPerUser(t *testing.T) {
	s, _ := Open(t.TempDir())
	w := Who{User: "alice"}
	// Fill the account's count without writing thousands of files.
	for range MaxPerUser {
		id := newID()
		s.entries[id] = &Entry{ID: id, Owner: "alice"}
	}
	if _, err := s.Create(w, input("One more", "2025-01-01"), Share{}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("over the limit: %v", err)
	}
}
