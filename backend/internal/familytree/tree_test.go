package familytree

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	eve   = Who{User: "eve"}
)

func person(given, surname string) PersonInput {
	in := PersonInput{Given: given, Surname: surname}
	if err := in.Clean(); err != nil {
		panic(err)
	}
	return in
}

func parentsNames(t *Tree, id string) []string {
	var out []string
	for _, f := range t.ParentsOf(id) {
		for _, x := range f.Partners {
			out = append(out, t.Person(x).Given)
		}
	}
	slices.Sort(out)
	return out
}

func TestAccess(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tr, err := s.Create(alice, "  Famille   Martin ", Share{})
	if err != nil || tr.Name != "Famille Martin" {
		t.Fatalf("create: %v %q", err, tr.Name)
	}
	if _, err := s.Get(bob, tr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads a private tree: %v", err)
	}
	if _, err := s.SetShare(bob, tr.ID, Share{Users: []string{"bob"}}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob shares alice's tree: %v", err)
	}
	// Read only for the family group.
	if _, err := s.SetShare(alice, tr.ID, Share{Groups: []string{"famille"}, Users: []string{"alice"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(bob, tr.ID)
	if err != nil || len(got.Share.Users) != 0 {
		t.Fatalf("bob reads: %v %+v", err, got.Share)
	}
	if _, _, err := s.AddPerson(bob, tr.ID, person("Bob", ""), "", "", ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only add: %v", err)
	}
	if _, err := s.Get(eve, tr.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("eve: %v", err)
	}
	if l := s.List(eve); len(l) != 0 {
		t.Fatalf("eve list: %v", l)
	}
	// With changes: bob adds, but cannot share nor delete.
	if _, err := s.SetShare(alice, tr.ID, Share{Groups: []string{"famille"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddPerson(bob, tr.ID, person("Bob", "Martin"), "", "", ""); err != nil {
		t.Fatalf("editor add: %v", err)
	}
	if _, err := s.SetShare(bob, tr.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("editor shares: %v", err)
	}
	if err := s.Delete(bob, tr.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("editor deletes: %v", err)
	}
	l := s.List(bob)
	if len(l) != 1 || l[0].Mine || !l[0].CanEdit || l[0].People != 1 || l[0].RootName != "Bob Martin" {
		t.Fatalf("bob list: %+v", l)
	}
	// Edit without anybody: private again.
	sh, _ := CleanShare(Share{Edit: true}, "alice")
	if sh.Edit {
		t.Fatal("edit without people")
	}
	// Reopened from disk.
	s2, err := Open(s.dir)
	if err != nil || !s2.Has(tr.ID) {
		t.Fatalf("reopen: %v", err)
	}
	fi, _ := os.Stat(filepath.Join(s.dir, tr.ID+".json"))
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if err := s.Delete(alice, tr.ID); err != nil || s.Has(tr.ID) {
		t.Fatalf("delete: %v", err)
	}
}

func TestRelations(t *testing.T) {
	s, _ := Open(t.TempDir())
	tr, _ := s.Create(alice, "Arbre", Share{})
	id := tr.ID
	tr, me, err := s.AddPerson(alice, id, person("Léa", "Martin"), "", "", "")
	if err != nil || tr.Root != me {
		t.Fatalf("first person is the root: %v %q", err, tr.Root)
	}
	_, dad, _ := s.AddPerson(alice, id, person("Paul", "Martin"), me, AsParent, "")
	tr, mum, err := s.AddPerson(alice, id, person("Anne", "Durand"), me, AsParent, "")
	if err != nil {
		t.Fatal(err)
	}
	// One family: Paul + Anne, child Léa.
	if len(tr.Families) != 1 || len(tr.Families[0].Partners) != 2 || !slices.Equal(tr.Families[0].Children, []string{me}) {
		t.Fatalf("families: %+v", tr.Families)
	}
	if _, _, err := s.AddPerson(alice, id, person("X", ""), me, AsParent, ""); err == nil {
		t.Fatal("a third parent")
	}
	// A brother: child of dad, goes into the same family.
	tr, bro, _ := s.AddPerson(alice, id, person("Tom", "Martin"), dad, AsChild, "")
	if got := parentsNames(&tr, bro); !slices.Equal(got, []string{"Anne", "Paul"}) {
		t.Fatalf("brother's parents: %v", got)
	}
	// Cycles are refused.
	if _, err := s.Link(alice, id, dad, AsParent, me, ""); err == nil {
		t.Fatal("own ancestor")
	}
	if _, err := s.Link(alice, id, me, AsChild, dad, ""); err == nil {
		t.Fatal("own ancestor (child)")
	}
	if _, err := s.Link(alice, id, me, AsPartner, me, ""); err == nil {
		t.Fatal("self link")
	}
	// Dad remarries: a child of dad must now choose the other parent.
	tr, step, _ := s.AddPerson(alice, id, person("Julie", "Petit"), dad, AsPartner, "")
	if _, _, err := s.AddPerson(alice, id, person("Zoé", ""), dad, AsChild, ""); err == nil {
		t.Fatal("several unions: the family must be chosen")
	}
	var fam string
	for _, f := range tr.UnionsOf(dad) {
		if slices.Contains(f.Partners, step) {
			fam = f.ID
		}
	}
	tr, half, err := s.AddPerson(alice, id, person("Zoé", ""), dad, AsChild, fam)
	if err != nil || !slices.Equal(parentsNames(&tr, half), []string{"Julie", "Paul"}) {
		t.Fatalf("half-sister: %v %v", err, parentsNames(&tr, half))
	}
	// Unlinking a parent keeps the other one.
	tr, err = s.Unlink(alice, id, me, AsParent, mum)
	if err != nil || !slices.Equal(parentsNames(&tr, me), []string{"Paul"}) {
		t.Fatalf("unlink mum: %v %v", err, parentsNames(&tr, me))
	}
	// Linking her again puts her back with Paul.
	tr, err = s.Link(alice, id, me, AsParent, mum, "")
	if err != nil || !slices.Equal(parentsNames(&tr, me), []string{"Anne", "Paul"}) {
		t.Fatalf("relink: %v %v", err, parentsNames(&tr, me))
	}
	// Partners with children cannot be unlinked.
	if _, err := s.Unlink(alice, id, dad, AsPartner, step); err == nil {
		t.Fatal("unlink partners with a child")
	}
	// Removing someone takes them out of the families; empty families go.
	tr, err = s.RemovePerson(alice, id, half)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Unlink(alice, id, dad, AsPartner, step); err != nil {
		t.Fatalf("unlink partners: %v", err)
	}
	tr, _ = s.RemovePerson(alice, id, step)
	for _, f := range tr.Families {
		if len(f.Partners)+len(f.Children) < 2 {
			t.Fatalf("empty family left: %+v", f)
		}
	}
	tr, err = s.RemovePerson(alice, id, me)
	if err != nil || tr.Root == me || tr.Root == "" {
		t.Fatalf("root after removal: %v %q", err, tr.Root)
	}
	// Family details and order of children.
	tr, _, _ = s.AddPerson(alice, id, person("Max", ""), dad, AsChild, "")
	f := tr.ParentsOf(bro)[0]
	rev := slices.Clone(f.Children)
	slices.Reverse(rev)
	tr, err = s.UpdateFamily(alice, id, f.ID, FamilyInput{Married: Event{Date: Date{Y: 1990, M: 6, D: 2}, Place: "Lyon"}, Children: rev})
	if err != nil || !slices.Equal(tr.Family(f.ID).Children, rev) || tr.Family(f.ID).Married.Place != "Lyon" {
		t.Fatalf("family update: %v", err)
	}
	if _, err := s.UpdateFamily(alice, id, f.ID, FamilyInput{Children: []string{"p999"}}); err == nil {
		t.Fatal("children changed through the order")
	}
	if _, err := s.UpdateFamily(alice, id, f.ID, FamilyInput{Married: Event{Date: Date{Y: 1990, M: 2, D: 30}}}); err == nil {
		t.Fatal("30 February")
	}
}

func TestValidation(t *testing.T) {
	bad := []PersonInput{
		{},
		{Given: strings.Repeat("a", MaxNamePart+1)},
		{Given: "a", Sex: "X"},
		{Given: "a", Birth: Event{Date: Date{Y: 1900, M: 13}}},
		{Given: "a", Birth: Event{Date: Date{Y: 1900, D: 3}}},
		{Given: "a", Birth: Event{Date: Date{Q: "maybe", Y: 1900}}},
		{Given: "a", Birth: Event{Date: Date{Y: 10000}}},
		{Given: "a", Birth: Event{Place: strings.Repeat("p", MaxPlace+1)}},
		{Given: "a", Notes: strings.Repeat("n", MaxNotes+1)},
		{Given: "a", Photos: []Photo{{Path: "relative.jpg", By: "alice"}}},
		{Given: "a", Journal: []string{"../x"}},
	}
	for i, in := range bad {
		if err := in.Clean(); err == nil {
			t.Errorf("%d: accepted %+v", i, in)
		}
	}
	in := PersonInput{Given: " Jean‮\x07 ", Surname: "Dupont", Sex: "m", Notes: "ligne 1\r\nligne 2\n\n", Birth: Event{Date: Date{Text: "  Pâques 1850 ", Q: "about"}},
		Photos: []Photo{{Path: "/srv/a/../b.jpg", By: "alice"}, {Path: "/srv/b.jpg", By: "bob"}}, Journal: []string{"0123456789abcdef", "0123456789abcdef"}}
	if err := in.Clean(); err != nil {
		t.Fatal(err)
	}
	if in.Given != "Jean" || in.Sex != "M" || in.Notes != "ligne 1\nligne 2" || in.Birth.Date.Text != "Pâques 1850" || len(in.Photos) != 1 || len(in.Journal) != 1 {
		t.Fatalf("clean: %+v", in)
	}
	var p Person
	in.Death = Event{Place: "Paris"}
	in.apply(&p)
	if !p.Deceased() || p.Living(nowFixed) {
		t.Fatal("dead with a place")
	}
	young := Person{Birth: Event{Date: Date{Y: 1990}}}
	old := Person{Birth: Event{Date: Date{Y: 1850}}}
	if !young.Living(nowFixed) || old.Living(nowFixed) || !(&Person{}).Living(nowFixed) {
		t.Fatal("living")
	}
}

func TestForgetUserAndImport(t *testing.T) {
	s, _ := Open(t.TempDir())
	a, _ := s.Create(alice, "A", Share{Users: []string{"bob"}, Edit: true})
	b, _ := s.Create(bob, "B", Share{})
	in := person("Jo", "")
	in.Photos = []Photo{{Path: "/srv/x.jpg", By: "bob"}, {Path: "/srv/y.jpg", By: "alice"}}
	_, _, _ = s.AddPerson(bob, a.ID, in, "", "", "")
	all := s.All()
	s.ForgetUser("bob")
	if s.Has(b.ID) {
		t.Fatal("bob's tree kept")
	}
	got, _ := s.Get(alice, a.ID)
	if len(got.Share.Users) != 0 || got.Share.Edit || len(got.People[0].Photos) != 1 {
		t.Fatalf("after forget: %+v %+v", got.Share, got.People[0].Photos)
	}
	// A backup puts back the missing tree and leaves the other.
	for _, tr := range all {
		if err := s.Import(tr); err != nil {
			t.Fatal(err)
		}
	}
	if !s.Has(b.ID) {
		t.Fatal("import")
	}
	got, _ = s.Get(alice, a.ID)
	if len(got.People[0].Photos) != 1 {
		t.Fatal("import overwrote an existing tree")
	}
	// A broken tree is refused.
	broken := all[0]
	broken.ID = "0000000000000000"
	broken.Families = []Family{{ID: "f1", Partners: []string{"p404"}}}
	if err := s.Import(broken); err == nil {
		t.Fatal("broken tree imported")
	}
}

func TestLimits(t *testing.T) {
	s, _ := Open(t.TempDir())
	for i := range MaxPerUser {
		if _, err := s.Create(alice, "T"+string(rune('a'+i%26)), Share{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Create(alice, "one more", Share{}); !errors.Is(err, ErrTooMany) {
		t.Fatalf("per account: %v", err)
	}
	if _, err := s.Create(bob, strings.Repeat("n", MaxName+1), Share{}); err == nil {
		t.Fatal("long name")
	}
	if _, err := s.Create(bob, "x", Share{Users: make([]string, MaxShare+1)}); err == nil {
		t.Fatal("share size")
	}
}
