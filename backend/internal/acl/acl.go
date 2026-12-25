// Package acl reads and writes the POSIX ACL of a file or folder of a share
// (getfacl/setfacl), the "Windows-style" permissions of the interface:
// named users and groups, next to the owner/group/other base entries.
//
// Everything is validated before setfacl runs: entries are well-formed,
// names are existing accounts, the path is confined to a share by the
// caller (os.Root), and setfacl gets its arguments as arguments (never a
// shell).
package acl

import (
	"fmt"
	"log/slog"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"strataos/internal/sys"
)

// Entry is one ACL line.
type Entry struct {
	Type  string `json:"type"`           // "user" | "group" | "mask" | "other" (base entries use "user"/"group"/"other" with no name)
	Name  string `json:"name,omitempty"` // account name for user/group entries
	Perms string `json:"perms"`          // e.g. "rwx", "r-x", "---"
}

// Has reports whether the acl tools are installed.
var Has = func() bool { return sys.Has("getfacl") && sys.Has("setfacl") }

// CanRead reports whether ACLs can be read: the index filtering only needs
// getfacl, so a missing setfacl must not disable it (ACLs set through SMB
// would otherwise stay invisible to the filter).
var CanRead = func() bool { return sys.Has("getfacl") }

// Getfacl/Setfacl are variables so tests can fake them.
var (
	Getfacl = func(path string) (string, error) { return sys.Run("getfacl", "-p", "--absolute-names", path) }
	Setfacl = func(path string, args ...string) (string, error) {
		return sys.Run("setfacl", setfaclArgs(path, args...)...)
	}
)

// setfaclArgs puts the options first and the file last, after "--":
// setfacl does not take options after the file name (it only printed its
// usage, so the rights of a file could never be changed from Files).
func setfaclArgs(path string, args ...string) []string {
	return append(append(append([]string{}, args...), "--"), path)
}

