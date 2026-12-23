package meals

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"strataos/internal/lists"
)

func TestAccess(t *testing.T) {
	groups := func(u string) []string {
		if u == "bob" {
			return []string{"famille"}
		}
		return nil
	}
	p := &Plan{Owner: "alice", Share: lists.Share{Mode: lists.SharePrivate}}
	if !p.Access("alice", groups) || p.Access("bob", groups) || p.Access("", groups) {
		t.Fatal("private")
	}
	p.Share = lists.Share{Mode: lists.SharePeople, Users: []string{"carl"}}
	if p.Access("bob", groups) || !p.Access("carl", groups) {
		t.Fatal("people")
	}
	p.Share = lists.Share{Mode: lists.ShareGroup, Group: "famille"}
	if !p.Access("bob", groups) || p.Access("carl", groups) {
		t.Fatal("group")
	}
	p.Share = lists.Share{Mode: lists.ShareAll}
	if !p.Access("carl", groups) {
		t.Fatal("all")
	}
}

func TestChecks(t *testing.T) {
	if _, err := ParseDay("2026-02-30"); !errors.Is(err, ErrInvalid) {
		t.Fatal("bad day accepted")
	}
	if _, err := ParseDay("1999-12-31"); err == nil {
		t.Fatal("old day accepted")
	}
	if AddDays("2026-12-28", 7) != "2027-01-04" || AddDays("2027-03-29", -1) != "2027-03-28" {
		t.Fatal("AddDays")
	}
	s, err := CleanSlots([]string{"dinner", "breakfast", "dinner"})
	if err != nil || !slices.Equal(s, []string{"breakfast", "dinner"}) {
		t.Fatalf("slots %v %v", s, err)
	}
	if s, _ := CleanSlots(nil); !slices.Equal(s, DefaultSlots) {
		t.Fatalf("default slots %v", s)
	}
	if _, err := CleanSlots([]string{"lunch", "brunch"}); err == nil {
		t.Fatal("unknown slot accepted")
	}
	if n, _ := CheckServings(0, 4); n != 4 {
		t.Fatal("default servings")
	}
	if _, err := CheckServings(51, 4); err == nil {
		t.Fatal("51 servings")
	}
	if title, err := CleanTitle("  Pâtes\n<b>bolo</b>  "); err != nil || title != "Pâtes <b>bolo</b>" {
		t.Fatalf("title %q %v", title, err)
	}
	if _, err := CleanTitle("   "); err == nil {
		t.Fatal("empty title")
	}
}

func TestBetweenAndCopy(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	p := &Plan{Meals: []*Meal{
		{ID: "a", Day: "2026-12-22", Slot: SlotDinner, Title: "Soupe", Servings: 4, Added: now},
		{ID: "b", Day: "2026-12-22", Slot: SlotLunch, Title: "Quiche", Servings: 4, Added: now.Add(time.Minute)},
		{ID: "c", Day: "2026-12-21", Slot: SlotDinner, Title: "Gratin", Recipe: "r1", Servings: 6, Added: now},
		{ID: "d", Day: "2026-12-28", Slot: SlotDinner, Title: "Soupe", Servings: 4, Added: now},
	}}
	got := p.Between("2026-12-21", "2026-12-28")
	ids := []string{}
	for _, m := range got {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"c", "b", "a"}) {
		t.Fatalf("between %v", ids)
	}
	// Copy the week of the 21st to the next one: "d" (a soup on the 28th)
	// is not the gratin copied to the 28th.
	n, err := p.CopyDays("2026-12-21", "2026-12-28", 7, "bob", now.Add(time.Hour))
	if err != nil || n != 3 {
		t.Fatalf("copy %d %v", n, err)
	}
	// Again: everything is already there.
	if n, _ := p.CopyDays("2026-12-21", "2026-12-28", 7, "bob", now); n != 0 {
		t.Fatalf("copied twice: %d", n)
	}
	week := p.Between("2026-12-28", "2027-01-04")
	if len(week) != 4 || week[1].Day != "2026-12-28" || week[1].Recipe != "r1" || week[1].Servings != 6 || week[1].AddedBy != "bob" {
		t.Fatalf("copied week %+v", week[1])
	}
	if _, err := p.CopyDays("2026-12-21", "2026-12-21", 7, "bob", now); err == nil {
		t.Fatal("copy onto itself")
	}
	if _, err := p.CopyDays("2026-12-21", "2026-12-28", 60, "bob", now); err == nil {
		t.Fatal("60 days")
	}
	p.Prune("2029-01-01")
	if len(p.Meals) != 0 {
		t.Fatalf("prune kept %d", len(p.Meals))
	}
}

func TestStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "meals", "meals.json")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	p := &Plan{ID: "p1", Name: "Famille", Owner: "alice", Share: lists.Share{Mode: lists.SharePeople, Users: []string{"bob"}}, Servings: 4, Slots: DefaultSlots}
	if err := s.Update(func(d *Data) ([]string, error) { d.Plans = append(d.Plans, p); return []string{"p1"}, nil }); err != nil {
		t.Fatal(err)
	}
	// A failing update changes nothing.
	_ = s.Update(func(d *Data) ([]string, error) { d.Plans = nil; return nil, Invalid("no") })
	if s.Count() != 1 {
		t.Fatal("failed update kept")
	}
	s2, err := Open(path)
	if err != nil || s2.Count() != 1 || !s2.Has("p1") || s2.All()[0].Rev != 1 {
		t.Fatalf("reopen %v", err)
	}
	if err := s2.ForgetUser("bob"); err != nil {
		t.Fatal(err)
	}
	if sh := s2.All()[0].Share; sh.Mode != lists.SharePrivate {
		t.Fatalf("bob still has it: %+v", sh)
	}
	if err := s2.ForgetUser("alice"); err != nil || s2.Count() != 0 {
		t.Fatal("alice's plan kept")
	}
	// Import: checked again, never overwrites.
	bad := Plan{ID: "p2", Owner: "alice", Name: "X", Meals: []*Meal{{Day: "nope", Slot: SlotLunch, Title: "A"}}}
	if err := s2.Import(bad); err == nil {
		t.Fatal("bad import accepted")
	}
	good := Plan{ID: "p2", Owner: "alice", Name: "X", Share: lists.Share{Mode: "weird"}, Meals: []*Meal{{Day: "2026-12-24", Slot: SlotDinner, Title: "Dinde"}}}
	if err := s2.Import(good); err != nil {
		t.Fatal(err)
	}
	good.Name = "Y"
	_ = s2.Import(good)
	all := s2.All()
	if len(all) != 1 || all[0].Name != "X" || all[0].Share.Mode != lists.SharePrivate || all[0].Meals[0].Servings != DefaultServings || all[0].Meals[0].ID == "" {
		t.Fatalf("import %+v", all)
	}
}
