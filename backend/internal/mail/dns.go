package mail

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"fmt"
	"net"
	"strings"

	"strataos/internal/store"
)

// GenerateDKIM returns a new 2048-bit RSA private key (PKCS#8 PEM).
func GenerateDKIM() (string, error) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return "", err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), nil
}

// DKIMRecord returns the TXT value publishing the public key of a private
// key (PEM): "v=DKIM1; k=rsa; p=…".
func DKIMRecord(keyPEM string) (string, error) {
	b, _ := pem.Decode([]byte(keyPEM))
	if b == nil {
		return "", fmt.Errorf("no DKIM key")
	}
	var pub any
	switch b.Type {
	case "PRIVATE KEY":
		k, err := x509.ParsePKCS8PrivateKey(b.Bytes)
		if err != nil {
			return "", err
		}
		rk, ok := k.(*rsa.PrivateKey)
		if !ok {
			return "", fmt.Errorf("the DKIM key is not an RSA key")
		}
		pub = &rk.PublicKey
	case "RSA PRIVATE KEY":
		k, err := x509.ParsePKCS1PrivateKey(b.Bytes)
		if err != nil {
			return "", err
		}
		pub = &k.PublicKey
	default:
		return "", fmt.Errorf("unknown DKIM key type %s", b.Type)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return "", err
	}
	return "v=DKIM1; k=rsa; p=" + base64.StdEncoding.EncodeToString(der), nil
}

// SplitTXT cuts a TXT value into strings of at most 255 characters, as
// zone files want them ("…" "…").
func SplitTXT(v string) string {
	var parts []string
	for len(v) > 255 {
		parts = append(parts, `"`+v[:255]+`"`)
		v = v[255:]
	}
	parts = append(parts, `"`+v+`"`)
	return strings.Join(parts, " ")
}

// Record is a DNS record to create at the domain's DNS provider.
type Record struct {
	Domain string `json:"domain"`
	// Kind: mx | a | spf | dkim | dmarc | srv-submission | srv-imaps | autoconfig
	Kind string `json:"kind"`
	Type string `json:"type"` // MX, A, TXT, SRV, CNAME
	// Name: the full name; Host: the part before the domain ("@" for the domain itself).
	Name     string `json:"name"`
	Host     string `json:"host"`
	Value    string `json:"value"`
	Priority int    `json:"priority,omitempty"`
	// Zone: the line for a zone file.
	Zone string `json:"zone"`
	// Advanced: optional (mail apps find the server by themselves).
	Advanced bool `json:"advanced,omitempty"`
	// Status of the last check: ok | missing | different | "" (not checked).
	Status string `json:"status,omitempty"`
	Found  string `json:"found,omitempty"`
}

// relaySPF maps well-known relay servers to their SPF include.
var relaySPF = map[string]string{
	"smtp.gmail.com":                     "_spf.google.com",
	"smtp-relay.gmail.com":               "_spf.google.com",
	"smtp.office365.com":                 "spf.protection.outlook.com",
	"smtp-mail.outlook.com":              "spf.protection.outlook.com",
	"smtp-relay.brevo.com":               "spf.brevo.com",
	"smtp-relay.sendinblue.com":          "spf.brevo.com",
	"smtp.sendgrid.net":                  "sendgrid.net",
	"smtp.mailgun.org":                   "mailgun.org",
	"smtp.eu.mailgun.org":                "mailgun.org",
	"smtp.fastmail.com":                  "spf.messagingengine.com",
	"mail.gandi.net":                     "_mailcust.gandi.net",
	"ssl0.ovh.net":                       "mx.ovh.com",
	"smtp.mail.ovh.net":                  "mx.ovh.com",
	"mail.infomaniak.com":                "spf.infomaniak.ch",
	"smtp.ionos.com":                     "_spf.perfora.net",
	"smtp.ionos.fr":                      "_spf.perfora.net",
	"smtp.ionos.de":                      "_spf.perfora.net",
	"smtp.mailjet.com":                   "spf.mailjet.com",
	"in-v3.mailjet.com":                  "spf.mailjet.com",
	"email-smtp.eu-west-1.amazonaws.com": "amazonses.com",
	"email-smtp.us-east-1.amazonaws.com": "amazonses.com",
}

// RelaySPF returns the SPF include of a relay server ("" when unknown).
func RelaySPF(host string) string { return relaySPF[strings.ToLower(host)] }

// SPF returns the SPF value of the domains: the mail server, plus the
// relay's servers when it sends through one.
func SPF(c store.Mail) string {
	v := "v=spf1 mx"
	if c.Relay.Host != "" {
		if inc := RelaySPF(c.Relay.Host); inc != "" {
			v += " include:" + inc
		} else {
			v += " a:" + c.Relay.Host
		}
	}
	return v + " ~all"
}

// hostOf names the record relative to the domain ("@" for the domain).
func hostOf(name, domain string) string {
	if name == domain {
		return "@"
	}
	return strings.TrimSuffix(name, "."+domain)
}

