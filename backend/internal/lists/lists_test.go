package lists

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func day(s string) time.Time {
	d, err := ParseDay(s)
	if err != nil {
		panic(err)
	}
	return d
}

func TestNext(t *testing.T) {
	cases := []struct {
		from string
		r    Repeat
		want string
	}{
		{"2026-12-22", Repeat{Unit: "day", Every: 1}, "2026-12-23"},
		{"2026-12-31", Repeat{Unit: "day", Every: 3}, "2027-01-03"},
		// Every Tuesday (2026-12-22 is a Tuesday).
		{"2026-12-22", Repeat{Unit: "week", Every: 1, Days: []int{2}}, "2026-12-29"},
		{"2026-12-22", Repeat{Unit: "week", Every: 1}, "2026-12-29"},
		// Tuesday and Thursday, every other week.
		{"2026-12-22", Repeat{Unit: "week", Every: 2, Days: []int{2, 4}}, "2026-12-24"},
		{"2026-12-24", Repeat{Unit: "week", Every: 2, Days: []int{2, 4}}, "2027-01-05"},
		// Sunday belongs to the week starting the Monday before.
		{"2026-12-27", Repeat{Unit: "week", Every: 2, Days: []int{0, 1}}, "2027-01-04"},
		// Monthly on the 31st: the last day of shorter months, back to the 31st after.
		{"2027-01-31", Repeat{Unit: "month", Every: 1, MonthDay: 31}, "2027-02-28"},
		{"2027-02-28", Repeat{Unit: "month", Every: 1, MonthDay: 31}, "2027-03-31"},
		{"2026-11-15", Repeat{Unit: "month", Every: 2, MonthDay: 15}, "2027-01-15"},
	}
	for _, c := range cases {
		if got := Next(day(c.from), c.r).Format(DateLayout); got != c.want {
			t.Errorf("Next(%s, %+v) = %s, want %s", c.from, c.r, got, c.want)
		}
	}
}

func TestCompleteRepeating(t *testing.T) {
	// "Take the bins out every Tuesday", done late on Thursday: next Tuesday.
	it := &Item{Text: "Bins", Due: "2026-12-15", Repeat: &Repeat{Unit: "week", Every: 1, Days: []int{2}}, Reminded: "2026-12-15 "}
	now := time.Date(2026, 12, 24, 19, 0, 0, 0, time.Local)
	Complete(it, "marie", now)
	if it.Done || it.Due != "2026-12-29" || it.LastDoneBy != "marie" || it.Reminded != "" {
		t.Fatalf("late: %+v", it)
	}
	// Done early (Monday for Tuesday): the Tuesday after.
	it.Due = "2026-12-29"
	Complete(it, "paul", time.Date(2026, 12, 28, 9, 0, 0, 0, time.Local))
	if it.Due != "2027-01-05" {
		t.Fatalf("early: %s", it.Due)
	}
	// A plain item stays checked.
	p := &Item{Text: "Milk"}
	Complete(p, "paul", now)
	if !p.Done || p.DoneBy != "paul" {
		t.Fatalf("plain: %+v", p)
	}
}

func TestCheckTask(t *testing.T) {
	bad := []Item{
		{Time: "10:00"},
		{Remind: true},
		{Due: "2026-13-01"},
		{Due: "2026-12-22", Time: "25:00"},
		{Due: "2026-12-22", Repeat: &Repeat{Unit: "year"}},
		{Due: "2026-12-22", Repeat: &Repeat{Unit: "week", Days: []int{7}}},
		{Due: "2026-12-22", Repeat: &Repeat{Unit: "day", Every: 1000}},
	}
	for _, it := range bad {
		if err := CheckTask(&it); !errors.Is(err, ErrInvalid) {
			t.Errorf("CheckTask(%+v) = %v, want invalid", it, err)
		}
	}
	it := Item{Due: "2026-12-31", Repeat: &Repeat{Unit: "month"}}
	if err := CheckTask(&it); err != nil || it.Repeat.MonthDay != 31 || it.Repeat.Every != 1 {
		t.Fatalf("monthly: %v %+v", err, it.Repeat)
	}
	w := Item{Due: "2026-12-31", Repeat: &Repeat{Unit: "week", Days: []int{4, 2, 2}}}
	if err := CheckTask(&w); err != nil || len(w.Repeat.Days) != 2 || w.Repeat.Days[0] != 2 {
		t.Fatalf("weekly: %v %+v", err, w.Repeat)
	}
}

func TestReminderDue(t *testing.T) {
	it := &Item{Due: "2026-12-22", Time: "19:30", Remind: true}
	if ReminderDue(it, time.Date(2026, 12, 22, 19, 29, 0, 0, time.Local)) {
		t.Fatal("before the time")
	}
	at := time.Date(2026, 12, 22, 19, 30, 0, 0, time.Local)
	if !ReminderDue(it, at) {
		t.Fatal("at the time")
	}
	it.Reminded = OccurrenceKey(it)
	if ReminderDue(it, at) {
		t.Fatal("sent twice")
	}
	it.Reminded = ""
	if ReminderDue(it, at.Add(25*time.Hour)) {
		t.Fatal("more than a day late")
	}
	// Without a time: in the morning.
	m := &Item{Due: "2026-12-22", Remind: true}
	if ReminderDue(m, time.Date(2026, 12, 22, 7, 59, 0, 0, time.Local)) || !ReminderDue(m, time.Date(2026, 12, 22, 8, 0, 0, 0, time.Local)) {
		t.Fatal("default time")
	}
	m.Done = true
	if ReminderDue(m, time.Date(2026, 12, 22, 9, 0, 0, 0, time.Local)) {
		t.Fatal("done")
	}
}

