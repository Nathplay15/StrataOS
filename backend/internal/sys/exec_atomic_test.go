package sys

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The exact perm must survive a restrictive umask: OpenFile alone would
// mask 0644 down to 0600 under umask 077.
func TestWriteFileAtomicPermUnderUmask(t *testing.T) {
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)
	dir := t.TempDir()
	for _, perm := range []os.FileMode{0o644, 0o640, 0o600, 0o664} {
		p := filepath.Join(dir, "f")
		// An existing file with another mode is replaced, mode included.
		if err := os.WriteFile(p, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteFileAtomic(p, []byte("new"), perm); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != perm {
			t.Errorf("perm %04o under umask 077: got %04o", perm, fi.Mode().Perm())
		}
		if b, _ := os.ReadFile(p); string(b) != "new" {
			t.Errorf("content %q", b)
		}
		if _, err := os.Stat(p + ".strata-tmp"); !os.IsNotExist(err) {
			t.Errorf("temp file left behind: %v", err)
		}
	}
}
