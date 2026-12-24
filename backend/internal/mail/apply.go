package mail

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

// Services of the mail server, in start order.
var Services = []string{"redis-server.service", "rspamd.service", "dovecot.service", "postfix.service"}

// Packages installed by install-mail.sh.
var Packages = []string{"postfix", "dovecot-core", "dovecot-imapd", "dovecot-lmtpd", "dovecot-pop3d", "dovecot-sieve", "rspamd", "redis-server"}

// Installed tells whether the packages are there.
func Installed() bool {
	return exists("/usr/sbin/postfix") && exists("/usr/sbin/dovecot") && exists("/usr/bin/rspamd")
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// Vmail returns the ids of the vmail user (made by the install script).
func Vmail() (uid, gid int, err error) {
	u, err := user.Lookup("vmail")
	if err != nil {
		return 0, 0, fmt.Errorf("the vmail user is missing (install the mail server again)")
	}
	uid, _ = strconv.Atoi(u.Uid)
	gid, _ = strconv.Atoi(u.Gid)
	return uid, gid, nil
}

// write writes a file only when it changed; it tells whether it did.
func write(path, content string, perm os.FileMode) (bool, error) {
	if old, err := os.ReadFile(path); err == nil && string(old) == content {
		_ = os.Chmod(path, perm)
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false, err
	}
	return true, sys.WriteFileAtomic(path, []byte(content), perm)
}

// chownGroup gives a file to root and a group (for a daemon to read it).
func chownGroup(path, group string) {
	if g, err := user.LookupGroup(group); err == nil {
		gid, _ := strconv.Atoi(g.Gid)
		_ = os.Chown(path, 0, gid)
	}
}

// Apply writes the configuration and starts or stops the services.
func Apply(e Env) error {
	if !e.Cfg.Enabled {
		Stop()
		return nil
	}
	if !Installed() {
		return fmt.Errorf("the mail server is not installed")
	}
	if e.Root == "" {
		return fmt.Errorf("no volume to keep the mail on")
	}
	// The mail folder: vmail only.
	if err := os.MkdirAll(e.Root, 0o700); err != nil {
		return err
	}
	_ = os.Chown(e.Root, e.VmailUID, e.VmailGID)
	_ = os.Chmod(e.Root, 0o700)

	changed := map[string]bool{}
	note := func(svc string, ch bool, err error) error {
		if ch {
			changed[svc] = true
		}
		return err
	}
	// rspamd: DKIM keys then local.d.
	if err := os.MkdirAll(DKIMDir, 0o750); err != nil {
		return err
	}
	chownGroup(DKIMDir, "_rspamd")
	for _, d := range e.Cfg.Domains {
		if d.DKIMKey == "" {
			continue
		}
		p := DKIMKeyPath(d)
		ch, err := write(p, d.DKIMKey, 0o640)
		if err := note("rspamd.service", ch, err); err != nil {
			return err
		}
		chownGroup(p, "_rspamd")
	}
	for name, content := range RenderRspamd(e.Cfg) {
		ch, err := write(filepath.Join(RspamdLocal, name), content, 0o644)
		if err := note("rspamd.service", ch, err); err != nil {
			return err
		}
	}
	// Dovecot.
	ch, err := write(PAMFile, PAMConf, 0o644)
	if err := note("dovecot.service", ch, err); err != nil {
		return err
	}
	if _, err := write(UsersList, RenderUsersList(e.Boxes), 0o644); err != nil {
		return err
	}
	ch, err = write(filepath.Join(DovecotDir, "users"), RenderUsers(e.Boxes), 0o640)
	if err := note("dovecot-users", ch, err); err != nil {
		return err
	}
	chownGroup(filepath.Join(DovecotDir, "users"), "dovecot")
	sieveCh := map[string]bool{}
	ch, err = write(filepath.Join(DovecotDir, "spam.sieve"), SieveSpam, 0o644)
	sieveCh["spam"] = ch
	if err := note("dovecot.service", ch, err); err != nil {
		return err
	}
	// Spam learning: the imapsieve scripts and the programs they run.
	for name, content := range map[string]string{"report-spam": SieveReportSpam, "report-ham": SieveReportHam} {
		ch, err := write(filepath.Join(DovecotDir, name+".sieve"), content, 0o644)
		sieveCh[name] = ch
		if err := note("dovecot.service", ch, err); err != nil {
			return err
		}
	}
	for _, kind := range []string{"spam", "ham"} {
		if _, err := write(filepath.Join(LearnDir, "learn-"+kind+".sh"), LearnScript(kind), 0o755); err != nil {
			return err
		}
	}
	ch, err = write(DovecotConf, RenderDovecot(e), 0o644)
	if err := note("dovecot.service", ch, err); err != nil {
		return err
	}
	// Compiled after dovecot.conf: sievec reads it for the extensions the
	// scripts need. The spam filing script is required; the learning
	// scripts are compiled at first use when sievec cannot.
	for _, name := range []string{"spam", "report-spam", "report-ham"} {
		if name != "spam" && e.Cfg.Spam.Off {
			continue
		}
		if !sieveCh[name] && !ch && exists(filepath.Join(DovecotDir, name+".svbin")) {
			continue
		}
		if out, err := sys.Run("sievec", filepath.Join(DovecotDir, name+".sieve")); err != nil {
			if name == "spam" {
				return fmt.Errorf("sievec: %s %v", out, err)
			}
			slog.Warn("mail: sievec", "script", name, "out", strings.TrimSpace(out), "err", err)
		}
	}
	// Out-of-office replies: each mailbox's own script.
	if err := writeVacations(e); err != nil {
		return err
	}
	// Postfix.
	maps := RenderMaps(e)
	for name, content := range map[string]string{"mailboxes": maps.Mailboxes, "aliases": maps.Aliases, "senders": maps.Senders} {
		ch, err := write(filepath.Join(PostfixDir, name), content, 0o644)
		if err := note("postfix-maps", ch, err); err != nil {
			return err
		}
	}
	pw := filepath.Join(PostfixDir, "relay_password")
	if maps.RelayPassword != "" {
		ch, err := write(pw, maps.RelayPassword, 0o600)
		if err := note("postfix-maps", ch, err); err != nil {
			return err
		}
	} else if exists(pw) {
		_ = os.Remove(pw)
		changed["postfix-maps"] = true
	}
	ch, err = write(PostfixMain, RenderPostfixMain(e), 0o644)
	if err := note("postfix.service", ch, err); err != nil {
		return err
	}
	cur, _ := os.ReadFile(PostfixMaster)
	ch, err = write(PostfixMaster, RenderMaster(string(cur)), 0o644)
	if err := note("postfix.service", ch, err); err != nil {
		return err
	}
	if _, err := os.Stat("/etc/aliases.db"); err != nil {
		_, _ = sys.Run("newaliases")
	}
	if out, err := sys.Run("postfix", "check"); err != nil {
		return fmt.Errorf("postfix check: %s %v", strings.TrimSpace(out), err)
	}
	if out, err := sys.Run("doveconf", "-n"); err != nil {
		return fmt.Errorf("dovecot configuration: %s %v", strings.TrimSpace(out), err)
	}
	// Start what is stopped, restart what changed.
	for _, svc := range Services {
		if _, err := sys.Run("systemctl", "enable", svc); err != nil {
			return err
		}
		active, _ := sys.Run("systemctl", "is-active", svc)
		action := ""
		switch {
		case strings.TrimSpace(active) != "active":
			action = "restart"
		case changed[svc]:
			action = "restart"
		case svc == "dovecot.service" && changed["dovecot-users"]:
			action = "reload"
		case svc == "postfix.service" && changed["postfix-maps"]:
			action = "reload" // texthash tables are read at start
		}
		if action == "" {
			continue
		}
		if out, err := sys.Run("systemctl", action, svc); err != nil {
			return fmt.Errorf("%s %s: %s %v", action, svc, strings.TrimSpace(out), err)
		}
	}
	return nil
}

// Stop stops and disables the services (the configuration stays).
func Stop() {
	if !Installed() {
		return
	}
	for i := len(Services) - 1; i >= 0; i-- {
		svc := Services[i]
		if svc == "redis-server.service" {
			continue // may serve something else
		}
		_, _ = sys.Run("systemctl", "disable", "--now", svc)
	}
}

// Reload makes the services read the certificate again.
func Reload() {
	for _, svc := range []string{"dovecot.service", "postfix.service"} {
		_, _ = sys.Run("systemctl", "reload", svc)
	}
}

// ServiceState reports whether each service runs.
func ServiceState() map[string]bool {
	out := map[string]bool{}
	for _, svc := range Services {
		a, _ := sys.Run("systemctl", "is-active", svc)
		out[strings.TrimSuffix(svc, ".service")] = strings.TrimSpace(a) == "active"
	}
	return out
}

// Usage is the size of each mailbox folder in bytes (du).
func Usage(root string, boxes []Mailbox) map[string]int64 {
	out := map[string]int64{}
	for _, b := range boxes {
		dir := filepath.Join(root, b.User)
		if !exists(dir) {
			continue
		}
		s, err := sys.Run("du", "-sb", "--", dir)
		if err != nil {
			continue
		}
		f := strings.Fields(s)
		if len(f) > 0 {
			n, _ := strconv.ParseInt(f[0], 10, 64)
			out[b.User] = n
		}
	}
	return out
}

// Port25Hosts are mail servers of big providers, used to tell whether this
// connection may send mail on port 25 (only a connection is opened; the
// server's greeting is read, nothing is sent).
var Port25Hosts = []string{"gmail-smtp-in.l.google.com", "mx1.mail.ovh.net", "mx00.ionos.com"}

// Dial opens a TCP connection (a variable for tests).
var Dial = func(ctx context.Context, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 6 * time.Second}
	return d.DialContext(ctx, "tcp", addr)
}

