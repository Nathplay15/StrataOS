package mail

import (
	"crypto/tls"
	"encoding/pem"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"strataos/internal/firewall"
	"strataos/internal/store"
)

// ---- Out-of-office replies (Sieve vacation) ----

// VacationScript is the name of each mailbox's own Sieve script (in the
// mailbox's home folder, <root>/<account>): StrataOS writes it from the
// account's out-of-office settings. Dovecot compiles it at delivery.
const VacationScript = "strata.sieve"

const dateLayout = "2006-01-02"

// ValidateVacation normalises and checks an out-of-office reply.
func ValidateVacation(v *store.MailVacation) error {
	v.Start = strings.TrimSpace(v.Start)
	v.End = strings.TrimSpace(v.End)
	v.Subject = strings.TrimSpace(v.Subject)
	v.Message = strings.TrimSpace(strings.ReplaceAll(v.Message, "\r\n", "\n"))
	var start, end time.Time
	var err error
	if v.Start != "" {
		if start, err = time.Parse(dateLayout, v.Start); err != nil {
			return fmt.Errorf("invalid start date")
		}
	}
	if v.End != "" {
		if end, err = time.Parse(dateLayout, v.End); err != nil {
			return fmt.Errorf("invalid end date")
		}
	}
	if v.Start != "" && v.End != "" && end.Before(start) {
		return fmt.Errorf("the end date is before the start date")
	}
	if strings.ContainsAny(v.Subject, "\r\n") || utf8.RuneCountInString(v.Subject) > 200 {
		return fmt.Errorf("invalid subject (one line, 200 characters at most)")
	}
	if !utf8.ValidString(v.Message) || !utf8.ValidString(v.Subject) {
		return fmt.Errorf("invalid text")
	}
	if len(v.Message) > 8000 {
		return fmt.Errorf("the message is too long (8000 characters at most)")
	}
	if v.Enabled && v.Message == "" {
		return fmt.Errorf("write the message to send back")
	}
	return nil
}

// VacationState tells where a reply stands on a day: "off", "scheduled"
// (starts later), "on" or "ended".
func VacationState(v store.MailVacation, today time.Time) string {
	if !v.Enabled {
		return "off"
	}
	d := today.Format(dateLayout)
	switch {
	case v.Start != "" && d < v.Start:
		return "scheduled"
	case v.End != "" && d > v.End:
		return "ended"
	}
	return "on"
}

// sieveString quotes s as a Sieve quoted string (RFC 5228: only the
// backslash and the double quote are escaped; line breaks are allowed).
func sieveString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// RenderVacation returns the account's Sieve script ("" when the reply is
// off or over: the script is then removed). addresses are all the
// addresses of the account, its shared ones included: a reply is only sent
// to mail sent to one of them (not to mailing lists or Bcc copies). The
// dates are checked by Sieve itself at delivery, so a reply starts and
// stops on its own.
func RenderVacation(v store.MailVacation, addresses []string, today time.Time) string {
	if st := VacationState(v, today); st == "off" || st == "ended" || strings.TrimSpace(v.Message) == "" {
		return ""
	}
	var conds []string
	if v.Start != "" {
		conds = append(conds, `currentdate :value "ge" "date" `+sieveString(v.Start))
	}
	if v.End != "" {
		conds = append(conds, `currentdate :value "le" "date" `+sieveString(v.End))
	}
	var addrs []string
	for _, a := range addresses {
		addrs = append(addrs, sieveString(a))
	}
	var b strings.Builder
	b.WriteString("# Managed by StrataOS: the out-of-office reply of this mailbox.\n")
	b.WriteString(`require ["vacation"`)
	if len(conds) > 0 {
		b.WriteString(`, "date", "relational"`)
	}
	b.WriteString("];\n")
	indent := ""
	if len(conds) > 0 {
		fmt.Fprintf(&b, "if allof (%s) {\n", strings.Join(conds, ", "))
		indent = "  "
	}
	b.WriteString(indent + "vacation :days 1")
	if v.Subject != "" {
		b.WriteString(" :subject " + sieveString(v.Subject))
	}
	if len(addrs) > 0 {
		b.WriteString(" :addresses [" + strings.Join(addrs, ", ") + "]")
	}
	b.WriteString(" " + sieveString(v.Message) + ";\n")
	if len(conds) > 0 {
		b.WriteString("}\n")
	}
	return b.String()
}

