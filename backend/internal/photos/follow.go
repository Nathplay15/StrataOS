package photos

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// lstat is os.Lstat (a variable for the tests).
var lstat = os.Lstat

// followChanges compares the index before and after a scan. A file that
// left the index and a new file with the same size and modification time
// (a pair found once on each side) is a move or a rename made outside of
// the NAS's file operations. A file that left the index is gone when it no
// longer exists while the scanned folder holding it is still there (a
// volume that is not mounted loses nothing).
func followChanges(old map[string]Item, items []Item, roots []string) (moved map[string]string, gone []string) {
	type key struct{ size, mtime int64 }
	now := make(map[string]bool, len(items))
	for _, it := range items {
		now[it.Path] = true
	}
	left := map[key][]string{}
	for p, it := range old {
		if !now[p] {
			k := key{it.Size, it.Mtime}
			left[k] = append(left[k], p)
		}
	}
	if len(left) == 0 {
		return nil, nil
	}
	added := map[key][]string{}
	for _, it := range items {
		if _, ok := old[it.Path]; !ok {
			k := key{it.Size, it.Mtime}
			if len(left[k]) > 0 {
				added[k] = append(added[k], it.Path)
			}
		}
	}
	moved = map[string]string{}
	for k, from := range left {
		if to := added[k]; len(from) == 1 && len(to) == 1 && k.size > 0 {
			moved[from[0]] = to[0]
			continue
		}
		for _, p := range from {
			if isGone(p, roots) {
				gone = append(gone, p)
			}
		}
	}
	return moved, gone
}

// isGone: p does not exist, and the scanned folder above it does.
func isGone(p string, roots []string) bool {
	if _, err := lstat(p); !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	for _, r := range roots {
		if strings.HasPrefix(p, strings.TrimSuffix(r, "/")+"/") {
			if fi, err := lstat(r); err == nil && fi.IsDir() {
				return true
			}
		}
	}
	return false
}
