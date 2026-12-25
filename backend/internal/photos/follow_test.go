package photos

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestFollowChanges(t *testing.T) {
	root := t.TempDir()
	p := func(n string) string { return filepath.Join(root, n) }
	old := map[string]Item{
		p("a.jpg"):     {Path: p("a.jpg"), Size: 100, Mtime: 1},
		p("b.jpg"):     {Path: p("b.jpg"), Size: 200, Mtime: 2},
		p("c.jpg"):     {Path: p("c.jpg"), Size: 300, Mtime: 3},
		p("same1.jpg"): {Path: p("same1.jpg"), Size: 400, Mtime: 4},
		p("same2.jpg"): {Path: p("same2.jpg"), Size: 400, Mtime: 4},
		p("keep.jpg"):  {Path: p("keep.jpg"), Size: 500, Mtime: 5},
	}
	items := []Item{
		{Path: p("keep.jpg"), Size: 500, Mtime: 5},
		{Path: p("Trip/a-renamed.jpg"), Size: 100, Mtime: 1}, // a.jpg moved and renamed
		{Path: p("other.jpg"), Size: 200, Mtime: 9},          // not b.jpg (other date)
		{Path: p("s1.jpg"), Size: 400, Mtime: 4},             // two candidates: no guess
		{Path: p("s2.jpg"), Size: 400, Mtime: 4},
	}
	// c.jpg still exists on disk (left the index for another reason).
	if err := os.WriteFile(p("c.jpg"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	moved, gone := followChanges(old, items, []string{root})
	if len(moved) != 1 || moved[p("a.jpg")] != p("Trip/a-renamed.jpg") {
		t.Fatalf("moved: %v", moved)
	}
	slices.Sort(gone)
	if want := []string{p("b.jpg"), p("same1.jpg"), p("same2.jpg")}; !slices.Equal(gone, want) {
		t.Fatalf("gone: %v, want %v", gone, want)
	}
}

func TestFollowChangesMissingRoot(t *testing.T) {
	// The volume is not mounted: the whole folder left the index, nothing is gone.
	root := filepath.Join(t.TempDir(), "unmounted")
	old := map[string]Item{root + "/a.jpg": {Path: root + "/a.jpg", Size: 1, Mtime: 1}}
	moved, gone := followChanges(old, nil, []string{root})
	if len(moved) != 0 || len(gone) != 0 {
		t.Fatalf("moved %v gone %v", moved, gone)
	}
}
