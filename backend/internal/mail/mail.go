// Package mail is the built-in mail server: Postfix (SMTP), Dovecot (IMAP,
// delivery, quotas) and rspamd (spam filter, DKIM signing), all from
// Debian. The NAS accounts are the mailboxes (name@each domain), checked
// with their NAS password through PAM; the mail is kept in Maildir folders
// on a data volume (<volume>/.strata-mail/<account>), owned by the vmail
// system user. Everything here but apply.go is pure and tested: the
// configuration files are rendered from the settings and the accounts.
//
// Why these and not Stalwart (one Go-like binary doing it all): Stalwart is
// not packaged in Debian, so it would bring its own update channel and
// format; Postfix, Dovecot and rspamd get Debian's security updates with the
// rest of the system, and their files are the ones every guide documents.
package mail

import (
	"fmt"
	"net/mail"
	"regexp"
	"slices"
	"sort"
	"strings"

	"strataos/internal/store"
)

// Selector is the default DKIM selector.
const Selector = "strata"

// Folder is the name of the mail folder in a volume.
const Folder = ".strata-mail"

var (
	labelRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	localRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9._+-]{0,62}[a-z0-9])?$`)
	selectorRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
)

// ValidDomain tells whether d is a domain name with at least two labels.
func ValidDomain(d string) bool {
	if len(d) > 253 || !strings.Contains(d, ".") {
		return false
	}
	labels := strings.Split(d, ".")
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return false
		}
	}
	// The top-level label is never all digits (an IP address is no domain).
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// validEmail: an outside address an alias may forward to.
func validEmail(a string) bool {
	if strings.ContainsAny(a, " \t\r\n,:\"<>") {
		return false
	}
	p, err := mail.ParseAddress(a)
	if err != nil || p.Address != a {
		return false
	}
	at := strings.LastIndex(a, "@")
	return at > 0 && ValidDomain(strings.ToLower(a[at+1:]))
}

// Validate normalises the settings and checks them. accounts are the NAS
// accounts that may have a mailbox (enabled local accounts).
func Validate(c *store.Mail, accounts []string) error {
	c.Hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(c.Hostname), "."))
	seen := map[string]bool{}
	for i := range c.Domains {
		d := &c.Domains[i]
		d.Name = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(d.Name), "."))
		if !ValidDomain(d.Name) {
			return fmt.Errorf("invalid domain name %q", d.Name)
		}
		if seen[d.Name] {
			return fmt.Errorf("the domain %s is listed twice", d.Name)
		}
		seen[d.Name] = true
		if d.DKIMSelector == "" {
			d.DKIMSelector = Selector
		}
		if !selectorRe.MatchString(d.DKIMSelector) {
			return fmt.Errorf("invalid DKIM selector %q", d.DKIMSelector)
		}
	}
	if c.Enabled && len(c.Domains) == 0 {
		return fmt.Errorf("add the domain of your addresses first")
	}
	if c.Hostname == "" && len(c.Domains) > 0 {
		c.Hostname = "mail." + c.Domains[0].Name
	}
	if c.Hostname != "" && !ValidDomain(c.Hostname) {
		return fmt.Errorf("invalid server name %q (a full name like mail.example.com)", c.Hostname)
	}
	if c.QuotaMB < 0 || c.QuotaMB > 16<<20 {
		return fmt.Errorf("invalid mailbox size")
	}
	if c.MaxMessageMB < 0 || c.MaxMessageMB > 200 {
		return fmt.Errorf("the largest message must be between 1 and 200 MB")
	}
	switch c.Spam.Level {
	case "", "relaxed", "normal", "strict":
	default:
		return fmt.Errorf("invalid spam filter level")
	}
	// Accounts: known, once each.
	have := map[string]bool{}
	out := c.Accounts[:0]
	for _, a := range c.Accounts {
		if !slices.Contains(accounts, a.User) {
			return fmt.Errorf("unknown account %q", a.User)
		}
		if have[a.User] {
			continue
		}
		if a.QuotaMB < -1 || a.QuotaMB > 16<<20 {
			return fmt.Errorf("invalid mailbox size for %s", a.User)
		}
		have[a.User] = true
		out = append(out, a)
	}
	c.Accounts = out
	sort.Slice(c.Accounts, func(i, j int) bool { return c.Accounts[i].User < c.Accounts[j].User })
	if c.Postmaster != "" && !have[c.Postmaster] {
		return fmt.Errorf("the postmaster %q has no mailbox", c.Postmaster)
	}
	for _, d := range c.Domains {
		if d.CatchAll != "" && !have[d.CatchAll] {
			return fmt.Errorf("the catch-all account %q of %s has no mailbox", d.CatchAll, d.Name)
		}
	}
	// Aliases: an address of a domain here, not a mailbox, to mailboxes or
	// outside addresses.
	addrs := map[string]bool{}
	for i := range c.Aliases {
		a := &c.Aliases[i]
		a.Address = strings.ToLower(strings.TrimSpace(a.Address))
		local, dom, ok := strings.Cut(a.Address, "@")
		if !ok || !localRe.MatchString(local) || !seen[dom] {
			return fmt.Errorf("invalid alias %q: use name@ one of your domains", a.Address)
		}
		if have[local] {
			return fmt.Errorf("%s is already the mailbox of %s", a.Address, local)
		}
		if local == "postmaster" || local == "abuse" {
			return fmt.Errorf("%s is kept for the postmaster (choose its account instead)", a.Address)
		}
		if addrs[a.Address] {
			return fmt.Errorf("the alias %s is listed twice", a.Address)
		}
		addrs[a.Address] = true
		var to []string
		for _, t := range a.To {
			t = strings.TrimSpace(t)
			switch {
			case t == "":
				continue
			case have[t]:
			case strings.Contains(t, "@") && validEmail(t):
			default:
				return fmt.Errorf("alias %s: %q is neither an account with a mailbox nor an address", a.Address, t)
			}
			if !slices.Contains(to, t) {
				to = append(to, t)
			}
		}
		if len(to) == 0 {
			return fmt.Errorf("alias %s goes nowhere", a.Address)
		}
		a.To = to
	}
	sort.Slice(c.Aliases, func(i, j int) bool { return c.Aliases[i].Address < c.Aliases[j].Address })
	r := &c.Relay
	r.Host = strings.ToLower(strings.TrimSpace(r.Host))
	if r.Host == "" {
		*r = store.MailRelay{}
	} else {
		if !ValidDomain(r.Host) {
			return fmt.Errorf("invalid relay server %q", r.Host)
		}
		if r.Port == 0 {
			r.Port = 587
		}
		if r.Port < 1 || r.Port > 65535 {
			return fmt.Errorf("invalid relay port")
		}
		if strings.ContainsAny(r.User+r.Password, "\r\n") || strings.ContainsAny(r.User, " \t:") {
			return fmt.Errorf("invalid relay account")
		}
		if (r.User == "") != (r.Password == "") {
			return fmt.Errorf("the relay needs both the account and its password (or neither)")
		}
	}
	return nil
}

// Mailbox is an account whose mailbox the server serves.
type Mailbox struct {
	User    string `json:"user"`
	QuotaMB int    `json:"quotaMB"` // 0 = no limit
	Admin   bool   `json:"admin,omitempty"`
}

// Account is what Mailboxes needs to know of a NAS account.
type Account struct {
	User     string
	Admin    bool
	Disabled bool
	Local    bool // not a directory account
}

// Mailboxes resolves the accounts with a mailbox: enabled local accounts
// only, with their effective quota.
func Mailboxes(c store.Mail, accounts []Account) []Mailbox {
	byName := map[string]Account{}
	for _, a := range accounts {
		byName[a.User] = a
	}
	var out []Mailbox
	for _, m := range c.Accounts {
		a, ok := byName[m.User]
		if !ok || a.Disabled || !a.Local {
			continue
		}
		q := m.QuotaMB
		switch q {
		case 0:
			q = c.QuotaMB
		case -1:
			q = 0
		}
		out = append(out, Mailbox{User: m.User, QuotaMB: q, Admin: a.Admin})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
	return out
}

// Postmaster is the account receiving postmaster@ and abuse@: the chosen
// one, else the first administrator, else the first mailbox ("" if none).
func Postmaster(c store.Mail, boxes []Mailbox) string {
	for _, b := range boxes {
		if b.User == c.Postmaster {
			return b.User
		}
	}
	for _, b := range boxes {
		if b.Admin {
			return b.User
		}
	}
	if len(boxes) > 0 {
		return boxes[0].User
	}
	return ""
}

// Addresses lists the addresses of an account: name@ each domain.
func Addresses(c store.Mail, user string) []string {
	var out []string
	for _, d := range c.Domains {
		out = append(out, user+"@"+d.Name)
	}
	return out
}

// PrimaryDomain is the first domain ("" when none).
func PrimaryDomain(c store.Mail) string {
	if len(c.Domains) == 0 {
		return ""
	}
	return c.Domains[0].Name
}

// MaxMessageMB is the effective largest message.
func MaxMessageMB(c store.Mail) int {
	if c.MaxMessageMB <= 0 {
		return 25
	}
	return c.MaxMessageMB
}