// Port25Open tells whether one of Port25Hosts answers on port 25 with an
// SMTP greeting (220): when none does, the provider blocks the port and
// the mail must go through a relay.
func Port25Open(ctx context.Context) (bool, string) {
	last := ""
	for _, h := range Port25Hosts {
		c, err := Dial(ctx, net.JoinHostPort(h, "25"))
		if err != nil {
			last = err.Error()
			continue
		}
		_ = c.SetDeadline(time.Now().Add(8 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		_, _ = c.Write([]byte("QUIT\r\n"))
		_ = c.Close()
		if err == nil && strings.HasPrefix(line, "220") {
			return true, h
		}
		if err != nil {
			last = err.Error()
		} else {
			last = strings.TrimSpace(line)
		}
	}
	return false, last
}

// writeVacations writes the out-of-office script of each mailbox that has
// one and removes the others' (with their compiled copy). The folder of a
// mailbox belongs to vmail, which compiles the script at delivery.
func writeVacations(e Env) error {
	for _, b := range e.Boxes {
		home := filepath.Join(e.Root, b.User)
		p := filepath.Join(home, VacationScript)
		script := e.Vacations[b.User]
		if script == "" {
			for _, f := range []string{p, strings.TrimSuffix(p, ".sieve") + ".svbin"} {
				if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
					return err
				}
			}
			continue
		}
		if !exists(home) {
			if err := os.MkdirAll(home, 0o700); err != nil {
				return err
			}
			_ = os.Chown(home, e.VmailUID, e.VmailGID)
		}
		if _, err := write(p, script, 0o600); err != nil {
			return err
		}
		_ = os.Chown(p, e.VmailUID, e.VmailGID)
	}
	return nil
}

// ExportCert writes the Let's Encrypt certificate the mail server uses
// (root only, outside StrataOS's data folder); changed tells whether the
// files are new.
func ExportCert(b CertBundle) (cert, key string, changed bool, err error) {
	cert, key = filepath.Join(MailTLSDir, "fullchain.pem"), filepath.Join(MailTLSDir, "privkey.pem")
	if err = os.MkdirAll(MailTLSDir, 0o700); err != nil {
		return
	}
	c1, err := write(key, string(b.Key), 0o600)
	if err != nil {
		return
	}
	c2, err := write(cert, string(b.Cert), 0o644)
	return cert, key, c1 || c2, err
}

// RemoveExportedCert removes the exported certificate (none fits any more,
// or the component is removed).
func RemoveExportedCert() {
	_ = os.RemoveAll(MailTLSDir)
}

// ReadBundleFiles reads Let's Encrypt certificates from folders StrataOS
// keeps them in: <name>.crt with <name>.key, and Let's Encrypt cache files
// holding both (no extension). Self-signed stand-ins (.self.crt) and
// unreadable files are skipped.
func ReadBundleFiles(dirs ...string) []CertBundle {
	var out []CertBundle
	for _, dir := range dirs {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, en := range entries {
			n := en.Name()
			if en.IsDir() || strings.HasSuffix(n, ".self.crt") || strings.HasSuffix(n, ".self.key") || strings.HasSuffix(n, ".key") {
				continue
			}
			p := filepath.Join(dir, n)
			certPEM, err := os.ReadFile(p)
			if err != nil || !bytes.Contains(certPEM, []byte("CERTIFICATE")) {
				continue
			}
			keyPEM := certPEM
			if base, ok := strings.CutSuffix(n, ".crt"); ok {
				if keyPEM, err = os.ReadFile(filepath.Join(dir, base+".key")); err != nil {
					continue
				}
			}
			if b, err := ParseBundle(p, certPEM, keyPEM); err == nil {
				out = append(out, b)
			}
		}
	}
	return out
}

// Copy copies the mail folder from to the new folder to (made, must not
// exist) and checks every file against the original by its content: an
// error leaves to removed. The services must be stopped.
func Copy(ctx context.Context, from, to string, logf func(string, ...any)) error {
	if exists(to) {
		return fmt.Errorf("%s already exists", to)
	}
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	fail := func(err error) error {
		_ = os.RemoveAll(to)
		return err
	}
	logf("copying %s to %s", from, to)
	if out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour}, "rsync", "-aH", "--numeric-ids", "--", from+"/", to+"/"); err != nil {
		return fail(fmt.Errorf("copy: %s %v", strings.TrimSpace(out), err))
	}
	logf("checking the copy")
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour}, "rsync", "-aHc", "--numeric-ids", "--delete", "--dry-run", "--out-format=%n", "--", from+"/", to+"/")
	if err != nil {
		return fail(fmt.Errorf("check: %s %v", strings.TrimSpace(out), err))
	}
	if !VerifyClean(out) {
		return fail(fmt.Errorf("the copy differs from the original: %s", firstLines(out, 5)))
	}
	return nil
}

func firstLines(s string, n int) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	if len(l) > n {
		l = append(l[:n], "…")
	}
	return strings.Join(l, ", ")
}

// StopForMove stops the services reading and writing the mailboxes
// (Postfix too: senders keep the mail and try again later).
func StopForMove() error {
	for _, svc := range []string{"postfix.service", "dovecot.service"} {
		if out, err := sys.Run("systemctl", "stop", svc); err != nil {
			return fmt.Errorf("stop %s: %s %v", svc, strings.TrimSpace(out), err)
		}
	}
	return nil
}

// StartAfterMove starts them again (when the move failed: nothing changed).
func StartAfterMove() {
	for _, svc := range []string{"dovecot.service", "postfix.service"} {
		_, _ = sys.Run("systemctl", "start", svc)
	}
}
