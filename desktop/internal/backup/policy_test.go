package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWindow(t *testing.T) {
	at := func(h, m int) time.Time { return time.Date(2026, 12, 24, h, m, 0, 0, time.Local) }
	night := Config{FromHour: 22, ToHour: 6}
	day := Config{FromHour: 12, ToHour: 14}
	cases := []struct {
		c    Config
		t    time.Time
		in   bool
		next time.Time
	}{
		{Config{}, at(3, 0), true, at(3, 0)},
		{Config{FromHour: 5, ToHour: 5}, at(3, 0), true, at(3, 0)},
		{night, at(23, 10), true, at(23, 10)},
		{night, at(5, 59), true, at(5, 59)},
		{night, at(6, 0), false, at(22, 0)},
		{night, at(21, 59), false, at(22, 0)},
		{day, at(13, 0), true, at(13, 0)},
		{day, at(14, 0), false, at(12, 0).AddDate(0, 0, 1)},
		{day, at(8, 0), false, at(12, 0)},
	}
	for i, c := range cases {
		if got := c.c.InWindow(c.t); got != c.in {
			t.Errorf("%d: in window %v", i, got)
		}
		if got := c.c.NextWindow(c.t); !got.Equal(c.next) {
			t.Errorf("%d: next %v, want %v", i, got, c.next)
		}
	}
}

func TestEffectiveAndPatterns(t *testing.T) {
	c := Config{EveryMin: 15, KeepDays: 7, Exclude: []string{"*.iso", "build"}, Paused: true}
	if e := c.Effective(); e.EveryMin != 15 || e.Paused != true || len(e.Exclude) != 2 {
		t.Fatalf("no plan: %+v", e)
	}
	c.Policy = &Policy{ID: "p", EveryMin: 1440, FromHour: 22, ToHour: 6, KeepDays: 90, KeepVersions: 5, Exclude: []string{"*.tmp", "build"}, Locked: true}
	e := c.Effective()
	if e.EveryMin != 1440 || e.KeepDays != 90 || e.KeepVersions != 5 || !e.Windowed() || !e.Enabled || e.Paused || !e.Locked() {
		t.Fatalf("plan: %+v", e)
	}
	if !slices.Equal(e.Exclude, []string{"*.tmp", "build", "*.iso"}) {
		t.Fatalf("exclusions: %v", e.Exclude)
	}
	if got := CleanPatterns([]string{" *.iso ", `Projects\build\`, "", "[", "*.iso"}); !slices.Equal(got, []string{"*.iso", "Projects/build"}) {
		t.Fatalf("clean: %v", got)
	}
	m := newMatcher(defaultIgnore, []string{"*.ISO", "node_modules", "Projects/*/build"})
	for rel, want := range map[string]bool{
		"film.iso": true, "a/b/Film.Iso": true, "web/node_modules": true, "Projects/app/build": true,
		"Projects/app/src": false, "build": false, "a.txt": false, ".Report.pages.icloud": true, "Thumbs.db": true,
	} {
		if m.match(rel) != want {
			t.Errorf("%s: %v", rel, !want)
		}
	}
}

// Exclusions, the version limit and a file written while it is sent.
func TestExclusionsVersionsAndTornCopy(t *testing.T) {
	docs := filepath.Join(t.TempDir(), "Documents")
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	now := t0.Add(time.Hour)
	write(t, filepath.Join(docs, "a.txt"), "a1", t0)
	write(t, filepath.Join(docs, "film.iso"), "big", t0)
	write(t, filepath.Join(docs, "app", "node_modules", "x.js"), "x", t0)
	write(t, filepath.Join(docs, "app", "main.go"), "m", t0)
	nas := newMem(dest)
	r := &Runner{Remote: nas, DB: filepath.Join(t.TempDir(), "backup.db"), Now: func() time.Time { return now }}
	cfg := Config{Enabled: true, Dest: dest, Folders: []Folder{{ID: "f1", Local: docs, Name: "Documents"}},
		Policy: &Policy{ID: "p", Exclude: []string{"*.iso", "node_modules"}, KeepVersions: 2}}
	ctx := context.Background()
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if nas.content("Documents/film.iso") != "<none>" || nas.content("Documents/app/node_modules/x.js") != "<none>" || nas.content("Documents/app/main.go") != "m" {
		t.Fatalf("exclusions: %v", nas.files)
	}
	if st := r.Status(); st.Files != 2 {
		t.Fatalf("files counted: %+v", st)
	}
	// Five changes of a.txt: only the 2 newest earlier copies stay.
	for i := 2; i <= 6; i++ {
		now = now.Add(time.Hour)
		write(t, filepath.Join(docs, "a.txt"), "a"+string(rune('0'+i)), now.Add(-time.Minute))
		if err := r.Run(ctx, cfg); err != nil {
			t.Fatal(err)
		}
	}
	h := nas.history("Documents/a.txt/")
	if len(h) != 2 {
		t.Fatalf("versions kept: %v", h)
	}
	slices.Sort(h)
	if nas.content(h[0]) != "a4" || nas.content(h[1]) != "a5" || nas.content("Documents/a.txt") != "a6" {
		t.Fatalf("which versions: %v %q %q", h, nas.content(h[0]), nas.content(h[1]))
	}

	// A file changed while it is sent is sent again at the next run.
	now = now.Add(time.Hour)
	p := filepath.Join(docs, "app", "main.go")
	write(t, p, "m2", now.Add(-time.Minute))
	nas.onUpload = func(rel string) {
		if rel == "Documents/app/main.go" {
			write(t, p, "m3", now.Add(-30*time.Second))
		}
	}
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	nas.onUpload = nil
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if got := nas.content("Documents/app/main.go"); got != "m3" {
		t.Fatalf("after a change during the upload: %q", got)
	}
	// Errors of a file are worded by ErrText.
	r.ErrText = func(err error) string { return "worded: " + err.Error() }
	cfg.Folders = append(cfg.Folders, Folder{ID: "f2", Local: filepath.Join(docs, "missing"), Name: "Missing"})
	if err := r.Run(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if f := r.Status().Failed; len(f) != 1 || !strings.Contains(f[0], "worded: ") {
		t.Fatalf("failed: %v", f)
	}
	_ = os.Remove(p)
}
