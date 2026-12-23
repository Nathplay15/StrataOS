package subscriptions

import (
	"bytes"
	"errors"
	"strings"
	"testing"
	"time"
)

func ptr[T any](v T) *T { return &v }

func day0(s string) time.Time {
	t, _ := time.ParseInLocation(time.DateOnly, s, time.Local)
	return t.Add(15 * time.Hour) // the time of the day does not matter
}

var (
	alice = Who{User: "alice", Groups: []string{"famille"}}
	bob   = Who{User: "bob", Groups: []string{"famille"}}
	carl  = Who{User: "carl"}
)

func TestNextRenewal(t *testing.T) {
	cases := []struct {
		period, anchor, ends, today, want string
	}{
		{Month, "2026-01-31", "", "2026-02-10", "2026-02-28"},
		{Month, "2026-01-31", "", "2026-03-01", "2026-03-31"},
		{Month, "2026-01-15", "", "2026-01-15", "2026-01-15"},
		{Month, "2026-05-15", "", "2026-01-01", "2026-05-15"}, // first payment to come
		{Year, "2020-03-01", "", "2026-03-02", "2027-03-01"},
		{Year, "2024-02-29", "", "2025-03-01", "2026-02-28"},
		{Quarter, "2026-01-10", "", "2026-04-11", "2026-07-10"},
		{Half, "2025-12-31", "", "2026-07-01", "2026-12-31"},
		{Week, "2026-01-05", "", "2026-01-06", "2026-01-12"},
		{Week, "2026-01-05", "", "2026-01-12", "2026-01-12"},
		{Month, "2026-01-10", "2026-03-01", "2026-02-11", ""}, // cancelled before the next one
		{Month, "2026-01-10", "2026-03-10", "2026-02-11", "2026-03-10"},
		{Month, "", "", "2026-02-11", ""},
	}
	for _, c := range cases {
		s := Sub{Period: c.period, Renewal: c.anchor, Ends: c.ends}
		if got := s.NextRenewal(day0(c.today)); got != c.want {
			t.Errorf("%s from %s on %s: %q, want %q", c.period, c.anchor, c.today, got, c.want)
		}
	}
}

func TestCosts(t *testing.T) {
	today := day0("2026-06-01")
	list := []Sub{
		{Price: 1399, Period: Month, Currency: "EUR"},                     // 13.99 a month
		{Price: 36000, Period: Year},                                      // 30 a month, EUR by default
		{Price: 500, Period: Week, Currency: "EUR"},                       // 260 a year
		{Price: 3000, Period: Quarter, Currency: "USD"},                   // 120 a year
		{Price: 9999, Period: Month, Currency: "EUR", Ends: "2026-05-31"}, // over: not counted
	}
	if m := list[0].Monthly(); m != 1399 {
		t.Fatalf("monthly %d", m)
	}
	if y := list[2].Yearly(); y != 26000 {
		t.Fatalf("weekly per year %d", y)
	}
	if m := list[2].Monthly(); m != 2167 {
		t.Fatalf("weekly per month %d", m)
	}
	tot := Totals(list, today)
	if len(tot) != 2 || tot[0].Currency != "EUR" || tot[0].Count != 3 || tot[0].Yearly != 1399*12+36000+26000 || tot[0].Monthly != (1399*12+36000+26000+6)/12 {
		t.Fatalf("totals %+v", tot)
	}
	if tot[1].Currency != "USD" || tot[1].Monthly != 1000 {
		t.Fatalf("usd %+v", tot[1])
	}
}