func TestAccessAndShare(t *testing.T) {
	groups := func(u string) []string {
		if u == "marie" {
			return []string{"famille"}
		}
		return nil
	}
	l := &List{Owner: "alice", Share: Share{Mode: SharePrivate}}
	if !l.Access("alice", groups) || l.Access("marie", groups) || l.Access("", groups) {
		t.Fatal("private")
	}
	l.Share = Share{Mode: SharePeople, Users: []string{"bob"}}
	if !l.Access("bob", groups) || l.Access("marie", groups) {
		t.Fatal("people")
	}
	l.Share = Share{Mode: ShareGroup, Group: "famille"}
	if !l.Access("marie", groups) || l.Access("bob", groups) {
		t.Fatal("group")
	}
	l.Share = Share{Mode: ShareAll}
	if !l.Access("bob", groups) {
		t.Fatal("all")
	}

	exists := func(u string) bool { return u == "bob" || u == "marie" || u == "alice" }
	sh, err := CheckShare(Share{Mode: SharePeople, Users: []string{"marie", "alice", "bob", "marie", " "}}, "alice", exists, nil)
	if err != nil || strings.Join(sh.Users, ",") != "bob,marie" {
		t.Fatalf("people: %v %+v", err, sh)
	}
	if _, err := CheckShare(Share{Mode: SharePeople, Users: []string{"typo"}}, "alice", exists, nil); err == nil {
		t.Fatal("unknown account accepted")
	}
	if sh, _ := CheckShare(Share{Mode: SharePeople, Users: []string{"alice"}}, "alice", exists, nil); sh.Mode != SharePrivate {
		t.Fatalf("only the owner: %+v", sh)
	}
	if _, err := CheckShare(Share{Mode: ShareGroup, Group: "admins"}, "alice", exists, []string{"famille"}); err == nil {
		t.Fatal("group the owner is not in accepted")
	}
	if _, err := CheckShare(Share{Mode: "world"}, "alice", exists, nil); err == nil {
		t.Fatal("invalid mode accepted")
	}

	// Reminders go to the assignee, or to everyone who has the list.
	l.Share = Share{Mode: SharePeople, Users: []string{"bob"}}
	it := &Item{Assignee: "bob"}
	if r := Recipients(l, it, []string{"alice", "bob", "marie"}, groups); strings.Join(r, ",") != "bob" {
		t.Fatalf("assignee: %v", r)
	}
	it.Assignee = "marie" // no longer has the list
	if r := Recipients(l, it, []string{"alice", "bob", "marie"}, groups); strings.Join(r, ",") != "alice,bob" {
		t.Fatalf("everyone: %v", r)
	}
}

func TestCleanText(t *testing.T) {
	if s, err := CleanText("  Lait\n<b>bio</b>\x00 ", MaxText, false, false); err != nil || s != "Lait <b>bio</b>" {
		t.Fatalf("%q %v", s, err)
	}
	if _, err := CleanText("   ", MaxText, false, false); err == nil {
		t.Fatal("empty accepted")
	}
	if _, err := CleanText(strings.Repeat("é", MaxText+1), MaxText, false, false); err == nil {
		t.Fatal("too long accepted")
	}
	if s, _ := CleanText("a\nb", MaxNote, true, true); s != "a\nb" {
		t.Fatalf("multiline: %q", s)
	}
}

func TestStorePersistsAndPublishes(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lists", "lists.json")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	ch, stop := s.Subscribe()
	defer stop()
	err = s.Update(func(d *Data) ([]string, error) {
		d.Lists = append(d.Lists, &List{ID: "a", Name: "Courses", Kind: KindShopping, Owner: "alice", Items: []*Item{{ID: "1", Text: "Pain"}}})
		return []string{"a"}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case id := <-ch:
		if id != "a" {
			t.Fatalf("published %q", id)
		}
	case <-time.After(time.Second):
		t.Fatal("not published")
	}
	// A failed update changes nothing.
	_ = s.Update(func(d *Data) ([]string, error) {
		d.Lists[0].Name = "x"
		return nil, Invalid("no")
	})
	s2, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s2.Read(func(d *Data) {
		if len(d.Lists) != 1 || d.Lists[0].Name != "Courses" || d.Lists[0].Rev != 1 || len(d.Lists[0].Items) != 1 {
			t.Fatalf("reloaded: %+v", d.Lists)
		}
	})
	s.Read(func(d *Data) {
		if d.Lists[0].Name != "Courses" {
			t.Fatal("failed update kept")
		}
	})
}
