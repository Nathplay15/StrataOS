package tiering

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestExcludeFiles(t *testing.T) {
	f := RsyncFilter("/srv/strata/a/", []string{"/srv/strata/a/x/photo [1].jpg", "/srv/strata/a/plain.txt", "/srv/strata/a/bad\nname"})
	want := "H /x/photo \\[1].jpg\nP /x/photo \\[1].jpg\nH /plain.txt\nP /plain.txt\n"
	if f != want {
		t.Errorf("rsync filter\n%q\nwant\n%q", f, want)
	}
	if r := ResticExcludes([]string{"/srv/strata/a/f*.txt"}); r != "/srv/strata/a/f\\*.txt\n" {
		t.Errorf("restic %q", r)
	}
}

// TestRsyncKeepsEarlierCopy runs rsync as the backups do (mirror with
// --delete-excluded): a placeholder is not read and the destination's
// earlier copy of it stays.
func TestRsyncKeepsEarlierCopy(t *testing.T) {
	if _, err := exec.LookPath("rsync"); err != nil {
		t.Skip("no rsync")
	}
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "src"), filepath.Join(dir, "dst")
	_ = os.MkdirAll(filepath.Join(src, "sub dir"), 0o755)
	_ = os.MkdirAll(filepath.Join(dst, "sub dir"), 0o755)
	_ = os.WriteFile(filepath.Join(src, "sub dir", "cold [1].bin"), make([]byte, 10), 0o644) // a placeholder: zeros
	_ = os.WriteFile(filepath.Join(dst, "sub dir", "cold [1].bin"), []byte("real content"), 0o644)
	_ = os.WriteFile(filepath.Join(src, "new.txt"), []byte("new"), 0o644)
	filter := filepath.Join(dir, "filter")
	_ = os.WriteFile(filter, []byte(RsyncFilter(src, []string{filepath.Join(src, "sub dir", "cold [1].bin")})), 0o600)
	out, err := exec.Command("rsync", "-a", "--delete", "--delete-excluded", "--exclude=/.recycle/", "--filter=. "+filter, "--", src+"/", dst+"/").CombinedOutput()
	if err != nil {
		t.Fatalf("rsync: %v %s", err, out)
	}
	got, _ := os.ReadFile(filepath.Join(dst, "sub dir", "cold [1].bin"))
	if string(got) != "real content" {
		t.Errorf("earlier copy replaced or deleted: %q", got)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "new.txt")); strings.TrimSpace(string(b)) != "new" {
		t.Error("other files not copied")
	}
}
