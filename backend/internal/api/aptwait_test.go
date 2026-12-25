package api

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every component install script sources packaging/scripts/apt-wait right
// after its "set -e", so that apt-get waits for another package manager
// instead of failing.
func TestInstallScriptsWaitForApt(t *testing.T) {
	files, _ := filepath.Glob("../../../packaging/scripts/install-*.sh")
	if len(files) == 0 {
		t.Fatal("no install scripts found")
	}
	setE := regexp.MustCompile(`(?m)^set -e[^\n]*\n# [^\n]*\n\. "\$\(dirname "\$0"\)/apt-wait"\n`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "apt-get") && !setE.Match(b) {
			t.Errorf("%s: apt-wait is not sourced right after set -e", filepath.Base(f))
		}
	}
}

// apt-get is run again while a lock is held, and only then; the dpkg lock
// timeout is passed.
func TestAptWaitRetriesOnLock(t *testing.T) {
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("no bash")
	}
	helper, err := filepath.Abs("../../../packaging/scripts/apt-wait")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	// A fake apt-get: refused because of a lock the first $LOCKED times.
	fake := `#!/bin/sh
n=$(cat "$COUNT" 2>/dev/null || echo 0); n=$((n + 1)); echo $n > "$COUNT"
echo "args: $*" >> "$ARGS"
if [ "$n" -le "$LOCKED" ]; then
  echo "E: Could not get lock /var/lib/apt/lists/lock. It is held by process 42 (apt-get)" >&2
  exit 100
fi
[ "$FAIL" = 1 ] && { echo "E: Unable to locate package nothing" >&2; exit 100; }
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "apt-get"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(locked, fail, tries string) (string, int, string) {
		count, args := filepath.Join(dir, "count-"+locked+fail+tries), filepath.Join(dir, "args-"+locked+fail+tries)
		cmd := exec.Command("bash", "-c", `set -euo pipefail; . "$1"; apt-get update; echo done`, "x", helper)
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "COUNT="+count, "ARGS="+args,
			"LOCKED="+locked, "FAIL="+fail, "APT_WAIT_PAUSE=0", "APT_WAIT_TRIES="+tries)
		out, err := cmd.CombinedOutput()
		code := 0
		if e, ok := err.(*exec.ExitError); ok {
			code = e.ExitCode()
		}
		n, _ := os.ReadFile(count)
		a, _ := os.ReadFile(args)
		return string(out) + "|" + string(a), code, strings.TrimSpace(string(n))
	}
	out, code, n := run("2", "0", "60")
	if code != 0 || n != "3" || !strings.Contains(out, "done") || !strings.Contains(out, "waiting") {
		t.Fatalf("locked twice: code %d, %s runs, %q", code, n, out)
	}
	if !strings.Contains(out, "args: -o DPkg::Lock::Timeout=0 update") {
		t.Fatalf("lock timeout not passed: %q", out)
	}
	// Another error: not run again, the script stops.
	out, code, n = run("0", "1", "60")
	if code != 100 || n != "1" || strings.Contains(out, "done") {
		t.Fatalf("other error: code %d, %s runs, %q", code, n, out)
	}
	// Still locked after every try: gives up with apt-get's error.
	out, code, n = run("9", "0", "3")
	if code != 100 || n != "3" || !strings.Contains(out, "Could not get lock") {
		t.Fatalf("always locked: code %d, %s runs, %q", code, n, out)
	}
}
