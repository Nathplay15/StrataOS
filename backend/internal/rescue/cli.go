package rescue

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// CLIArg is the subcommand of the strata binary run by the installer's
// restore entry (packaging/iso/restore.sh), inside the new system:
//
//	strata rescue-open probe <device>              exit 0: a backup is on the stick (prints its size)
//	strata rescue-open check <device> <passfile>   exit 0: the passphrase opens it, 3: wrong
//	strata rescue-open extract <device> <passfile> <empty dir>
//
// <device> is the installation medium (/dev/sdb or a partition of it); exit
// 2 means no system backup on it.
const CLIArg = "rescue-open"

// WholeDisk is the disk of a partition (/dev/sdb1 → /dev/sdb), or dev.
func WholeDisk(dev string) string {
	name := filepath.Base(dev)
	if _, err := os.Stat(filepath.Join("/sys/class/block", name, "partition")); err != nil {
		return dev
	}
	link, err := filepath.EvalSymlinks(filepath.Join("/sys/class/block", name))
	if err != nil {
		return dev
	}
	return "/dev/" + filepath.Base(filepath.Dir(link))
}

func openStick(dev string) (*os.File, int64, Header, error) {
	f, err := os.Open(WholeDisk(dev))
	if err != nil {
		return nil, 0, Header{}, err
	}
	size, _ := f.Seek(0, io.SeekEnd)
	off, h, err := Find(f, size)
	if err != nil {
		f.Close()
		return nil, 0, h, err
	}
	return f, off, h, nil
}

func readPass(p string) (string, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// CLI runs the subcommand and returns the exit code.
func CLI(args []string, stdout, stderr io.Writer) int {
	fail := func(code int, err error) int {
		fmt.Fprintln(stderr, "rescue-open:", err)
		return code
	}
	if len(args) < 2 {
		return fail(1, fmt.Errorf("usage: strata %s probe|check|extract <device> [passfile] [dir]", CLIArg))
	}
	f, off, h, err := openStick(args[1])
	if err == ErrNoPayload {
		return fail(2, err)
	}
	if err != nil {
		return fail(1, err)
	}
	defer f.Close()
	switch {
	case args[0] == "probe":
		fmt.Fprintf(stdout, "%d %s\n", h.Total(), h.Created.Format("2006-01-02T15:04:05Z"))
		return 0
	case args[0] == "check" && len(args) == 3:
		pass, err := readPass(args[2])
		if err != nil {
			return fail(1, err)
		}
		if err := CheckPassphrase(h, pass); err != nil {
			return fail(3, err)
		}
		return 0
	case args[0] == "extract" && len(args) == 4:
		pass, err := readPass(args[2])
		if err != nil {
			return fail(1, err)
		}
		if err := CheckPassphrase(h, pass); err != nil {
			return fail(3, err)
		}
		dir := args[3]
		if ents, err := os.ReadDir(dir); err != nil || len(ents) > 0 {
			return fail(1, fmt.Errorf("%s must be an empty folder", dir))
		}
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err == nil {
			free := int64(st.Bavail) * int64(st.Bsize)
			if free < h.Total()+512<<20 {
				return fail(4, fmt.Errorf("not enough room on the new system disk for the system backup of the stick (%s needed, %s free)", HumanSize(h.Total()+512<<20), HumanSize(free)))
			}
		}
		last := -1
		_, err = Open(context.Background(), f, off, pass, dir, func(d, t int64) {
			if t > 0 {
				if p := int(d * 10 / t); p != last {
					last = p
					fmt.Fprintf(stdout, "decrypted %d%%\n", p*10)
				}
			}
		})
		if err != nil {
			ents, _ := os.ReadDir(dir)
			for _, e := range ents {
				_ = os.Remove(filepath.Join(dir, e.Name()))
			}
			return fail(1, err)
		}
		return 0
	}
	return fail(1, fmt.Errorf("unknown command %q", strings.Join(args, " ")))
}
