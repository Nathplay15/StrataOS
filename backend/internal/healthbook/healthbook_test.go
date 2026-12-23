package healthbook

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

var (
	mum   = Who{User: "mum"}
	dad   = Who{User: "dad"}
	kid   = Who{User: "kid"}
	gran  = Who{User: "gran", Groups: []string{"family"}}
	admin = Who{User: "admin", Groups: []string{"admins"}}
)

func TestAccess(t *testing.T) {
	s := open(t)
	r, err := s.Create(mum, "", RecordInput{Name: ptr("Léa"), Birth: ptr("2018-04-02"), BloodType: ptr("o+")})
	if err != nil {
		t.Fatal(err)
	}
	if r.BloodType != "O+" || r.Shared() {
		t.Fatalf("record %+v", r)
	}
	// Private: nobody else, administrators included.
	for _, w := range []Who{dad, kid, gran, admin, {}} {
		if _, err := s.Get(w, r.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s reads a private record: %v", w.User, err)
		}
		if len(s.List(w)) != 0 {
			t.Errorf("%s lists a private record", w.User)
		}
		if _, err := s.AddEntry(w, r.ID, EntryInput{Kind: ptr(KindVaccine), Title: ptr("x")}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s adds an entry: %v", w.User, err)
		}
		if err := s.Delete(w, r.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s deletes: %v", w.User, err)
		}
	}
	// Dad manages, gran's group reads, the kid's account sees it.
	r, err = s.SetAccess(mum, r.ID, Access{Managers: []string{"dad", "mum", "dad"}, Readers: []string{"dad"}, Groups: []string{"family"}}, "kid")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Access.Managers) != 1 || len(r.Access.Readers) != 0 || !r.Shared() {
		t.Fatalf("access %+v", r.Access)
	}
	e, err := s.AddEntry(dad, r.ID, EntryInput{Kind: ptr(KindVaccine), Title: ptr("DTP"), Date: ptr("2024-01-10"), Due: ptr("2029-01-10")})
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []Who{gran, kid} {
		if _, err := s.Get(w, r.ID); err != nil {
			t.Errorf("%s cannot read: %v", w.User, err)
		}
		if _, err := s.UpdateEntry(w, r.ID, e.ID, 0, EntryInput{Title: ptr("x")}); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s changes an entry: %v", w.User, err)
		}
		if err := s.RemoveEntry(w, r.ID, e.ID); !errors.Is(err, ErrReadOnly) {
			t.Errorf("%s removes an entry: %v", w.User, err)
		}
	}
	if _, err := s.Get(admin, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("admin reads: %v", err)
	}
	// Only the owner shares, transfers or deletes.
	if _, err := s.SetAccess(dad, r.ID, Access{Readers: []string{"admin"}}, ""); !errors.Is(err, ErrOwner) {
		t.Errorf("manager shares: %v", err)
	}
	if err := s.Delete(dad, r.ID); !errors.Is(err, ErrOwner) {
		t.Errorf("manager deletes: %v", err)
	}
	if _, err := s.Transfer(dad, r.ID, "dad", false); !errors.Is(err, ErrOwner) {
		t.Errorf("manager transfers: %v", err)
	}
	// Conflicts.
	if _, err := s.UpdateEntry(mum, r.ID, e.ID, e.Rev+1, EntryInput{Title: ptr("y")}); !errors.Is(err, ErrConflict) {
		t.Errorf("entry conflict: %v", err)
	}
	if _, err := s.Update(mum, r.ID, r.Rev+5, RecordInput{Name: ptr("y")}); !errors.Is(err, ErrConflict) {
		t.Errorf("record conflict: %v", err)
	}
	// Transfer to the grown-up child, mum stays a manager.
	r, err = s.Transfer(mum, r.ID, "kid", true)
	if err != nil {
		t.Fatal(err)
	}
	if r.Owner != "kid" || !r.Manages(mum) || !r.Manages(dad) {
		t.Fatalf("after transfer %+v", r)
	}
}