func TestStoreAccess(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := db.Create(alice, Input{Name: ptr("  Netflix\x00 "), Category: ptr("video"), Price: ptr[int64](1399), Currency: ptr("eur"), Renewal: ptr("2026-01-05")})
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Netflix" || s.Currency != "EUR" || s.Period != Month || s.Rev != 1 {
		t.Fatalf("created %+v", s)
	}
	for _, in := range []Input{
		{Name: ptr("")},
		{Name: ptr("x"), Period: ptr("day")},
		{Name: ptr("x"), Category: ptr("<b>")},
		{Name: ptr("x"), Price: ptr[int64](-1)},
		{Name: ptr("x"), Currency: ptr("euro")},
		{Name: ptr("x"), Renewal: ptr("2026-02-30")},
		{Name: ptr("x"), RemindDays: ptr(400)},
		{Name: ptr("x"), URL: ptr("javascript:alert(1)")},
		{Name: ptr("x"), URL: ptr("https://a.example/\"><script>")},
		{Name: ptr(strings.Repeat("a", MaxName+1))},
	} {
		var ve *ValidationError
		if _, err := db.Create(alice, in); !errors.As(err, &ve) {
			t.Errorf("%+v: %v, want a refusal", in, err)
		}
	}
	if x, err := db.Create(alice, Input{Name: ptr("Box"), URL: ptr("www.example.com/account")}); err != nil || x.URL != "https://www.example.com/account" {
		t.Fatalf("url %q %v", x.URL, err)
	}

	// Private.
	for _, w := range []Who{bob, carl, {}} {
		if _, err := db.Get(w, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s reads: %v", w.User, err)
		}
		if _, err := db.Update(w, s.ID, 0, Input{Name: ptr("x")}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s updates: %v", w.User, err)
		}
		if err := db.Delete(w, s.ID); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s deletes: %v", w.User, err)
		}
		if _, err := db.SetShare(w, s.ID, Share{Users: []string{w.User}}); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s shares: %v", w.User, err)
		}
		if len(db.List(w)) != 0 {
			t.Errorf("%s lists it", w.User)
		}
	}

	// Shared with a group, read only.
	if _, err := db.SetShare(alice, s.ID, Share{Groups: []string{"famille"}, Users: []string{"alice", " "}}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get(bob, s.ID); err != nil {
		t.Fatalf("bob in the group: %v", err)
	}
	if _, err := db.Get(carl, s.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("carl not in the group: %v", err)
	}
	if _, err := db.Update(bob, s.ID, 0, Input{Price: ptr[int64](1)}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read only: %v", err)
	}
	// With editing: bob changes, not deletes nor shares.
	x, _ := db.SetShare(alice, s.ID, Share{Groups: []string{"famille"}, Edit: true})
	if len(x.Share.Users) != 0 {
		t.Fatalf("the owner is not in her own share: %+v", x.Share)
	}
	up, err := db.Update(bob, s.ID, x.Rev, Input{Price: ptr[int64](1799)})
	if err != nil || up.Price != 1799 || up.UpdatedBy != "bob" {
		t.Fatalf("bob edits: %+v %v", up, err)
	}
	if _, err := db.Update(alice, s.ID, x.Rev, Input{Price: ptr[int64](1)}); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale revision: %v", err)
	}
	if err := db.Delete(bob, s.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob deletes: %v", err)
	}
	if _, err := db.SetShare(bob, s.ID, Share{}); !errors.Is(err, ErrOwner) {
		t.Fatalf("bob shares: %v", err)
	}

	// Kept on disk.
	db2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := db2.Get(bob, s.ID); err != nil || got.Price != 1799 || !got.Share.Edit {
		t.Fatalf("reopened: %+v %v", got, err)
	}

	// An account deleted: its subscriptions go, it leaves the shares.
	b, _ := db2.Create(bob, Input{Name: ptr("Spotify")})
	_, _ = db2.SetShare(bob, b.ID, Share{Users: []string{"alice"}, Edit: true})
	_, _ = db2.SetShare(alice, s.ID, Share{Users: []string{"bob"}, Edit: true})
	db2.ForgetUser("bob")
	if db2.Has(b.ID) {
		t.Fatal("bob's subscription kept")
	}
	if got, _ := db2.Get(alice, s.ID); len(got.Share.Users) != 0 || got.Share.Edit {
		t.Fatalf("bob still in the share: %+v", got.Share)
	}
	if err := db2.Delete(alice, s.ID); err != nil || db2.Has(s.ID) {
		t.Fatalf("delete: %v", err)
	}
}

