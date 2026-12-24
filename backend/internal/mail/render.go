package mail

import (
	"fmt"
	"sort"
	"strings"

	"strataos/internal/store"
)

// Env is everything the configuration files are rendered from.
type Env struct {
	Cfg       store.Mail
	Boxes     []Mailbox
	Root      string // mail folder (<volume>/.strata-mail)
	Cert, Key string // the NAS certificate (PEM files)
	VmailUID  int
	VmailGID  int
	// Vacations: the out-of-office script of each mailbox (RenderVacation;
	// none = no reply).
	Vacations map[string]string
}

// Files written by StrataOS.
var (
	PostfixMain    = "/etc/postfix/main.cf"
	PostfixMaster  = "/etc/postfix/master.cf"
	PostfixDir     = "/etc/postfix/strata"
	DovecotConf    = "/etc/dovecot/dovecot.conf"
	DovecotDir     = "/etc/dovecot/strata"
	LearnDir       = "/etc/dovecot/strata/learn"
	MailTLSDir     = "/etc/strata/mail-tls"
	PAMFile        = "/etc/pam.d/strata-mail"
	UsersList      = "/etc/strata/mail-users"
	RspamdLocal    = "/etc/rspamd/local.d"
	DKIMDir        = "/var/lib/rspamd/dkim"
	MilterAddress  = "inet:127.0.0.1:11332"
	DovecotSockets = "/var/spool/postfix/private"
)

// The rspamd files StrataOS writes in local.d (removed with the component).
var RspamdFiles = []string{"actions.conf", "dkim_signing.conf", "arc.conf", "milter_headers.conf", "greylist.conf", "redis.conf", "classifier-bayes.conf"}

const managed = "# Managed by StrataOS — changes are overwritten.\n"

// relayNext is the relayhost value: [host]:port (no MX lookup).
func relayNext(r store.MailRelay) string {
	return fmt.Sprintf("[%s]:%d", r.Host, r.Port)
}

// RenderPostfixMain returns main.cf.
func RenderPostfixMain(e Env) string {
	c := e.Cfg
	var domains []string
	for _, d := range c.Domains {
		domains = append(domains, d.Name)
	}
	var b strings.Builder
	w := func(k, v string) { fmt.Fprintf(&b, "%s = %s\n", k, v) }
	b.WriteString(managed)
	w("compatibility_level", "3.6")
	w("myhostname", c.Hostname)
	w("myorigin", "$myhostname")
	w("mydestination", "localhost, localhost.localdomain")
	w("mynetworks", "127.0.0.0/8 [::1]/128")
	w("inet_interfaces", "all")
	w("inet_protocols", "all")
	w("smtpd_banner", "$myhostname ESMTP")
	w("biff", "no")
	w("append_dot_mydomain", "no")
	w("readme_directory", "no")
	w("alias_maps", "hash:/etc/aliases")
	w("alias_database", "hash:/etc/aliases")
	w("recipient_delimiter", "+")
	w("mailbox_size_limit", "0")
	w("message_size_limit", fmt.Sprint(MaxMessageMB(c)*1024*1024))
	b.WriteString("\n# Mailboxes: the NAS accounts, delivered by Dovecot (LMTP).\n")
	w("virtual_mailbox_domains", strings.Join(domains, " "))
	w("virtual_mailbox_maps", "texthash:"+PostfixDir+"/mailboxes")
	w("virtual_alias_maps", "texthash:"+PostfixDir+"/aliases")
	w("virtual_transport", "lmtp:unix:private/dovecot-lmtp")
	w("smtpd_sender_login_maps", "texthash:"+PostfixDir+"/senders")
	b.WriteString("\n# TLS: the NAS certificate.\n")
	w("smtpd_tls_cert_file", e.Cert)
	w("smtpd_tls_key_file", e.Key)
	w("smtpd_tls_security_level", "may")
	w("smtpd_tls_auth_only", "yes")
	w("smtpd_tls_mandatory_protocols", ">=TLSv1.2")
	w("smtpd_tls_protocols", ">=TLSv1.2")
	w("smtpd_tls_loglevel", "1")
	w("smtp_tls_loglevel", "1")
	w("smtp_tls_CApath", "/etc/ssl/certs")
	b.WriteString("\n# Sign-in to send: the NAS accounts, through Dovecot.\n")
	w("smtpd_sasl_type", "dovecot")
	w("smtpd_sasl_path", "private/auth")
	w("smtpd_sasl_auth_enable", "no")
	w("smtpd_sasl_security_options", "noanonymous")
	b.WriteString("\n# Who may send what.\n")
	w("smtpd_helo_required", "yes")
	w("disable_vrfy_command", "yes")
	w("smtpd_relay_restrictions", "permit_mynetworks, permit_sasl_authenticated, defer_unauth_destination")
	w("smtpd_recipient_restrictions", "permit_mynetworks, permit_sasl_authenticated, reject_unauth_destination, reject_unlisted_recipient")
	w("smtpd_sender_restrictions", "reject_non_fqdn_sender, reject_unknown_sender_domain")
	b.WriteString("\n# Spam filter and DKIM signatures: rspamd.\n")
	w("smtpd_milters", MilterAddress)
	w("non_smtpd_milters", "$smtpd_milters")
	w("milter_default_action", "accept")
	w("milter_protocol", "6")
	w("milter_mail_macros", "i {mail_addr} {client_addr} {client_name} {auth_authen}")
	if c.Relay.Host != "" {
		b.WriteString("\n# Outgoing mail goes through the provider's server (relay).\n")
		w("relayhost", relayNext(c.Relay))
		if c.Relay.Port == 465 {
			w("smtp_tls_wrappermode", "yes")
		}
		w("smtp_tls_security_level", "encrypt")
		if c.Relay.User != "" {
			w("smtp_sasl_auth_enable", "yes")
			w("smtp_sasl_password_maps", "texthash:"+PostfixDir+"/relay_password")
			w("smtp_sasl_security_options", "noanonymous")
			w("smtp_sasl_tls_security_options", "noanonymous")
		}
	} else {
		w("relayhost", "")
		w("smtp_tls_security_level", "may")
	}
	return b.String()
}