// AccountAddresses lists every address an account receives: its own
// (name@ each domain) and the shared addresses (aliases) delivering to it.
func AccountAddresses(c store.Mail, user string) []string {
	out := Addresses(c, user)
	for _, a := range c.Aliases {
		if slices.Contains(a.To, user) {
			out = append(out, a.Address)
		}
	}
	return out
}

// ---- Spam learning (Dovecot imapsieve → rspamc) ----

// The scripts run when a message is moved into Junk (spam) or out of it
// (ham), from doc.dovecot.org/2.4.1/core/config/spam_reporting.html. The
// learn scripts must live in sieve_pipe_bin_dir; rspamc talks to rspamd's
// controller on the loopback, where it needs no password.
const (
	SieveReportSpam = `# Managed by StrataOS: a message moved into Junk teaches the spam filter.
require ["vnd.dovecot.pipe", "copy", "imapsieve", "environment", "variables"];
pipe :copy "learn-spam.sh";
`
	SieveReportHam = `# Managed by StrataOS: a message moved out of Junk teaches the spam filter.
require ["vnd.dovecot.pipe", "copy", "imapsieve", "environment", "variables"];
if environment :matches "imap.mailbox" "*" {
  set "mailbox" "${1}";
}
# Deleting spam, or moving it within Junk, teaches nothing.
if anyof (string "${mailbox}" "Trash", string "${mailbox}" "Junk") {
  stop;
}
pipe :copy "learn-ham.sh";
`
)

// LearnScript is the shell script handing a message to rspamd (kind is
// "spam" or "ham"). A failure (rspamd stopped, message already learnt)
// never blocks the move.
func LearnScript(kind string) string {
	return `#!/bin/sh
# Managed by StrataOS: teaches rspamd that the message on stdin is ` + kind + `.
/usr/bin/rspamc -h 127.0.0.1:11334 -t 20 learn_` + kind + ` >/dev/null 2>&1 || cat >/dev/null
exit 0
`
}

// ---- Let's Encrypt certificate ----

// CertBundle is a certificate chain and its private key (PEM).
type CertBundle struct {
	Source   string // where it was found (for the page and the log)
	Cert     []byte // the CERTIFICATE blocks, leaf first
	Key      []byte // the private key block
	NotAfter time.Time
}

// ParseBundle reads a certificate chain and its key; certPEM and keyPEM
// may be the same file (Let's Encrypt's cache keeps both in one). It fails
// when the key does not match the certificate.
func ParseBundle(source string, certPEM, keyPEM []byte) (CertBundle, error) {
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return CertBundle{}, err
	}
	b := CertBundle{Source: source, NotAfter: pair.Leaf.NotAfter}
	for rest := certPEM; ; {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type == "CERTIFICATE" {
			b.Cert = append(b.Cert, pem.EncodeToMemory(blk)...)
		}
	}
	for rest := keyPEM; ; {
		var blk *pem.Block
		blk, rest = pem.Decode(rest)
		if blk == nil {
			break
		}
		if blk.Type == "PRIVATE KEY" || strings.HasSuffix(blk.Type, " PRIVATE KEY") {
			b.Key = pem.EncodeToMemory(blk)
			break
		}
	}
	if len(b.Key) == 0 {
		return CertBundle{}, fmt.Errorf("no private key")
	}
	return b, nil
}

