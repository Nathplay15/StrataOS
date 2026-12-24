package mail

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"strings"
	"testing"

	"strataos/internal/store"
)

func cfg() store.Mail {
	return store.Mail{
		Enabled:  true,
		Domains:  []store.MailDomain{{Name: "Example.com."}, {Name: "family.org", CatchAll: "bob"}},
		Accounts: []store.MailAccount{{User: "bob", QuotaMB: -1}, {User: "alice"}, {User: "alice"}},
		Aliases:  []store.MailAlias{{Address: "Contact@example.com", To: []string{"alice", " bob ", "friend@other.net", "alice"}}},
		QuotaMB:  2048,
	}
}

var accounts = []string{"alice", "bob", "carol"}

func validated(t *testing.T) store.Mail {
	t.Helper()
	c := cfg()
	if err := Validate(&c, accounts); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestValidateNormalises(t *testing.T) {
	c := validated(t)
	if c.Domains[0].Name != "example.com" || c.Hostname != "mail.example.com" {
		t.Errorf("names: %+v %s", c.Domains, c.Hostname)
	}
	if c.Domains[0].DKIMSelector != Selector {
		t.Errorf("selector %q", c.Domains[0].DKIMSelector)
	}
	if len(c.Accounts) != 2 || c.Accounts[0].User != "alice" {
		t.Errorf("accounts %+v", c.Accounts)
	}
	a := c.Aliases[0]
	if a.Address != "contact@example.com" || strings.Join(a.To, ",") != "alice,bob,friend@other.net" {
		t.Errorf("alias %+v", a)
	}
}

func TestValidateRefuses(t *testing.T) {
	cases := map[string]func(c *store.Mail){
		"no domain":         func(c *store.Mail) { c.Domains = nil },
		"bad domain":        func(c *store.Mail) { c.Domains[0].Name = "exa mple.com" },
		"ip":                func(c *store.Mail) { c.Domains[0].Name = "192.0.2.1" },
		"twice":             func(c *store.Mail) { c.Domains[1].Name = "example.com" },
		"unknown account":   func(c *store.Mail) { c.Accounts = append(c.Accounts, store.MailAccount{User: "mallory"}) },
		"alias of mailbox":  func(c *store.Mail) { c.Aliases[0].Address = "bob@example.com" },
		"alias elsewhere":   func(c *store.Mail) { c.Aliases[0].Address = "x@other.net" },
		"alias postmaster":  func(c *store.Mail) { c.Aliases[0].Address = "postmaster@example.com" },
		"alias nowhere":     func(c *store.Mail) { c.Aliases[0].To = []string{" "} },
		"alias to stranger": func(c *store.Mail) { c.Aliases[0].To = []string{"carol"} }, // no mailbox
		"alias bad address": func(c *store.Mail) { c.Aliases[0].To = []string{"a b@x.org"} },
		"catch-all":         func(c *store.Mail) { c.Domains[1].CatchAll = "carol" },
		"postmaster":        func(c *store.Mail) { c.Postmaster = "carol" },
		"relay host":        func(c *store.Mail) { c.Relay = store.MailRelay{Host: "smtp provider"} },
		"relay half":        func(c *store.Mail) { c.Relay = store.MailRelay{Host: "smtp.example.net", User: "me"} },
		"relay newline":     func(c *store.Mail) { c.Relay = store.MailRelay{Host: "smtp.example.net", User: "me", Password: "a\nb"} },
		"spam level":        func(c *store.Mail) { c.Spam.Level = "paranoid" },
		"big message":       func(c *store.Mail) { c.MaxMessageMB = 500 },
		"hostname":          func(c *store.Mail) { c.Hostname = "mail" },
	}
	for name, f := range cases {
		c := cfg()
		f(&c)
		if err := Validate(&c, accounts); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Off, nothing is required.
	if err := Validate(&store.Mail{}, nil); err != nil {
		t.Errorf("empty: %v", err)
	}
	c := cfg()
	c.Relay = store.MailRelay{Host: "SMTP.Example.net "}
	if err := Validate(&c, accounts); err != nil || c.Relay.Port != 587 || c.Relay.Host != "smtp.example.net" {
		t.Errorf("relay defaults: %v %+v", err, c.Relay)
	}
}

func env(t *testing.T) Env {
	c := validated(t)
	boxes := Mailboxes(c, []Account{{User: "alice", Local: true}, {User: "bob", Local: true, Admin: true}, {User: "carol", Local: true}})
	return Env{Cfg: c, Boxes: boxes, Root: "/srv/strata/tank/.strata-mail", Cert: "/c.pem", Key: "/k.pem", VmailUID: 990, VmailGID: 985}
}

func TestMailboxes(t *testing.T) {
	c := validated(t)
	boxes := Mailboxes(c, []Account{{User: "alice", Local: true}, {User: "bob", Local: true, Disabled: true}})
	if len(boxes) != 1 || boxes[0].User != "alice" || boxes[0].QuotaMB != 2048 {
		t.Errorf("disabled or quota: %+v", boxes)
	}
	boxes = Mailboxes(c, []Account{{User: "alice"}, {User: "bob", Local: true}})
	if len(boxes) != 1 || boxes[0].User != "bob" || boxes[0].QuotaMB != 0 {
		t.Errorf("directory account or unlimited: %+v", boxes)
	}
	e := env(t)
	if Postmaster(e.Cfg, e.Boxes) != "bob" {
		t.Errorf("postmaster: the administrator")
	}
	e.Cfg.Postmaster = "alice"
	if Postmaster(e.Cfg, e.Boxes) != "alice" {
		t.Errorf("postmaster: the chosen one")
	}
}

func lines(s string) map[string]bool {
	out := map[string]bool{}
	for _, l := range strings.Split(s, "\n") {
		out[l] = true
	}
	return out
}

func TestMaps(t *testing.T) {
	m := RenderMaps(env(t))
	mb := lines(m.Mailboxes)
	for _, a := range []string{"alice@example.com OK", "alice@family.org OK", "bob@example.com OK", "bob@family.org OK"} {
		if !mb[a] {
			t.Errorf("mailbox %s missing:\n%s", a, m.Mailboxes)
		}
	}
	al := lines(m.Aliases)
	for _, a := range []string{
		"alice@family.org alice@family.org", // identity before the catch-all
		"postmaster@example.com bob@example.com",
		"abuse@family.org bob@example.com",
		"contact@example.com alice@example.com, bob@example.com, friend@other.net",
		"@family.org bob@example.com",
	} {
		if !al[a] {
			t.Errorf("alias %q missing:\n%s", a, m.Aliases)
		}
	}
	if al["@example.com bob@example.com"] {
		t.Error("catch-all on the wrong domain")
	}
	se := lines(m.Senders)
	if !se["contact@example.com alice, alice@example.com, alice@family.org, bob, bob@example.com, bob@family.org"] || !se["alice@example.com alice, alice@example.com, alice@family.org"] {
		t.Errorf("senders:\n%s", m.Senders)
	}
	if m.RelayPassword != "" {
		t.Error("relay password without a relay")
	}
	e := env(t)
	e.Cfg.Relay = store.MailRelay{Host: "smtp.example.net", Port: 465, User: "me@example.com", Password: "p w"}
	if m := RenderMaps(e); !strings.Contains(m.RelayPassword, "[smtp.example.net]:465 me@example.com:p w\n") {
		t.Errorf("relay password: %q", m.RelayPassword)
	}
}

func TestPostfixMain(t *testing.T) {
	e := env(t)
	m := lines(RenderPostfixMain(e))
	for _, want := range []string{
		"myhostname = mail.example.com",
		"virtual_mailbox_domains = example.com family.org",
		"virtual_transport = lmtp:unix:private/dovecot-lmtp",
		"smtpd_tls_cert_file = /c.pem",
		"smtpd_milters = inet:127.0.0.1:11332",
		"message_size_limit = 26214400",
		"relayhost = ",
		"smtp_tls_security_level = may",
	} {
		if !m[want] {
			t.Errorf("main.cf lacks %q", want)
		}
	}
	e.Cfg.Relay = store.MailRelay{Host: "smtp.example.net", Port: 465, User: "u", Password: "p"}
	m = lines(RenderPostfixMain(e))
	for _, want := range []string{"relayhost = [smtp.example.net]:465", "smtp_tls_wrappermode = yes", "smtp_tls_security_level = encrypt", "smtp_sasl_auth_enable = yes"} {
		if !m[want] {
			t.Errorf("relay main.cf lacks %q", want)
		}
	}
	e.Cfg.Relay = store.MailRelay{Host: "smtp.example.net", Port: 587}
	m = lines(RenderPostfixMain(e))
	if m["smtp_tls_wrappermode = yes"] || m["smtp_sasl_auth_enable = yes"] || !m["relayhost = [smtp.example.net]:587"] {
		t.Error("relay on 587 without an account")
	}
}

const debianMaster = `# Postfix master process configuration file.
smtp      inet  n       -       y       -       -       smtpd
#submission inet n       -       y       -       -       smtpd
#  -o syslog_name=postfix/submission
submissions inet n       -       y       -       -       smtpd
  -o syslog_name=postfix/submissions
  -o smtpd_tls_wrappermode=yes
pickup    unix  n       -       y       60      1       pickup
lmtp      unix  -       -       y       -       -       lmtp
`

func TestMaster(t *testing.T) {
	once := RenderMaster(debianMaster)
	if RenderMaster(once) != once {
		t.Errorf("not stable:\n%s\n---\n%s", once, RenderMaster(once))
	}
	if strings.Count(once, "\nsubmissions inet") != 1 || strings.Count(once, "\nsubmission inet") != 1 {
		t.Errorf("services defined twice:\n%s", once)
	}
	if !strings.Contains(once, "#submissions inet n       -       y") || !strings.Contains(once, "#  -o smtpd_tls_wrappermode=yes") {
		t.Errorf("package's submissions not commented out:\n%s", once)
	}
	if !strings.Contains(once, "\npickup    unix") || !strings.Contains(once, "smtpd_sender_restrictions=reject_sender_login_mismatch") {
		t.Errorf("block:\n%s", once)
	}
	back := StripMaster(once)
	if strings.Contains(back, "StrataOS") || !strings.Contains(back, "lmtp      unix") {
		t.Errorf("strip:\n%s", back)
	}
}

func TestDovecot(t *testing.T) {
	e := env(t)
	d := RenderDovecot(e)
	for _, want := range []string{
		"dovecot_config_version = 2.4.0",
		"protocols = imap lmtp\n",
		"ssl_server_cert_file = /c.pem",
		"first_valid_uid = 990\nlast_valid_uid = 990",
		"service_name = strata-mail",
		"home:default = /srv/strata/tank/.strata-mail/%{user | username | lower}",
		"postmaster_address = postmaster@example.com",
		"unix_listener /var/spool/postfix/private/dovecot-lmtp {",
		"inet_listener imap {\n    port = 0",
		"path = /etc/dovecot/strata/spam.sieve",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("dovecot.conf lacks %q", want)
		}
	}
	if strings.Contains(d, "pop3") {
		t.Error("POP3 while off")
	}
	e.Cfg.POP3, e.Cfg.IMAP143 = true, true
	d = RenderDovecot(e)
	if !strings.Contains(d, "protocols = imap lmtp pop3") || !strings.Contains(d, "port = 995") || !strings.Contains(d, "port = 143") {
		t.Error("POP3 and IMAP 143")
	}
	if strings.Count(d, "{") != strings.Count(d, "}") {
		t.Error("unbalanced braces")
	}
	u := RenderUsers(e.Boxes)
	if u != "alice:::::::userdb_quota_storage_size=2048M\nbob:::::::\ncarol:::::::\n" && !strings.Contains(u, "alice:::::::userdb_quota_storage_size=2048M\n") {
		t.Errorf("users:\n%s", u)
	}
	if !strings.Contains(u, "bob:::::::\n") {
		t.Errorf("unlimited bob:\n%s", u)
	}
	if !strings.Contains(PAMConf, "pam_listfile.so item=user sense=allow file=/etc/strata/mail-users onerr=fail") {
		t.Error("PAM must refuse accounts without a mailbox")
	}
}

func TestRspamd(t *testing.T) {
	c := validated(t)
	f := RenderRspamd(c)
	if !strings.Contains(f["actions.conf"], "reject = 15;") || !strings.Contains(f["actions.conf"], "greylist = null;") || f["greylist.conf"] != managed+"enabled = false;\n" {
		t.Errorf("normal:\n%s%s", f["actions.conf"], f["greylist.conf"])
	}
	c.Spam.Level = "strict"
	f = RenderRspamd(c)
	if !strings.Contains(f["actions.conf"], "reject = 10;") || !strings.Contains(f["actions.conf"], "greylist = 3;") || !strings.Contains(f["greylist.conf"], "true") {
		t.Errorf("strict:\n%s", f["actions.conf"])
	}
	c.Spam = store.MailSpam{NoReject: true}
	if f := RenderRspamd(c); !strings.Contains(f["actions.conf"], "reject = null;") {
		t.Error("no reject")
	}
	c.Spam = store.MailSpam{Off: true}
	if f := RenderRspamd(c); strings.Contains(f["actions.conf"], "add_header = 6") {
		t.Error("off still files")
	}
	d := f["dkim_signing.conf"]
	if !strings.Contains(d, `"family.org" {`) || !strings.Contains(d, `path = "/var/lib/rspamd/dkim/example.com.strata.key";`) {
		t.Errorf("dkim:\n%s", d)
	}
	for name := range f {
		found := false
		for _, n := range RspamdFiles {
			found = found || n == name
		}
		if !found {
			t.Errorf("%s not in RspamdFiles (uninstall)", name)
		}
	}
}

func TestDKIM(t *testing.T) {
	k, err := GenerateDKIM()
	if err != nil {
		t.Fatal(err)
	}
	v, err := DKIMRecord(k)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(v, "v=DKIM1; k=rsa; p=") {
		t.Fatalf("record %q", v)
	}
	der, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(v, "v=DKIM1; k=rsa; p="))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := x509.ParsePKIXPublicKey(der); err != nil {
		t.Fatal(err)
	}
	if _, err := DKIMRecord("nothing"); err == nil {
		t.Error("no key accepted")
	}
	s := SplitTXT(strings.Repeat("a", 300))
	if s != `"`+strings.Repeat("a", 255)+`" "`+strings.Repeat("a", 45)+`"` {
		t.Errorf("split %s", s)
	}
}

