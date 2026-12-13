package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestResolvePathSymlinks(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(root, "real")
	if err := os.MkdirAll(filepath.Join(real, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if got, want := ResolvePath(filepath.Join(link, "sub")), ResolvePath(filepath.Join(real, "sub")); got != want {
		t.Fatalf("resolved link: %q, want %q", got, want)
	}
	// A non-existing leaf under a linked parent resolves through the link.
	if got, want := ResolvePath(filepath.Join(link, "new", "leaf")), filepath.Join(ResolvePath(real), "new", "leaf"); got != want {
		t.Fatalf("resolved leaf: %q, want %q", got, want)
	}
	if !IsSymlink(link) || IsSymlink(real) {
		t.Fatal("IsSymlink")
	}
	if !PathInside(filepath.Join(real, "sub"), real) || !PathInside(real, real) || PathInside(real, filepath.Join(real, "sub")) {
		t.Fatal("PathInside")
	}
	// The parent of the settings folder contains it.
	if !PathInside(ResolvePath(real), ResolvePath(root)) {
		t.Fatal("parent contains settings")
	}
}