// Records lists the DNS records each domain needs. publicIP is the
// address the A record of the server name points to ("" when unknown).
func Records(c store.Mail, publicIP string) []Record {
	out := []Record{} // a list for the page, even with no domain yet
	add := func(r Record) {
		r.Host = hostOf(r.Name, r.Domain)
		v := r.Value
		if r.Type == "TXT" {
			v = SplitTXT(v)
		}
		if r.Type == "MX" {
			r.Zone = fmt.Sprintf("%s. 3600 IN MX %d %s.", r.Name, r.Priority, r.Value)
		} else if r.Type == "SRV" || r.Type == "CNAME" {
			r.Zone = fmt.Sprintf("%s. 3600 IN %s %s.", r.Name, r.Type, r.Value)
		} else {
			r.Zone = fmt.Sprintf("%s. 3600 IN %s %s", r.Name, r.Type, v)
		}
		out = append(out, r)
	}
	if c.Hostname != "" && publicIP != "" && len(c.Domains) > 0 {
		// The server's own name, in the domain holding it (else the first).
		typ := "A"
		if strings.Contains(publicIP, ":") {
			typ = "AAAA"
		}
		dom := c.Domains[0].Name
		for _, x := range c.Domains {
			if strings.HasSuffix(c.Hostname, "."+x.Name) {
				dom = x.Name
				break
			}
		}
		add(Record{Domain: dom, Kind: "a", Type: typ, Name: c.Hostname, Value: publicIP})
	}
	for _, d := range c.Domains {
		add(Record{Domain: d.Name, Kind: "mx", Type: "MX", Name: d.Name, Value: c.Hostname, Priority: 10})
		add(Record{Domain: d.Name, Kind: "spf", Type: "TXT", Name: d.Name, Value: SPF(c)})
		if d.DKIMKey != "" {
			if v, err := DKIMRecord(d.DKIMKey); err == nil {
				add(Record{Domain: d.Name, Kind: "dkim", Type: "TXT", Name: d.DKIMSelector + "._domainkey." + d.Name, Value: v})
			}
		}
		add(Record{Domain: d.Name, Kind: "dmarc", Type: "TXT", Name: "_dmarc." + d.Name, Value: "v=DMARC1; p=quarantine; rua=mailto:postmaster@" + d.Name})
		add(Record{Domain: d.Name, Kind: "srv-submission", Type: "SRV", Name: "_submissions._tcp." + d.Name, Value: "0 1 465 " + c.Hostname, Advanced: true})
		add(Record{Domain: d.Name, Kind: "srv-imaps", Type: "SRV", Name: "_imaps._tcp." + d.Name, Value: "0 1 993 " + c.Hostname, Advanced: true})
	}
	return out
}

// Resolver is the part of net.Resolver the check uses.
type Resolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
	LookupSRV(ctx context.Context, service, proto, name string) (string, []*net.SRV, error)
}

func notFound(err error) bool {
	if de, ok := err.(*net.DNSError); ok {
		return de.IsNotFound
	}
	return false
}

// Check looks each record up and sets its Status: ok, missing (nothing
// published), different (another value is published: Found), or error.
func Check(ctx context.Context, r Resolver, recs []Record) []Record {
	out := make([]Record, len(recs))
	for i, rec := range recs {
		out[i] = rec
		var found []string
		var err error
		match := false
		switch rec.Type {
		case "MX":
			var mx []*net.MX
			mx, err = r.LookupMX(ctx, rec.Name)
			for _, m := range mx {
				h := strings.TrimSuffix(strings.ToLower(m.Host), ".")
				found = append(found, h)
				match = match || h == rec.Value
			}
		case "A", "AAAA":
			var ips []net.IPAddr
			ips, err = r.LookupIPAddr(ctx, rec.Name)
			for _, ip := range ips {
				found = append(found, ip.IP.String())
				match = match || ip.IP.Equal(net.ParseIP(rec.Value))
			}
		case "TXT":
			var txt []string
			txt, err = r.LookupTXT(ctx, rec.Name)
			prefix, _, _ := strings.Cut(rec.Value, " ")
			for _, t := range txt {
				if !strings.HasPrefix(t, prefix) && !strings.HasPrefix(t, strings.TrimSuffix(prefix, ";")) {
					continue // another kind of TXT record (site verification…)
				}
				found = append(found, t)
				match = match || txtEqual(rec.Kind, t, rec.Value)
			}
		case "SRV":
			var srv []*net.SRV
			_, srv, err = r.LookupSRV(ctx, "", "", rec.Name)
			want := strings.Fields(rec.Value)
			for _, s := range srv {
				v := fmt.Sprintf("%d %d %d %s", s.Priority, s.Weight, s.Port, strings.TrimSuffix(s.Target, "."))
				found = append(found, v)
				match = match || (len(want) == 4 && fmt.Sprint(s.Port) == want[2] && strings.EqualFold(strings.TrimSuffix(s.Target, "."), want[3]))
			}
		}
		switch {
		case match:
			out[i].Status = "ok"
		case len(found) > 0:
			out[i].Status, out[i].Found = "different", strings.Join(found, " | ")
		case err == nil || notFound(err):
			out[i].Status = "missing"
		default:
			out[i].Status = "error"
		}
	}
	return out
}

// txtEqual compares TXT values the way they matter: DKIM by its key,
// SPF by its mechanisms, DMARC by its policy; spaces and case aside.
func txtEqual(kind, got, want string) bool {
	norm := func(s string) string { return strings.ToLower(strings.Join(strings.Fields(s), " ")) }
	switch kind {
	case "dkim":
		return dkimKey(got) != "" && dkimKey(got) == dkimKey(want)
	case "spf":
		// Every mechanism wanted is there (the user may have added others).
		g := strings.Fields(strings.ToLower(got))
		for _, m := range strings.Fields(strings.ToLower(want)) {
			if strings.HasSuffix(m, "all") {
				continue
			}
			found := false
			for _, x := range g {
				found = found || x == m
			}
			if !found {
				return false
			}
		}
		return true
	case "dmarc":
		return strings.HasPrefix(norm(got), "v=dmarc1")
	}
	return norm(got) == norm(want)
}

func dkimKey(v string) string {
	for _, f := range strings.Split(v, ";") {
		k, val, ok := strings.Cut(strings.TrimSpace(f), "=")
		if ok && strings.TrimSpace(k) == "p" {
			return strings.Join(strings.Fields(val), "")
		}
	}
	return ""
}
