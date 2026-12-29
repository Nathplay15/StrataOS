package sys

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivileged(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"systemctl", []string{"stop", "docker.socket", "docker.service"}, true},
		{"/usr/bin/systemctl", []string{"--no-block", "restart", "smbd"}, true},
		{"systemctl", []string{"is-active", "docker"}, false},
		{"systemctl", []string{"--quiet", "is-enabled", "ssh"}, false},
		{"systemctl", []string{"show", "-p", "ActiveState", "x"}, false},
		{"systemctl", nil, false},
		{"mount", nil, false},
		{"mount", []string{"/dev/sdb1", "/mnt"}, true},
		{"umount", []string{"/mnt"}, true},
		{"apt-get", []string{"install", "-y", "kodi"}, true},
		{"dpkg", []string{"-i", "x.deb"}, true},
		{"apt", []string{"list", "--upgradable"}, false},
		{"apt", []string{"-qq", "policy", "strataos"}, false},
		{"apt", []string{"install", "-y", "x"}, true},
		{"apt", []string{"full-upgrade"}, true},
		{"apt", nil, true},
		{"dpkg", []string{"--print-architecture"}, false},
		{"dpkg", []string{"-l", "tesseract-ocr"}, false},
		{"docker", []string{"compose", "version"}, false},
		{"docker", []string{"version"}, false},
		{"docker", []string{"compose", "-p", "demo", "--project-directory", "/tmp/x", "-f", "/tmp/x/compose.yaml", "config", "--format", "json"}, false},
		{"docker", []string{"compose", "-p", "config", "up", "-d"}, true},
		{"docker", []string{"compose", "-p", "web", "down"}, true},
		{"docker", []string{"--project-name=x", "compose", "config"}, true},
		{"docker", []string{"stop", "web"}, true},
		{"docker", nil, true},
		{"pkexec", []string{"true"}, true},
		{"zfs", []string{"create", "tank/x"}, true},
		{"mkfs.ext4", []string{"/dev/sdz"}, true},
		{"reboot", nil, true},
		{"virsh", []string{"--connect", "qemu:///system", "list", "--all", "--name"}, true},
		{"virt-install", []string{"--connect", "qemu:///system", "--name", "x"}, true},
		{"qemu-img", []string{"create", "-q", "-f", "qcow2", "--", "/tmp/x", "1G"}, true},
		{"ls", []string{"-l"}, false},
		{"smartctl", []string{"-a", "/dev/sda"}, false},
	}
	for _, c := range cases {
		if got := privileged(c.name, c.args); got != c.want {
			t.Errorf("privileged(%q, %q) = %v, want %v", c.name, c.args, got, c.want)
		}
	}
}

// fakeTool writes an executable shell script dir/name that creates dir/ran.
func fakeTool(t *testing.T, dir, name string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\ntouch \""+filepath.Join(dir, "ran")+"\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// withGuard sets the guard's inputs for one test (real root or not, the
// system folders) and restores them after.
func withGuard(t *testing.T, root bool, sysDirs ...string) {
	t.Helper()
	oldRoot, oldDirs := realRoot, systemDirs
	realRoot = func() bool { return root }
	systemDirs = sysDirs
	t.Setenv(AllowPrivilegedEnv, "")
	t.Cleanup(func() { realRoot, systemDirs = oldRoot, oldDirs })
}

func ran(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "ran"))
	return err == nil
}

func TestGuardRefusesSystemCommandWhenNotRoot(t *testing.T) {
	sysDir := filepath.Join(t.TempDir(), "sbin")
	tool := fakeTool(t, sysDir, "systemctl")
	withGuard(t, false, sysDir+"/")

	_, err := RunOpts(context.Background(), Opts{}, tool, "stop", "docker.socket", "docker.service")
	var ce *CmdError
	if !errors.As(err, &ce) || !strings.Contains(err.Error(), "refused: ") || !strings.Contains(err.Error(), AllowPrivilegedEnv+"=1") {
		t.Fatalf("want a refusal naming the override, got %v", err)
	}
	if ran(sysDir) {
		t.Fatal("the refused command ran")
	}
	err = Stream(context.Background(), Opts{}, &bytes.Buffer{}, tool, "restart", "smbd")
	if err == nil || !strings.Contains(err.Error(), "refused: ") {
		t.Fatalf("Stream: want a refusal, got %v", err)
	}
	if ran(sysDir) {
		t.Fatal("the refused command ran (Stream)")
	}
}

func TestGuardAllowsReadOnlyVerbs(t *testing.T) {
	sysDir := filepath.Join(t.TempDir(), "sbin")
	tool := fakeTool(t, sysDir, "systemctl")
	withGuard(t, false, sysDir+"/")
	if _, err := RunOpts(context.Background(), Opts{}, tool, "is-active", "docker"); err != nil {
		t.Fatal(err)
	}
	if !ran(sysDir) {
		t.Fatal("a read-only verb did not run")
	}
}

func TestGuardAllowsShimsOutsideSystemFolders(t *testing.T) {
	shimDir := filepath.Join(t.TempDir(), "shim")
	fakeTool(t, shimDir, "apt-get")
	withGuard(t, false, filepath.Join(t.TempDir(), "elsewhere")+"/")
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if _, err := Run("apt-get", "install", "-y", "kodi"); err != nil {
		t.Fatal(err)
	}
	if !ran(shimDir) {
		t.Fatal("the shim did not run")
	}
}

func TestGuardRealRootAndOverride(t *testing.T) {
	sysDir := filepath.Join(t.TempDir(), "sbin")
	tool := fakeTool(t, sysDir, "systemctl")

	withGuard(t, true, sysDir+"/")
	if _, err := Run(tool, "stop", "x.service"); err != nil || !ran(sysDir) {
		t.Fatalf("real root: want the command run, got %v ran=%v", err, ran(sysDir))
	}
	os.Remove(filepath.Join(sysDir, "ran"))

	withGuard(t, false, sysDir+"/")
	t.Setenv(AllowPrivilegedEnv, "1")
	if _, err := Run(tool, "stop", "x.service"); err != nil || !ran(sysDir) {
		t.Fatalf("override: want the command run, got %v ran=%v", err, ran(sysDir))
	}
}

func TestGuardMissingCommandFailsAsBefore(t *testing.T) {
	withGuard(t, false, "/")
	t.Setenv("PATH", t.TempDir())
	_, err := Run("zfs", "create", "tank/x")
	if err == nil || strings.Contains(err.Error(), "refused") {
		t.Fatalf("want the usual exec error, got %v", err)
	}
}

// The real check: this test process is not root inside a user namespace.
func TestIsRealRootMatchesEuid(t *testing.T) {
	if os.Geteuid() != 0 && isRealRoot() {
		t.Fatal("not root but isRealRoot")
	}
}