func TestRecords(t *testing.T) {
	c := validated(t)
	k, _ := GenerateDKIM()
	c.Domains[0].DKIMKey = k
	recs := Records(c, "192.0.2.10")
	kinds := map[string]Record{}
	for _, r := range recs {
		kinds[r.Domain+"/"+r.Kind] = r
	}
	if a := kinds["example.com/a"]; a.Name != "mail.example.com" || a.Host != "mail" || a.Type != "A" {
		t.Errorf("A: %+v", a)
	}
	if mx := kinds["family.org/mx"]; mx.Value != "mail.example.com" || mx.Host != "@" || mx.Zone != "family.org. 3600 IN MX 10 mail.example.com." {
		t.Errorf("MX: %+v", mx)
	}
	if spf := kinds["example.com/spf"]; spf.Value != "v=spf1 mx ~all" {
		t.Errorf("SPF: %+v", spf)
	}
	if d := kinds["example.com/dkim"]; d.Host != "strata._domainkey" || !strings.HasPrefix(d.Zone, "strata._domainkey.example.com. 3600 IN TXT \"v=DKIM1") || !strings.Contains(d.Zone, `" "`) {
		t.Errorf("DKIM: %+v", d)
	}
	if _, ok := kinds["family.org/dkim"]; ok {
		t.Error("DKIM record without a key")
	}
	if d := kinds["family.org/dmarc"]; d.Host != "_dmarc" || !strings.Contains(d.Value, "p=quarantine") {
		t.Errorf("DMARC: %+v", d)
	}
	if !kinds["example.com/srv-imaps"].Advanced {
		t.Error("SRV records are advanced")
	}
	c.Relay = store.MailRelay{Host: "smtp-relay.brevo.com", Port: 587}
	if SPF(c) != "v=spf1 mx include:spf.brevo.com ~all" {
		t.Errorf("SPF relay: %s", SPF(c))
	}
	c.Relay.Host = "smtp.unknown-isp.net"
	if SPF(c) != "v=spf1 mx a:smtp.unknown-isp.net ~all" {
		t.Errorf("SPF unknown relay: %s", SPF(c))
	}
	if len(Records(c, "")) == len(recs) {
		t.Error("an A record without an address")
	}
}