// PickCert chooses the certificate the mail server uses for host among
// the Let's Encrypt certificates StrataOS obtained: one covering host
// (wildcards included), issued by a real authority (not self-signed),
// valid now; the one lasting longest wins. ok is false when none fits:
// the mail server then keeps the NAS certificate.
func PickCert(host string, now time.Time, bundles []CertBundle) (CertBundle, bool) {
	var best CertBundle
	found := false
	for _, b := range bundles {
		pair, err := tls.X509KeyPair(b.Cert, b.Key)
		if err != nil || pair.Leaf == nil {
			continue
		}
		leaf := pair.Leaf
		if host == "" || leaf.VerifyHostname(host) != nil {
			continue
		}
		if now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
			continue
		}
		if leaf.Issuer.String() == leaf.Subject.String() {
			continue // self-signed
		}
		if !found || leaf.NotAfter.After(best.NotAfter) {
			best, found = b, true
			best.NotAfter = leaf.NotAfter
		}
	}
	return best, found
}

// ---- NAS firewall ----

// FirewallComment marks the rule the mail page adds to the NAS firewall.
const FirewallComment = "Mail server (StrataOS)"

// FirewallPorts are the ports the mail server listens on: SMTP 25,
// submissions 465, submission 587, IMAPS 993, and POP3S 995 / IMAP 143
// when they are on.
func FirewallPorts(c store.Mail) []int {
	p := []int{25, 465, 587, 993}
	if c.IMAP143 {
		p = append(p, 143)
	}
	if c.POP3 {
		p = append(p, 995)
	}
	slices.Sort(p)
	return p
}

// FirewallRule is the accept rule for the mail ports, from anywhere.
func FirewallRule(c store.Mail) firewall.Rule {
	var s []string
	for _, p := range FirewallPorts(c) {
		s = append(s, strconv.Itoa(p))
	}
	return firewall.Rule{Dir: "in", Action: "accept", Proto: "tcp", Ports: strings.Join(s, ","), Comment: FirewallComment}
}

// HasFirewallRule tells whether the NAS rules hold the mail page's rule.
func HasFirewallRule(rules []firewall.Rule) bool {
	return slices.ContainsFunc(rules, func(r firewall.Rule) bool { return r.Comment == FirewallComment })
}

// FirewallRuleCurrent tells whether the rule is there, on, and opens
// every port the mail server uses now.
func FirewallRuleCurrent(rules []firewall.Rule, c store.Mail) bool {
	want := FirewallRule(c)
	return slices.ContainsFunc(rules, func(r firewall.Rule) bool {
		return r.Comment == FirewallComment && !r.Disabled && r.Ports == want.Ports && r.Action == "accept"
	})
}

// WithFirewallRule returns the rules with the mail page's rule (replaced
// when there, else added at the end).
func WithFirewallRule(rules []firewall.Rule, c store.Mail) []firewall.Rule {
	out := WithoutFirewallRule(rules)
	return append(out, FirewallRule(c))
}

// WithoutFirewallRule returns the rules without the mail page's rule.
func WithoutFirewallRule(rules []firewall.Rule) []firewall.Rule {
	out := []firewall.Rule{}
	for _, r := range rules {
		if r.Comment != FirewallComment {
			out = append(out, r)
		}
	}
	return out
}

// ---- Moving the mail to another volume ----

// OldFolder is the name the mail folder takes on the previous volume
// after a move (kept until deleted from the page).
const OldFolder = ".strata-mail.old"

// MoveRoom checks there is room for the mail on the new volume: its size,
// a tenth more, and 256 MB for the mail arriving meanwhile.
func MoveRoom(used, free int64) error {
	need := used + used/10 + 256<<20
	if free < need {
		return fmt.Errorf("not enough free space on that volume: %s needed, %s free", sizeText(need), sizeText(free))
	}
	return nil
}

func sizeText(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	default:
		return fmt.Sprintf("%d MB", (n+(1<<20)-1)>>20)
	}
}

// VerifyClean tells whether rsync's checksum comparison (dry run, one
// line per difference) found nothing left to copy.
func VerifyClean(out string) bool {
	return strings.TrimSpace(out) == ""
}
