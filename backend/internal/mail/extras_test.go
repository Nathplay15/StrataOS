package mail

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/firewall"
	"strataos/internal/store"
)

func TestValidateVacation(t *testing.T) {
	v := store.MailVacation{Enabled: true, Start: " 2026-12-24 ", End: "2027-01-02", Subject: " Away ", Message: "Back on the 3rd.\r\n"}
	if err := ValidateVacation(&v); err != nil {
		t.Fatal(err)
	}
	if v.Start != "2026-12-24" || v.Subject != "Away" || v.Message != "Back on the 3rd." {
		t.Errorf("not normalised: %+v", v)
	}
	for _, bad := range []store.MailVacation{
		{Enabled: true, Message: ""},
		{Message: "x", Start: "24/12/2026"},
		{Message: "x", End: "2027-13-01"},
		{Message: "x", Start: "2027-01-02", End: "2027-01-01"},
		{Message: "x", Subject: "two\nlines"},
		{Message: strings.Repeat("x", 8001)},
	} {
		if err := ValidateVacation(&bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	// Off with no message: fine (the form saved turned off).
	off := store.MailVacation{}
	if err := ValidateVacation(&off); err != nil {
		t.Error(err)
	}
}

func TestVacationState(t *testing.T) {
	day := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	cases := map[string]store.MailVacation{
		"off":       {Message: "x"},
		"on":        {Enabled: true, Message: "x"},
		"scheduled": {Enabled: true, Start: "2026-12-25", Message: "x"},
		"ended":     {Enabled: true, End: "2026-12-23", Message: "x"},
	}
	for want, v := range cases {
		if got := VacationState(v, day); got != want {
			t.Errorf("%+v: %s, want %s", v, got, want)
		}
	}
	// Both days are included.
	if VacationState(store.MailVacation{Enabled: true, Start: "2026-12-24", End: "2026-12-24"}, day) != "on" {
		t.Error("a one-day reply is on that day")
	}
}

func TestRenderVacation(t *testing.T) {
	day := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	v := store.MailVacation{Enabled: true, Start: "2026-12-24", End: "2027-01-02", Subject: `Away "for" Christmas`, Message: "Hello,\nI am away.\\Back soon."}
	s := RenderVacation(v, []string{"alice@example.com", "family@example.com"}, day)
	for _, want := range []string{
		`require ["vacation", "date", "relational"];`,
		`if allof (currentdate :value "ge" "date" "2026-12-24", currentdate :value "le" "date" "2027-01-02") {`,
		`vacation :days 1 :subject "Away \"for\" Christmas" :addresses ["alice@example.com", "family@example.com"] "Hello,` + "\n" + `I am away.\\Back soon.";`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("script lacks %q:\n%s", want, s)
		}
	}
	if strings.Count(s, "{") != strings.Count(s, "}") {
		t.Errorf("unbalanced:\n%s", s)
	}
	// No dates: no condition, no date extension.
	s = RenderVacation(store.MailVacation{Enabled: true, Message: "Away"}, nil, day)
	if strings.Contains(s, "date") || strings.Contains(s, "if ") || !strings.Contains(s, `vacation :days 1 "Away";`) {
		t.Errorf("plain reply:\n%s", s)
	}
	// Off, or over: no script.
	if RenderVacation(store.MailVacation{Message: "x"}, nil, day) != "" || RenderVacation(store.MailVacation{Enabled: true, End: "2026-12-01", Message: "x"}, nil, day) != "" {
		t.Error("a script for a reply that is off or over")
	}
	// A reply starting later is written now: Sieve checks the date.
	if RenderVacation(store.MailVacation{Enabled: true, Start: "2027-02-01", Message: "x"}, nil, day) == "" {
		t.Error("a scheduled reply must be written in advance")
	}
}

func TestAccountAddresses(t *testing.T) {
	c := store.Mail{Domains: []store.MailDomain{{Name: "example.com"}, {Name: "family.org"}},
		Aliases: []store.MailAlias{{Address: "kids@family.org", To: []string{"alice", "bob"}}, {Address: "bob@family.org", To: []string{"bob"}}}}
	got := strings.Join(AccountAddresses(c, "alice"), " ")
	if got != "alice@example.com alice@family.org kids@family.org" {
		t.Errorf("addresses: %s", got)
	}
}

func TestDovecotSpamLearning(t *testing.T) {
	e := Env{Cfg: store.Mail{Hostname: "mail.example.com", Domains: []store.MailDomain{{Name: "example.com"}}}, Root: "/srv/strata/tank/.strata-mail", Cert: "/c.pem", Key: "/k.pem"}
	d := RenderDovecot(e)
	for _, want := range []string{
		"    imap_quota = yes\n    imap_sieve = yes\n  }",
		"sieve_imapsieve = yes",
		"sieve_extprograms = yes",
		"vnd.dovecot.pipe = yes",
		"vnd.dovecot.environment = yes",
		"sieve_pipe_bin_dir = /etc/dovecot/strata/learn",
		"mailbox Junk {\n  sieve_script report-spam {\n    type = before\n    cause = copy\n    path = /etc/dovecot/strata/report-spam.sieve",
		"imapsieve_from Junk {\n  sieve_script report-ham {",
		"sieve_script personal {\n  driver = file\n  path = ~/strata.sieve\n}",
	} {
		if !strings.Contains(d, want) {
			t.Errorf("dovecot.conf lacks %q", want)
		}
	}
	if strings.Count(d, "{") != strings.Count(d, "}") {
		t.Error("unbalanced braces")
	}
	// Spam filter off: nothing to learn.
	e.Cfg.Spam.Off = true
	d = RenderDovecot(e)
	if strings.Contains(d, "imap_sieve") || strings.Contains(d, "report-spam") || !strings.Contains(d, "sieve_script personal") {
		t.Error("learning while the spam filter is off")
	}
	if strings.Count(d, "{") != strings.Count(d, "}") {
		t.Error("unbalanced braces (spam off)")
	}
	// The scripts: spam into Junk, ham out of it but not to Trash.
	if !strings.Contains(SieveReportSpam, `pipe :copy "learn-spam.sh";`) || !strings.Contains(SieveReportHam, `pipe :copy "learn-ham.sh";`) ||
		!strings.Contains(SieveReportHam, `string "${mailbox}" "Trash"`) {
		t.Error("learning scripts")
	}
	for _, k := range []string{"spam", "ham"} {
		sh := LearnScript(k)
		if !strings.HasPrefix(sh, "#!/bin/sh\n") || !strings.Contains(sh, "rspamc -h 127.0.0.1:11334 -t 20 learn_"+k+" ") || !strings.HasSuffix(sh, "exit 0\n") {
			t.Errorf("learn-%s.sh:\n%s", k, sh)
		}
	}
}

// testCA makes a certificate authority and a certificate it signed for
// names, valid from notBefore to notAfter (PEM).
func testCerts(t *testing.T, names []string, notBefore, notAfter time.Time, selfSigned bool) (certPEM, keyPEM []byte) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Test R3"}, NotBefore: notBefore.Add(-time.Hour), NotAfter: notAfter.Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: notBefore, NotAfter: notAfter}
	parent, signer := caCert, any(caKey)
	if selfSigned {
		parent, signer = leaf, key
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, parent, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	kb, _ := x509.MarshalECPrivateKey(key)
	certPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if !selfSigned {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})...)
	}
	return certPEM, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kb})
}

