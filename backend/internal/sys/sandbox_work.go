package sys

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// The converters and decoders of user files run as SandboxUser (sandbox.go).
// They must never be handed a path inside a share: the sandbox account
// cannot read it (share permissions), and a path swapped for a symbolic
// link after the scan would make a root-started tool read elsewhere. The
// daemon opens the file itself without following a final link, then either
// feeds the open file to the tool (stdin / fd:) or copies it into a private
// work folder owned by the sandbox account, like preview does.

// OpenRegularNoFollow opens path read-only without following a symbolic
// link at the final component, and refuses anything but a regular file.
// A folder on the way swapped for a link after the file was authorized or
// indexed is refused too: the file actually opened must be at path itself
// (path is absolute and canonical: share and index paths are).
func OpenRegularNoFollow(path string) (*os.File, fs.FileInfo, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if filepath.IsAbs(path) {
		if real, err := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd)); err != nil || real != filepath.Clean(path) {
			f.Close()
			return nil, nil, fmt.Errorf("%s is not at its place (a folder on the way is a link)", filepath.Base(path))
		}
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, nil, fmt.Errorf("%s is not a regular file", filepath.Base(path))
	}
	return f, info, nil
}

// SandboxWorkDir creates a private work folder for a sandboxed command:
// mode 0700, owned by the sandbox account when privileges are dropped, so
// the tool can write its output there and nobody else can look in. parent
// "" is the system temporary folder. A named parent must be traversable
// by the sandbox account (the daemon's own folders are 0700): parents
// under /var/cache or /tmp are made search-only (0711, never readable),
// like the preview cache; other parents are the caller's responsibility.
func SandboxWorkDir(parent, pattern string) (string, error) {
	if parent != "" {
		if err := os.MkdirAll(parent, 0o711); err != nil {
			return "", err
		}
		_ = os.Chmod(parent, 0o711)
		for p := filepath.Dir(parent); strings.HasPrefix(p, "/var/cache/") || strings.HasPrefix(p, "/tmp/"); p = filepath.Dir(p) {
			if st, err := os.Stat(p); err == nil && st.Mode().Perm()&0o011 != 0o011 {
				_ = os.Chmod(p, st.Mode().Perm()|0o011)
			}
		}
	}
	dir, err := os.MkdirTemp(parent, pattern)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	if uid, gid := SandboxOwner(); uid >= 0 {
		if err := os.Chown(dir, uid, gid); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// CopyToSandbox copies f (from its start) into dir as name, readable by the
// sandbox account, refusing more than limit bytes. It returns the copy's
// path: the only path a sandboxed tool is ever given for user content.
func CopyToSandbox(f *os.File, dir, name string, limit int64) (string, error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	out, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	n, err := io.Copy(out, io.LimitReader(f, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(p)
		return "", err
	}
	if n > limit {
		os.Remove(p)
		return "", fmt.Errorf("file too large for the converter (%d bytes at most)", limit)
	}
	if uid, gid := SandboxOwner(); uid >= 0 {
		_ = os.Chown(p, uid, gid)
	}
	return p, nil
}

// SandboxEnv is the minimal environment of a sandboxed command working in
// dir: no daemon variables leak into a decoder of untrusted files.
func SandboxEnv(dir string) []string {
	return []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "LC_ALL=C.UTF-8", "TMPDIR=" + dir}
}
