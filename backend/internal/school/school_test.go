package school

import (
	"errors"
	"strings"
	"testing"
	"time"

	"strataos/internal/agenda"
)

var (
	mum  = Who{User: "mum"}
	dad  = Who{User: "dad", Groups: []string{"parents"}}
	lea  = Who{User: "lea"}
	carl = Who{User: "carl"}
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local) }
	return s
}

func TestAccess(t *testing.T) {
	s := open(t)
	c, err := s.Create(mum, ChildInput{Name: "  Léa ", Grade: "CM1", Account: "lea"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "Léa" || c.Account != "lea" || c.Rev != 1 {
		t.Fatalf("created: %+v", c)
	}
	if _, err := s.Create(mum, ChildInput{Name: ""}); err == nil {
		t.Fatal("empty name accepted")
	}
	if _, err := s.Create(mum, ChildInput{Name: "x", Color: "red;"}); err == nil {
		t.Fatal("bad color accepted")
	}

	// Private: neither dad nor carl see it; the child's account does.
	for _, w := range []Who{dad, carl} {
		if _, err := s.Get(w, c.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s sees a private child: %v", w.User, err)
		}
		if len(s.List(w)) != 0 {
			t.Fatalf("%s lists a private child", w.User)
		}
		if _, _, err := s.AddHomework(w, c.ID, HomeworkInput{Text: "x", Due: "2026-12-24"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%s adds homework: %v", w.User, err)
		}
	}
	if _, err := s.Get(lea, c.ID); err != nil {
		t.Fatal(err)
	}

	// The child ticks, does not edit, share or delete.
	c, h, err := s.AddHomework(mum, c.ID, HomeworkInput{Subject: "Maths", Text: "Exercice 3 p. 12", Due: "2026-12-24"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddHomework(lea, c.ID, HomeworkInput{Text: "x", Due: "2026-12-24"}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("child adds homework: %v", err)
	}
	c, err = s.Tick(lea, c.ID, h.ID, true)
	if err != nil || !c.Homework[0].Done || c.Homework[0].DoneBy != "lea" {
		t.Fatalf("tick: %v %+v", err, c.Homework)
	}
	if _, err := s.SetShare(lea, c.ID, Share{Users: []string{"carl"}}); !errors.Is(err, ErrOwner) {
		t.Fatalf("child shares: %v", err)
	}
	if _, err := s.Delete(lea, c.ID); !errors.Is(err, ErrOwner) {
		t.Fatalf("child deletes: %v", err)
	}
	if _, err := s.Update(lea, c.ID, 0, ChildInput{Name: "Léa", Account: ""}); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("child edits: %v", err)
	}

	// Shared with the parents group, read only, then with editing.
	if _, err := s.SetShare(mum, c.ID, Share{Groups: []string{"parents"}, Users: []string{"mum"}}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(dad, c.ID)
	if err != nil || len(got.Share.Users) != 0 {
		t.Fatalf("dad: %v %+v", err, got.Share)
	}
	if _, err := s.Tick(dad, c.ID, h.ID, false); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only tick: %v", err)
	}
	if _, err := s.SetShare(mum, c.ID, Share{Groups: []string{"parents"}, Edit: true}); err != nil {
		t.Fatal(err)
	}
	// An editor cannot link another account to the child.
	c, err = s.Update(dad, c.ID, 0, ChildInput{Name: "Léa B.", Account: "carl"})
	if err != nil || c.Account != "lea" || c.Name != "Léa B." {
		t.Fatalf("editor update: %v %+v", err, c)
	}
	if _, err := s.Get(carl, c.ID); err == nil {
		t.Fatal("carl linked by an editor")
	}
	// Stale revision.
	if _, err := s.Update(mum, c.ID, 1, ChildInput{Name: "x"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("conflict: %v", err)
	}

	// Account deleted: out of the share and unlinked; the owner's go.
	s.ForgetUser("lea")
	if got, _ := s.Get(mum, c.ID); got.Account != "" {
		t.Fatal("account still linked")
	}
	gone := s.ForgetUser("mum")
	if len(gone) != 1 || s.Count() != 0 {
		t.Fatalf("owner gone: %d %d", len(gone), s.Count())
	}

	// Reloaded from disk.
	c2, _ := s.Create(dad, ChildInput{Name: "Tom"})
	s2, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s2.Get(dad, c2.ID); err != nil || got.Name != "Tom" {
		t.Fatalf("reload: %v %+v", err, got)
	}
}

func TestTimetableHomeworkEvents(t *testing.T) {
	s := open(t)
	c, _ := s.Create(mum, ChildInput{Name: "Tom"})
	slots := []Slot{
		{Day: 2, Start: "10:00", End: "11:00", Subject: "Anglais"},
		{Day: 1, Start: "08:30", End: "09:30", Subject: "Maths", Room: "B12"},
	}
	c, err := s.SetTimetable(mum, c.ID, slots)
	if err != nil {
		t.Fatal(err)
	}
	if c.Slots[0].Subject != "Maths" || len(c.Slots[0].ID) != 12 {
		t.Fatalf("slots: %+v", c.Slots)
	}
	for _, bad := range []Slot{
		{Day: 0, Start: "08:00", End: "09:00", Subject: "x"},
		{Day: 1, Start: "8h", End: "09:00", Subject: "x"},
		{Day: 1, Start: "10:00", End: "09:00", Subject: "x"},
		{Day: 1, Start: "08:00", End: "09:00", Subject: " "},
	} {
		if _, err := s.SetTimetable(mum, c.ID, []Slot{bad}); err == nil {
			t.Fatalf("bad slot accepted: %+v", bad)
		}
	}
	if _, err := s.SetTimetable(mum, c.ID, make([]Slot, MaxSlots+1)); err == nil {
		t.Fatal("too many slots")
	}

	_, h1, _ := s.AddHomework(mum, c.ID, HomeworkInput{Text: "Lire", Due: "2026-12-28"})
	_, _, _ = s.AddHomework(mum, c.ID, HomeworkInput{Text: "Poésie", Due: "2026-12-24"})
	c, _ = s.Tick(mum, c.ID, h1.ID, true)
	if c.Homework[0].Text != "Poésie" || !c.Homework[1].Done {
		t.Fatalf("order: %+v", c.Homework)
	}
	if _, _, err := s.AddHomework(mum, c.ID, HomeworkInput{Text: strings.Repeat("x", MaxText+1), Due: "2026-12-24"}); err == nil {
		t.Fatal("long homework")
	}
	if _, _, err := s.AddHomework(mum, c.ID, HomeworkInput{Text: "x", Due: "demain"}); err == nil {
		t.Fatal("bad date")
	}
	if _, err := s.Tick(mum, c.ID, "aaaaaaaaaaaa", true); !errors.Is(err, ErrItem) {
		t.Fatalf("unknown homework: %v", err)
	}
	// Done homework long past is dropped at the next change.
	_, old, _ := s.AddHomework(mum, c.ID, HomeworkInput{Text: "Vieux", Due: "2026-01-02"})
	_, _ = s.Tick(mum, c.ID, old.ID, true)
	c, _ = s.Tick(mum, c.ID, h1.ID, false)
	for _, h := range c.Homework {
		if h.ID == old.ID {
			t.Fatal("old homework kept")
		}
	}

	c, e, err := s.AddEvent(mum, c.ID, EventInput{Kind: "trip", Title: "Musée", Day: "2027-01-15", Start: "08:00", End: "17:00", Bring: "Pique-nique", Slip: true, Remind: true})
	if err != nil {
		t.Fatal(err)
	}
	if e.Kind != "trip" || !e.Slip || e.Signed {
		t.Fatalf("event: %+v", e)
	}
	for _, bad := range []EventInput{
		{Title: "", Day: "2027-01-15"},
		{Title: "x", Day: "2027-13-01"},
		{Title: "x", Day: "2027-01-15", Until: "2027-01-10"},
		{Title: "x", Day: "2027-01-15", Until: "2027-06-10"},
		{Title: "x", Day: "2027-01-15", Start: "10:00", End: "09:00"},
	} {
		if _, _, err := s.AddEvent(mum, c.ID, bad); err == nil {
			t.Fatalf("bad event accepted: %+v", bad)
		}
	}
	c, err = s.UpdateEvent(mum, c.ID, e.ID, EventInput{Kind: "weird", Title: "Musée", Day: "2027-01-15", Signed: true})
	if err != nil || c.Events[0].Kind != "event" || c.Events[0].Signed {
		t.Fatalf("update event: %v %+v", err, c.Events)
	}
	c, err = s.DeleteEvent(mum, c.ID, e.ID)
	if err != nil || len(c.Events) != 0 {
		t.Fatalf("delete event: %v", err)
	}
}

func TestAgendaEvent(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Paris")
	l := Labels{Bring: "À apporter", Slip: "Autorisation à signer", Signed: "Autorisation signée", Category: map[string]string{"trip": "Sortie"}}
	e := Event{ID: "abcdefabcdef", Kind: "trip", Title: "Musée", Day: "2027-01-15", Start: "08:30", End: "17:00", Place: "Louvre", Bring: "Pique-nique", Slip: true, Remind: true}
	ev := e.AgendaEvent("Léa", l, loc)
	if ev.Title != "Léa: Sortie · Musée" || ev.AllDay || ev.Start != "2027-01-15T08:30:00+01:00" || ev.End != "2027-01-15T17:00:00+01:00" {
		t.Fatalf("timed: %+v", ev)
	}
	if !strings.Contains(ev.Notes, "À apporter: Pique-nique") || !strings.Contains(ev.Notes, "Autorisation à signer") {
		t.Fatalf("notes: %q", ev.Notes)
	}
	// The evening before, 18:00: 14 h 30 before 08:30.
	if len(ev.Reminders) != 1 || ev.Reminders[0] != 14*60+30 {
		t.Fatalf("reminder: %v", ev.Reminders)
	}
	data, err := agenda.Apply(nil, ev, loc, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	back, err := agenda.Parse(data, loc)
	if err != nil || back.Title != ev.Title || back.UID != ev.UID {
		t.Fatalf("parse: %v %+v", err, back)
	}

	e = Event{ID: "abcdefabcdef", Kind: "holiday", Title: "Vacances", Day: "2027-02-06", Until: "2027-02-21", Remind: true}
	ev = e.AgendaEvent("", l, loc)
	if !ev.AllDay || ev.Start != "2027-02-06" || ev.End != "2027-02-21" || ev.Reminders[0] != 360 || ev.Title != "Vacances" {
		t.Fatalf("all day: %+v", ev)
	}
	if _, err := agenda.Apply(nil, ev, loc, time.Now()); err != nil {
		t.Fatal(err)
	}
	if AgendaObject(e.ID) != "school-abcdefabcdef.ics" {
		t.Fatal(AgendaObject(e.ID))
	}
}

func TestImport(t *testing.T) {
	s := open(t)
	c, _ := s.Create(mum, ChildInput{Name: "Léa"})
	c, _ = s.SetTimetable(mum, c.ID, []Slot{{Day: 1, Start: "08:00", End: "09:00", Subject: "Maths"}})
	_, _, _ = s.AddHomework(mum, c.ID, HomeworkInput{Text: "Lire", Due: "2026-12-28"})
	_, _, _ = s.AddEvent(mum, c.ID, EventInput{Title: "Kermesse", Day: "2027-06-20"})
	all := s.All()

	s2 := open(t)
	if err := s2.Import(all[0]); err != nil {
		t.Fatal(err)
	}
	got, err := s2.Get(mum, c.ID)
	if err != nil || len(got.Slots) != 1 || len(got.Homework) != 1 || len(got.Events) != 1 {
		t.Fatalf("import: %v %+v", err, got)
	}
	bad := all[0]
	bad.ID = "0123456789abcdef"
	bad.Events = []Event{{Title: "", Day: "x"}}
	if err := s2.Import(bad); err == nil {
		t.Fatal("bad import accepted")
	}
}
