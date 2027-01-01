package sys

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestOpenRegularNoFollow(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real.jpg")
	if err := os.WriteFile(real, []byte("jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, info, err := OpenRegularNoFollow(real)
	if err != nil || info.Size() != 4 {
		t.Fatalf("regular: %v %v", info, err)
	}
	f.Close()
	link := filepath.Join(dir, "link.jpg")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenRegularNoFollow(link); err == nil {
		t.Fatal("a symbolic link was followed")
	}
	if _, _, err := OpenRegularNoFollow(dir); err == nil {
		t.Fatal("a folder was accepted")
	}
	// A folder on the way swapped for a link (after the file was indexed
	// or authorized) is not followed either.
	other := filepath.Join(dir, "other")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "real.jpg"), []byte("closed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, filepath.Join(dir, "pics")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenRegularNoFollow(filepath.Join(dir, "pics", "real.jpg")); err == nil {
		t.Fatal("a symbolic link on the way was followed")
	}
}

func TestCopyToSandboxLimit(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in.bin")
	if err := os.WriteFile(src, []byte("1234567890"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, _, err := OpenRegularNoFollow(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	work, err := SandboxWorkDir(dir, "work-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(work)
	if st, _ := os.Stat(work); st.Mode().Perm() != 0o700 {
		t.Errorf("work folder mode %v", st.Mode().Perm())
	}
	if _, err := CopyToSandbox(f, work, "in.bin", 5); err == nil {
		t.Fatal("over the limit was copied")
	}
	p, err := CopyToSandbox(f, work, "in.bin", 10)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "1234567890" {
		t.Errorf("copy: %q", b)
	}
}

// As root (the daemon, and this test machine), a sandboxed command really
// runs as the sandbox account with a minimal environment.
func TestRunOptsSandboxDropsPrivileges(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("not root: nothing to drop")
	}
	out, err := RunOpts(context.Background(), Opts{Sandbox: true}, "id", "-u")
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := SandboxOwner()
	if strings.TrimSpace(out) != strconv.Itoa(uid) || uid == 0 {
		t.Fatalf("sandboxed uid %q, want %d", strings.TrimSpace(out), uid)
	}
	out, err = RunOpts(context.Background(), Opts{Sandbox: true}, "printenv")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "HOME=/root") || !strings.Contains(out, "HOME=/nonexistent") {
		t.Errorf("sandbox environment: %s", out)
	}
}
