package dl

// Staging (0.18.7): aria2 no longer writes into share folders. It runs as
// the unprivileged account strata-dl and downloads into a private staging
// folder on the destination's volume (<volume>/.strata-dl/<random>, the
// parent root-owned 0711, the folder 0700 and owned by strata-dl). Once a
// download is complete, the daemon copies its files into the destination
// through the share's os.Root, as the user who added it: never following a
// symlink, never replacing a file (a taken name gets "name (2)"), within
// the user's quota, the files given to that user. A symlink a user plants
// in a share therefore cannot redirect a download into another share, and
// aria2 (which parses untrusted network content) cannot write anywhere a
// share's permissions do not open to everyone.

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"strings"
	"syscall"

	"strataos/internal/sys"
)

// Account runs aria2 (strata-dl.service, User=).
const Account = "strata-dl"

// StageDirName is the staging folder at the root of a volume.
const StageDirName = ".strata-dl"

// AccountIDs returns the uid and gid of Account, creating the account when
// the daemon runs as root and it is missing (postinst creates it too). In
// tests (not root) it returns -1, -1: nothing is chowned. A variable for
// tests.
var AccountIDs = func() (int, int, error) {
	if os.Geteuid() != 0 {
		return -1, -1, nil
	}
	if _, err := user.Lookup(Account); err != nil {
		_ = exec.Command("useradd", "--system", "--no-create-home", "--home-dir", "/nonexistent", "--shell", "/usr/sbin/nologin", "--user-group", Account).Run()
	}
	u, err := user.Lookup(Account)
	if err != nil {
		return -1, -1, fmt.Errorf("the account %s is missing: %v", Account, err)
	}
	uid, gid, err := sys.AccountIDs(u)
	if err != nil {
		return -1, -1, err
	}
	return int(uid), int(gid), nil
}

// Stage is a staging folder created by NewStage.
type Stage struct {
	Dir string // absolute path given to aria2 as "dir"
	Dev uint64 // device and inode of the folder, checked again before
	Ino uint64 // its files are delivered (never another folder swapped in)
}

// NewStage creates a staging folder on the volume whose root is volRoot.
func NewStage(volRoot string) (Stage, error) {
	uid, gid, err := AccountIDs()
	if err != nil {
		return Stage{}, err
	}
	rt, err := os.OpenRoot(volRoot)
	if err != nil {
		return Stage{}, err
	}
	defer rt.Close()
	if err := rt.Mkdir(StageDirName, 0o711); err != nil && !errors.Is(err, fs.ErrExist) {
		return Stage{}, err
	}
	fi, err := rt.Lstat(StageDirName)
	if err != nil {
		return Stage{}, err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		return Stage{}, fmt.Errorf("%s is not a folder: downloads refused on this volume", filepath.Join(volRoot, StageDirName))
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && os.Geteuid() == 0 && st.Uid != 0 {
		return Stage{}, fmt.Errorf("%s does not belong to the system: downloads refused on this volume", filepath.Join(volRoot, StageDirName))
	}
	_ = rt.Chmod(StageDirName, 0o711)
	var rnd [12]byte
	if _, err := rand.Read(rnd[:]); err != nil {
		return Stage{}, err
	}
	rel := path.Join(StageDirName, hex.EncodeToString(rnd[:]))
	if err := rt.Mkdir(rel, 0o700); err != nil {
		return Stage{}, err
	}
	if uid >= 0 {
		if err := rt.Lchown(rel, uid, gid); err != nil {
			_ = rt.Remove(rel)
			return Stage{}, err
		}
	}
	fi, err = rt.Lstat(rel)
	if err != nil {
		return Stage{}, err
	}
	st, _ := fi.Sys().(*syscall.Stat_t)
	if st == nil {
		_ = rt.Remove(rel)
		return Stage{}, errors.New("cannot identify the staging folder")
	}
	return Stage{Dir: filepath.Join(volRoot, rel), Dev: uint64(st.Dev), Ino: st.Ino}, nil
}

// OpenStage opens a staging folder for delivery: it must still be the very
// folder NewStage created (same device and inode, not a symlink, owned by
// Account), whatever happened to the path since.
func OpenStage(s Stage) (*os.Root, error) {
	vol, name := filepath.Dir(filepath.Dir(s.Dir)), filepath.Base(s.Dir)
	if filepath.Base(filepath.Dir(s.Dir)) != StageDirName {
		return nil, fmt.Errorf("%s is not a staging folder", s.Dir)
	}
	vr, err := os.OpenRoot(vol)
	if err != nil {
		return nil, err
	}
	defer vr.Close()
	for _, rel := range []string{StageDirName, path.Join(StageDirName, name)} {
		fi, err := vr.Lstat(rel)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is not a folder", rel)
		}
	}
	rt, err := vr.OpenRoot(path.Join(StageDirName, name))
	if err != nil {
		return nil, err
	}
	fi, err := rt.Stat(".")
	if err != nil {
		rt.Close()
		return nil, err
	}
	st, _ := fi.Sys().(*syscall.Stat_t)
	if st == nil || uint64(st.Dev) != s.Dev || st.Ino != s.Ino {
		rt.Close()
		return nil, fmt.Errorf("the staging folder %s was replaced: delivery refused", s.Dir)
	}
	if uid, _, err := AccountIDs(); err == nil && uid >= 0 && int(st.Uid) != uid {
		rt.Close()
		return nil, fmt.Errorf("the staging folder %s does not belong to %s: delivery refused", s.Dir, Account)
	}
	return rt, nil
}

