// Parsing of Synology DSM and TrueNAS exports (CSV of users or shared
// folders) for the migration wizard. Header-driven and tolerant: column
// names are matched case-insensitively against the names both systems use.
package migrate

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// NASUser is one row of a users CSV.
type NASUser struct {
	Username string   `json:"username"`
	Password string   `json:"password,omitempty"`
	FullName string   `json:"fullName,omitempty"`
	Email    string   `json:"email,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Disabled bool     `json:"disabled,omitempty"`
}

// NASShare is one row of a shared-folders CSV. ACL maps a user or "@group"
// to "rw", "ro" or "none".
type NASShare struct {
	Name        string            `json:"name"`
	Path        string            `json:"path,omitempty"`
	Description string            `json:"description,omitempty"`
	ACL         map[string]string `json:"acl,omitempty"`
}

// norm lowercases and treats "_" as a space, so "full_name" matches "full name".
func norm(s string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "_", " ")
}

// col finds a column index by any of its accepted names.
func col(header []string, names ...string) int {
	for i, h := range header {
		for _, n := range names {
			if norm(h) == n {
				return i
			}
		}
	}
	return -1
}

func field(rec []string, idx int) string {
	if idx < 0 || idx >= len(rec) {
		return ""
	}
	return strings.TrimSpace(rec[idx])
}

func splitList(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '|' || r == ',' })
	out := make([]string, 0, len(f))
	for _, x := range f {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func isTrue(s string) bool {
	switch norm(s) {
	case "1", "true", "yes", "y", "disabled", "locked", "on":
		return true
	}
	return false
}

// ParseUsersCSV reads a users export (DSM Control Panel or TrueNAS).
func ParseUsersCSV(r io.Reader) ([]NASUser, []string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1 // tolerate ragged rows
	cr.TrimLeadingSpace = true
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("invalid CSV: %w", err)
	}
	if len(recs) == 0 {
		return nil, nil, fmt.Errorf("empty file")
	}
	header := recs[0]
	iUser := col(header, "username", "name", "user", "login", "account")
	iPass := col(header, "password", "pwd", "pass")
	iFull := col(header, "full name", "fullname", "display name", "gecos", "comment", "description")
	iMail := col(header, "email", "e-mail", "mail")
	iGrp := col(header, "groups", "group", "memberof", "member of")
	iDis := col(header, "disabled", "status", "state")
	if iUser < 0 {
		return nil, nil, fmt.Errorf("no user-name column found (expected one of: username, name, user, login, account); header: %s", strings.Join(header, ", "))
	}
	var out []NASUser
	var warnings []string
	for n, rec := range recs[1:] {
		u := NASUser{
			Username: field(rec, iUser),
			Password: field(rec, iPass),
			FullName: field(rec, iFull),
			Email:    field(rec, iMail),
			Groups:   splitList(field(rec, iGrp)),
			Disabled: isTrue(field(rec, iDis)),
		}
		if u.Username == "" {
			warnings = append(warnings, fmt.Sprintf("line %d: empty user name, skipped", n+2))
			continue
		}
		out = append(out, u)
	}
	if len(out) == 0 {
		return nil, warnings, fmt.Errorf("no user row found")
	}
	return out, warnings, nil
}

// permOf maps DSM/TrueNAS right names to StrataOS ones.
func permOf(s string) (string, bool) {
	switch norm(s) {
	case "rw", "read-write", "readwrite", "full", "allow", "w", "write", "admin":
		return "rw", true
	case "ro", "r", "read", "readonly", "read-only":
		return "ro", true
	case "none", "deny", "no", "n":
		return "none", true
	}
	return "", false
}

// ParseACL reads "user:rw;@group:ro" (also "=" instead of ":").
func ParseACL(s string) (map[string]string, []string) {
	out := map[string]string{}
	var warnings []string
	for _, entry := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '|' }) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		sep := strings.IndexAny(entry, ":=")
		if sep < 0 {
			warnings = append(warnings, fmt.Sprintf("ACL entry %q has no permission, skipped", entry))
			continue
		}
		who := strings.TrimSpace(entry[:sep])
		perm, ok := permOf(entry[sep+1:])
		if who == "" || !ok {
			warnings = append(warnings, fmt.Sprintf("ACL entry %q not understood, skipped", entry))
			continue
		}
		out[who] = perm
	}
	return out, warnings
}

// ParseSharesCSV reads a shared-folders export (DSM or TrueNAS).
func ParseSharesCSV(r io.Reader) ([]NASShare, []string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	recs, err := cr.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("invalid CSV: %w", err)
	}
	if len(recs) == 0 {
		return nil, nil, fmt.Errorf("empty file")
	}
	header := recs[0]
	iName := col(header, "name", "share", "sharename", "shared folder", "folder")
	iPath := col(header, "path", "location", "mount path", "volume", "directory")
	iDesc := col(header, "description", "comment", "remark")
	iACL := col(header, "acl", "permissions", "rights", "access")
	if iName < 0 {
		return nil, nil, fmt.Errorf("no share-name column found (expected one of: name, share, folder); header: %s", strings.Join(header, ", "))
	}
	var out []NASShare
	var warnings []string
	for n, rec := range recs[1:] {
		sh := NASShare{
			Name:        field(rec, iName),
			Path:        field(rec, iPath),
			Description: field(rec, iDesc),
		}
		if acl, w := ParseACL(field(rec, iACL)); len(acl) > 0 {
			sh.ACL = acl
			warnings = append(warnings, w...)
		} else {
			warnings = append(warnings, w...)
		}
		if sh.Name == "" {
			warnings = append(warnings, fmt.Sprintf("line %d: empty share name, skipped", n+2))
			continue
		}
		out = append(out, sh)
	}
	if len(out) == 0 {
		return nil, warnings, fmt.Errorf("no share row found")
	}
	return out, warnings, nil
}
