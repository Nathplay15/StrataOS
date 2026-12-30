package syncjournal

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"strataos/internal/tiering"
)

// The background hashing leaves out the files cloud tiering keeps in the
// cloud: opening a placeholder brings the file back, so hashing a
// synchronized folder would bring back everything that was moved out.
func TestHashPendingSkipsCloudPlaceholders(t *testing.T) {
	old := tiering.XattrName
	tiering.XattrName = "user.strata.tier" // the system class needs root
	t.Cleanup(func() { tiering.XattrName = old })

	root := t.TempDir()
	write(t, root, "local.txt", "on the NAS")
	// More placeholders than one batch: they must not hold the others back.
	for i := range 40 {
		name := fmt.Sprintf("cloud/%02d.bin", i)
		write(t, root, name, "placeholder")
		err := unix.Setxattr(filepath.Join(root, name), tiering.XattrName, []byte(`{"v":1,"s":"stub","k":"nas/r/x","n":11}`), 0)
		if errors.Is(err, unix.ENOTSUP) {
			t.Skip("no user extended attributes here")
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if !tiering.IsPlaceholder(filepath.Join(root, "cloud/00.bin")) {
		t.Fatal("test placeholder not recognised")
	}
	j := New(root)
	scan(t, j)

	if !hashPending(j, 32) {
		t.Fatal("the file on the NAS was not hashed")
	}
	if e, _ := j.Lookup("local.txt"); e.Hash == "" {
		t.Fatal("local.txt has no hash")
	}
	for i := range 40 {
		if e, _ := j.Lookup(fmt.Sprintf("cloud/%02d.bin", i)); e.Hash != "" {
			t.Fatalf("placeholder %02d was read in the background", i)
		}
	}
	if hashPending(j, 32) {
		t.Fatal("only placeholders are left: nothing to hash")
	}
	// Still listed for the clients, which hash them on demand.
	if u := j.Unhashed(100); len(u) != 40 {
		t.Fatalf("unhashed: %d", len(u))
	}
}
