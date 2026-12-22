package pets

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestAddRepeat(t *testing.T) {
	cases := []struct {
		day  string
		r    Repeat
		want string
	}{
		{"2026-01-31", Repeat{1, "month"}, "2026-02-28"},
		{"2028-01-31", Repeat{1, "month"}, "2028-02-29"},
		{"2026-11-15", Repeat{3, "month"}, "2027-02-15"},
		{"2026-12-30", Repeat{2, "week"}, "2027-01-13"},
		{"2026-12-30", Repeat{3, "day"}, "2027-01-02"},
		{"2026-12-30", Repeat{}, "2026-12-30"},
	}
	for _, c := range cases {
		if got := AddRepeat(c.day, c.r); got != c.want {
			t.Errorf("AddRepeat(%s, %v) = %s, want %s", c.day, c.r, got, c.want)
		}
	}
	if got := NextAfter("2026-01-01", Repeat{1, "week"}, "2026-01-20"); got != "2026-01-22" {
		t.Errorf("NextAfter = %s", got)
	}
}

func TestChecks(t *testing.T) {
	if _, err := CheckRepeat(Repeat{5, "year"}); !errors.Is(err, ErrInvalid) {
		t.Error("unit year accepted")
	}
	if _, err := CheckRepeat(Repeat{400, "day"}); err == nil {
		t.Error("400 days accepted")
	}
	if r, err := CheckRepeat(Repeat{0, "junk"}); err != nil || r != (Repeat{}) {
		t.Error("once refused")
	}
	if _, err := CheckDay("2026-02-30", false); err == nil {
		t.Error("bad day accepted")
	}
	if d, err := CheckDay("", true); err != nil || d != "" {
		t.Error("optional day refused")
	}
	if _, err := CheckKg(-1); err == nil {
		t.Error("negative weight accepted")
	}
	if kg, _ := CheckKg(4.12345); kg != 4.123 {
		t.Errorf("kg rounded to %v", kg)
	}
	if _, err := CheckTime("25:00"); err == nil {
		t.Error("bad time accepted")
	}
	s, err := CleanText("  Rex‮\x00 le\nchien ", MaxName, false, false)
	if err != nil || s != "Rex le chien" {
		t.Errorf("CleanText = %q, %v", s, err)
	}
	if s, _ := CleanText("a\r\nb", MaxText, false, true); s != "a\nb" {
		t.Errorf("multiline = %q", s)
	}
	if _, err := CleanText("   ", MaxName, false, false); err == nil {
		t.Error("empty name accepted")
	}
}

func TestShareAndAccess(t *testing.T) {
	exists := func(u string) bool { return u == "marie" || u == "bob" }
	sh, err := CheckShare(Share{Mode: SharePeople, Users: []string{"marie", "alice", "marie"}}, "alice", exists, nil)
	if err != nil || len(sh.Users) != 1 || sh.Users[0] != "marie" {
		t.Fatalf("share = %+v, %v", sh, err)
	}
	if _, err := CheckShare(Share{Mode: SharePeople, Users: []string{"ghost"}}, "alice", exists, nil); err == nil {
		t.Error("unknown account accepted")
	}
	if _, err := CheckShare(Share{Mode: ShareGroup, Group: "travail"}, "alice", exists, []string{"famille"}); err == nil {
		t.Error("group of others accepted")
	}
	groups := func(u string) []string {
		if u == "marie" {
			return []string{"famille"}
		}
		return nil
	}
	p := &Pet{Owner: "alice", Share: Share{Mode: ShareGroup, Group: "famille"}}
	if !p.Access("alice", groups) || !p.Access("marie", groups) || p.Access("bob", groups) || p.Access("", groups) {
		t.Error("group access wrong")
	}
	p.Share = Share{Mode: SharePrivate}
	if p.Access("marie", groups) {
		t.Error("private pet seen")
	}
}

