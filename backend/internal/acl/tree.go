package acl

// Applying a folder's rights to everything inside it (Files › Properties ›
// Permissions, and the rights step of a shared folder): Merge or Overwrite.
//
// The walk is descriptor-based, like shares.RemoveOtherWrite: every folder
// is opened relative to its parent with O_NOFOLLOW, every file is opened
// and checked to be the very inode that was listed, and the ACL is read and
// written on that descriptor (fgetxattr/fsetxattr). A symlink planted in
// the share is never followed, a folder swapped for a link meanwhile is
// refused by the kernel, and the walk never leaves the folder's file system
// (a mounted volume, a snapshot sub-volume). Files with several hard links
// are left alone: the same file may sit in another shared folder whose
// rights must not change.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"

	"golang.org/x/sys/unix"
)

// Apply modes.
const (
	ModeNone      = "none"
	ModeMerge     = "merge"
	ModeOverwrite = "overwrite"
)

// ValidMode reports whether m is an apply mode ("" means none).
func ValidMode(m string) bool {
	return m == "" || m == ModeNone || m == ModeMerge || m == ModeOverwrite
}

// TreeOptions drive ApplyTree.
type TreeOptions struct {
	Mode string
	// Skip leaves an entry (and what it holds) alone: rel is relative to
	// the root, slash-separated. Nested shared folders, recycle bins.
	Skip func(rel string, dir bool) bool
	// Progress is called now and then with the entries done and the
	// total (0 while unknown).
	Progress func(done, total int)
	// MaxDepth bounds the folder depth (default 512).
	MaxDepth int
	// MaxCount bounds the counting pass (default 5 000 000); past it the
	// progress is reported without a total.
	MaxCount int
}

// TreeResult says what an apply did.
type TreeResult struct {
	Changed   int      `json:"changed"`
	Unchanged int      `json:"unchanged"`
	Skipped   int      `json:"skipped"`
	Failed    int      `json:"failed"`
	Errors    []string `json:"errors,omitempty"` // the first few, relative paths
}

const maxReportedErrors = 20

// ErrNoACLSupport: the file system does not keep POSIX ACLs.
var ErrNoACLSupport = errors.New("this volume does not keep access rights per person (POSIX ACLs are off)")

// Xattr access, variables so tests can count or fail them.
var (
	fgetxattr    = unix.Fgetxattr
	fsetxattr    = unix.Fsetxattr
	fremovexattr = unix.Fremovexattr
)

// readXattrACL reads an ACL attribute of fd; ok is false when there is
// none (ENODATA).
func readXattrACL(fd int, name string) (XACL, bool, error) {
	buf := make([]byte, 1024)
	for {
		n, err := fgetxattr(fd, name, buf)
		switch {
		case errors.Is(err, unix.ERANGE):
			if len(buf) >= 1<<20 {
				return nil, false, err
			}
			buf = make([]byte, len(buf)*4)
			continue
		case errors.Is(err, unix.ENODATA):
			return nil, false, nil
		case errors.Is(err, unix.EOPNOTSUPP):
			return nil, false, ErrNoACLSupport
		case err != nil:
			return nil, false, err
		}
		a, err := DecodeXattr(buf[:n])
		return a, err == nil, err
	}
}