// RemoveStage deletes a staging folder and what it holds (through the
// volume's root: nothing outside it is ever touched).
func RemoveStage(dir string) error {
	if filepath.Base(filepath.Dir(dir)) != StageDirName {
		return fmt.Errorf("%s is not a staging folder", dir)
	}
	vr, err := os.OpenRoot(filepath.Dir(filepath.Dir(dir)))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer vr.Close()
	return vr.RemoveAll(path.Join(StageDirName, filepath.Base(dir)))
}

// controlFile reports aria2's resume files (<name>.aria2): never delivered.
func controlFile(name string) bool { return strings.HasSuffix(name, ".aria2") }

// Deliver copies the content of a staging folder into dir of dst: regular
// files and folders only (links and special files are skipped and listed),
// never replacing anything (free picks another name for a taken one),
// every created item passed to own (the new owner). room caps the bytes
// written (-1: no limit); the total is checked before anything is written.
// It returns the names created in dir.
func Deliver(src, dst *os.Root, dir string, room int64, free func(dst *os.Root, dir, name string) (string, error), own func(dst *os.Root, rel string)) (delivered, skipped []string, err error) {
	var total int64
	err = fs.WalkDir(src.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && !controlFile(d.Name()) {
			if i, err := d.Info(); err == nil {
				total += i.Size()
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	if room >= 0 && total > room {
		return nil, nil, ErrNoRoom
	}
	ents, err := fs.ReadDir(src.FS(), ".")
	if err != nil {
		return nil, nil, err
	}
	for _, e := range ents {
		if controlFile(e.Name()) {
			continue
		}
		if !e.Type().IsRegular() && !e.IsDir() {
			skipped = append(skipped, e.Name())
			continue
		}
		name, err := free(dst, dir, e.Name())
		if err != nil {
			return delivered, skipped, err
		}
		if e.IsDir() {
			err = copyDir(src, dst, e.Name(), path.Join(dir, name), own, &skipped)
		} else {
			err = copyFile(src, dst, e.Name(), path.Join(dir, name), own)
		}
		if err != nil {
			return delivered, skipped, fmt.Errorf("%s: %w", e.Name(), err)
		}
		delivered = append(delivered, name)
	}
	return delivered, skipped, nil
}

// ErrNoRoom: the files do not fit in the user's quota or the free space.
var ErrNoRoom = errors.New("not enough room left in the destination (quota or free space)")

func copyFile(src, dst *os.Root, srel, drel string, own func(*os.Root, string)) error {
	in, err := src.OpenFile(srel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	fi, err := in.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	out, err := dst.OpenFile(drel, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return err
	}
	// *os.File to *os.File: copy_file_range (a reflink on btrfs/XFS, block
	// cloning on ZFS) when the file systems allow it.
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = dst.Remove(drel)
		return err
	}
	_ = dst.Chtimes(drel, fi.ModTime(), fi.ModTime())
	if own != nil {
		own(dst, drel)
	}
	return nil
}

func copyDir(src, dst *os.Root, srel, drel string, own func(*os.Root, string), skipped *[]string) error {
	if err := dst.Mkdir(drel, 0o755); err != nil {
		return err
	}
	if own != nil {
		own(dst, drel)
	}
	ents, err := fs.ReadDir(src.FS(), srel)
	if err != nil {
		return err
	}
	for _, e := range ents {
		c, dc := path.Join(srel, e.Name()), path.Join(drel, e.Name())
		switch {
		case controlFile(e.Name()):
		case e.IsDir():
			if err := copyDir(src, dst, c, dc, own, skipped); err != nil {
				return err
			}
		case e.Type().IsRegular():
			if err := copyFile(src, dst, c, dc, own); err != nil {
				return err
			}
		default:
			*skipped = append(*skipped, c)
		}
	}
	return nil
}

// StageState sums up the downloads aria2 reports for one staging folder:
// "running" while one is active, waiting or paused (a magnet's metadata
// download is followed by the real one in the same folder), "complete"
// when one finished (and none runs), "failed" when they all ended in error
// or were removed, "" when aria2 does not know the folder (restarted, or
// not added yet).
func StageState(list []Status) string {
	state := ""
	for _, s := range list {
		switch s.Status {
		case "active", "waiting", "paused":
			return "running"
		case "complete":
			state = "complete"
		case "error", "removed":
			if state == "" {
				state = "failed"
			}
		}
	}
	return state
}