func TestDueDefaults(t *testing.T) {
	db, _ := Open(t.TempDir())
	today := day0("2026-03-01")
	ins, _ := db.Create(alice, Input{Name: ptr("Assurance"), Period: ptr(Year), Renewal: ptr("2025-03-20")})
	box, _ := db.Create(alice, Input{Name: ptr("Box"), Renewal: ptr("2025-01-03"), CommitmentEnd: ptr("2026-03-25")})
	box2, _ := db.Create(alice, Input{Name: ptr("Box 2"), Renewal: ptr("2025-01-03"), RemindDays: ptr(3)})
	_, _ = db.Create(alice, Input{Name: ptr("Silencieux"), Period: ptr(Year), Renewal: ptr("2025-03-10"), RemindDays: ptr(-1), CommitmentEnd: ptr("2026-03-05")})
	_, _ = db.Create(alice, Input{Name: ptr("Résilié"), Period: ptr(Year), Renewal: ptr("2025-03-10"), Ends: ptr("2026-03-09")})
	_, _ = db.Create(alice, Input{Name: ptr("Mensuel"), Renewal: ptr("2025-01-02")})
	_, _ = db.Create(alice, Input{Name: ptr("Loin"), Period: ptr(Year), Renewal: ptr("2025-06-01")})

	due := db.Due(today)
	got := map[string]Reminder{}
	for _, r := range due {
		got[r.Sub.Name+"/"+r.Kind] = r
	}
	want := map[string]struct {
		id, day string
		days    int
	}{
		"Box 2/renewal":     {box2.ID, "2026-03-03", 2},
		"Assurance/renewal": {ins.ID, "2026-03-20", 19},
		"Box/commitment":    {box.ID, "2026-03-25", 24},
	}
	if len(got) != len(want) {
		t.Fatalf("due: %+v", got)
	}
	for k, w := range want {
		r, ok := got[k]
		if !ok || r.Sub.ID != w.id || r.Day != w.day || r.Days != w.days {
			t.Errorf("%s: %+v, want %+v", k, r, w)
		}
	}
	for _, r := range due {
		db.MarkReminded(r)
	}
	if again := db.Due(today); len(again) != 0 {
		t.Fatalf("reminded twice: %+v", again)
	}
	// The next renewal of the insurance, a year later, is reminded again.
	if next := db.Due(day0("2027-03-01")); len(next) != 2 { // the insurance and Box 2 (its March renewal)
		t.Fatalf("next year: %+v", next)
	}
}

func TestImportAndCSV(t *testing.T) {
	db, _ := Open(t.TempDir())
	today := day0("2026-03-01")
	s, _ := db.Create(alice, Input{Name: ptr("=HYPERLINK(\"x\")"), Category: ptr("video"), Price: ptr[int64](1399), Renewal: ptr("2026-01-05"), PaidWith: ptr("Carte")})
	other, _ := Open(t.TempDir())
	if err := other.Import(s); err != nil || !other.Has(s.ID) {
		t.Fatalf("import: %v", err)
	}
	if err := other.Import(Sub{ID: "zz", Owner: "alice", Name: "x"}); err == nil {
		t.Fatal("bad id imported")
	}
	if err := other.Import(Sub{ID: "0123456789abcdef", Owner: "alice", Name: "x", Period: "day"}); err == nil {
		t.Fatal("bad period imported")
	}
	if err := other.Import(Sub{ID: "0123456789abcdee", Owner: "alice", Name: "y", URL: "javascript:alert(1)"}); err != nil {
		t.Fatal(err)
	}
	if x, _ := other.Get(alice, "0123456789abcdee"); x.URL != "" || x.Period != Month {
		t.Fatalf("imported %+v", x)
	}

	var b bytes.Buffer
	if err := WriteCSV(&b, db.List(alice), today, nil); err != nil {
		t.Fatal(err)
	}
	out := strings.TrimPrefix(b.String(), "\ufeff")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Name,Category,Price") {
		t.Fatalf("csv:\n%s", out)
	}
	if !strings.HasPrefix(lines[1], `"'=HYPERLINK(""x"")",Video streaming,13.99,EUR,Every month,13.99,167.88,2026-03-05,`) {
		t.Fatalf("row: %s", lines[1])
	}
	if FormatMoney(123456, "EUR", "fr") != "1 234,56 €" || FormatMoney(1399, "USD", "en") != "$13.99" {
		t.Fatalf("money %q %q", FormatMoney(123456, "EUR", "fr"), FormatMoney(1399, "USD", "en"))
	}
}
