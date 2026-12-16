// Package cloudmount mounts a cloud folder as a local folder of the NAS
// (/srv/strata/<name>), so the file manager, the apps and the shares see it
// like any other folder. It is a live mount (rclone mount), not a sync:
// the folder can also be shared (SMB, NFS…) through its mountpoint.
//
// Only S3-compatible, WebDAV and full-custom rclone remotes are configured
// from the interface; secrets stay in a root-only rclone.conf (0600) and are
// masked ("********") in every API answer, kept on update when masked.
package cloudmount

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"strataos/internal/netguard"
	"strataos/internal/store"
	"strataos/internal/sys"
)

const (
	// ConfDir holds the rclone configuration of all mounts (root-only).
	ConfDir = "/var/lib/strata/cloudmount"
	// ConfFile is the rclone configuration file.
	ConfFile = ConfDir + "/rclone.conf"
	// UnitsDir is where the mount services are written.
	UnitsDir = "/etc/systemd/system"
	// MountRoot is where the mountpoints live (shares must live under
	// /srv/strata).
	MountRoot = "/srv/strata"
	// Mask is what secrets look like in API answers.
	Mask = "********"
)

// rclone / systemctl are variables so tests can fake them.
var (
	HasRclone = func() bool { return sys.Has("rclone") }
	Obscure   = func(secret string) (string, error) {
		out, err := sys.Run("rclone", "obscure", secret)
		return strings.TrimSpace(out), err
	}
	Systemctl  = func(args ...string) (string, error) { return sys.Run("systemctl", args...) }
	Fusermount = func(dir string) error {
		_, err := sys.Run("fusermount", "-u", dir)
		if err != nil {
			_, err = sys.Run("fusermount3", "-u", dir)
		}
		return err
	}
	IsMounted = func(dir string) bool {
		out, err := sys.Run("mountpoint", "-q", dir)
		return err == nil && strings.TrimSpace(out) == ""
	}
)

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$`)
var safeValueRe = regexp.MustCompile(`^[A-Za-z0-9._:/+@=-]*$`)

// EndpointOK vets a cloud address chosen by the administrator: https to
// anywhere (public or private LAN), plain http only to a literal private or
// loopback address; link-local (cloud metadata) and everything else are
// refused.
func EndpointOK(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("invalid address")
	}
	ip, ipErr := netip.ParseAddr(u.Hostname())
	switch u.Scheme {
	case "https":
		if ipErr == nil && netguard.Blocked(ip) && !ip.IsPrivate() {
			return netguard.ErrBlocked
		}
		return nil
	case "http":
		if ipErr != nil || (!ip.IsPrivate() && !ip.IsLoopback()) || ip.IsLinkLocalUnicast() {
			return errors.New("plain http is only allowed to a private or loopback address; use https")
		}
		return nil
	}
	return errors.New("only http and https addresses are allowed")
}

// Remote is the rclone remote name of a mount.
func Remote(name string) string { return "strata-" + name }

// MountPoint is the local mountpoint of a mount.
func MountPoint(name string) string { return filepath.Join(MountRoot, name) }

// UnitName is the systemd unit of a mount.
func UnitName(name string) string { return "strata-cloudmount-" + name + ".service" }

// Validate checks a mount: name, type, fields, addresses (through netguard:
// https only, but a private LAN address is allowed for a server chosen by the
// administrator, like a webhook), and collisions.
func Validate(m *store.CloudMount, taken map[string]bool) error {
	if !nameRe.MatchString(m.Name) {
		return fmt.Errorf("the name may hold only lower-case letters, digits and dashes (max 32)")
	}
	if taken[m.Name] {
		return fmt.Errorf("a share or a cloud folder already uses the name %q", m.Name)
	}
	// Every value is written into the rclone INI file or the unit: a line
	// break or another control character could add keys or sections.
	for _, v := range []string{m.Endpoint, m.Path, m.AccessKey, m.SecretKey, m.Region, m.URL, m.User, m.Pass} {
		if strings.ContainsFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("control characters (line breaks…) are not allowed in the fields")
		}
	}
	switch m.Type {
	case "s3":
		if m.Endpoint == "" || m.Path == "" || m.AccessKey == "" || m.SecretKey == "" {
			return fmt.Errorf("endpoint, path (bucket), access key and secret key are required")
		}
		if err := EndpointOK(m.Endpoint); err != nil {
			return fmt.Errorf("bad endpoint address: %v", err)
		}
		if strings.Contains(m.Path, "..") || strings.HasPrefix(m.Path, "/") {
			return fmt.Errorf("the path is a bucket or bucket/prefix, without a leading slash")
		}
		if m.Region != "" && !safeValueRe.MatchString(m.Region) {
			return fmt.Errorf("bad region")
		}
	case "webdav":
		if m.URL == "" || m.User == "" || m.Pass == "" {
			return fmt.Errorf("address, user and password are required")
		}
		if err := EndpointOK(m.URL); err != nil {
			return fmt.Errorf("bad address: %v", err)
		}
		if strings.Contains(m.Path, "..") {
			return fmt.Errorf("bad path")
		}
	case "custom":
		if m.Config == "" || m.Path == "" {
			return fmt.Errorf("the rclone configuration and the remote:path are required")
		}
		remote, _, ok := strings.Cut(m.Path, ":")
		if !ok || !nameRe.MatchString(remote) {
			return fmt.Errorf("the path must be remote:path, with a valid remote name")
		}
		if _, _, err := parseINI(m.Config); err != nil {
			return fmt.Errorf("the rclone configuration is not valid: %v", err)
		}
		if !hasSection(m.Config, remote) {
			return fmt.Errorf("the configuration has no [%s] section", remote)
		}
	default:
		return fmt.Errorf("unknown type %q (s3, webdav or custom)", m.Type)
	}
	return nil
}

// hasSection tells whether the INI text has a [name] section.
func hasSection(ini, name string) bool {
	secs, _, _ := parseINI(ini)
	_, ok := secs[name]
	return ok
}

// parseINI parses a small INI (sections + scalar key = value). It refuses
// anything that is not a section header or a scalar pair: no continuations,
// no multiline values.
func parseINI(text string) (sections map[string]map[string]string, order []string, err error) {
	sections = map[string]map[string]string{}
	cur := ""
	for i, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") || strings.HasPrefix(ln, ";") {
			continue
		}
		if strings.HasPrefix(ln, "[") {
			if !strings.HasSuffix(ln, "]") || len(ln) < 3 {
				return nil, nil, fmt.Errorf("line %d: bad section", i+1)
			}
			cur = strings.TrimSpace(ln[1 : len(ln)-1])
			if cur == "" || strings.ContainsAny(cur, "]\n\r") {
				return nil, nil, fmt.Errorf("line %d: bad section name", i+1)
			}
			if _, dup := sections[cur]; !dup {
				sections[cur] = map[string]string{}
				order = append(order, cur)
			}
			continue
		}
		if cur == "" {
			return nil, nil, fmt.Errorf("line %d: a key outside any section", i+1)
		}
		k, v, ok := strings.Cut(ln, "=")
		if !ok {
			return nil, nil, fmt.Errorf("line %d: not key = value", i+1)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if k == "" || strings.ContainsAny(k, " \t[\n\r") || strings.ContainsAny(v, "\n\r") {
			return nil, nil, fmt.Errorf("line %d: bad pair", i+1)
		}
		sections[cur][k] = v
	}
	return sections, order, nil
}

// RenderConf writes the rclone configuration of all mounts: the known types
// are rendered from their fields (secrets obscured), a custom remote is
// re-rendered from its parsed INI.
func RenderConf(mounts []store.CloudMount) (string, error) {
	var b strings.Builder
	names := make([]string, 0, len(mounts))
	byName := map[string]store.CloudMount{}
	for _, m := range mounts {
		names = append(names, m.Name)
		byName[m.Name] = m
	}
	sort.Strings(names)
	for _, name := range names {
		m := byName[name]
		fmt.Fprintf(&b, "[%s]\n", Remote(name))
		switch m.Type {
		case "s3":
			b.WriteString("type = s3\nprovider = Other\n")
			fmt.Fprintf(&b, "endpoint = %s\n", m.Endpoint)
			if m.Region != "" {
				fmt.Fprintf(&b, "region = %s\n", m.Region)
			}
			fmt.Fprintf(&b, "access_key_id = %s\n", m.AccessKey)
			obs, err := Obscure(m.SecretKey)
			if err != nil {
				return "", fmt.Errorf("cannot obscure the secret key of %s: %v", name, err)
			}
			fmt.Fprintf(&b, "secret_access_key = %s\n", obs)
			b.WriteString("force_path_style = true\nno_check_bucket = true\n")
		case "webdav":
			b.WriteString("type = webdav\nvendor = other\n")
			fmt.Fprintf(&b, "url = %s\n", strings.TrimRight(m.URL, "/")+"/"+strings.TrimLeft(m.Path, "/"))
			fmt.Fprintf(&b, "user = %s\n", m.User)
			obs, err := Obscure(m.Pass)
			if err != nil {
				return "", fmt.Errorf("cannot obscure the password of %s: %v", name, err)
			}
			fmt.Fprintf(&b, "pass = %s\n", obs)
		case "custom":
			// The remote of a custom mount is renamed to strata-<name> so
			// the mount command is uniform; re-render the parsed INI.
			secs, order, err := parseINI(m.Config)
			if err != nil {
				return "", err
			}
			remote, path, _ := strings.Cut(m.Path, ":")
			_ = path
			for _, s := range order {
				sec := s
				if s == remote {
					sec = Remote(name)
				}
				fmt.Fprintf(&b, "[%s]\n", sec)
				keys := make([]string, 0, len(secs[s]))
				for k := range secs[s] {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				for _, k := range keys {
					fmt.Fprintf(&b, "%s = %s\n", k, secs[s][k])
				}
			}
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}

// RemotePath is the rclone "remote:path" of a mount (uniform for all types).
func RemotePath(m *store.CloudMount) string {
	if m.Type == "custom" {
		return m.Path
	}
	return Remote(m.Name) + ":" + m.Path
}

// Unit renders the systemd unit of a mount.
func Unit(m *store.CloudMount) string {
	mp := MountPoint(m.Name)
	args := []string{"mount", RemotePath(m), mp,
		"--config", ConfFile,
		"--vfs-cache-mode", "writes",
		"--dir-cache-time", "10s",
		"--vfs-cache-max-size", "2G",
		"--log-level", "INFO",
		"--log-file", "/var/log/" + strings.TrimSuffix(UnitName(m.Name), ".service") + ".log",
	}
	if m.ReadOnly {
		args = append(args, "--read-only")
	}
	return fmt.Sprintf(`[Unit]
