package mail

import (
	"bufio"
	"context"
	"fmt"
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
	ch, err = write(filepath.Join(DovecotDir, "spam.sieve"), SieveSpam, 0o644)
	if err := note("dovecot.service", ch, err); err != nil {
		return err
	}
	if ch || !exists(filepath.Join(DovecotDir, "spam.svbin")) {
		if out, err := sys.Run("sievec", filepath.Join(DovecotDir, "spam.sieve")); err != nil {
			return fmt.Errorf("sievec: %s %v", out, err)
		}
	}
	ch, err = write(DovecotConf, RenderDovecot(e), 0o644)
	if err := note("dovecot.service", ch, err); err != nil {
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
