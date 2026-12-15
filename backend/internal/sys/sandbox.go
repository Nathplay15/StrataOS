package sys

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/user"
	"strconv"
	"sync"
	"syscall"
)

// SandboxUser is the account that runs the converters and decoders of user
// files (ffmpeg, LibreOffice, libvips, 7-Zip): a flaw in one of them, fed a
// crafted file, then cannot touch the system or other users' data.
const SandboxUser = "strata-preview"

type sandboxIDs struct {
	uid, gid uint32
	groups   []uint32
	ok       bool
}

var sandbox = sync.OnceValue(func() sandboxIDs {
	if os.Geteuid() != 0 {
		return sandboxIDs{} // unit tests and development: nothing to drop
	}
	if _, err := user.Lookup(SandboxUser); err != nil {
		// Directly, not through Run: RunOpts itself consults this value
		// for its Sandbox option (initialization cycle).
		_ = exec.Command("useradd", "--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--user-group", SandboxUser).Run()
	}
	u, err := user.Lookup(SandboxUser)
	if err != nil {
		u, err = user.Lookup("nobody")
	}
	if err != nil {
		return sandboxIDs{uid: 65534, gid: 65534, ok: true}
	}
	uid, gid, err := AccountIDs(u)
	if err != nil {
		// Never root by accident: an unreadable entry falls back to nobody.
		return sandboxIDs{uid: 65534, gid: 65534, ok: true}
	}
	ids := sandboxIDs{uid: uid, gid: gid, ok: true}
	// Video acceleration: the render nodes belong to these groups.
	for _, g := range []string{"render", "video"} {
		if gr, err := user.LookupGroup(g); err == nil {
			if n, err := ParseID(gr.Gid); err == nil {
				ids.groups = append(ids.groups, n)
			}
		}
	}
	return ids
})

// Sandboxed returns process attributes that run a command as SandboxUser (when
// the daemon runs as root), in its own process group, killed with the daemon.
func Sandboxed() *syscall.SysProcAttr {
	a := &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	if ids := sandbox(); ids.ok {
		a.Credential = &syscall.Credential{Uid: ids.uid, Gid: ids.gid, Groups: ids.groups}
	}
	return a
}

// SandboxOwner returns the uid and gid of SandboxUser (-1 when not dropping
// privileges), for the private work folders given to sandboxed commands.
func SandboxOwner() (int, int) {
	if ids := sandbox(); ids.ok {
		return int(ids.uid), int(ids.gid)
	}
	return -1, -1
}

// ParseID reads a numeric user or group id (0 to 2^32-2; 4294967295 is the
// "no id" value of the kernel).
func ParseID(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil || n == math.MaxUint32 {
		return 0, fmt.Errorf("invalid id %q", s)
	}
	return uint32(n), nil
}

// AccountIDs returns the uid and gid of an unprivileged account: an id that
// does not parse, or root's, is an error (a command meant to drop its
// privileges must never run as root instead).
func AccountIDs(u *user.User) (uid, gid uint32, err error) {
	if uid, err = ParseID(u.Uid); err != nil {
		return 0, 0, err
	}
	if gid, err = ParseID(u.Gid); err != nil {
		return 0, 0, err
	}
	if uid == 0 || gid == 0 {
		return 0, 0, fmt.Errorf("the account %s is privileged", u.Username)
	}
	return uid, gid, nil
}
