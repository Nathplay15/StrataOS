package davcal

import (
	"path/filepath"
	"strings"
	"testing"
)

// FuzzMigrateNames covers the parsing of an old single-file calendar or
// address book: every object found is a whole BEGIN/END block, and the file
// name made from its UID is one the store accepts, inside the account folder.
func FuzzMigrateNames(f *testing.F) {
	f.Add("BEGIN:VCALENDAR\r\nBEGIN:VEVENT\r\nUID:abc@x\r\nEND:VEVENT\r\nBEGIN:VTODO\nUID:../../etc/passwd\nEND:VTODO\r\nEND:VCALENDAR\r\n", "alice")
	f.Add("BEGIN:VCARD\nuid: ....//x\nEND:VCARD\nBEGIN:VCARD\nUID:\x00\nEND:VCARD", "bob")
	f.Fuzz(func(t *testing.T, data, user string) {
		h := &Handler{Dir: "/var/lib/strata/dav"}
		for _, m := range []struct {
			obj  string
			card bool
		}{{"VEVENT", false}, {"VTODO", false}, {"VCARD", true}} {
			for _, b := range blocks(data, m.obj) {
				lines := strings.Split(b, "\n")
				if strings.ToUpper(strings.TrimRight(lines[0], "\r")) != "BEGIN:"+m.obj || strings.ToUpper(strings.TrimRight(lines[len(lines)-1], "\r")) != "END:"+m.obj {
					t.Fatalf("block %q is not a whole %s", b, m.obj)
				}
				name := sanitize(uidOf(b))
				if name == "" {
					continue
				}
				ext := ".ics"
				if m.card {
					ext = ".vcf"
				}
				if !nameRe.MatchString(name + ext) {
					t.Fatalf("sanitize(%q) = %q, refused by the store", uidOf(b), name)
				}
				if strings.Contains(name, "/") || name == "." || name == ".." {
					t.Fatalf("sanitize(%q) = %q", uidOf(b), name)
				}
				if accountOK(user) {
					c := h.UserCalendar(user)
					if m.card {
						c = h.UserContacts(user)
					}
					got, err := c.fileOf(name + ext)
					if err != nil || filepath.Dir(got) != c.Dir {
						t.Fatalf("object %q of %q maps to %q, %v", name, user, got, err)
					}
				}
			}
		}
	})
}

// accountOK keeps the user names the handler is ever given (account names).
func accountOK(u string) bool {
	if u == "" || len(u) > 32 {
		return false
	}
	for _, r := range u {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}
