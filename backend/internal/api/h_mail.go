package api

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/docker"
	"strataos/internal/mail"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/vpn"
)

// The built-in mail server (internal/mail): settings, the accounts with a
// mailbox, the DNS records to publish, the port 25 test and the webmail
// (the App Center's Roundcube, set up for this server).

var mailMu sync.Mutex

const mailMask = "********"

// mailVolume is the volume holding the mail: the chosen one, else the first.
func (s *Server) mailVolume(c store.Mail) string {
	if c.Volume != "" {
		return c.Volume
	}
	return nasDefaultVolume(s)
}

// mailRoot is the mail folder ("" without a volume).
func (s *Server) mailRoot(c store.Mail) string {
	v := s.mailVolume(c)
	if v == "" {
		return ""
	}
	return filepath.Join(v, mail.Folder)
}

// mailAccountsOf lists the NAS accounts for mail.Mailboxes.
func mailAccountsOf(st *store.State) []mail.Account {
	var out []mail.Account
	for _, u := range st.Users {
		out = append(out, mail.Account{User: u.Username, Admin: u.Role == "admin", Disabled: u.Disabled, Local: u.Source == ""})
	}
	return out
}

// mailEligible: the accounts that may have a mailbox (local accounts; a
// disabled one keeps its mailbox, served again once enabled).
func mailEligible(st *store.State) []string {
	var out []string
	for _, u := range st.Users {
		if u.Source == "" {
			out = append(out, u.Username)
		}
	}
	return out
}

// mailForget drops the accounts deleted since (their mailbox entries and
// alias targets), so saving the page never trips on them.
func mailForget(c *store.Mail, known []string) {
	c.Accounts = slices.DeleteFunc(c.Accounts, func(a store.MailAccount) bool { return !slices.Contains(known, a.User) })
	for i := range c.Aliases {
		c.Aliases[i].To = slices.DeleteFunc(c.Aliases[i].To, func(t string) bool {
			return !strings.Contains(t, "@") && !slices.Contains(known, strings.TrimSpace(t)) && strings.TrimSpace(t) != ""
		})
	}
	if c.Postmaster != "" && !slices.Contains(known, c.Postmaster) {
		c.Postmaster = ""
	}
	for i := range c.Domains {
		if c.Domains[i].CatchAll != "" && !slices.Contains(known, c.Domains[i].CatchAll) {
			c.Domains[i].CatchAll = ""
		}
	}
}

// applyMail writes the mail server's configuration for the current
// settings and accounts, and starts or stops it.
func (s *Server) applyMail() error {
	mailMu.Lock()
	defer mailMu.Unlock()
	var c store.Mail
	var accts []mail.Account
	s.store.Read(func(st *store.State) {
		c = st.Mail
		accts = mailAccountsOf(st)
	})
	if !c.Enabled {
		mail.Stop()
		return nil
	}
	if mailMoving.Load() {
		return errMailMoving
	}
	e := mail.Env{Cfg: c, Boxes: mail.Mailboxes(c, accts), Root: s.mailRoot(c), Vacations: mailVacationScripts(c, time.Now())}
	var renewed bool
	e.Cert, e.Key, _, renewed = s.mailCertFiles(c)
	var err error
	if e.VmailUID, e.VmailGID, err = mail.Vmail(); err == nil {
		err = mail.Apply(e)
	}
	if err == nil && renewed {
		mail.Reload() // same file names, new certificate
	}
	s.mailWebmailConfig(c)
	if err != nil {
		slog.Warn("mail", "err", err)
	}
	return err
}

// applyMailLogged applies in the background, the error in the log.
func (s *Server) applyMailLogged() {
	var on bool
	s.store.Read(func(st *store.State) { on = st.Mail.Enabled })
	if !on || mailMoving.Load() {
		return
	}
	if err := s.applyMail(); err != nil {
		s.store.Log("error", "mail", "", "Mail server: "+err.Error())
	}
}

// mailWebmailStack is the stack of the App Center's Roundcube ("" if none).
func (s *Server) mailWebmailStack() string {
	if !sys.Has("docker") || s.docker == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stacks, _ := docker.ListStacks(ctx, s.docker)
	return installedApps(stacks)["roundcube"]
}

// mailWebmailConfig writes StrataOS's configuration into Roundcube's config
// folder, when it is installed.
func (s *Server) mailWebmailConfig(c store.Mail) {
	stack := s.mailWebmailStack()
	if stack == "" {
		return
	}
	s.mailWebmailWrite(stack, c)
}