func TestPickCert(t *testing.T) {
	now := time.Now()
	bundle := func(src string, names []string, from, to time.Time, self bool) CertBundle {
		c, k := testCerts(t, names, from, to, self)
		b, err := ParseBundle(src, c, k)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	ui := bundle("ui", []string{"nas.example.com"}, now.Add(-time.Hour), now.Add(60*24*time.Hour), false)
	wild := bundle("wild", []string{"example.com", "*.example.com"}, now.Add(-time.Hour), now.Add(80*24*time.Hour), false)
	mailOld := bundle("mail-old", []string{"mail.example.com"}, now.Add(-time.Hour), now.Add(10*24*time.Hour), false)
	expired := bundle("expired", []string{"mail.example.com"}, now.Add(-90*24*time.Hour), now.Add(-time.Hour), false)
	self := bundle("self", []string{"mail.example.com"}, now.Add(-time.Hour), now.Add(3650*24*time.Hour), true)
	if len(ui.Cert) == 0 || !strings.Contains(string(ui.Cert), "CERTIFICATE") || strings.Contains(string(ui.Cert), "PRIVATE") || !strings.Contains(string(ui.Key), "EC PRIVATE KEY") {
		t.Fatal("bundle split")
	}
	if strings.Count(string(ui.Cert), "BEGIN CERTIFICATE") != 2 {
		t.Error("the chain must be kept")
	}
	if _, ok := PickCert("mail.example.com", now, []CertBundle{ui, expired, self}); ok {
		t.Error("picked a certificate not for the name, expired or self-signed")
	}
	if b, ok := PickCert("mail.example.com", now, []CertBundle{ui, mailOld, wild, expired}); !ok || b.Source != "wild" {
		t.Errorf("picked %q, want the wildcard (lasts longest)", b.Source)
	}
	if b, ok := PickCert("mail.example.com", now, []CertBundle{mailOld}); !ok || b.Source != "mail-old" {
		t.Error("the exact name")
	}
	if _, ok := PickCert("a.b.example.com", now, []CertBundle{wild}); ok {
		t.Error("a wildcard covers one level only")
	}
	if _, ok := PickCert("", now, []CertBundle{wild}); ok {
		t.Error("no server name, no certificate")
	}
	// A key that is not the certificate's is refused.
	c1, _ := testCerts(t, []string{"mail.example.com"}, now.Add(-time.Hour), now.Add(time.Hour), false)
	_, k2 := testCerts(t, []string{"mail.example.com"}, now.Add(-time.Hour), now.Add(time.Hour), false)
	if _, err := ParseBundle("x", c1, k2); err == nil {
		t.Error("mismatched key accepted")
	}
}

func TestReadBundleFiles(t *testing.T) {
	now := time.Now()
	dir := t.TempDir()
	acme := filepath.Join(dir, "acme")
	domains := filepath.Join(dir, "domains")
	_ = os.MkdirAll(acme, 0o700)
	_ = os.MkdirAll(domains, 0o700)
	// Let's Encrypt's cache: key and chain in one file named by the domain.
	c, k := testCerts(t, []string{"nas.example.com"}, now.Add(-time.Hour), now.Add(time.Hour), false)
	_ = os.WriteFile(filepath.Join(acme, "nas.example.com"), append(k, c...), 0o600)
	_ = os.WriteFile(filepath.Join(acme, "acme_account+key"), k, 0o600)
	// App domains: .crt/.key pairs, and self-signed stand-ins skipped.
	c, k = testCerts(t, []string{"mail.example.com"}, now.Add(-time.Hour), now.Add(time.Hour), false)
	_ = os.WriteFile(filepath.Join(domains, "mail.example.com.crt"), c, 0o644)
	_ = os.WriteFile(filepath.Join(domains, "mail.example.com.key"), k, 0o600)
	c, k = testCerts(t, []string{"x.example.com"}, now.Add(-time.Hour), now.Add(time.Hour), true)
	_ = os.WriteFile(filepath.Join(domains, "x.example.com.self.crt"), c, 0o644)
	_ = os.WriteFile(filepath.Join(domains, "x.example.com.self.key"), k, 0o600)
	got := ReadBundleFiles(acme, domains, filepath.Join(dir, "missing"))
	if len(got) != 2 {
		t.Fatalf("%d bundles", len(got))
	}
	b, ok := PickCert("mail.example.com", now, got)
	if !ok || !strings.HasSuffix(b.Source, "mail.example.com.crt") {
		t.Errorf("picked %+v", b.Source)
	}
	// Export: two files, the key private.
	old := MailTLSDir
	MailTLSDir = filepath.Join(dir, "mail-tls")
	defer func() { MailTLSDir = old }()
	cert, key, changed, err := ExportCert(b)
	if err != nil || !changed {
		t.Fatal(err, changed)
	}
	if fi, _ := os.Stat(key); fi == nil || fi.Mode().Perm() != 0o600 {
		t.Error("the key must be root only")
	}
	if got, _ := os.ReadFile(cert); string(got) != string(b.Cert) {
		t.Error("chain written")
	}
	if _, _, changed, _ := ExportCert(b); changed {
		t.Error("written again without a change")
	}
	RemoveExportedCert()
	if _, err := os.Stat(MailTLSDir); err == nil {
		t.Error("not removed")
	}
}

func TestFirewallRule(t *testing.T) {
	c := store.Mail{}
	r := FirewallRule(c)
	if r.Ports != "25,465,587,993" || r.Proto != "tcp" || r.Action != "accept" || r.Dir != "in" || r.Source != "" {
		t.Errorf("rule: %+v", r)
	}
	c.POP3, c.IMAP143 = true, true
	if FirewallRule(c).Ports != "25,143,465,587,993,995" {
		t.Errorf("with POP3 and IMAP 143: %s", FirewallRule(c).Ports)
	}
	user := firewall.Rule{Dir: "in", Action: "accept", Proto: "tcp", Ports: "22", Comment: "SSH"}
	rules := WithFirewallRule([]firewall.Rule{user}, store.Mail{})
	if len(rules) != 2 || !HasFirewallRule(rules) || !FirewallRuleCurrent(rules, store.Mail{}) {
		t.Fatalf("added: %+v", rules)
	}
	if FirewallRuleCurrent(rules, c) {
		t.Error("POP3 turned on since: the rule is not current")
	}
	rules = WithFirewallRule(rules, c)
	if len(rules) != 2 || !FirewallRuleCurrent(rules, c) {
		t.Errorf("replaced, not added again: %+v", rules)
	}
	rules = WithoutFirewallRule(rules)
	if len(rules) != 1 || rules[0].Comment != "SSH" || HasFirewallRule(rules) {
		t.Errorf("removed: %+v", rules)
	}
	cfg := firewall.Config{Host: firewall.Host{Enabled: true, Rules: WithFirewallRule(nil, c)}}
	if err := cfg.Validate(); err != nil {
		t.Errorf("the rule must pass the firewall's checks: %v", err)
	}
}

func TestMoveRoom(t *testing.T) {
	if err := MoveRoom(10<<30, 12<<30); err != nil {
		t.Error(err)
	}
	if err := MoveRoom(10<<30, 11<<30); err == nil || !strings.Contains(err.Error(), "not enough free space") {
		t.Errorf("tight: %v", err)
	}
	if err := MoveRoom(0, 100<<20); err == nil {
		t.Error("an empty mail folder still needs a margin")
	}
	if !VerifyClean("\n") || VerifyClean("alice/Maildir/cur/1\n") {
		t.Error("VerifyClean")
	}
}