func TestValidation(t *testing.T) {
	s := open(t)
	if _, err := s.Create(mum, "", RecordInput{Name: ptr("  ")}); err == nil {
		t.Error("empty name accepted")
	}
	for _, in := range []RecordInput{
		{Name: ptr("a"), Birth: ptr("2020-13-01")},
		{Name: ptr("a"), BloodType: ptr("Z")},
		{Name: ptr(strings.Repeat("a", MaxName+1))},
	} {
		if _, err := s.Create(mum, "", in); err == nil {
			t.Errorf("accepted %+v", in)
		}
	}
	r, _ := s.Create(mum, "mum", RecordInput{Name: ptr("Me")})
	for _, in := range []EntryInput{
		{Kind: ptr("surgery"), Title: ptr("x")},
		{Kind: ptr(KindVaccine)},
		{Kind: ptr(KindAppointment), Title: ptr("GP")},
		{Kind: ptr(KindAppointment), Title: ptr("GP"), Date: ptr("2026-01-01"), Time: ptr("25:00")},
		{Kind: ptr(KindAllergy), Title: ptr("Peanuts"), Severity: ptr("deadly")},
		{Kind: ptr(KindVaccine), Title: ptr("x"), RemindDays: ptr(400)},
		{Kind: ptr(KindVaccine), Title: ptr("x"), Paper: ptr("../etc")},
		{Kind: ptr(KindVaccine), Title: ptr("x"), Notes: ptr(strings.Repeat("a", MaxNotes+1))},
	} {
		if _, err := s.AddEntry(mum, r.ID, in); err == nil {
			t.Errorf("accepted %+v", in)
		} else if _, ok := err.(*ValidationError); !ok {
			t.Errorf("not a validation error: %v", err)
		}
	}
	e, err := s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindAllergy), Title: ptr(" Peanuts\x00 "), Severity: ptr("severe"), Due: ptr("2030-01-01"), Time: ptr("10:00")})
	if err != nil {
		t.Fatal(err)
	}
	if e.Title != "Peanuts" || e.Due != "" || e.Time != "" || e.Severity != "severe" {
		t.Fatalf("entry %+v", e)
	}
}

func TestDueAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s, _ := Open(dir)
	today := time.Date(2026, 3, 1, 9, 0, 0, 0, time.Local)
	r, _ := s.Create(mum, "", RecordInput{Name: ptr("Léa")})
	_, _ = s.SetAccess(mum, r.ID, Access{Managers: []string{"dad"}}, "kid")
	boost, _ := s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindVaccine), Title: ptr("DTP"), Due: ptr("2026-03-10")})
	_, _ = s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindVaccine), Title: ptr("far"), Due: ptr("2026-06-10")})
	_, _ = s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindAppointment), Title: ptr("GP"), Date: ptr("2026-03-02")})
	_, _ = s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindAppointment), Title: ptr("later"), Date: ptr("2026-03-05")})
	_, _ = s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindCheckup), Title: ptr("eyes"), Due: ptr("2026-03-03"), Done: ptr(true)})
	_, _ = s.AddEntry(mum, r.ID, EntryInput{Kind: ptr(KindCheckup), Title: ptr("off"), Due: ptr("2026-03-03"), RemindDays: ptr(-1)})
	due := s.Due(today)
	if len(due) != 2 || due[0].Entry.Title != "GP" || due[1].Entry.Title != "DTP" || due[1].Days != 9 {
		t.Fatalf("due %+v", due)
	}
	if strings.Join(due[0].People, ",") != "mum,dad,kid" {
		t.Fatalf("people %v", due[0].People)
	}
	s.MarkReminded(r.ID, boost.ID, "2026-03-10")
	if len(s.Due(today)) != 1 {
		t.Fatal("reminded twice")
	}
	// A new date reminds again.
	_, _ = s.UpdateEntry(mum, r.ID, boost.ID, 0, EntryInput{Due: ptr("2026-03-12")})
	if len(s.Due(today)) != 2 {
		t.Fatal("new date not reminded")
	}
	// Files.
	f, err := s.AddFile(dad, r.ID, boost.ID, "../../scan.pdf", "application/pdf", strings.NewReader("%PDF-1"), 1<<20, nil)
	if err != nil || f.Name != "scan.pdf" {
		t.Fatalf("file %+v %v", f, err)
	}
	if _, err := s.AddFile(kid, r.ID, "", "x", "", strings.NewReader("x"), 1<<20, nil); !errors.Is(err, ErrReadOnly) {
		t.Errorf("reader adds a file: %v", err)
	}
	if _, err := s.AddFile(mum, r.ID, "nosuchentry0000", "x", "", strings.NewReader("x"), 1<<20, nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown entry: %v", err)
	}
	if _, err := s.AddFile(mum, r.ID, "", "x", "", strings.NewReader("toolarge"), 3, nil); err == nil {
		t.Error("too large accepted")
	}
	quota := func(owner string, add int64) error {
		if owner != "mum" {
			t.Errorf("quota of %s", owner)
		}
		return ErrQuota
	}
	if _, err := s.AddFile(dad, r.ID, "", "x", "", strings.NewReader("x"), 10, quota); !errors.Is(err, ErrQuota) {
		t.Errorf("quota: %v", err)
	}
	if fh, _, err := s.OpenFile(kid, r.ID, f.ID); err != nil {
		t.Errorf("reader opens: %v", err)
	} else {
		fh.Close()
	}
	if _, _, err := s.OpenFile(admin, r.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("admin opens: %v", err)
	}
	if s.Usage("mum") == 0 || s.Usage("dad") != 0 {
		t.Error("usage")
	}
	// Reopened from disk.
	s2, _ := Open(dir)
	r2, err := s2.Get(dad, r.ID)
	if err != nil || len(r2.Entries) != 6 || len(r2.Files) != 1 {
		t.Fatalf("reopened %+v %v", r2, err)
	}
	// Removing the entry removes its scan.
	if err := s2.RemoveEntry(mum, r.ID, boost.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, r.ID, "files", f.ID)); !os.IsNotExist(err) {
		t.Error("scan left behind")
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", fi.Mode().Perm())
	}
}

func TestForgetUserAndImport(t *testing.T) {
	s := open(t)
	a, _ := s.Create(mum, "", RecordInput{Name: ptr("Léa")})
	_, _ = s.SetAccess(mum, a.ID, Access{Managers: []string{"dad"}, Readers: []string{"gran"}}, "kid")
	b, _ := s.Create(mum, "mum", RecordInput{Name: ptr("Me")})
	s.ForgetUser("mum")
	if s.Has(b.ID) {
		t.Error("private record of a deleted account kept")
	}
	r, err := s.Get(dad, a.ID)
	if err != nil || r.Owner != "dad" || len(r.Access.Managers) != 0 {
		t.Fatalf("child's record not handed to the other parent: %+v %v", r, err)
	}
	s.ForgetUser("kid")
	if r, _ := s.Get(dad, a.ID); r.Account != "" {
		t.Error("account kept")
	}
	all := s.All()
	s2 := open(t)
	for _, r := range all {
		if err := s2.Import(r); err != nil {
			t.Fatal(err)
		}
		if err := s2.Import(r); err != nil {
			t.Fatal(err)
		}
	}
	if s2.Count() != 1 {
		t.Fatalf("count %d", s2.Count())
	}
	if err := s2.Import(Record{ID: "../x", Owner: "a", Name: "x"}); err == nil {
		t.Error("bad id imported")
	}
	if err := s2.Import(Record{ID: "0123456789abcdef", Owner: "a", Name: "x", Entries: []Entry{{ID: "0123456789abcdef", Kind: "bad", Title: "t"}}}); err == nil {
		t.Error("bad entry imported")
	}
}