const (
	masterBegin = "# BEGIN StrataOS mail (managed)"
	masterEnd   = "# END StrataOS mail"
)

// masterBlock: submission (587, STARTTLS) and submissions (465, TLS), only
// for signed-in accounts, sending as one of their own addresses.
func masterBlock() string {
	opts := []string{
		"smtpd_tls_auth_only=yes",
		"smtpd_sasl_auth_enable=yes",
		"smtpd_client_restrictions=permit_sasl_authenticated,reject",
		"smtpd_sender_restrictions=reject_sender_login_mismatch,permit_sasl_authenticated,reject",
		"smtpd_relay_restrictions=permit_sasl_authenticated,reject",
		"smtpd_recipient_restrictions=permit_sasl_authenticated,reject",
		"milter_macro_daemon_name=ORIGINATING",
	}
	var b strings.Builder
	b.WriteString(masterBegin + "\n")
	b.WriteString("submission inet n       -       n       -       -       smtpd\n")
	b.WriteString("  -o syslog_name=postfix/submission\n  -o smtpd_tls_security_level=encrypt\n")
	for _, o := range opts {
		b.WriteString("  -o " + o + "\n")
	}
	b.WriteString("submissions inet n      -       n       -       -       smtpd\n")
	b.WriteString("  -o syslog_name=postfix/submissions\n  -o smtpd_tls_wrappermode=yes\n")
	for _, o := range opts {
		b.WriteString("  -o " + o + "\n")
	}
	b.WriteString(masterEnd + "\n")
	return b.String()
}

// RenderMaster returns master.cf with StrataOS's block replaced (or added):
// the rest of the package's file is kept. Uncommented submission/submissions
// (or smtps) services outside the block are commented out, Postfix refuses
// a service defined twice.
func RenderMaster(cur string) string {
	var out []string
	lines := strings.Split(strings.TrimRight(cur, "\n"), "\n")
	in, inOther := false, false
	for _, l := range lines {
		switch {
		case strings.TrimSpace(l) == masterBegin:
			in = true
			continue
		case in:
			if strings.TrimSpace(l) == masterEnd {
				in = false
			}
			continue
		}
		f := strings.Fields(l)
		if len(f) >= 2 && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") && !strings.HasPrefix(l, "#") {
			inOther = (f[0] == "submission" || f[0] == "submissions" || f[0] == "smtps" || f[0] == "465") && f[1] == "inet"
			if inOther {
				out = append(out, "#"+l)
				continue
			}
		} else if inOther && (strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t")) {
			out = append(out, "#"+l)
			continue
		}
		if !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t") {
			inOther = false
		}
		out = append(out, l)
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	s := strings.Join(out, "\n")
	if s != "" {
		s += "\n\n"
	}
	return s + masterBlock()
}