func TestCareAndReminders(t *testing.T) {
	p := &Pet{
		Vaccines: []*Vaccine{
			{ID: "v1", Name: "Rage", Date: "2025-03-01", Next: "2026-03-01"},
			{ID: "v2", Name: "rage", Date: "2026-03-02", Next: "2027-03-02"},
			{ID: "v3", Name: "CHPPi", Date: "2026-01-10", Next: "2027-01-10"},
		},
		Treatments: []*Treatment{
			{ID: "t1", Name: "Vermifuge", Dose: "1 cp", Repeat: Repeat{3, "month"}, Next: "2027-01-05"},
			{ID: "t2", Name: "Antibio", Repeat: Repeat{1, "day"}, Next: "2027-01-05", Until: "2027-01-06"},
		},
		Reminders: []*Reminder{{ID: "r1", Text: "Toilettage", Due: "2027-01-05", Repeat: Repeat{1, "month"}}},
	}
	cur := CurrentVaccines(p)
	if len(cur) != 2 || cur[1].ID != "v2" {
		t.Fatalf("current vaccines = %+v", cur)
	}
	due := DueItems(p)
	if len(due) != 5 || due[0].Date != "2027-01-05" || due[len(due)-1].ID != "v2" {
		t.Fatalf("due = %+v", due)
	}

	// Booster: announced a week before, at 9:00; once.
	at := func(s string) time.Time { d, _ := time.ParseInLocation("2006-01-02 15:04", s, time.Local); return d }
	if got := RemindNow(p, at("2027-01-03 08:59")); len(got) != 0 {
		t.Fatalf("early reminders: %+v", got)
	}
	if got := RemindNow(p, at("2027-01-03 09:00")); len(got) != 1 || got[0].ID != "v3" {
		t.Fatalf("booster reminder: %+v", got)
	}
	if got := RemindNow(p, at("2027-01-04 10:00")); len(got) != 0 {
		t.Fatalf("booster reminded twice: %+v", got)
	}
	if got := RemindNow(p, at("2027-01-05 12:00")); len(got) != 3 {
		t.Fatalf("day reminders: %+v", got)
	}
	// After the day, nothing more is sent (a NAS off for a week does not
	// send old reminders).
	p.Reminders[0].Reminded = ""
	if got := RemindNow(p, at("2027-01-06 00:01")); len(got) != 0 {
		t.Fatalf("late reminder sent: %+v", got)
	}

	// Given: next time one repetition later; past its last day, finished.
	now := time.Now()
	Given(p.Treatments[0], "marie", "2027-01-06", now)
	if p.Treatments[0].Next != "2027-04-06" || p.Treatments[0].LastBy != "marie" || p.Treatments[0].Reminded != "" {
		t.Fatalf("given: %+v", p.Treatments[0])
	}
	Given(p.Treatments[1], "marie", "2027-01-06", now)
	if p.Treatments[1].Next != "" {
		t.Fatalf("finished treatment still due: %+v", p.Treatments[1])
	}
	ReminderDone(p.Reminders[0], "2027-02-10")
	if p.Reminders[0].Due != "2027-03-05" || p.Reminders[0].Done {
		t.Fatalf("repeating reminder: %+v", p.Reminders[0])
	}
	once := &Reminder{Due: "2027-01-01"}
	ReminderDone(once, "2027-01-02")
	if !once.Done {
		t.Fatal("reminder once not done")
	}
}

func TestWeights(t *testing.T) {
	p := &Pet{}
	_ = SetWeight(p, Weight{"2026-05-01", 10})
	_ = SetWeight(p, Weight{"2026-01-01", 8})
	_ = SetWeight(p, Weight{"2026-05-01", 11})
	if len(p.Weights) != 2 || p.Weights[0].Date != "2026-01-01" || p.Weights[1].Kg != 11 {
		t.Fatalf("weights = %+v", p.Weights)
	}
}

func TestStoreAndForget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pets", "pets.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = s.Update(func(d *Data) ([]string, error) {
		d.Pets = append(d.Pets,
			&Pet{ID: "a", Owner: "alice", Name: "Rex", Photo: "a.jpg", Vaccines: []*Vaccine{{ID: "v", Name: "Rage"}}},
			&Pet{ID: "b", Owner: "bob", Name: "Mimi", Share: Share{Mode: SharePeople, Users: []string{"alice"}}})
		return []string{"a", "b"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A failing update changes nothing.
	_ = s.Update(func(d *Data) ([]string, error) {
		d.Pets = nil
		return nil, Invalid("no")
	})
	s2, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	s2.Read(func(d *Data) { n = len(d.Pets) })
	if n != 2 {
		t.Fatalf("reopened: %d pets", n)
	}
	var photos []string
	_ = s2.Update(func(d *Data) ([]string, error) {
		photos = ForgetUser(d, "alice")
		return nil, nil
	})
	s2.Read(func(d *Data) {
		if len(d.Pets) != 1 || d.Pets[0].Share.Mode != SharePrivate {
			t.Fatalf("after forget: %+v", d.Pets)
		}
	})
	if len(photos) != 1 || photos[0] != "a.jpg" {
		t.Fatalf("photos = %v", photos)
	}
	if !SameToken("abc", "abc") || SameToken("", "") || SameToken("abc", "abd") {
		t.Fatal("SameToken")
	}
}