type fakeDNS struct {
	mx  map[string][]*net.MX
	txt map[string][]string
	ip  map[string][]net.IPAddr
}

func (f fakeDNS) LookupMX(_ context.Context, n string) ([]*net.MX, error) {
	if v, ok := f.mx[n]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}
func (f fakeDNS) LookupTXT(_ context.Context, n string) ([]string, error) {
	if v, ok := f.txt[n]; ok {
		return v, nil
	}
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}
func (f fakeDNS) LookupIPAddr(_ context.Context, n string) ([]net.IPAddr, error) {
	if v, ok := f.ip[n]; ok {
		return v, nil
	}
	return nil, errors.New("timeout")
}
func (f fakeDNS) LookupSRV(context.Context, string, string, string) (string, []*net.SRV, error) {
	return "", nil, &net.DNSError{IsNotFound: true}
}

func TestCheck(t *testing.T) {
	c := validated(t)
	k, _ := GenerateDKIM()
	c.Domains[0].DKIMKey = k
	dk, _ := DKIMRecord(k)
	recs := Records(c, "192.0.2.10")
	f := fakeDNS{
		mx: map[string][]*net.MX{"example.com": {{Host: "Mail.Example.com.", Pref: 10}}, "family.org": {{Host: "mx.other.net.", Pref: 10}}},
		txt: map[string][]string{
			"example.com":                   {"google-site-verification=x", "v=spf1 mx include:_spf.google.com -all"},
			"strata._domainkey.example.com": {strings.ReplaceAll(dk, "; ", ";")},
			"_dmarc.example.com":            {"v=DMARC1; p=none"},
			"family.org":                    {"v=spf1 a -all"},
		},
	}
	got := map[string]Record{}
	for _, r := range Check(context.Background(), f, recs) {
		got[r.Domain+"/"+r.Kind] = r
	}
	want := map[string]string{
		"example.com/mx": "ok", "family.org/mx": "different", "example.com/spf": "ok", "family.org/spf": "different",
		"example.com/dkim": "ok", "example.com/dmarc": "ok", "family.org/dmarc": "missing", "example.com/a": "error",
		"example.com/srv-imaps": "missing",
	}
	for k, w := range want {
		if got[k].Status != w {
			t.Errorf("%s: %s (found %q), want %s", k, got[k].Status, got[k].Found, w)
		}
	}
	if got["family.org/mx"].Found != "mx.other.net" {
		t.Errorf("found: %q", got["family.org/mx"].Found)
	}
}

func TestPort25(t *testing.T) {
	old := Dial
	defer func() { Dial = old }()
	Dial = func(context.Context, string) (net.Conn, error) { return nil, errors.New("i/o timeout") }
	if ok, why := Port25Open(context.Background()); ok || why != "i/o timeout" {
		t.Errorf("blocked: %v %s", ok, why)
	}
	n := 0
	Dial = func(_ context.Context, addr string) (net.Conn, error) {
		n++
		if n == 1 {
			return nil, errors.New("refused")
		}
		c1, c2 := net.Pipe()
		go func() {
			_, _ = c2.Write([]byte("220 mx ESMTP\r\n"))
			buf := make([]byte, 16)
			_, _ = c2.Read(buf)
			c2.Close()
		}()
		return c1, nil
	}
	if ok, host := Port25Open(context.Background()); !ok || host != Port25Hosts[1] {
		t.Errorf("open: %v %s", ok, host)
	}
}

// The page reads the records as a list, even before any domain is set.
func TestRecordsEmptyIsList(t *testing.T) {
	if r := Records(store.Mail{}, ""); r == nil {
		t.Fatal("nil records for a mail server without domains")
	}
}
