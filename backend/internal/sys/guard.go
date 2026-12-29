package sys

import (
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// The guard keeps a process that is not really root (a developer's test run,
// vm/api-contracts-local.sh under unshare -r) from changing the machine it
// runs on: systemctl stop, apt-get install, mount… from a test once stopped
// the Docker of the laptop through a polkit prompt. On the NAS strata runs as
// root and nothing is refused. Shims (a command found outside the system
// folders, as tests and api-contracts-local.sh put on PATH) still run.

// AllowPrivilegedEnv set to 1 lets a process that is not root run them anyway.
const AllowPrivilegedEnv = "STRATA_ALLOW_PRIVILEGED"

// isRealRoot: euid 0 outside any user namespace (unshare -r maps the user to
// 0, but systemctl from there still reaches the host's systemd as that user).
var isRealRoot = sync.OnceValue(func() bool {
	if os.Geteuid() != 0 {
		return false
	}
	b, err := os.ReadFile("/proc/self/uid_map")
	return err != nil || strings.Join(strings.Fields(string(b)), " ") == "0 0 4294967295"
})

// realRoot is a variable for the tests.
var realRoot = isRealRoot

// systemDirs: a command resolved below one of these is the real one (not a shim).
var systemDirs = []string{"/usr/", "/bin/", "/sbin/", "/snap/"}

// privilegedNames change the machine whatever their arguments.
var privilegedNames = map[string]bool{
	"umount": true, "apt-get": true, "reboot": true, "poweroff": true, "shutdown": true, "halt": true,
	"hostnamectl": true, "timedatectl": true, "localectl": true, "loginctl": true, "busctl": true, "nmcli": true,
	"udisksctl": true, "pkexec": true, "docker": true, "useradd": true, "usermod": true, "userdel": true,
	"groupadd": true, "groupdel": true, "gpasswd": true, "chpasswd": true, "smbpasswd": true, "pdbedit": true,
	"zpool": true, "zfs": true, "mdadm": true, "cryptsetup": true, "nft": true, "wipefs": true, "sgdisk": true,
	"parted": true, "exportfs": true, "losetup": true,
	// libvirt: the host socket asks polkit (org.libvirt.unix.manage) for every call.
	"virsh": true, "virt-install": true, "virt-clone": true, "virt-xml": true, "qemu-img": true,
}

// systemctlReadOnly: verbs that only read (no polkit, no change).
var systemctlReadOnly = map[string]bool{
	"is-active": true, "is-enabled": true, "is-failed": true, "is-system-running": true, "show": true,
	"status": true, "cat": true, "list-units": true, "list-unit-files": true, "list-timers": true,
	"list-jobs": true, "list-dependencies": true, "show-environment": true,
}

// dpkgReadOnly: dpkg actions that only read the package database.
var dpkgReadOnly = map[string]bool{
	"-l": true, "--list": true, "-L": true, "--listfiles": true, "-s": true, "--status": true, "-S": true,
	"--search": true, "--print-architecture": true, "--print-foreign-architectures": true,
	"--compare-versions": true, "--version": true, "--get-selections": true, "--audit": true,
}

// aptReadOnly: apt verbs that only read the package lists.
var aptReadOnly = map[string]bool{
	"list": true, "show": true, "policy": true, "search": true, "depends": true, "rdepends": true, "showsrc": true,
}

// composeValueFlags: docker compose options followed by a value.
var composeValueFlags = map[string]bool{
	"-p": true, "--project-name": true, "-f": true, "--file": true, "--project-directory": true,
	"--env-file": true, "--profile": true, "--ansi": true, "--progress": true, "--parallel": true,
}

// dockerReadOnly: "docker version", "docker compose version" and
// "docker compose … config" (renders a compose file; the daemon is not used).
func dockerReadOnly(args []string) bool {
	if len(args) == 1 && args[0] == "version" {
		return true
	}
	if len(args) == 0 || args[0] != "compose" {
		return false
	}
	rest := args[1:]
	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if strings.HasPrefix(a, "-") {
			if composeValueFlags[a] {
				i++
			}
			continue
		}
		return a == "version" || a == "config"
	}
	return false
}

// firstVerb is the first argument that is not an option.
func firstVerb(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

// privileged: the command changes the machine or asks polkit for it.
func privileged(name string, args []string) bool {
	base := filepath.Base(name)
	switch base {
	case "systemctl":
		v := firstVerb(args)
		return v != "" && !systemctlReadOnly[v]
	case "mount":
		return len(args) > 0 // "mount" alone lists the mounts
	case "dpkg":
		return len(args) == 0 || !dpkgReadOnly[args[0]]
	case "apt":
		return !aptReadOnly[firstVerb(args)]
	case "docker":
		return !dockerReadOnly(args)
	}
	return privilegedNames[base] || strings.HasPrefix(base, "mkfs")
}

// guard refuses a privileged command when the process is not real root,
// unless the binary is a shim (outside the system folders) or
// STRATA_ALLOW_PRIVILEGED=1.
func guard(name string, args []string) error {
	if !privileged(name, args) || realRoot() || os.Getenv(AllowPrivilegedEnv) == "1" {
		return nil
	}
	p, err := exec.LookPath(name)
	if err != nil {
		return nil // not installed: exec fails as before
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	for _, d := range systemDirs {
		if strings.HasPrefix(p, d) {
			line := OneLine(name + " " + strings.Join(args, " "))
			slog.Warn("refused a command that changes the system: this process is not root", "cmd", line, "override", AllowPrivilegedEnv+"=1")
			return &CmdError{Cmd: name, Code: -1,
				Stderr: "refused: " + line + " changes the system and this process is not root (set " + AllowPrivilegedEnv + "=1 to force)"}
		}
	}
	return nil
}
