package upkeep

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC) }
	return s
}

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	carl  = Who{User: "carl"}
)

func date(s string) time.Time { t, _ := time.Parse(time.DateOnly, s); return t }

func TestAccess(t *testing.T) {
	s := newStore(t)
	a, err := s.Create(alice, AssetInput{Kind: "car", Name: "Clio", Plate: "AB-123-CD"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob reads a private asset: %v", err)
	}
	if len(s.List(bob)) != 0 {
		t.Fatal("bob lists alice's asset")
	}
	if _, _, err := s.AddEvent(bob, a.ID, EventInput{Date: "2026-01-02", Title: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob adds to a private asset: %v", err)
	}
	// Shared read only with the group.
	if _, err := s.SetShare(alice, a.ID, Share{Groups: []string{"famille"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get(bob, a.ID); err != nil {
		t.Fatalf("bob in the group: %v", err)
	}
	if _, err := s.Get(carl, a.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl: %v", err)
	}
	if _, _, err := s.AddEvent(bob, a.ID, EventInput{Date: "2026-01-02", Title: "x"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only: %v", err)
	}
	if _, err := s.SetShare(bob, a.ID, Share{Users: []string{"carl"}}); !errors.Is(err, ErrReadOnly) && !errors.Is(err, ErrOwner) {
		t.Fatalf("bob reshares: %v", err)
	}
	// With editing: bob adds, cannot share or delete.
	if _, err := s.SetShare(alice, a.ID, Share{Groups: []string{"famille"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddEvent(bob, a.ID, EventInput{Date: "2026-01-02", Title: "Pneus"}); err != nil {
		t.Fatalf("bob edits: %v", err)
	}
	if _, err := s.SetShare(bob, a.ID, Share{Users: []string{"carl"}}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob reshares: %v", err)
	}
	if err := s.Delete(bob, a.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}
	// Made private again: the edit right goes too.
	b, _ := s.SetShare(alice, a.ID, Share{Edit: true})
	if b.Share.Edit || b.Shared() {
		t.Fatalf("private keeps edit: %+v", b.Share)
	}
	if err := s.Delete(alice, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Dir(), a.ID)); !os.IsNotExist(err) {
		t.Fatal("folder left after delete")
	}
}

func TestValidation(t *testing.T) {
	s := newStore(t)
	bad := []AssetInput{
		{Kind: "rocket", Name: "x"},
		{Kind: "car", Name: ""},
		{Kind: "car", Name: strings.Repeat("é", MaxName+1)},
		{Kind: "car", Name: "x", Year: 1800},
		{Kind: "car", Name: "x", Since: "2026-13-01"},
		{Kind: "car", Name: "x", Notes: strings.Repeat("a", MaxNotes+1)},
	}
	for _, in := range bad {
		var ve *ValidationError
		if _, err := s.Create(alice, in, nil); !errors.As(err, &ve) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	a, _ := s.Create(alice, AssetInput{Kind: "boiler", Name: " Chaudière\x00\n gaz "}, nil)
	if a.Name != "Chaudière  gaz" {
		t.Fatalf("name not cleaned: %q", a.Name)
	}
	for _, in := range []EventInput{
		{Date: "", Title: "x"}, {Date: "2026-01-01"}, {Date: "2026-01-01", Title: "x", Cost: -1},
		{Date: "2026-01-01", Title: "x", Km: -5}, {Date: "2026-01-01", Title: "x", Task: "nope"},
		{Date: "1900-01-01", Title: "x"},
	} {
		if _, _, err := s.AddEvent(alice, a.ID, in); err == nil {
			t.Errorf("event %+v accepted", in)
		}
	}
	if _, err := s.AddTask(alice, a.ID, TaskInput{Title: "Entretien"}); err == nil {
		t.Error("task without interval accepted")
	}
	if _, err := s.AddReading(alice, a.ID, Reading{Date: "2026-01-01", Km: 10}); err == nil {
		t.Error("mileage on a boiler accepted")
	}
}

func TestDueByMonths(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "boiler", Name: "Chaudière"}, nil)
	a, _ = s.AddTask(alice, a.ID, TaskInput{Title: "Entretien annuel", Months: 12})
	tid := a.Tasks[0].ID
	now := date("2026-06-01")
	if d := a.DueOf(&a.Tasks[0], now); d.Status != StatusUnknown {
		t.Fatalf("never done: %+v", d)
	}
	a, _, _ = s.AddEvent(alice, a.ID, EventInput{Date: "2025-06-20", Task: tid, Cost: 12000})
	if a.Events[0].Title != "Entretien annuel" {
		t.Fatalf("title from the task: %q", a.Events[0].Title)
	}
	d := a.DueOf(&a.Tasks[0], now)
	if d.Date != "2026-06-20" || *d.Days != 19 || d.Status != StatusSoon {
		t.Fatalf("due: %+v days %v", d, *d.Days)
	}
	if d := a.DueOf(&a.Tasks[0], date("2026-07-01")); d.Status != StatusOverdue {
		t.Fatalf("late: %+v", d)
	}
	if d := a.DueOf(&a.Tasks[0], date("2026-01-01")); d.Status != StatusOK {
		t.Fatalf("ok: %+v", d)
	}
	// End of month stays in the month.
	if got := addMonths(date("2025-01-31"), 1).Format(time.DateOnly); got != "2025-02-28" {
		t.Fatalf("31 Jan + 1 month = %s", got)
	}
	c := a.CostsOf(now)
	if c.Total != 12000 || c.ThisYear != 0 || c.ByYear["2025"] != 12000 {
		t.Fatalf("costs: %+v", c)
	}
}

func TestDueFixedDate(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "car", Name: "Neuve"}, nil)
	// First MOT of a new car: a fixed date, then every 2 years.
	a, _ = s.AddTask(alice, a.ID, TaskInput{Title: "Contrôle technique", Months: 24, DueDate: "2026-06-10"})
	tid := a.Tasks[0].ID
	if d := a.DueOf(&a.Tasks[0], date("2026-06-01")); d.Date != "2026-06-10" || d.Status != StatusSoon {
		t.Fatalf("fixed date: %+v", d)
	}
	a, _, _ = s.AddEvent(alice, a.ID, EventInput{Date: "2026-06-08", Task: tid, Km: 12000})
	if a.Tasks[0].DueDate != "" {
		t.Fatal("fixed date kept once done")
	}
	if d := a.DueOf(&a.Tasks[0], date("2026-06-09")); d.Date != "2028-06-08" || d.Status != StatusOK {
		t.Fatalf("after the first MOT: %+v", d)
	}
}

func TestDueByKm(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "car", Name: "Clio"}, nil)
	a, _ = s.AddTask(alice, a.ID, TaskInput{Title: "Vidange", Months: 12, Km: 15000, LastDate: "2026-01-01", LastKm: 50000})
	// 1,000 km a month.
	_, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-01-01", Km: 50000})
	a, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-05-01", Km: 54000})
	if km, d := a.Mileage(); km != 54000 || d != "2026-05-01" {
		t.Fatalf("mileage %d %s", km, d)
	}
	if p := a.KmPerYear(); p < 12000 || p > 12200 {
		t.Fatalf("pace %d", p)
	}
	d := a.DueOf(&a.Tasks[0], date("2026-05-01"))
	if d.Km != 65000 || *d.KmLeft != 11000 || d.KmDate != "2027-03-27" || d.Date != "2027-01-01" || *d.Days != 245 {
		t.Fatalf("by km: %+v", d)
	}
	if d.Status != StatusOK {
		t.Fatalf("status: %+v", d)
	}
	// 800 km left: soon, whatever the pace.
	a, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-05-02", Km: 64200})
	if d := a.DueOf(&a.Tasks[0], date("2026-05-02")); d.Status != StatusSoon {
		t.Fatalf("800 km left: %+v", d)
	}
	a, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-05-03", Km: 65100})
	if d := a.DueOf(&a.Tasks[0], date("2026-05-03")); d.Status != StatusOverdue {
		t.Fatalf("past the mileage: %+v", d)
	}
	// Same day replaces.
	a, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-05-03", Km: 65000})
	if len(a.Readings) != 4 {
		t.Fatalf("readings %v", a.Readings)
	}
}

func TestReminders(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "chimney", Name: "Cheminée"}, nil)
	a, _ = s.AddTask(alice, a.ID, TaskInput{Title: "Ramonage", Months: 12, LastDate: "2025-06-15"})
	now := date("2026-06-01")
	rs := s.Reminders(now)
	if len(rs) != 1 || rs[0].Due.Title != "Ramonage" {
		t.Fatalf("reminders: %+v", rs)
	}
	s.MarkReminded(a.ID, a.Tasks[0].ID, rs[0].Due.Key())
	if rs := s.Reminders(now); len(rs) != 0 {
		t.Fatalf("reminded twice: %+v", rs)
	}
	// Done: the next occurrence is reminded again next year.
	_, _, _ = s.AddEvent(alice, a.ID, EventInput{Date: "2026-06-10", Task: a.Tasks[0].ID})
	if rs := s.Reminders(date("2027-05-20")); len(rs) != 1 {
		t.Fatalf("next year: %+v", rs)
	}
	// Reloaded from disk: the mark is kept.
	s2, _ := Open(s.Dir())
	if rs := s2.Reminders(now); len(rs) != 0 {
		t.Fatalf("after reload: %+v", rs)
	}
}

func TestFilesQuotaForget(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "appliance", Name: "Lave-linge"}, nil)
	a, e, _ := s.AddEvent(alice, a.ID, EventInput{Date: "2026-02-01", Title: "Réparation", Cost: 8900})
	f, err := s.AddFile(alice, a.ID, e.ID, "../../facture.pdf", "application/pdf", strings.NewReader("%PDF-1.4"), 1<<20, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Name != "facture.pdf" || f.Event != e.ID || f.Size != 8 {
		t.Fatalf("file: %+v", f)
	}
	if _, err := s.AddFile(alice, a.ID, "", "big", "", strings.NewReader(strings.Repeat("x", 2048)), 1024, nil); err == nil {
		t.Fatal("too large accepted")
	}
	quota := func(add int64) error { return ErrQuota }
	if _, err := s.AddFile(alice, a.ID, "", "x", "", strings.NewReader("abc"), 1024, quota); !errors.Is(err, ErrQuota) {
		t.Fatalf("quota: %v", err)
	}
	if _, _, err := s.OpenFile(carl, a.ID, f.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl opens: %v", err)
	}
	fh, _, err := s.OpenFile(alice, a.ID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	fh.Close()
	if u := s.Usage("alice"); u < 8 {
		t.Fatalf("usage %d", u)
	}
	if left, _ := os.ReadDir(filepath.Join(s.Dir(), "tmp")); len(left) != 0 {
		t.Fatalf("temporary files left: %v", left)
	}
	// Deleting the event keeps its invoice with the asset.
	a, _ = s.DeleteEvent(alice, a.ID, e.ID)
	if len(a.Files) != 1 || a.Files[0].Event != "" {
		t.Fatalf("files after event delete: %+v", a.Files)
	}
	// An account removed: its assets go, it leaves the others' shares.
	b, _ := s.Create(bob, AssetInput{Kind: "car", Name: "Bob's"}, nil)
	_, _ = s.SetShare(bob, b.ID, Share{Users: []string{"alice"}, Edit: true})
	s.ForgetUser("alice")
	if s.Has(a.ID) {
		t.Fatal("alice's asset kept")
	}
	if got, _ := s.Get(bob, b.ID); got.Shared() || got.Share.Edit {
		t.Fatalf("share kept: %+v", got.Share)
	}
}

func TestImport(t *testing.T) {
	s := newStore(t)
	a, _ := s.Create(alice, AssetInput{Kind: "car", Name: "Clio"}, nil)
	a, _ = s.AddTask(alice, a.ID, TaskInput{Title: "Révision", Months: 12})
	a, _, _ = s.AddEvent(alice, a.ID, EventInput{Date: "2026-01-02", Task: a.Tasks[0].ID, Km: 1000, Cost: 25000})
	a, _ = s.AddReading(alice, a.ID, Reading{Date: "2026-03-01", Km: 3000})
	all := s.All()
	s2 := newStore(t)
	if err := s2.Import(all[0]); err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get(alice, a.ID)
	if err != nil || len(got.Events) != 1 || got.Events[0].Task != a.Tasks[0].ID || len(got.Readings) != 1 {
		t.Fatalf("imported: %+v %v", got, err)
	}
	bad := all[0]
	bad.ID = "../x"
	if err := s2.Import(bad); err == nil {
		t.Fatal("bad id imported")
	}
	bad = all[0]
	bad.ID = "0123456789abcdef"
	bad.Events = []Event{{ID: "0123456789abcdef", Date: "x", Title: "t"}}
	if err := s2.Import(bad); err == nil {
		t.Fatal("bad event imported")
	}
}
