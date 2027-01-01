package ondemand

import (
	"runtime"
	"testing"

	"strataos-sync/internal/engine"
)

// Names the NAS sends never lead out of the folder on demand: "..", an
// empty part, and on Windows a backslash (a separator there) are left out
// of the tree, like the full sync leaves them out.
func TestTreeRefusesEscapingNames(t *testing.T) {
	tr := NewTree()
	bad := []string{"Docs/..", "Docs/../Other", "Docs//x", "../x"}
	if runtime.GOOS == "windows" {
		bad = append(bad, `Docs/..\..\Users`)
	}
	var c engine.Changes
	for _, p := range append(bad, "Docs/ok.txt") {
		c.Entries = append(c.Entries, engine.RemoteEntry{Path: p, Dir: p != "Docs/ok.txt"})
	}
	tr.Apply(c, true)
	for _, p := range bad {
		if _, ok := tr.Get(p); ok {
			t.Errorf("%q kept in the tree", p)
		}
	}
	if _, ok := tr.Get("Docs/ok.txt"); !ok {
		t.Error("a valid name was left out")
	}
}
