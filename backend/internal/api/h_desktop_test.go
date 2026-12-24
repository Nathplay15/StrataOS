package api

import (
	"fmt"
	"testing"

	"strataos/internal/store"
)

func TestValidDesktopIcons(t *testing.T) {
	ok := []map[string][2]int{
		nil,
		{"overview": {0, 0}, "storage": {0, 1}, "custom-my_stack": {3, 2}, "onlyoffice": {199, 199}},
	}
	for _, m := range ok {
		if err := validDesktopIcons(m); err != nil {
			t.Errorf("%v: %v", m, err)
		}
	}
	big := map[string][2]int{}
	for i := 0; i <= maxDesktopIcons; i++ {
		big[fmt.Sprintf("a%d", i)] = [2]int{i % 100, i / 100}
	}
	bad := []map[string][2]int{
		{"overview": {0, 0}, "storage": {0, 0}}, // same cell
		{"overview": {-1, 0}},
		{"overview": {0, maxDesktopCell}},
		{"../x": {0, 0}},
		{"": {0, 0}},
		{"a b": {0, 0}},
		big,
	}
	for _, m := range bad {
		if len(m) < 10 {
			if err := validDesktopIcons(m); err == nil {
				t.Errorf("%v accepted", m)
			}
		} else if validDesktopIcons(m) == nil {
			t.Errorf("%d icons accepted", len(m))
		}
	}
}

func TestValidDesktopWidgets(t *testing.T) {
	for _, w := range [][]string{nil, {}, {"status", "resources", "storage", "apps"}, {"temps", "ups", "notifications"}} {
		if err := validDesktopWidgets(w); err != nil {
			t.Errorf("%v: %v", w, err)
		}
	}
	for _, w := range [][]string{{"status", "status"}, {"nope"}, {""}, {"Status"}} {
		if validDesktopWidgets(w) == nil {
			t.Errorf("%v accepted", w)
		}
	}
}

func TestValidAppearance(t *testing.T) {
	ok := [][2]string{{"", ""}, {"aurora", "#4f6bff"}, {"strata", ""}, {"", "#000000"}}
	for _, c := range ok {
		if err := validAppearance(c[0], c[1], false); err != nil {
			t.Errorf("%v: %v", c, err)
		}
	}
	if err := validAppearance("custom", "", true); err != nil {
		t.Error(err)
	}
	bad := [][2]string{{"custom", ""}, {"../x", ""}, {"", "red"}, {"", "#FFF"}, {"", "#4F6BFF"}, {"", "#12345g"}, {"", "#1234567"}}
	for _, c := range bad {
		if validAppearance(c[0], c[1], false) == nil {
			t.Errorf("%v accepted", c)
		}
	}
}

func TestValidUIMode(t *testing.T) {
	for _, m := range []string{"", "desktop", "classic"} {
		if err := validUIMode(m); err != nil {
			t.Errorf("%q: %v", m, err)
		}
	}
	for _, m := range []string{"auto", "Desktop", "simple", "x"} {
		if validUIMode(m) == nil {
			t.Errorf("%q accepted", m)
		}
	}
}

func TestValidDesktopGroups(t *testing.T) {
	ok := [][]store.DesktopGroup{
		nil,
		{},
		{{ID: "family", Name: "", Apps: []string{"notes", "lists"}}, {ID: "g1", Name: "Media et films", Apps: []string{"custom-jellyfin"}}},
		{{ID: "empty", Name: "Group", Apps: nil}},
	}
	for _, g := range ok {
		if err := validDesktopGroups(g); err != nil {
			t.Errorf("%v: %v", g, err)
		}
	}
	many := make([]store.DesktopGroup, maxDesktopGroups+1)
	for i := range many {
		many[i] = store.DesktopGroup{ID: fmt.Sprintf("g%d", i)}
	}
	bad := [][]store.DesktopGroup{
		{{ID: "Family"}},
		{{ID: ""}},
		{{ID: "a"}, {ID: "a"}},
		{{ID: "a", Name: " padded"}},
		{{ID: "a", Name: "line\nbreak"}},
		{{ID: "a", Name: "a name far too long for a desktop group, really"}},
		{{ID: "a", Apps: []string{"notes"}}, {ID: "b", Apps: []string{"notes"}}},
		{{ID: "a", Apps: []string{"group:b"}}},
		{{ID: "a", Apps: []string{"../x"}}},
		many,
	}
	for _, g := range bad {
		if validDesktopGroups(g) == nil {
			t.Errorf("%v accepted", g)
		}
	}
}

func TestValidDesktopExtras(t *testing.T) {
	if err := validDesktopExtras([]string{"files", "custom-x"}, map[string]store.WidgetOpt{"device": {Size: "l", Pinned: true}, "start": {}}, map[string]bool{"clock": true, "gauges": false}, "fit"); err != nil {
		t.Error(err)
	}
	if err := validDesktopExtras(nil, nil, nil, ""); err != nil {
		t.Error(err)
	}
	bad := []func() error{
		func() error { return validDesktopExtras([]string{"files", "files"}, nil, nil, "") },
		func() error { return validDesktopExtras([]string{"a b"}, nil, nil, "") },
		func() error { return validDesktopExtras(nil, map[string]store.WidgetOpt{"nope": {}}, nil, "") },
		func() error {
			return validDesktopExtras(nil, map[string]store.WidgetOpt{"device": {Size: "xl"}}, nil, "")
		},
		func() error { return validDesktopExtras(nil, nil, map[string]bool{"weather": true}, "") },
		func() error { return validDesktopExtras(nil, nil, nil, "stretch") },
	}
	for i, f := range bad {
		if f() == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}