var permsRe = regexp.MustCompile(`^[r-][w-][x-]$`)
var nameRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,30}$`)

// MaxEntries bounds the ACL of one file (setfacl itself has no small limit,
// the interface stays readable).
const MaxEntries = 64

// Parse reads getfacl output into entries (comment lines skipped).
func Parse(out string) []Entry {
	var out2 []Entry
	for _, ln := range strings.Split(out, "\n") {
		ln = strings.TrimSpace(ln)
		// The default ACL of a folder (default:user::rwx…) is not part of
		// its access entries: Set and SetDefault write it on their own.
		if ln == "" || strings.HasPrefix(ln, "#") || strings.HasPrefix(ln, "default:") {
			continue
		}
		parts := strings.SplitN(ln, ":", 3)
		if len(parts) != 3 {
			continue
		}
		e := Entry{Type: parts[0], Name: parts[1], Perms: parts[2]}
		if e.Type == "user" && e.Name == "" {
			e.Name = "" // base owner entry: user::rwx
		}
		out2 = append(out2, e)
	}
	return out2
}

// Validate checks entries before setfacl: base entries present, well-formed
// perms, existing accounts for named entries, no duplicates, bounded count.
func Validate(entries []Entry) error {
	if len(entries) == 0 || len(entries) > MaxEntries {
		return fmt.Errorf("between 1 and %d entries", MaxEntries)
	}
	seenBase := map[string]bool{}
	seenNamed := map[string]bool{}
	for _, e := range entries {
		switch e.Type {
		case "user", "group", "other", "mask":
		default:
			return fmt.Errorf("unknown ACL entry type %q", e.Type)
		}
		if !permsRe.MatchString(e.Perms) {
			return fmt.Errorf("bad permissions %q (rwx, r-x, ---…)", e.Perms)
		}
		if e.Type == "mask" {
			if e.Name != "" {
				return fmt.Errorf("a mask entry has no name")
			}
			continue
		}
		if e.Type == "other" {
			if e.Name != "" {
				return fmt.Errorf("the other entry has no name")
			}
			if seenBase["other"] {
				return fmt.Errorf("the base other entry is given twice")
			}
			seenBase["other"] = true
			continue
		}
		if e.Name == "" {
			// Base entry (owner / owning group).
			if seenBase[e.Type] {
				return fmt.Errorf("the base %s entry is given twice", e.Type)
			}
			seenBase[e.Type] = true
			continue
		}
		if e.Type != "user" && e.Type != "group" {
			return fmt.Errorf("a %s entry cannot have a name", e.Type)
		}
		if !nameRe.MatchString(e.Name) {
			return fmt.Errorf("bad account name %q", e.Name)
		}
		key := e.Type + ":" + e.Name
		if seenNamed[key] {
			return fmt.Errorf("the %s %s is given twice", e.Type, e.Name)
		}
		seenNamed[key] = true
		var err error
		if e.Type == "user" {
			_, err = user.Lookup(e.Name)
		} else {
			_, err = user.LookupGroup(e.Name)
		}
		if err != nil {
			return fmt.Errorf("unknown %s %q", e.Type, e.Name)
		}
	}
	for _, base := range []string{"user", "group", "other"} {
		if !seenBase[base] {
			return fmt.Errorf("the base %s entry (owner/group/other) is missing", base)
		}
	}
	return nil
}

// Spec renders the setfacl -m specification of entries: u::rwx,u:alice:r--,g::r-x,…
func Spec(entries []Entry) string {
	parts := make([]string, 0, len(entries))
	for _, e := range entries {
		prefix := map[string]string{"user": "u", "group": "g", "mask": "m", "other": "o"}[e.Type]
		parts = append(parts, prefix+":"+e.Name+":"+e.Perms)
	}
	return strings.Join(parts, ",")
}

// Get returns the ACL of path.
func Get(path string) ([]Entry, error) {
	out, err := Getfacl(path)
	if err != nil {
		return nil, err
	}
	return Parse(out), nil
}

// Set replaces the ACL of path by entries (validated first): the extended
// entries are cleared, then the new ones are set in one setfacl call.
func Set(path string, entries []Entry) error {
	if err := Validate(entries); err != nil {
		return err
	}
	if _, err := Setfacl(path, "-b"); err != nil {
		return err
	}
	if _, err := Setfacl(path, "-m", Spec(entries)); err != nil {
		return err
	}
	return nil
}

// SetDefault replaces the default ACL of a folder (what new files and
// folders created in it get) by entries, validated like Set.
func SetDefault(path string, entries []Entry) error {
	if err := Validate(entries); err != nil {
		return err
	}
	if _, err := Setfacl(path, "-k"); err != nil {
		return err
	}
	_, err := Setfacl(path, "-d", "-m", Spec(entries))
	return err
}

// permAnd intersects two "rwx"-style permission strings, permOr unions them.
func permAnd(a, b string) string {
	out := []byte("---")
	for i := 0; i < 3 && i < len(a) && i < len(b); i++ {
		if a[i] != '-' && b[i] != '-' {
			out[i] = a[i]
		}
	}
	return string(out)
}

func permOr(a, b string) string {
	out := []byte("---")
	for i := 0; i < 3; i++ {
		ca, cb := byte('-'), byte('-')
		if i < len(a) {
			ca = a[i]
		}
		if i < len(b) {
			cb = b[i]
		}
		if ca != '-' {
			out[i] = ca
		} else if cb != '-' {
			out[i] = cb
		}
	}
	return string(out)
}

// grants reports whether perm ("rwx"-style) grants the need ("r", "x").
func grants(perm, need string) bool {
	switch need {
	case "r":
		return strings.HasPrefix(perm, "r")
	case "x":
		return len(perm) >= 3 && perm[2] == 'x'
	case "w":
		return len(perm) >= 2 && perm[1] == 'w'
	}
	return false
}

// Eval returns the effective permissions ("rwx"-style) of a user on a file:
// POSIX 1003.1e draft 17 — the owner entry when the uid matches (the mask does
// not apply to it), else a named user entry, else the union of the matching
// group entries limited by the mask, else the other entry.
func Eval(entries []Entry, ownerUID, ownerGID, uid, gid int, uname string, gnames []string) string {
	mask := "rwx"
	namedUser := ""
	groups := ""
	other := "---"
	for _, e := range entries {
		switch {
		case e.Type == "mask":
			mask = e.Perms
		case e.Type == "user" && e.Name == "":
			if uid == ownerUID {
				return e.Perms
			}
		case e.Type == "user" && e.Name == uname:
			namedUser = e.Perms
		case e.Type == "group" && e.Name == "":
			if gid == ownerGID {
				groups = permOr(groups, e.Perms)
			}
		case e.Type == "group" && slices.Contains(gnames, e.Name):
			groups = permOr(groups, e.Perms)
		case e.Type == "other":
			other = e.Perms
		}
	}
	if namedUser != "" {
		return permAnd(namedUser, mask)
	}
	if groups != "" {
		return permAnd(groups, mask)
	}
	return other
}

// ReadAllowed reports whether the user may read rel inside root: the ACL of
// every folder from root down to the file is evaluated (execute on the
// folders, read on a file), because the NAS reads the shares as root and the
// POSIX ACLs would otherwise not apply to the interface. A symlink on the way
// is not followed: nothing is shown through it.
func ReadAllowed(root, rel string, uid, gid int, uname string, gnames []string) bool {
	return ReadAllowedCache(root, rel, uid, gid, uname, gnames, map[string][]Entry{})
}

// ReadAllowedCache is ReadAllowed with a getfacl cache shared between calls
// (one per request listing many files).
func ReadAllowedCache(root, rel string, uid, gid int, uname string, gnames []string, cache map[string][]Entry) bool {
	get := func(dir string) []Entry {
		if e, ok := cache[dir]; ok {
			return e
		}
		out, err := Getfacl(dir)
		if err != nil {
			// Fail closed (Eval of no entries is other ---), but say so:
			// a whole share silently vanishing from the indexes is
			// otherwise undebuggable.
			slog.Warn("getfacl failed, treating the folder as closed", "dir", dir, "err", err)
			cache[dir] = nil
			return nil
		}
		e := Parse(out)
		cache[dir] = e
		return e
	}
	// The share root itself is evaluated too (execute): an ACL closing the
	// root must close everything under it.
	if fi, err := os.Lstat(root); err != nil || fi.Mode()&os.ModeSymlink != 0 ||
		!grants(evalFor(get(root), fi, uid, gid, uname, gnames), "x") {
		return false
	}
	cur := root
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		cur = filepath.Join(cur, p)
		fi, err := os.Lstat(cur)
		if err != nil {
			return false
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return false
		}
		perm := evalFor(get(cur), fi, uid, gid, uname, gnames)
		need := "r"
		if fi.IsDir() {
			need = "x" // to go through the folder
		}
		if !grants(perm, need) {
			return false
		}
	}
	return true
}

// evalFor evaluates entries for fi, recognising the owning group also when
// it is only a supplementary group of the user (Eval alone only compares
// the primary gid).
func evalFor(entries []Entry, fi os.FileInfo, uid, gid int, uname string, gnames []string) string {
	ouid, ogid := -1, -1
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		ouid, ogid = int(st.Uid), int(st.Gid)
	}
	if gid != ogid && ogid >= 0 {
		if g, err := user.LookupGroupId(strconv.Itoa(ogid)); err == nil && slices.Contains(gnames, g.Name) {
			gid = ogid
		}
	}
	return Eval(entries, ouid, ogid, uid, gid, uname, gnames)
}