func (s *Server) mailWebmailWrite(stack string, c store.Mail) {
	dir := docker.EnvValue(stack, "DATA_DIR")
	if dir == "" || !strings.HasPrefix(filepath.Clean(dir), storage.MountRoot+"/") {
		return
	}
	cfg := filepath.Join(filepath.Clean(dir), "config")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		return
	}
	p := filepath.Join(cfg, "strataos.php")
	want := mail.RenderRoundcube(c)
	if old, err := os.ReadFile(p); err == nil && string(old) == want {
		return
	}
	if err := sys.WriteFileAtomic(p, []byte(want), 0o644); err != nil {
		slog.Warn("webmail config", "err", err)
	}
}

// mailAfterAppInstall sets up the App Center's Roundcube for this server.
func (s *Server) mailAfterAppInstall(app, stack string) {
	if app != "roundcube" {
		return
	}
	var c store.Mail
	s.store.Read(func(st *store.State) { c = st.Mail })
	s.mailWebmailWrite(stack, c)
}

// mailLoop applies the configuration after start, then every hour picks
// up a renewed certificate (reloading the services) and every day writes
// the out-of-office scripts again (a reply whose end date passed is
// removed; Sieve itself checks the dates in between).
func (s *Server) mailLoop() {
	time.Sleep(45 * time.Second)
	var last string
	var lastApply time.Time
	for {
		var c store.Mail
		s.store.Read(func(st *store.State) { c = st.Mail })
		if c.Enabled && mail.Installed() && !mailMoving.Load() {
			if time.Since(lastApply) > 24*time.Hour {
				s.applyMailLogged()
				lastApply = time.Now()
			}
			cert, key, _, _ := s.mailCertFiles(c)
			id := mailCertID(cert, key)
			if last != "" && id != last {
				mail.Reload()
			}
			last = id
		}
		time.Sleep(time.Hour)
	}
}

type mailBoxView struct {
	User      string   `json:"user"`
	FullName  string   `json:"fullName,omitempty"`
	Addresses []string `json:"addresses"`
	QuotaMB   int      `json:"quotaMB"`
	Used      int64    `json:"used"`
}

type mailAccountView struct {
	User     string `json:"user"`
	FullName string `json:"fullName,omitempty"`
	Admin    bool   `json:"admin,omitempty"`
}

type mailVolumeView struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type mailCertView struct {
	Names       []string  `json:"names"`
	Covers      bool      `json:"covers"`
	SelfSigned  bool      `json:"selfSigned"`
	LetsEncrypt bool      `json:"letsEncrypt"`
	NotAfter    time.Time `json:"notAfter,omitzero"`
}

// mailCert reads the certificate the mail server uses.
func (s *Server) mailCert(c store.Mail) mailCertView {
	v := mailCertView{Names: []string{}}
	// Read only: the files are written when the configuration is applied.
	var b []byte
	le, ok := s.mailLECert(c)
	if ok {
		b = le.Cert
	} else if s.certs != nil {
		certFile, _ := s.certs.Files()
		b, _ = os.ReadFile(certFile)
	}
	blk, _ := pem.Decode(b)
	if blk == nil {
		return v
	}
	x, err := x509.ParseCertificate(blk.Bytes)
	if err != nil {
		return v
	}
	v.Names = append(v.Names, x.DNSNames...)
	v.SelfSigned = x.Issuer.String() == x.Subject.String()
	v.Covers = c.Hostname != "" && x.VerifyHostname(c.Hostname) == nil
	v.LetsEncrypt = ok
	v.NotAfter = x.NotAfter
	return v
}

// mailMasked is the configuration as sent to the browser: no private key,
// no relay password.
func mailMasked(c store.Mail) store.Mail {
	c.Domains = slices.Clone(c.Domains)
	for i := range c.Domains {
		c.Domains[i].DKIMKey = ""
	}
	c.Vacations = nil // each account's own
	if c.Relay.Password != "" {
		c.Relay.Password = mailMask
	}
	if c.Domains == nil {
		c.Domains = []store.MailDomain{}
	}
	if c.Accounts == nil {
		c.Accounts = []store.MailAccount{}
	}
	if c.Aliases == nil {
		c.Aliases = []store.MailAlias{}
	}
	return c
}

// mailVolumes lists the volumes the mail may be kept on.
func (s *Server) mailVolumes() []mailVolumeView {
	out := []mailVolumeView{}
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if !v.USB && v.MountPoint != "" {
				out = append(out, mailVolumeView{Path: v.MountPoint, Name: v.Name})
			}
		}
	})
	if pools, _ := storage.ListZPools(false); len(pools) > 0 {
		for _, p := range pools {
			out = append(out, mailVolumeView{Path: storage.MountRoot + "/" + p.Name, Name: p.Name})
		}
	}
	return out
}

