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
	"os/user"
	"regexp"
	"strings"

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

// Getfacl/Setfacl are variables so tests can fake them.
var (
	Getfacl = func(path string) (string, error) { return sys.Run("getfacl", "-p", "--absolute-names", path) }
	Setfacl = func(path string, args ...string) (string, error) {
		return sys.Run("setfacl", append([]string{path}, args...)...)
	}
)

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
		if ln == "" || strings.HasPrefix(ln, "#") {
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