// StripMaster removes StrataOS's block (uninstall).
func StripMaster(cur string) string {
	if !strings.Contains(cur, masterBegin) {
		return cur
	}
	var out []string
	in := false
	for _, l := range strings.Split(cur, "\n") {
		if strings.TrimSpace(l) == masterBegin {
			in = true
			continue
		}
		if in {
			if strings.TrimSpace(l) == masterEnd {
				in = false
			}
			continue
		}
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// Maps are Postfix's lookup tables (texthash: no postmap needed).
type Maps struct {
	Mailboxes, Aliases, Senders, RelayPassword string
}

// RenderMaps returns the lookup tables.
func RenderMaps(e Env) Maps {
	c := e.Cfg
	boxes := map[string]bool{}
	for _, b := range e.Boxes {
		boxes[b.User] = true
	}
	primary := PrimaryDomain(c)
	target := func(t string) string {
		if strings.Contains(t, "@") {
			return t
		}
		if boxes[t] && primary != "" {
			return t + "@" + primary
		}
		return ""
	}
	var mb, al, se []string
	pm := Postmaster(c, e.Boxes)
	for _, b := range e.Boxes {
		for _, a := range Addresses(c, b.User) {
			mb = append(mb, a+" OK")
			// Identity: a catch-all never takes a mailbox's mail.
			al = append(al, a+" "+a)
		}
	}
	// Who may send as an address: its accounts, by their sign-in name
	// (Dovecot gives Postfix the account name; the full address is listed
	// too in case a client signs in with it).
	logins := func(u string) []string { return append([]string{u}, Addresses(c, u)...) }
	owners := map[string][]string{}
	for _, b := range e.Boxes {
		for _, a := range Addresses(c, b.User) {
			owners[a] = append(owners[a], logins(b.User)...)
		}
	}
	for _, d := range c.Domains {
		if pm != "" {
			for _, l := range []string{"postmaster", "abuse"} {
				al = append(al, fmt.Sprintf("%s@%s %s", l, d.Name, target(pm)))
			}
			owners["postmaster@"+d.Name] = append(owners["postmaster@"+d.Name], logins(pm)...)
		}
	}
	for _, a := range c.Aliases {
		var to []string
		for _, t := range a.To {
			if x := target(t); x != "" {
				to = append(to, x)
			}
			if boxes[t] {
				owners[a.Address] = append(owners[a.Address], logins(t)...)
			}
		}
		if len(to) > 0 {
			al = append(al, a.Address+" "+strings.Join(to, ", "))
		}
	}
	for _, d := range c.Domains {
		if d.CatchAll != "" && boxes[d.CatchAll] {
			al = append(al, "@"+d.Name+" "+target(d.CatchAll))
		}
	}
	for a, o := range owners {
		var list []string
		for _, u := range o {
			if !contains(list, u) {
				list = append(list, u)
			}
		}
		se = append(se, a+" "+strings.Join(list, ", "))
	}
	sort.Strings(mb)
	sort.Strings(al)
	sort.Strings(se)
	m := Maps{Mailboxes: table(mb), Aliases: table(al), Senders: table(se)}
	if r := c.Relay; r.Host != "" && r.User != "" {
		m.RelayPassword = managed + relayNext(r) + " " + r.User + ":" + r.Password + "\n"
	}
	return m
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func table(lines []string) string {
	if len(lines) == 0 {
		return managed
	}
	return managed + strings.Join(lines, "\n") + "\n"
}

// SieveSpam files the messages rspamd marked as spam into Junk.
const SieveSpam = `# Managed by StrataOS: messages marked as spam go to Junk.
require ["fileinto"];
if anyof (header :is "X-Spam" "Yes", header :matches "X-Spam-Status" "Yes,*") {
  fileinto "Junk";
  stop;
}
`

// RenderDovecot returns dovecot.conf (the whole file: Debian's conf.d is
// not read any more).
func RenderDovecot(e Env) string {
	c := e.Cfg
	protocols := "imap lmtp"
	if c.POP3 {
		protocols += " pop3"
	}
	imap := 0
	if c.IMAP143 {
		imap = 143
	}
	postmaster := "postmaster@" + PrimaryDomain(c)
	if PrimaryDomain(c) == "" {
		postmaster = "postmaster@" + c.Hostname
	}
	// Spam learning: moving a message into Junk or out of it teaches
	// rspamd (imapsieve, IMAP only).
	imapPlugins, learn := "", ""
	if !c.Spam.Off {
		imapPlugins = "    imap_sieve = yes\n"
		learn = fmt.Sprintf(`
# Spam learning: a message moved into Junk is spam, out of Junk is not.
sieve_plugins {
  sieve_imapsieve = yes
  sieve_extprograms = yes
}
sieve_global_extensions {
  vnd.dovecot.pipe = yes
  vnd.dovecot.environment = yes
}
sieve_pipe_bin_dir = %[1]s
mailbox Junk {
  sieve_script report-spam {
    type = before
    cause = copy
    path = %[2]s/report-spam.sieve
  }
}
imapsieve_from Junk {
  sieve_script report-ham {
    type = before
    cause = copy
    path = %[2]s/report-ham.sieve
  }
}
`, LearnDir, DovecotDir)
	}
	var b strings.Builder
	b.WriteString(managed)
	fmt.Fprintf(&b, `dovecot_config_version = 2.4.0
dovecot_storage_version = 2.4.0

protocols = %s
listen = *, ::
log_path = syslog
syslog_facility = mail

ssl = required
ssl_server_cert_file = %s
ssl_server_key_file = %s
ssl_min_protocol = TLSv1.2

auth_mechanisms = plain login
auth_allow_cleartext = no
auth_username_format = %%{user | username | lower}

# The vmail user owns every mailbox; no other user id is accepted.
first_valid_uid = %d
last_valid_uid = %d
first_valid_gid = %d
last_valid_gid = %d

# The NAS password of the account (PAM), for the accounts with a mailbox.
passdb pam {
  service_name = strata-mail
}
userdb passwd-file {
  passwd_file_path = %s/users
  fields {
    uid:default = vmail
    gid:default = vmail
    home:default = %s/%%{user | username | lower}
  }
}

mail_driver = maildir
mail_path = ~/Maildir
mailbox_list_index = yes

namespace inbox {
  inbox = yes
  separator = /
  mailbox Drafts {
    special_use = \Drafts
    auto = subscribe
  }
  mailbox Sent {
    special_use = \Sent
    auto = subscribe
  }
  mailbox Junk {
    special_use = \Junk
    auto = subscribe
    autoexpunge = 30d
  }
  mailbox Trash {
    special_use = \Trash
    auto = subscribe
    autoexpunge = 30d
  }
  mailbox Archive {
    special_use = \Archive
    auto = create
  }
}

mail_plugins {
  quota = yes
}
quota_driver = count
quota "User quota" {
}
quota_exceeded_message = This mailbox is full.
protocol !indexer-worker {
  mail_vsize_bg_after_count = 100
}

protocol imap {
  mail_plugins {
    imap_quota = yes
%s  }
}

protocol lmtp {
  postmaster_address = %s
  mail_plugins {
    sieve = yes
  }
}

sieve_script spam {
  type = before
  path = %s/spam.sieve
}

# Each mailbox's own script: its out-of-office reply, written by StrataOS.
sieve_script personal {
  driver = file
  path = ~/%s
}
%s
service lmtp {
  unix_listener %s/dovecot-lmtp {
    mode = 0600
    user = postfix
    group = postfix
  }
}

service auth {
  unix_listener %s/auth {
    mode = 0660
    user = postfix
    group = postfix
  }
}

service auth-worker {
  user = root
}

service imap-login {
  inet_listener imap {
    port = %d
  }
  inet_listener imaps {
    port = 993
    ssl = yes
  }
}
`, protocols, e.Cert, e.Key, e.VmailUID, e.VmailUID, e.VmailGID, e.VmailGID, DovecotDir, e.Root, imapPlugins, postmaster, DovecotDir, VacationScript, learn, DovecotSockets, DovecotSockets, imap)
	if c.POP3 {
		b.WriteString(`
service pop3-login {
  inet_listener pop3 {
    port = 0
  }
  inet_listener pop3s {
    port = 995
    ssl = yes
  }
}
pop3_uidl_format = %{guid}
`)
	}
	return b.String()
}

// RenderUsers returns Dovecot's user list (passwd-file without passwords:
// PAM checks them) with each mailbox's quota.
func RenderUsers(boxes []Mailbox) string {
	var b strings.Builder
	for _, m := range boxes {
		b.WriteString(m.User + ":::::::")
		if m.QuotaMB > 0 {
			fmt.Fprintf(&b, "userdb_quota_storage_size=%dM", m.QuotaMB)
		}
		b.WriteString("\n")
	}
	return b.String()
}

// RenderUsersList returns the accounts PAM lets in (pam_listfile).
func RenderUsersList(boxes []Mailbox) string {
	var b strings.Builder
	for _, m := range boxes {
		b.WriteString(m.User + "\n")
	}
	return b.String()
}

// PAMConf: the account must have a mailbox, then its NAS password and
// state (locked = disabled) are checked.
var PAMConf = `# Managed by StrataOS
auth     required pam_listfile.so item=user sense=allow file=` + UsersList + ` onerr=fail
auth     required pam_unix.so
account  required pam_unix.so
`

// Thresholds of the spam filter levels: greylist, add header (Junk), reject.
func thresholds(level string) (greylist, header, reject float64) {
	switch level {
	case "relaxed":
		return 7, 9, 20
	case "strict":
		return 3, 4, 10
	}
	return 4, 6, 15
}

// DKIMKeyPath is where rspamd reads the private key of a domain.
func DKIMKeyPath(d store.MailDomain) string {
	return fmt.Sprintf("%s/%s.%s.key", DKIMDir, d.Name, d.DKIMSelector)
}

// RenderRspamd returns the files of /etc/rspamd/local.d, by name.
func RenderRspamd(c store.Mail) map[string]string {
	g, h, r := thresholds(c.Spam.Level)
	greylist := c.Spam.Greylist || c.Spam.Level == "strict"
	out := map[string]string{}
	var a strings.Builder
	a.WriteString(managed)
	if c.Spam.Off {
		// Nothing is filed or refused; signatures still work.
		a.WriteString("reject = null;\nadd_header = null;\ngreylist = null;\nrewrite_subject = null;\n")
	} else {
		if c.Spam.NoReject {
			a.WriteString("reject = null;\n")
		} else {
			fmt.Fprintf(&a, "reject = %g;\n", r)
		}
		fmt.Fprintf(&a, "add_header = %g;\n", h)
		if greylist {
			fmt.Fprintf(&a, "greylist = %g;\n", g)
		} else {
			a.WriteString("greylist = null;\n")
		}
		a.WriteString("rewrite_subject = null;\n")
	}
	out["actions.conf"] = a.String()
	var d strings.Builder
	d.WriteString(managed)
	d.WriteString(`enabled = true;
sign_authenticated = true;
sign_local = true;
use_domain = "header";
use_esld = false;
allow_username_mismatch = true;
allow_hdrfrom_mismatch = false;
domain {
`)
	for _, dom := range c.Domains {
		fmt.Fprintf(&d, "  %q {\n    selector = %q;\n    path = %q;\n  }\n", dom.Name, dom.DKIMSelector, DKIMKeyPath(dom))
	}
	d.WriteString("}\n")
	out["dkim_signing.conf"] = d.String()
	out["arc.conf"] = d.String()
	out["milter_headers.conf"] = managed + `use = ["x-spamd-bar", "x-spam-level", "x-spam-status", "authentication-results"];
authenticated_headers = ["authentication-results"];
`
	out["greylist.conf"] = managed + fmt.Sprintf("enabled = %t;\n", greylist && !c.Spam.Off)
	out["redis.conf"] = managed + "servers = \"127.0.0.1\";\n"
	out["classifier-bayes.conf"] = managed + "backend = \"redis\";\nautolearn = true;\n"
	return out
}

// RenderRoundcube returns the configuration StrataOS adds to the Roundcube
// app of the App Center (its config folder, read after the image's own):
// the server is the NAS itself, reached on the Docker host, whose
// certificate is for the NAS's name (not host.docker.internal), so the
// name is not checked on that local hop. Users sign in with their NAS
// account name; their address is name@ the first domain.
func RenderRoundcube(c store.Mail) string {
	dom := PrimaryDomain(c)
	return fmt.Sprintf(`<?php
// Managed by StrataOS — changes are overwritten.
$config['imap_host'] = 'ssl://host.docker.internal:993';
$config['smtp_host'] = 'ssl://host.docker.internal:465';
$config['smtp_user'] = '%%u';
$config['smtp_pass'] = '%%p';
$config['imap_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['smtp_conn_options'] = ['ssl' => ['verify_peer' => false, 'verify_peer_name' => false]];
$config['username_domain'] = %s;
$config['mail_domain'] = %s;
$config['product_name'] = 'Webmail';
$config['max_message_size'] = '%dM';
`, phpString(dom), phpString(dom), MaxMessageMB(c))
}

// phpString quotes a value for a PHP single-quoted string.
func phpString(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'"
}