// ReadFD returns the access ACL of fd (from its mode when it has none) and
// its default ACL (nil when none).
func ReadFD(fd int) (access, def XACL, st unix.Stat_t, err error) {
	if err = unix.Fstat(fd, &st); err != nil {
		return
	}
	a, ok, err := readXattrACL(fd, XattrAccess)
	if err != nil {
		return nil, nil, st, err
	}
	if !ok {
		a = FromMode(st.Mode)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFDIR {
		d, ok, derr := readXattrACL(fd, XattrDefault)
		if derr != nil {
			return nil, nil, st, derr
		}
		if ok {
			def = d
		}
	}
	return a, def, st, nil
}

// planned is the new ACL of one entry; nil fields mean no change.
type planned struct {
	access    XACL
	def       XACL
	removeDef bool
}

// Plan computes what Merge or Overwrite does to one entry, from the
// source folder's ACLs: the entry's current access and default ACLs, its
// mode and whether it is a folder. Pure: unit-tested.
func Plan(mode string, srcAccess, srcDefault, access, def XACL, st uint32, isDir bool) (newAccess, newDefault XACL, removeDefault bool) {
	isFile := !isDir
	exec := st&0o111 != 0
	switch mode {
	case ModeMerge:
		newAccess = Merge(access, srcAccess, isFile, exec)
		if isDir {
			newDefault = MergeDefault(def, access, srcDefault)
		}
	case ModeOverwrite:
		newAccess = Overwrite(access, srcAccess, isFile, exec)
		if isDir {
			if len(srcDefault) == 0 {
				removeDefault = len(def) > 0
			} else {
				// A default ACL is what new files get, whoever creates
				// them: copied whole, the owner entry included.
				newDefault = append(XACL(nil), srcDefault...)
			}
		}
	default:
		return access, def, false
	}
	return newAccess, newDefault, removeDefault
}

func sameACL(a, b XACL) bool { return bytes.Equal(a.Encode(), b.Encode()) }

// applyFD writes the planned ACLs on fd. changed reports a write.
func applyFD(fd int, mode string, srcAccess, srcDefault XACL) (changed bool, err error) {
	access, def, st, err := ReadFD(fd)
	if err != nil {
		return false, err
	}
	isDir := st.Mode&unix.S_IFMT == unix.S_IFDIR
	na, nd, rm := Plan(mode, srcAccess, srcDefault, access, def, st.Mode, isDir)
	if !na.Valid() {
		return false, fmt.Errorf("invalid ACL computed")
	}
	if !sameACL(na, access) {
		if err := fsetxattr(fd, XattrAccess, na.Encode(), 0); err != nil {
			if errors.Is(err, unix.EOPNOTSUPP) {
				return false, ErrNoACLSupport
			}
			return false, err
		}
		changed = true
	}
	if isDir {
		switch {
		case rm:
			if err := fremovexattr(fd, XattrDefault); err != nil && !errors.Is(err, unix.ENODATA) {
				return changed, err
			}
			changed = true
		case len(nd) > 0 && (len(def) == 0 || !sameACL(nd, def)):
			if !nd.Valid() {
				return changed, fmt.Errorf("invalid default ACL computed")
			}
			if err := fsetxattr(fd, XattrDefault, nd.Encode(), 0); err != nil {
				return changed, err
			}
			changed = true
		}
	}
	return changed, nil
}

// ApplyTree applies the rights of the folder root to everything inside it
// (root itself is the source and is not changed). It stops when ctx is
// cancelled (what was done stays done) and fails at once when the volume
// does not keep ACLs. Per-entry errors are counted, not fatal.
func ApplyTree(ctx context.Context, root string, opt TreeOptions) (TreeResult, error) {
	var res TreeResult
	if opt.Mode != ModeMerge && opt.Mode != ModeOverwrite {
		return res, nil
	}
	if opt.MaxDepth <= 0 {
		opt.MaxDepth = 512
	}
	if opt.MaxCount <= 0 {
		opt.MaxCount = 5_000_000
	}
	fd, err := openNoSymlinks(root)
	if err != nil {
		return res, fmt.Errorf("open folder: %w", err)
	}
	defer unix.Close(fd)
	srcAccess, srcDefault, st, err := ReadFD(fd)
	if err != nil {
		return res, err
	}
	w := &walker{ctx: ctx, opt: opt, dev: st.Dev, srcAccess: srcAccess, srcDefault: srcDefault, res: &res}
	if opt.Progress != nil {
		w.total = countTree(ctx, fd, opt, st.Dev)
		opt.Progress(0, w.total)
	}
	err = w.dir(fd, ".", 0)
	if opt.Progress != nil {
		opt.Progress(w.done, w.total)
	}
	return res, err
}

// openNoSymlinks opens the folder root refusing a symlink anywhere on its
// path (openat2 RESOLVE_NO_SYMLINKS): a folder of the path swapped for a
// link after the caller's checks cannot send the walk elsewhere. Kernels
// without openat2 fall back to O_NOFOLLOW on the last component.
func openNoSymlinks(root string) (int, error) {
	how := unix.OpenHow{Flags: unix.O_RDONLY | unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS}
	fd, err := unix.Openat2(unix.AT_FDCWD, root, &how)
	if errors.Is(err, unix.ENOSYS) {
		return unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	}
	return fd, err
}

type walker struct {
	ctx                   context.Context
	opt                   TreeOptions
	dev                   uint64
	srcAccess, srcDefault XACL
	res                   *TreeResult
	done, total           int
}

func (w *walker) fail(rel string, err error) {
	w.res.Failed++
	if len(w.res.Errors) < maxReportedErrors {
		w.res.Errors = append(w.res.Errors, rel+": "+err.Error())
	}
}

func (w *walker) tick() {
	w.done++
	if w.opt.Progress != nil && w.done%500 == 0 {
		w.opt.Progress(w.done, w.total)
	}
}

// eachName lists a folder in batches (a huge folder is never held in
// memory at once), calling fn for every name.
func eachName(dirfd int, fn func(name string) error) error {
	dup, err := unix.Dup(dirfd)
	if err != nil {
		return err
	}
	// A dup shares the offset of dirfd: start from the beginning (the
	// counting pass has read the same folder already).
	if _, err := unix.Seek(dup, 0, io.SeekStart); err != nil {
		unix.Close(dup)
		return err
	}
	f := os.NewFile(uintptr(dup), "dir")
	defer f.Close()
	for {
		names, err := f.Readdirnames(1024)
		for _, n := range names {
			if ferr := fn(n); ferr != nil {
				return ferr
			}
		}
		if errors.Is(err, io.EOF) || (err == nil && len(names) == 0) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (w *walker) dir(dirfd int, rel string, depth int) error {
	return eachName(dirfd, func(name string) error {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		crel := path.Join(rel, name)
		var cst unix.Stat_t
		if err := unix.Fstatat(dirfd, name, &cst, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil // gone meanwhile
		}
		w.tick()
		typ := cst.Mode & unix.S_IFMT
		isDir := typ == unix.S_IFDIR
		if typ != unix.S_IFDIR && typ != unix.S_IFREG {
			w.res.Skipped++ // symlinks, devices, sockets: never touched
			return nil
		}
		if (w.opt.Skip != nil && w.opt.Skip(crel, isDir)) || cst.Dev != w.dev || (!isDir && cst.Nlink > 1) {
			w.res.Skipped++
			return nil
		}
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY
		if isDir {
			if depth+1 > w.opt.MaxDepth {
				w.res.Skipped++
				return nil
			}
			flags |= unix.O_DIRECTORY
		}
		cfd, err := unix.Openat(dirfd, name, flags, 0)
		if err != nil {
			w.fail(crel, err)
			return nil
		}
		defer unix.Close(cfd)
		var now unix.Stat_t
		if err := unix.Fstat(cfd, &now); err != nil || now.Ino != cst.Ino || now.Dev != cst.Dev {
			w.fail(crel, errors.New("changed while being updated"))
			return nil
		}
		changed, err := applyFD(cfd, w.opt.Mode, w.srcAccess, w.srcDefault)
		switch {
		case errors.Is(err, ErrNoACLSupport):
			return err
		case err != nil:
			w.fail(crel, err)
		case changed:
			w.res.Changed++
		default:
			w.res.Unchanged++
		}
		if isDir {
			if err := w.dir(cfd, crel, depth+1); err != nil {
				if errors.Is(err, ErrNoACLSupport) || w.ctx.Err() != nil {
					return err
				}
				w.fail(crel, err)
			}
		}
		return nil
	})
}

// countTree counts the entries the walk will visit (bounded), for the
// progress. Same rules as the walk, without opening files.
func countTree(ctx context.Context, rootfd int, opt TreeOptions, dev uint64) int {
	n := 0
	var walk func(dirfd int, rel string, depth int) error
	stop := errors.New("stop")
	walk = func(dirfd int, rel string, depth int) error {
		return eachName(dirfd, func(name string) error {
			if ctx.Err() != nil || n >= opt.MaxCount {
				return stop
			}
			n++
			var cst unix.Stat_t
			if unix.Fstatat(dirfd, name, &cst, unix.AT_SYMLINK_NOFOLLOW) != nil || cst.Mode&unix.S_IFMT != unix.S_IFDIR || cst.Dev != dev || depth+1 > opt.MaxDepth {
				return nil
			}
			crel := path.Join(rel, name)
			if opt.Skip != nil && opt.Skip(crel, true) {
				return nil
			}
			cfd, err := unix.Openat(dirfd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return nil
			}
			defer unix.Close(cfd)
			return walk(cfd, crel, depth+1)
		})
	}
	if err := walk(rootfd, ".", 0); err != nil && n >= opt.MaxCount {
		return 0
	}
	return n
}
