package dl

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func freeTest(rt *os.Root, dir, name string) (string, error) {
	for i := 1; i < 100; i++ {
		n := name
		if i > 1 {
			n = fmt.Sprintf("%s (%d)", name, i)
		}
		if _, err := rt.Lstat(path.Join(dir, n)); errors.Is(err, os.ErrNotExist) {
			return n, nil
		}
	}
	return "", errors.New("full")
}

// A staging folder is a fresh private folder under <volume>/.strata-dl;
// a symlink planted in place of .strata-dl is refused, and a folder
// swapped in place of a staging folder is never delivered.
func TestStageCreateAndCheck(t *testing.T) {
	vol := t.TempDir()
	st, err := NewStage(vol)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(st.Dir) != filepath.Join(vol, StageDirName) {
		t.Fatalf("stage %s", st.Dir)
	}
	if fi, _ := os.Stat(st.Dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("stage mode %v", fi.Mode().Perm())
	}
	if fi, _ := os.Stat(filepath.Join(vol, StageDirName)); fi.Mode().Perm() != 0o711 {
		t.Errorf("parent mode %v", fi.Mode().Perm())
	}
	st2, _ := NewStage(vol)
	if st2.Dir == st.Dir {
		t.Fatal("two downloads share a staging folder")
	}
	rt, err := OpenStage(st)
	if err != nil {
		t.Fatal(err)
	}
	rt.Close()
	// The folder swapped for another one (a user's folder with someone
	// else's files, say): refused.
	os.Rename(st.Dir, st.Dir+".old")
	os.MkdirAll(st.Dir, 0o700)
	if _, err := OpenStage(st); err == nil || !strings.Contains(err.Error(), "replaced") {
		t.Fatalf("swapped folder accepted: %v", err)
	}
	os.RemoveAll(st.Dir)
	os.Symlink(st.Dir+".old", st.Dir)
	if _, err := OpenStage(st); err == nil {
		t.Fatal("symlinked staging folder accepted")
	}
	if err := RemoveStage(st2.Dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(st2.Dir); !os.IsNotExist(err) {
		t.Fatal("stage not removed")
	}
	if RemoveStage("/etc") == nil {
		t.Fatal("RemoveStage outside a staging folder")
	}
	// .strata-dl replaced by a symlink (to another share): refused.
	vol2 := t.TempDir()
	other := t.TempDir()
	os.Symlink(other, filepath.Join(vol2, StageDirName))
	if _, err := NewStage(vol2); err == nil {
		t.Fatal("symlinked .strata-dl accepted")
	}
	if ents, _ := os.ReadDir(other); len(ents) != 0 {
		t.Fatalf("staging created through the symlink: %v", ents)
	}
}

// Delivery copies files and folders into the destination through its root:
// never replacing a file (another name), never following a symlink planted
// in the destination or a link in the staging folder, aria2's control files
// left out, every created item handed to own, and refused whole when it
// does not fit.
func TestDeliver(t *testing.T) {
	stage, share, other := t.TempDir(), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(stage, "movie.mkv"), []byte("movie"), 0o640)
	os.WriteFile(filepath.Join(stage, "movie.mkv.aria2"), []byte("ctl"), 0o640)
	os.MkdirAll(filepath.Join(stage, "album", "cd1"), 0o750)
	os.WriteFile(filepath.Join(stage, "album", "cd1", "01.flac"), []byte("song"), 0o640)
	os.WriteFile(filepath.Join(other, "secret"), []byte("secret"), 0o600)
	os.Symlink(filepath.Join(other, "secret"), filepath.Join(stage, "album", "link"))
	// The user planted symlinks in the destination: a file name and a
	// folder name of the download, pointing into another share.
	os.MkdirAll(filepath.Join(share, "dl"), 0o755)
	os.Symlink(filepath.Join(other, "db.sqlite"), filepath.Join(share, "dl", "movie.mkv"))
	os.Symlink(other, filepath.Join(share, "dl", "album"))

	src, _ := os.OpenRoot(stage)
	defer src.Close()
	dst, _ := os.OpenRoot(share)
	defer dst.Close()
	var owned []string
	own := func(rt *os.Root, rel string) { owned = append(owned, rel) }
	if _, _, err := Deliver(src, dst, "dl", 5, freeTest, own); !errors.Is(err, ErrNoRoom) {
		t.Fatalf("too big for the room: %v", err)
	}
	got, skipped, err := Deliver(src, dst, "dl", -1, freeTest, own)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"album (2)", "movie.mkv (2)"}) {
		t.Fatalf("delivered %v", got)
	}
	if !slices.Equal(skipped, []string{"album/link"}) {
		t.Errorf("skipped %v", skipped)
	}
	if b, _ := os.ReadFile(filepath.Join(share, "dl", "album (2)", "cd1", "01.flac")); string(b) != "song" {
		t.Error("folder content not delivered")
	}
	if b, _ := os.ReadFile(filepath.Join(share, "dl", "movie.mkv (2)")); string(b) != "movie" {
		t.Error("file not delivered")
	}
	if ents, _ := os.ReadDir(other); len(ents) != 1 {
		t.Fatalf("something was written through a planted symlink: %v", ents)
	}
	if _, err := os.Lstat(filepath.Join(share, "dl", "movie.mkv.aria2")); err == nil {
		t.Error("control file delivered")
	}
	for _, want := range []string{"dl/movie.mkv (2)", "dl/album (2)", "dl/album (2)/cd1", "dl/album (2)/cd1/01.flac"} {
		if !slices.Contains(owned, want) {
			t.Errorf("%s not given to the user: %v", want, owned)
		}
	}
}

func TestStageState(t *testing.T) {
	cases := []struct {
		st   []string
		want string
	}{
		{nil, ""},
		{[]string{"active"}, "running"},
		{[]string{"complete", "active"}, "running"}, // magnet metadata done, files running
		{[]string{"complete", "complete"}, "complete"},
		{[]string{"error"}, "failed"},
		{[]string{"removed", "complete"}, "complete"},
		{[]string{"paused"}, "running"},
	}
	for _, c := range cases {
		var l []Status
		for _, s := range c.st {
			l = append(l, Status{Status: s})
		}
		if got := StageState(l); got != c.want {
			t.Errorf("%v: %q, want %q", c.st, got, c.want)
		}
	}
}

func TestYTDLPArgs(t *testing.T) {
	a := YTDLPArgs("http://p", "https://example.com/watch?v=1")
	for _, want := range []string{"--ignore-config", "--no-cache-dir", "--"} {
		if !slices.Contains(a, want) {
			t.Errorf("missing %s: %v", want, a)
		}
	}
	if a[len(a)-1] != "https://example.com/watch?v=1" || a[len(a)-2] != "--" {
		t.Errorf("address not after --: %v", a)
	}
}
