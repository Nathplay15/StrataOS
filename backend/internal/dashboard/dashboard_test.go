package dashboard

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/agenda"
	"strataos/internal/lists"
)

func TestShown(t *testing.T) {
	all := strings.Join(Sections, ",")
	if got := strings.Join(Shown(nil, nil, false, false), ","); got != all {
		t.Fatalf("adult default: %s", got)
	}
	if got := Shown(nil, nil, false, true); slices.Contains(got, Status) || len(got) != len(Sections)-1 {
		t.Fatalf("kids default must hide the NAS state only: %v", got)
	}
	if got := Shown(nil, nil, true, true); len(got) != len(Sections) {
		t.Fatalf("kids with nothing hidden on purpose: %v", got)
	}
	got := Shown([]string{Weather}, []string{Photos}, true, true)
	if slices.Contains(got, Weather) || slices.Contains(got, Photos) || !slices.Contains(got, Status) {
		t.Fatalf("hidden for all + for kids: %v", got)
	}
	if got := Shown([]string{Weather}, []string{Photos}, true, false); slices.Contains(got, Weather) || !slices.Contains(got, Photos) {
		t.Fatalf("adult ignores the kids list: %v", got)
	}
}

func TestClean(t *testing.T) {
	if got := strings.Join(Clean([]string{"status", "x", "agenda", "agenda", "<b>"}), ","); got != "agenda,status" {
		t.Fatalf("Clean: %s", got)
	}
	if Valid("nope") || !Valid(Photos) {
		t.Fatal("Valid")
	}
}

func TestCleanName(t *testing.T) {
	if got := CleanName("  Cuisine\n‮\x00 tablette "); got != "Cuisine tablette" {
		t.Fatalf("CleanName: %q", got)
	}
	if got := CleanName(strings.Repeat("é", 100)); len([]rune(got)) != MaxName {
		t.Fatalf("length: %d", len([]rune(got)))
	}
	if CleanName(" \t ") != "" {
		t.Fatal("blank")
	}
}

func TestToken(t *testing.T) {
	tok, prefix, hash, err := NewToken()
	if err != nil {
		t.Fatal(err)
	}
	if !WellFormed(tok) || !strings.HasPrefix(tok, prefix) || HashToken(tok) != hash || strings.Contains(hash, tok[len(TokenPrefix):]) {
		t.Fatalf("token %q prefix %q", tok, prefix)
	}
	tok2, _, _, _ := NewToken()
	if tok == tok2 {
		t.Fatal("tokens repeat")
	}
	for _, bad := range []string{"", "stwall_", "stt_" + strings.Repeat("a", 64), TokenPrefix + strings.Repeat("z", 64), TokenPrefix + strings.Repeat("a", 65)} {
		if WellFormed(bad) {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestEvents(t *testing.T) {
	loc := time.FixedZone("CET", 3600)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, loc)
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, loc) }
	occ := []agenda.Occurrence{
		{Title: "Dentiste", Start: at(23, 14).Format(time.RFC3339), At: at(23, 14), Until: at(23, 15)},
		{Title: "Petit-déjeuner", At: at(23, 8), Until: at(23, 9)}, // over
		{Title: "Noël", Start: "2026-12-25", End: "2026-12-25", AllDay: true, At: at(25, 0), Until: at(26, 0)},
		{Title: "Vacances", Start: "2026-12-20", End: "2026-12-31", AllDay: true, At: at(20, 0), Until: at(32, 0)},
		{Title: "Mamie", Birthday: true, Age: 80, Start: "2026-12-24", End: "2026-12-24", AllDay: true, At: at(24, 0), Until: at(25, 0)},
	}
	ev := Events(occ, now, loc)
	var got []string
	for _, e := range ev {
		got = append(got, fmt.Sprintf("%s@%s:%v", e.Title, e.Day, e.Today))
	}
	want := "Vacances@2026-12-23:true,Dentiste@2026-12-23:true,Mamie@2026-12-24:false,Noël@2026-12-25:false"
	if strings.Join(got, ",") != want {
		t.Fatalf("events:\n got %s\nwant %s", strings.Join(got, ","), want)
	}
	var many []agenda.Occurrence
	for i := range 40 {
		many = append(many, agenda.Occurrence{Title: fmt.Sprint(i), At: now.Add(time.Duration(i+1) * time.Hour), Until: now.Add(time.Duration(i+2) * time.Hour)})
	}
	if n := len(Events(many, now, loc)); n != MaxEvents {
		t.Fatalf("cap: %d", n)
	}
}

func TestFromLists(t *testing.T) {
	ls := []*lists.List{
		{ID: "s1", Name: "Courses", Kind: lists.KindShopping, TV: true, Items: []*lists.Item{{Text: "Pain"}, {Text: "Lait", Qty: "2"}, {Text: "Oeufs", Done: true}}},
		{ID: "s2", Name: "Secret", Kind: lists.KindShopping, Items: []*lists.Item{{Text: "Cadeau"}}}, // not on the TV
		{ID: "t1", Name: "Maison", Kind: lists.KindTasks, TV: true, Items: []*lists.Item{
			{Text: "Poubelles", Due: "2026-12-23", Time: "19:00", Assignee: "alice"},
			{Text: "Arroser", Due: "2026-12-21"},
			{Text: "Demain", Due: "2026-12-24"},
			{Text: "Sans date"},
			{Text: "Fait", Due: "2026-12-23", Done: true},
		}},
	}
	shop, tasks := FromLists(ls, "2026-12-23")
	if len(shop) != 1 || shop[0].Name != "Courses" || len(shop[0].Items) != 2 || shop[0].Items[1].Qty != "2" {
		t.Fatalf("shop: %+v", shop)
	}
	if len(tasks) != 2 || tasks[0].Text != "Arroser" || !tasks[0].Late || tasks[1].Text != "Poubelles" || tasks[1].Assignee != "alice" {
		t.Fatalf("tasks: %+v", tasks)
	}
	big := &lists.List{ID: "b", Kind: lists.KindShopping, TV: true}
	for i := range MaxListItems + 5 {
		big.Items = append(big.Items, &lists.Item{Text: fmt.Sprint(i)})
	}
	shop, _ = FromLists([]*lists.List{big}, "2026-12-23")
	if len(shop[0].Items) != MaxListItems || shop[0].More != 5 {
		t.Fatalf("cap: %d +%d", len(shop[0].Items), shop[0].More)
	}
}

func TestPickPhotos(t *testing.T) {
	var in []Photo
	for i := range 5 {
		in = append(in, Photo{Album: "A", Path: fmt.Sprintf("/a/%d.jpg", i), Date: int64(100 + i)})
		in = append(in, Photo{Album: "B", Path: fmt.Sprintf("/b/%d.jpg", i), Date: int64(10 + i)})
	}
	in = append(in, Photo{Album: "B", Path: "/a/4.jpg", Date: 104}) // same photo in two albums
	out := PickPhotos(in)
	if len(out) != 10 {
		t.Fatalf("dedup: %d", len(out))
	}
	if out[0].Path != "/a/4.jpg" || out[1].Album != "B" || out[2].Album != "A" {
		t.Fatalf("mix: %+v", out[:3])
	}
	var many []Photo
	for i := range MaxPhotos + 20 {
		many = append(many, Photo{Album: "A", Path: fmt.Sprint(i), Date: int64(i)})
	}
	out = PickPhotos(many)
	if len(out) != MaxPhotos || out[0].Date != int64(MaxPhotos+19) {
		t.Fatalf("cap/newest: %d %d", len(out), out[0].Date)
	}
}