// mailHasMail tells whether a mail folder holds mailboxes.
func mailHasMail(root string) bool {
	entries, err := os.ReadDir(root)
	return err == nil && len(entries) > 0
}

func (s *Server) mailRoutes() {
	go s.mailLoop()

	s.admin("GET /api/mail", func(r *http.Request) (any, error) {
		var c store.Mail
		var accts []mail.Account
		var eligible []mailAccountView
		full := map[string]string{}
		var firewallOn bool
		s.store.Read(func(st *store.State) {
			c = st.Mail
			accts = mailAccountsOf(st)
			for _, u := range st.Users {
				full[u.Username] = u.FullName
				if !u.Disabled && u.Source == "" {
					eligible = append(eligible, mailAccountView{User: u.Username, FullName: u.FullName, Admin: u.Role == "admin"})
				}
			}
			firewallOn = st.Firewall != nil && st.Firewall.Host.Enabled
		})
		fw := s.fwConfig()
		if eligible == nil {
			eligible = []mailAccountView{}
		}
		boxes := mail.Mailboxes(c, accts)
		root := s.mailRoot(c)
		used := mail.Usage(root, boxes)
		views := []mailBoxView{}
		for _, b := range boxes {
			views = append(views, mailBoxView{User: b.User, FullName: full[b.User], Addresses: mail.Addresses(c, b.User), QuotaMB: b.QuotaMB, Used: used[b.User]})
		}
		installed := mail.Installed()
		var services map[string]bool
		if installed {
			services = mail.ServiceState()
		}
		webmail := map[string]any{"installed": false}
		if stack := s.mailWebmailStack(); stack != "" {
			webmail = map[string]any{"installed": true, "stack": stack, "port": docker.EnvValue(stack, "WEB_PORT")}
		}
		return map[string]any{
			"installed":       installed,
			"config":          mailMasked(c),
			"mailboxes":       views,
			"accounts":        eligible,
			"volumes":         s.mailVolumes(),
			"root":            root,
			"hasMail":         mailHasMail(root),
			"services":        services,
			"postmaster":      mail.Postmaster(c, boxes),
			"records":         mail.Records(c, ""),
			"cert":            s.mailCert(c),
			"firewall":        firewallOn,
			"firewallOpen":    mail.HasFirewallRule(fw.Host.Rules),
			"firewallCurrent": mail.FirewallRuleCurrent(fw.Host.Rules, c),
			"firewallPorts":   mail.FirewallPorts(c),
			"moving":          mailMoving.Load(),
			"oldCopy":         c.OldCopy,
			"oldCopySize":     mailOldCopySize(c.OldCopy),
			"webmail":         webmail,
			"docker":          sys.Has("docker"),
			"relaySPF":        mail.RelaySPF(c.Relay.Host),
		}, nil
	})

	s.admin("PUT /api/mail", func(r *http.Request) (any, error) {
		var c store.Mail
		if err := decode(r, &c); err != nil {
			return nil, err
		}
		if c.Enabled && !mail.Installed() {
			return nil, badRequest("install the mail server first")
		}
		if mailMoving.Load() {
			return nil, errMailMoving
		}
		if c.Volume != "" {
			c.Volume = filepath.Clean(c.Volume)
			if !strings.HasPrefix(c.Volume, storage.MountRoot+"/") || !pathOnVolumeFn(s, c.Volume) {
				return nil, badRequest("choose a mounted volume for the mail")
			}
		}
		var eligible []string
		var old store.Mail
		s.store.Read(func(st *store.State) {
			eligible = mailEligible(st)
			old = st.Mail
		})
		// Kept by the NAS, not by the page: the accounts' out-of-office
		// replies and the copy left by a move.
		c.Vacations, c.OldCopy = old.Vacations, old.OldCopy
		// Secrets stay on the NAS: the relay password unless typed again
		// (for the same server), the DKIM keys always.
		if c.Relay.Password == mailMask {
			if !strings.EqualFold(strings.TrimSpace(c.Relay.Host), old.Relay.Host) && old.Relay.Password != "" {
				return nil, badRequest("the relay server changed: type its password again")
			}
			c.Relay.Password = old.Relay.Password
		}
		mailForget(&c, eligible)
		if err := mail.Validate(&c, eligible); err != nil {
			return nil, badErr(err)
		}
		for i := range c.Domains {
			d := &c.Domains[i]
			d.DKIMKey = ""
			for _, o := range old.Domains {
				if o.Name == d.Name && o.DKIMSelector == d.DKIMSelector {
					d.DKIMKey = o.DKIMKey
				}
			}
			if d.DKIMKey == "" {
				k, err := mail.GenerateDKIM()
				if err != nil {
					return nil, err
				}
				d.DKIMKey = k
			}
		}
		// The mail is never left behind on another volume.
		if oldRoot, newRoot := s.mailRoot(old), s.mailRoot(c); oldRoot != "" && newRoot != oldRoot && mailHasMail(oldRoot) {
			return nil, &Error{Status: http.StatusConflict, Msg: "the mail is kept in " + oldRoot + ": use \"Move the mail\" to take it to another volume"}
		}
		if c.Enabled && s.mailRoot(c) == "" {
			return nil, badRequest("create a storage volume first: the mail is kept on it")
		}
		if err := s.store.Update(func(st *store.State) error { st.Mail = c; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "mail", "Changed the mail server settings")
		// Turned off: the mail ports opened from this page close again.
		if old.Enabled && !c.Enabled {
			if err := s.mailFirewall(r.Context(), false); err != nil {
				s.store.Log("warning", "mail", "", "Mail server: the mail ports stay open in the firewall: "+err.Error())
			}
		}
		if err := s.applyMail(); err != nil {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()}
		}
		return nil, nil
	})

	// A new DKIM key for a domain (its DNS record must be published again).
	s.admin("POST /api/mail/domains/{domain}/dkim", func(r *http.Request) (any, error) {
		name := strings.ToLower(r.PathValue("domain"))
		k, err := mail.GenerateDKIM()
		if err != nil {
			return nil, err
		}
		found := false
		if err := s.store.Update(func(st *store.State) error {
			for i := range st.Mail.Domains {
				if st.Mail.Domains[i].Name == name {
					st.Mail.Domains[i].DKIMKey = k
					found = true
				}
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if !found {
			return nil, notFound("unknown domain")
		}
		s.audit(r, "mail", "New DKIM key for "+name)
		if err := s.applyMail(); err != nil {
			return nil, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()}
		}
		return nil, nil
	})

	// The DNS records, checked against the public DNS when asked; ip is the
	// public address (found through the VPN's address service otherwise).
	s.admin("GET /api/mail/dns", func(r *http.Request) (any, error) {
		var c store.Mail
		s.store.Read(func(st *store.State) { c = st.Mail })
		ip := strings.TrimSpace(r.URL.Query().Get("ip"))
		if ip != "" && net.ParseIP(ip) == nil {
			return nil, badRequest("invalid address")
		}
		check := r.URL.Query().Get("check") == "1"
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if ip == "" && check {
			ip, _ = vpn.PublicIP(ctx)
		}
		recs := mail.Records(c, ip)
		if check {
			recs = mail.Check(ctx, net.DefaultResolver, recs)
		}
		return map[string]any{"records": recs, "publicIP": ip}, nil
	})

	// Whether this Internet connection lets mail out on port 25.
	s.admin("POST /api/mail/port25", func(r *http.Request) (any, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		open, detail := mail.Port25Open(ctx)
		return map[string]any{"open": open, "detail": detail}, nil
	})

	// The account's own mail: its addresses and how to set up a mail app.
	s.mailExtraRoutes()

	s.user("GET /api/me/mail", func(r *http.Request) (any, error) {
		me := userOf(r)
		var c store.Mail
		var accts []mail.Account
		s.store.Read(func(st *store.State) {
			c = st.Mail
			accts = mailAccountsOf(st)
		})
		out := map[string]any{"enabled": false}
		if !c.Enabled {
			return out, nil
		}
		for _, b := range mail.Mailboxes(c, accts) {
			if b.User != me {
				continue
			}
			var aliases []string
			for _, a := range c.Aliases {
				if slices.Contains(a.To, me) {
					aliases = append(aliases, a.Address)
				}
			}
			used := mail.Usage(s.mailRoot(c), []mail.Mailbox{b})[me]
			out = map[string]any{
				"enabled":   true,
				"user":      me,
				"addresses": mail.Addresses(c, me),
				"aliases":   aliases,
				"server":    c.Hostname,
				"quotaMB":   b.QuotaMB,
				"used":      used,
				"pop3":      c.POP3,
				"vacation":  mailVacationView(c.Vacations[me]),
			}
			if stack := s.mailWebmailStack(); stack != "" {
				out["webmailPort"] = docker.EnvValue(stack, "WEB_PORT")
			}
		}
		return out, nil
	})
}
