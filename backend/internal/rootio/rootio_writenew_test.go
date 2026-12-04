package rootio

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// WriteNew never replaces anything: a file, or a link planted at the name.
func TestWriteNew(t *testing.T) {
	dir := t.TempDir()
	rt, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Close()
	if err := WriteNew(rt, "a.srt", []byte("new"), 0o644, NoOwner); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.srt")); string(b) != "new" {
		t.Fatalf("%q", b)
	}
	if err := WriteNew(rt, "a.srt", []byte("other"), 0o644, NoOwner); !errors.Is(err, ErrExists) {
		t.Fatalf("existing file replaced: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.srt")); string(b) != "new" {
		t.Fatalf("content changed: %q", b)
	}
	os.Symlink("/etc/passwd", filepath.Join(dir, "l.srt"))
	if err := WriteNew(rt, "l.srt", []byte("x"), 0o644, NoOwner); !errors.Is(err, ErrExists) {
		t.Fatalf("link: %v", err)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 2 {
		t.Fatalf("leftovers: %v", ents)
	}
}
