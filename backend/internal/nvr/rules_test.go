package nvr

import (
	"testing"
	"time"

	"strataos/internal/detect"
	"strataos/internal/store"
)

func at(day time.Weekday, hhmm string) time.Time {
	m, _ := ParseClock(hhmm)
	// 2026-12-20 is a Sunday.
	return time.Date(2026, 12, 20+int(day), m/60, m%60, 0, 0, time.Local)
}

func TestParseClock(t *testing.T) {
	for s, want := range map[string]int{"00:00": 0, "07:05": 425, "23:59": 1439, " 22:00 ": 1320} {
		if got, err := ParseClock(s); err != nil || got != want {
			t.Errorf("%q: %d %v", s, got, err)
		}
	}
	for _, s := range []string{"", "24:00", "7", "07:5", "aa:bb", "12:60", "-1:00"} {
		if _, err := ParseClock(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestValidateRule(t *testing.T) {
	cams := []string{"c1"}
	r := &store.DetectRule{Name: " Someone at the door ", Camera: "c1", Objects: []string{"person", "person"}, From: "22:00", To: "7:00", Days: []int{5, 1, 1}, Who: "unknown",
		Zones: `[{"x":0.1,"y":0.2,"w":0.3,"h":0.4}]`}
	if err := ValidateRule(r, cams); err != nil {
		t.Fatal(err)
	}
	if r.Name != "Someone at the door" || len(r.Objects) != 1 || r.To != "07:00" || len(r.Days) != 2 || r.Days[0] != 1 || r.Zones != `[{"x":0.1,"y":0.2,"w":0.3,"h":0.4}]` {
		t.Fatalf("not normalized: %+v", r)
	}
	all := &store.DetectRule{Objects: []string{"vehicle"}, Days: []int{0, 1, 2, 3, 4, 5, 6}, Who: "unknown"}
	if err := ValidateRule(all, cams); err != nil || all.Days != nil || all.Who != "" {
		t.Fatalf("every day = no days; unknown needs people: %+v %v", all, err)
	}
	for name, bad := range map[string]store.DetectRule{
		"no objects":      {},
		"unknown object":  {Objects: []string{"unicorn"}},
		"unknown camera":  {Objects: []string{"person"}, Camera: "nope"},
		"zones, all cams": {Objects: []string{"person"}, Zones: `[{"x":0.1,"y":0.2,"w":0.3,"h":0.4}]`},
		"one hour only":   {Objects: []string{"person"}, From: "22:00"},
		"same hours":      {Objects: []string{"person"}, From: "22:00", To: "22:00"},
		"bad day":         {Objects: []string{"person"}, Days: []int{7}},
		"bad who":         {Objects: []string{"person"}, Who: "friends"},
		"control char":    {Objects: []string{"person"}, Name: "a\nb"},
	} {
		if err := ValidateRule(&bad, cams); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestActive(t *testing.T) {
	night := &store.DetectRule{From: "22:00", To: "07:00", Days: []int{5}} // Friday night
	cases := []struct {
		at   time.Time
		want bool
	}{
		{at(time.Friday, "21:59"), false},
		{at(time.Friday, "22:00"), true},
		{at(time.Saturday, "03:00"), true}, // still Friday's night
		{at(time.Saturday, "07:00"), false},
		{at(time.Saturday, "23:00"), false},
		{at(time.Friday, "03:00"), false}, // Thursday's night
	}
	for _, c := range cases {
		if got := Active(night, c.at); got != c.want {
			t.Errorf("%s: %v", c.at.Format("Mon 15:04"), got)
		}
	}
	day := &store.DetectRule{From: "08:00", To: "18:00"}
	if !Active(day, at(time.Monday, "08:00")) || Active(day, at(time.Monday, "18:00")) || Active(day, at(time.Monday, "02:00")) {
		t.Error("daytime window")
	}
	if !Active(&store.DetectRule{}, at(time.Wednesday, "12:34")) {
		t.Error("no hours: always")
	}
}

func TestRuleMatches(t *testing.T) {
	door := &store.DetectRule{Enabled: true, Camera: "c1", Objects: []string{"person"}, From: "22:00", To: "07:00",
		Zones: `[{"x":0.5,"y":0.0,"w":0.5,"h":1}]`}
	person := func(x float64) detect.Object {
		return detect.Object{Label: "person", Box: &detect.Box{X: x, Y: 0.2, W: 0.1, H: 0.6}}
	}
	night := at(time.Tuesday, "23:30")
	if !RuleMatches(door, night, Seen{Analyzed: true, Objects: []detect.Object{person(0.7)}}) {
		t.Error("person at the door at night")
	}
	if RuleMatches(door, at(time.Tuesday, "12:00"), Seen{Analyzed: true, Objects: []detect.Object{person(0.7)}}) {
		t.Error("in the day: no")
	}
	if RuleMatches(door, night, Seen{Analyzed: true, Objects: []detect.Object{person(0.1)}}) {
		t.Error("outside the zone: no")
	}
	if !RuleMatches(door, night, Seen{Analyzed: true, Objects: []detect.Object{{Label: "person"}}}) {
		t.Error("no box (hook): the zone cannot say, yes")
	}
	if RuleMatches(door, night, Seen{Analyzed: true, Objects: []detect.Object{{Label: "car", Box: &detect.Box{X: 0.6, Y: 0.1, W: 0.2, H: 0.2}}}}) {
		t.Error("a car for a people rule: no")
	}
	if !RuleMatches(door, night, Seen{}) {
		t.Error("not analyzed (busy NAS): warned during the rule's hours")
	}
	door.Enabled = false
	if RuleMatches(door, night, Seen{}) {
		t.Error("disabled rule")
	}
	door.Enabled = true
	// Straddling the zone edge: the feet inside count.
	if !RuleMatches(door, night, Seen{Analyzed: true, Objects: []detect.Object{{Label: "person", Box: &detect.Box{X: 0.45, Y: 0.2, W: 0.1, H: 0.6}}}}) {
		t.Error("feet in the zone")
	}
	strangers := &store.DetectRule{Enabled: true, Objects: []string{"person", "animal"}, Who: "unknown"}
	p := []detect.Object{{Label: "person"}}
	if RuleMatches(strangers, night, Seen{Analyzed: true, Objects: p, FacesOn: true, Known: []string{"Alice"}}) {
		t.Error("only Alice, known: no")
	}
	if !RuleMatches(strangers, night, Seen{Analyzed: true, Objects: p, FacesOn: true, Known: []string{"Alice"}, Unknown: 1}) {
		t.Error("Alice and a stranger: yes")
	}
	if !RuleMatches(strangers, night, Seen{Analyzed: true, Objects: p, FacesOn: true}) {
		t.Error("no face seen (back turned): a stranger for the rule")
	}
	if !RuleMatches(strangers, night, Seen{Analyzed: true, Objects: append(p, detect.Object{Label: "dog"}), FacesOn: true, Known: []string{"Alice"}}) {
		t.Error("the dog still counts")
	}
	rules := []*store.DetectRule{door, strangers, {Enabled: true, Camera: "c2", Objects: []string{"person"}}}
	if got := RulesFor(rules, "c1"); len(got) != 2 {
		t.Errorf("rules of c1: %d", len(got))
	}
	if got := Matching(rules, "c1", night, Seen{Analyzed: true, Objects: []detect.Object{person(0.7)}}); len(got) != 2 {
		t.Errorf("matching: %d", len(got))
	}
}