Description=StrataOS cloud folder %s
Documentation=https://github.com/Nathplay15/StrataOS
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=/usr/bin/rclone %s
ExecStop=/bin/sh -c 'fusermount -u %s 2>/dev/null || fusermount3 -u %s 2>/dev/null || true'
Restart=on-failure
RestartSec=5s
# Only measures that create no mount namespace: the FUSE mount must
# propagate to the host for the shares and apps to see it, so
# ProtectKernelLogs/ProtectSystem/PrivateTmp/ProtectHome/ProtectProc/
# InaccessiblePaths
# (private mount namespace, slave propagation) would hide the mount.
# The cache lives under /root/.cache, which ProtectHome would also cut.
UMask=0027
NoNewPrivileges=yes
RestrictAddressFamilies=AF_INET AF_INET6 AF_UNIX AF_NETLINK
ProtectClock=yes
ProtectHostname=yes
LockPersonality=yes
RestrictNamespaces=yes
MemoryDenyWriteExecute=yes
RestrictRealtime=yes
KeyringMode=private
SystemCallArchitectures=native

[Install]
WantedBy=multi-user.target
`, m.Name, strings.Join(args, " "), mp, mp)
}

// WriteAll writes the rclone configuration and every mount unit, then reloads
// systemd. Root only. A variable so tests can stub it.
var WriteAll = func(mounts []store.CloudMount) error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("root required")
	}
	conf, err := RenderConf(mounts)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(ConfDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(ConfFile, []byte(conf), 0o600); err != nil {
		return err
	}
	for _, m := range mounts {
		if err := os.MkdirAll(MountPoint(m.Name), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(UnitsDir, UnitName(m.Name)), []byte(Unit(&m)), 0o644); err != nil {
			return err
		}
	}
	if _, err := Systemctl("daemon-reload"); err != nil {
		return err
	}
	return nil
}

// ApplyOne starts/stops and enables/disables one mount's unit. A variable so
// tests can stub it.
var ApplyOne = func(m *store.CloudMount, start bool) error {
	unit := UnitName(m.Name)
	if _, err := Systemctl("daemon-reload"); err != nil {
		return err
	}
	if m.AutoStart {
		if _, err := Systemctl("enable", unit); err != nil {
			return err
		}
	} else {
		_, _ = Systemctl("disable", unit)
	}
	if start {
		if _, err := Systemctl("restart", unit); err != nil {
			return err
		}
	} else {
		if _, err := Systemctl("stop", unit); err != nil {
			return err
		}
	}
	return nil
}

// Stop disables and stops a mount and removes its unit. A variable so tests
// can stub it.
var Stop = func(name string) error {
	unit := UnitName(name)
	_, _ = Systemctl("disable", "--now", unit)
	_ = Fusermount(MountPoint(name))
	_ = os.Remove(filepath.Join(UnitsDir, unit))
	_, _ = Systemctl("daemon-reload")
	return nil
}

// Status tells whether a mount's unit is active and its mountpoint mounted.
// A variable so tests can stub it.
var Status = func(name string) (active, mounted bool) {
	out, err := Systemctl("is-active", UnitName(name))
	active = err == nil && strings.TrimSpace(out) == "active"
	mounted = IsMounted(MountPoint(name))
	return active, mounted
}

// Mask replaces the secrets of a mount by the mask, for API answers.
func MaskSecrets(m *store.CloudMount) {
	if m.SecretKey != "" {
		m.SecretKey = Mask
	}
	if m.Pass != "" {
		m.Pass = Mask
	}
	if m.Config != "" {
		m.Config = Mask
	}
}

// RestoreMasked keeps the previous secret when the new one is the mask.
func RestoreMasked(m, prev *store.CloudMount) {
	if m.SecretKey == Mask {
		m.SecretKey = prev.SecretKey
	}
	if m.Pass == Mask {
		m.Pass = prev.Pass
	}
	if m.Config == Mask {
		m.Config = prev.Config
	}
}
