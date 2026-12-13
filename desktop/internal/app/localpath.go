package app

import (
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

// IsSymlink reports whether p itself is a symbolic link: resolving p
// differs from resolving its parent and appending its name.
func IsSymlink(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	p = filepath.Clean(p)
	parent, base := filepath.Dir(p), filepath.Base(p)
	if parent == p {
		return false
	}
	resolved, err := filepath.EvalSymlinks(p)
	if err != nil {
		return false
	}
	return resolved != filepath.Join(ResolvePath(parent), base)
}

// PathInside reports whether a is b or inside b (both already resolved).
func PathInside(a, b string) bool {
	rel, err := filepath.Rel(b, a)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}
