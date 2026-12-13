package app

import (
	"os"
	"path/filepath"
	"strings"
)

// ResolvePath returns p with every symbolic link of its longest existing
// ancestor resolved, the non-existing remainder appended unchanged. A plain
// filepath.Clean comparison is not enough to keep a sync root out of the
// settings folder: a link (or a linked parent) can point into it.
func ResolvePath(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			if rest == "" {
				return r
			}
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// IsSymlink reports whether p itself is a symbolic link.
func IsSymlink(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	// codeql[go/path-injection] p is the local folder the user picked on
	// this computer to synchronize; inspecting it is the point of the check.
	st, err := os.Lstat(filepath.Clean(p))
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

// PathInside reports whether a is b or inside b (both already resolved).
func PathInside(a, b string) bool {
	rel, err := filepath.Rel(b, a)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
