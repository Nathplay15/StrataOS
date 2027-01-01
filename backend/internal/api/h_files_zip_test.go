package api

import (
	"io"
	"os"
	"path/filepath"
	"testing"
)

// A folder ZIP opens what its walk listed, not what a symlink swapped in
// since then points to.
func TestOpenListedRefusesSwap(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "closed"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "f.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "closed", "f.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	info, err := rt.Lstat("a/f.txt")
	if err != nil {
		t.Fatal(err)
	}
	f, err := openListed(rt.FS(), "a/f.txt", info)
	if err != nil {
		t.Fatalf("listed file refused: %v", err)
	}
	f.Close()
	// The listed folder is swapped for a link to another one.
	if err := os.Rename(filepath.Join(dir, "a"), filepath.Join(dir, "a.old")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("closed", filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if f, err := openListed(rt.FS(), "a/f.txt", info); err == nil {
		b, _ := io.ReadAll(f)
		f.Close()
		t.Fatalf("swapped folder followed: %q", b)
	}
}
