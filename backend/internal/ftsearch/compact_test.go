package ftsearch

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

func seedIndex(x *Index, n int) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for i := 0; i < n; i++ {
		text := fmt.Sprintf("common doc%d %s", i, strings.Repeat("even ", i%2*(i+1)))
		x.add(indexText(fmt.Sprintf("/s/%03d.txt", i), fmt.Sprintf("%03d.txt", i), text, 1, 1))
	}
}

func paths(h []Hit) []string {
	out := []string{}
	for _, x := range h {
		out = append(out, fmt.Sprintf("%s:%d", x.Path, x.Score))
	}
	return out
}

// AND of the terms, score from the first one, same answers before and after
// removals and a compaction.
func TestSearchAndCompact(t *testing.T) {
	x := newIndex()
	seedIndex(x, 20)
	if got := paths(x.Search([]string{"even", "doc3"}, 10)); !reflect.DeepEqual(got, []string{"/s/003.txt:4"}) {
		t.Fatalf("AND: %v", got)
	}
	if got := len(x.Search([]string{"common"}, 100)); got != 20 {
		t.Fatalf("common: %d", got)
	}
	if got := x.Search([]string{"common", "missing"}, 10); len(got) != 0 {
		t.Fatalf("missing term: %v", got)
	}
	x.mu.Lock()
	for i := 0; i < 20; i += 3 {
		x.remove(fmt.Sprintf("/s/%03d.txt", i))
	}
	x.mu.Unlock()
	before := paths(x.Search([]string{"even"}, 100))
	if len(before) != 7 { // odd numbers under 20 not divisible by 3
		t.Fatalf("after removal: %v", before)
	}
	x.mu.Lock()
	livePostings := x.postings
	x.compact()
	x.mu.Unlock()
	if after := paths(x.Search([]string{"even"}, 100)); !reflect.DeepEqual(before, after) {
		t.Fatalf("compaction changed results: %v vs %v", before, after)
	}
	if _, ok := x.terms["doc3"]; ok {
		t.Fatal("term of a removed document kept")
	}
	n := 0
	for _, l := range x.inv {
		n += len(l)
	}
	if n != livePostings || x.dead != 0 {
		t.Fatalf("postings %d, live %d, dead %d", n, livePostings, x.dead)
	}
	// Added after the compaction: found, list order kept.
	x.mu.Lock()
	x.add(indexText("/s/new.txt", "new.txt", "even even fresh", 1, 1))
	x.mu.Unlock()
	if got := paths(x.Search([]string{"fresh", "even"}, 10)); !reflect.DeepEqual(got, []string{"/s/new.txt:1"}) {
		t.Fatalf("after compaction: %v", got)
	}
}

// An index.json of the format before 0.15.5 (documents with a counts map)
// is read, searched the same, and written again in the new format.
func TestLoadOldFormat(t *testing.T) {
	tempDir(t)
	old := []map[string]any{
		{"path": "/s/a.txt", "name": "a.txt", "size": 3, "mtime": 1, "counts": map[string]int{"alpha": 2, "beta": 1}, "total": 3},
		{"path": "/s/b.txt", "name": "b.txt", "size": 3, "mtime": 1, "counts": map[string]int{"beta": 5}, "total": 5},
		{"path": "/s/bad.pdf", "name": "bad.pdf", "size": 9, "mtime": 2, "counts": nil, "total": 0, "failed": true},
	}
	b, _ := json.Marshal(old)
	if err := os.MkdirAll(Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexFile(), b, 0o640); err != nil {
		t.Fatal(err)
	}
	x := newIndex()
	x.Load()
	want := []string{"/s/b.txt:5", "/s/a.txt:1"}
	if got := paths(x.Search([]string{"beta"}, 10)); !reflect.DeepEqual(got, want) {
		t.Fatalf("old format: %v", got)
	}
	if x.failed["/s/bad.pdf"] == nil || !x.dirty {
		t.Fatalf("failed %v, dirty %v", x.failed, x.dirty)
	}
	x.mu.Lock()
	x.save()
	x.mu.Unlock()
	raw, _ := os.ReadFile(indexFile())
	if !strings.HasPrefix(string(raw), `{"version":2`) || strings.Contains(string(raw), `"counts"`) {
		t.Fatalf("not migrated: %.120s", raw)
	}
	y := newIndex()
	y.Load()
	if got := paths(y.Search([]string{"beta"}, 10)); !reflect.DeepEqual(got, want) {
		t.Fatalf("new format: %v", got)
	}
	if got := paths(y.Search([]string{"alpha", "beta"}, 10)); !reflect.DeepEqual(got, []string{"/s/a.txt:2"}) {
		t.Fatalf("new format AND: %v", got)
	}
	if y.failed["/s/bad.pdf"] == nil || y.dirty || y.postings != 3 {
		t.Fatalf("reloaded: failed %v dirty %v postings %d", y.failed, y.dirty, y.postings)
	}
}
