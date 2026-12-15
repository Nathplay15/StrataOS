// Package ha pairs two StrataOS NAS for high availability: the primary
// replicates accounts, share definitions and data to the secondary, and a
// virtual IP address (keepalived, VRRP) moves to the secondary when the
// primary stops answering.
package ha

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

var (
	KeepalivedConf = "/etc/keepalived/keepalived.conf"
	StateFile      = "/run/strata/ha-state"
	NotifyScript   = "/usr/lib/strata/scripts/ha-notify"
	AuthorizedKeys = "/root/.ssh/authorized_keys"
	StorageRoot    = "/srv/strata"
	keyMarker      = "strata-ha"
)

func Installed() bool {
	return fileExists("/usr/sbin/keepalived") && rrsync() != ""
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// rrsync restricts the replication key to rsync inside the storage.
func rrsync() string {
	for _, p := range []string{"/usr/bin/rrsync", "/usr/share/doc/rsync/scripts/rrsync"} {
		if fileExists(p) {
			return p
		}
	}
	return ""
}

var (
	hostRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-:]{0,252}$`)
	ifaceRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\-]{0,14}$`)
	// authPassRe: the VRRP PASS password keepalived accepts (8 hex chars).
	authPassRe = regexp.MustCompile(`^[0-9a-fA-F]{8}$`)
)

// ValidPeer checks one VRRP peer address: it lands in the keepalived
// configuration file, so anything but a plain address is refused (a newline
// would inject configuration — root code execution through keepalived).
func ValidPeer(p string) bool {
	ip := net.ParseIP(p)
	return ip != nil && ip.To4() != nil
}

// ValidToken checks a shared HA/cluster token: 64 lowercase hex chars.
func ValidToken(t string) bool {
	if len(t) != 64 {
		return false
	}
	_, err := hex.DecodeString(t)
	return err == nil && t == strings.ToLower(t)
}

// Validate checks the settings typed on the primary.
func Validate(c *store.HA) error {
	if !hostRe.MatchString(c.PeerHost) {
		return fmt.Errorf("invalid address of the other NAS")
	}
	ip, n, err := net.ParseCIDR(c.VIP)
	if err != nil || ip.To4() == nil {
		return fmt.Errorf("the shared address must be an IPv4 address with its prefix, e.g. 192.168.1.50/24")
	}
	if ones, _ := n.Mask.Size(); ones < 8 || ones > 30 {
		return fmt.Errorf("invalid prefix length")
	}
	if !ifaceRe.MatchString(c.Interface) {
		return fmt.Errorf("invalid network interface")
	}
	if c.VRID == 0 {
		c.VRID = 51
	}
	if c.VRID < 1 || c.VRID > 255 {
		return fmt.Errorf("the VRRP router ID must be between 1 and 255")
	}
	if c.Interval <= 0 {
		c.Interval = 15
	}
	if c.Interval > 24*60 {
		return fmt.Errorf("replication interval too long")
	}
	if c.Role != "" && c.Role != "primary" && c.Role != "secondary" {
		return fmt.Errorf("invalid role")
	}
	// Empty is allowed here: pairing generates the password before the
	// configuration is applied (ApplyKeepalived refuses an empty one).
	if c.AuthPass != "" && !authPassRe.MatchString(c.AuthPass) {
		return fmt.Errorf("invalid VRRP password")
	}
	for _, p := range c.Peers {
		if !ValidPeer(p) {
			return fmt.Errorf("invalid peer address %q", p)
		}
	}
	return nil
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// ResolveIPv4 returns host as an IPv4 address (resolving a DNS name), or ""
// when it cannot: keepalived unicast peers must be plain addresses.
func ResolveIPv4(ctx context.Context, host string) string {
	if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
		return ip.String()
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip4", host)
	if err != nil || len(ips) == 0 {
		return ""
	}
	return ips[0].String()
}

// SelfIP returns the first IPv4 address of iface that is not the VIP.
func SelfIP(iface, vip string) string {
	out, err := sys.Run("ip", "-4", "-o", "addr", "show", "dev", iface)
	if err != nil {
		return ""
	}
	v, _, _ := strings.Cut(vip, "/")
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "inet" {
				if a, _, _ := strings.Cut(f[i+1], "/"); a != v {
					return a
				}
			}
		}
	}
	return ""
}

// InterfaceFor finds the interface whose IPv4 network contains vip.
func InterfaceFor(vip string) string {
	ip, _, err := net.ParseCIDR(vip)
	if err != nil {
		return ""
	}
	out, _ := sys.Run("ip", "-4", "-o", "addr", "show")
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		for i := 0; i+1 < len(f); i++ {
			if f[i] == "inet" {
				if _, n, err := net.ParseCIDR(f[i+1]); err == nil && n.Contains(ip) {
					return f[1]
				}
			}
		}
	}
	return ""
}

// RenderKeepalived returns the VRRP configuration. Both NAS start as BACKUP
// with nopreempt: the primary (higher priority) wins the first election, and
// a primary coming back never takes the address back by itself (the
// secondary may hold newer data).
func RenderKeepalived(c store.HA, self string) string {
	prio, delay := 100, 30
	if c.Priority > 0 {
		prio = c.Priority
	}
	if c.Role == "primary" {
		prio, delay = 150, 0
	}
	peers := c.Peers
	if len(peers) == 0 {
		peers = []string{c.PeerHost}
	}
	// Defense in depth: an invalid peer never reaches the configuration file
	// (Validate refuses the whole configuration; here it is just dropped).
	var valid []string
	for _, p := range peers {
		if ValidPeer(p) && !contains(valid, p) {
			valid = append(valid, p)
		}
	}
	peers = valid
	peerBlock := ""
	if len(peers) > 0 {
		peerBlock = "    unicast_peer {\n        " + strings.Join(peers, "\n        ") + "\n    }\n"
	}
	startup := ""
	if delay > 0 {
		// The secondary waits before taking part, so that the primary (higher
		// priority) wins the first election when both start together.
		startup = fmt.Sprintf("    vrrp_startup_delay %d\n", delay)
	}
	return fmt.Sprintf(`# Managed by StrataOS — changes are overwritten.
global_defs {
    router_id strata_%s
    script_user root
    enable_script_security
%s}

vrrp_instance STRATA {
    state BACKUP
    nopreempt
    interface %s
    virtual_router_id %d
    priority %d
    advert_int 1
    authentication {
        auth_type PASS
        auth_pass %s
    }
    unicast_src_ip %s
%s    virtual_ipaddress {
        %s dev %s
    }
    notify %s
}
`, c.Role, startup, c.Interface, c.VRID, prio, c.AuthPass, self, peerBlock, c.VIP, c.Interface, NotifyScript)
}

// ApplyKeepalived writes the configuration and (re)starts keepalived, or stops
// it when the NAS is not paired. The configuration is validated first: an
// invalid value must never reach the file (keepalived runs as root).
func ApplyKeepalived(c store.HA) error {
	if c.Role == "" {
		_, _ = runCmd("systemctl", "disable", "--now", "keepalived.service")
		_ = os.Remove(KeepalivedConf)
		_ = os.Remove(StateFile)
		ClearSplitBrainLatch()
		return nil
	}
	if err := Validate(&c); err != nil {
		return err
	}
	if !authPassRe.MatchString(c.AuthPass) {
		return fmt.Errorf("invalid VRRP password")
	}
	self := SelfIP(c.Interface, c.VIP)
	if self == "" {
		return fmt.Errorf("interface %s has no IPv4 address", c.Interface)
	}
	if err := os.MkdirAll(filepath.Dir(KeepalivedConf), 0o755); err != nil {
		return err
	}
	if err := sys.WriteFileAtomic(KeepalivedConf, []byte(RenderKeepalived(c, self)), 0o600); err != nil {
		return err
	}
	if c.Role == "primary" {
		ClearSplitBrainLatch() // the primary is the authority, never latched
	} else if _, latched := ReadSplitBrainLatch(); latched {
		// Stepped down after a split-brain: the new configuration is on
		// disk, but keepalived stays disabled and stopped until the HA
		// loop clears the latch (primary observed not master, or latch
		// expired with the primary unreachable). A member/token update
		// must not resurrect the second MASTER.
		return stopKeepalivedDurably()
	}
	_, _ = runCmd("systemctl", "enable", "keepalived.service")
	_, err := runCmd("systemctl", "restart", "keepalived.service")
	return err
}

// Release gives the virtual address away (used to hand control back): the
// restart drops the VIP, the startup delay lets the primary take it, and
// this NAS comes back as BACKUP. It is NOT the split-brain step-down (a
// restart can become MASTER again in seconds when adverts do not arrive):
// that is StepDownSplitBrain, which latches on disk and disables
// keepalived.
func Release() error {
	_, err := runCmd("systemctl", "restart", "keepalived.service")
	return err
}

// State is MASTER (this NAS holds the address), BACKUP, FAULT or "".
func State() string {
	b, err := os.ReadFile(StateFile)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// ---- Trust between the two NAS ----

// CertFingerprint returns the SHA-256 of the peer's HTTPS certificate.
func CertFingerprint(ctx context.Context, host string) (string, error) {
	d := &tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}, NetDialer: &net.Dialer{Timeout: 10 * time.Second}}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(host, "7443"))
	if err != nil {
		return "", fmt.Errorf("cannot reach %s:7443: %w", host, err)
	}
	defer conn.Close()
	certs := conn.(*tls.Conn).ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return "", fmt.Errorf("no certificate")
	}
	sum := sha256.Sum256(certs[0].Raw)
	return hex.EncodeToString(sum[:]), nil
}

// Peer calls the other NAS's HA API, pinning its certificate.
type Peer struct {
	Host, Token, CertFP string
}

func (p Peer) client() *http.Client {
	// The NAS use self-signed certificates: the chain is not checked, the
	// fingerprint pinned at pairing is (every pairing records one).
	cfg := &tls.Config{InsecureSkipVerify: true, VerifyPeerCertificate: pinCheck(p.CertFP)}
	return &http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{TLSClientConfig: cfg}}
}

// pinCheck accepts only the certificate whose SHA-256 is fp. An empty fp
// (no pairing) accepts nothing: a token is never sent unpinned.
func pinCheck(fp string) func([][]byte, [][]*x509.Certificate) error {
	return func(raw [][]byte, _ [][]*x509.Certificate) error {
		if len(raw) == 0 {
			return fmt.Errorf("no certificate")
		}
		sum := sha256.Sum256(raw[0])
		if fp == "" || subtle.ConstantTimeCompare([]byte(hex.EncodeToString(sum[:])), []byte(strings.ToLower(fp))) != 1 {
			return fmt.Errorf("the other NAS presented an unexpected certificate (pair again if it was replaced)")
		}
		return nil
	}
}

// Call sends a JSON request to https://peer:7443/api/ha/peer/<path>.
func (p Peer) Call(ctx context.Context, path string, in, out any) error {
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+net.JoinHostPort(p.Host, "7443")+"/api/ha/peer/"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Strata", "1")
	if p.Token != "" {
		req.Header.Set("X-Strata-HA", p.Token)
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil && e.Error != "" {
			return fmt.Errorf("%s", e.Error)
		}
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// ---- Replication key ----

var pubKeyRe = regexp.MustCompile(`^ssh-ed25519 [A-Za-z0-9+/=]{40,100}( [^\n]*)?$`)

// AuthorizeKey lets the other NAS run rsync into the storage as root, and
// nothing else (rrsync, no shell, no forwarding).
func AuthorizeKey(pub string) error {
	pub = strings.TrimSpace(pub)
	if !pubKeyRe.MatchString(pub) {
		return fmt.Errorf("invalid SSH public key")
	}
	f := strings.Fields(pub)
	line := fmt.Sprintf(`command="%s %s",restrict %s %s %s`, rrsync(), StorageRoot, f[0], f[1], keyMarker)
	return rewriteKeys(line)
}

// RevokeKey removes the replication key.
func RevokeKey() error { return rewriteKeys("") }

func rewriteKeys(add string) error {
	if err := os.MkdirAll(filepath.Dir(AuthorizedKeys), 0o700); err != nil {
		return err
	}
	old, _ := os.ReadFile(AuthorizedKeys)
	var lines []string
	for _, l := range strings.Split(string(old), "\n") {
		if l != "" && !strings.HasSuffix(l, " "+keyMarker) {
			lines = append(lines, l)
		}
	}
	if add != "" {
		lines = append(lines, add)
	}
	return sys.WriteFileAtomic(AuthorizedKeys, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// SyncPath mirrors a folder of the storage to the same place on the peer.
func SyncPath(ctx context.Context, key, knownHosts, peer, path string, logf func(string, ...any)) error {
	return SyncDir(ctx, key, knownHosts, peer, path, true, logf)
}

// SyncDir copies one folder to the peer: with its whole tree, or only its
// direct content (files, and removal of what was deleted) when recursive is
// false, for the near-continuous replication.
func SyncDir(ctx context.Context, key, knownHosts, peer, path string, recursive bool, logf func(string, ...any)) error {
	return SyncDirTo(ctx, key, knownHosts, peer, path, path, recursive, logf)
}

// maxDelete bounds how many entries one replication run may delete on the
// peer. It is enforced twice: a dry-run preflight (preflightDeletes)
// refuses the run before anything is deleted when more than this many
// deletions are pending — with --max-delete alone, every scheduled run
// would delete another 1000 and a wrong or partially unmounted source
// would empty the replica over successive runs — and --max-delete itself
// bounds the real run if the source changes between the preflight and
// the transfer. A legitimate deletion of more than maxDelete entries in
// a share needs an administrator to look at it (the error says so): it
// is exactly what a lost volume looks like.
const maxDelete = 1000

// preflightDeletes runs the replication command as a dry run first and
// refuses it, before any deletion, when it would delete more than
// maxDelete entries on the peer. The dry run keeps --max-delete, so
// rsync stops counting at the limit and exits 25 exactly when the limit
// would be exceeded (exactly the limit exits 0); the "deleting" lines
// are counted for the message. A preflight that cannot run at all is
// also a refusal: a mirror whose deletions cannot be counted must not
// delete. Exit 24 (files vanished during the scan) lets the real run
// proceed.
func preflightDeletes(ctx context.Context, rel string, args []string) error {
	dry := append([]string{"--dry-run", "--info=name0,del1"}, args...)
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 24 * time.Hour}, "rsync", dry...)
	if err == nil {
		return nil
	}
	if ce, ok := err.(*sys.CmdError); ok {
		switch ce.Code {
		case 24: // vanished during the scan: the real run copes
			return nil
		case 25:
			n := 0
			for _, l := range strings.Split(out, "\n") {
				if strings.HasPrefix(l, "deleting ") {
					n++
				}
			}
			return fmt.Errorf("refusing to replicate %s: more than %d entries would be deleted on the other NAS (the preflight stopped counting at %d) and nothing was deleted — check that the source is really mounted and complete; if the mass deletion is intended, delete the excess on the other NAS by hand first, then replicate again", rel, maxDelete, n)
		}
	}
	return fmt.Errorf("refusing to replicate %s: cannot check the deletions beforehand (%s), nothing was deleted on the other NAS", rel, lastLine(out+" "+err.Error()))
}

// isMountpoint is storage.IsMountpoint, replaced in tests.
var isMountpoint = storage.IsMountpoint

// checkSource refuses to mirror a folder whose volume is not mounted: the
// path is then an empty folder of the system disk and rsync --delete
// would empty the replica on the peer, the copy meant to protect the
// data. A recursive (whole share) sync also refuses an effectively empty
// source, which is what an unmounted nested dataset looks like even when
// the volume itself is mounted. A non-recursive sync only mirrors the
// direct content of one folder, where empty is legitimate (the last file
// was deleted): the mountpoint check and the deletion preflight bound it.
func checkSource(clean string, recursive bool) error {
	vol := storage.VolumeMountpoint(StorageRoot, clean)
	if vol == "" || !isMountpoint(vol) {
		return fmt.Errorf("refusing to replicate %s: the volume %s is not mounted (nothing was deleted on the other NAS)", clean, vol)
	}
	if fi, err := os.Stat(clean); err != nil || !fi.IsDir() {
		return fmt.Errorf("refusing to replicate %s: the folder does not exist (is the volume mounted?)", clean)
	}
	if recursive {
		empty, err := effectivelyEmpty(clean)
		if err != nil {
			return fmt.Errorf("refusing to replicate %s: cannot list the source (%v), nothing was deleted on the other NAS", clean, err)
		}
		if empty {
			return fmt.Errorf("refusing to replicate %s: the source is empty, mirroring it would empty the other NAS (is the volume mounted? if the share was emptied on purpose, put a file back or remove the share from replication)", clean)
		}
	}
	return nil
}

// effectivelyEmpty reports whether dir holds no file rsync would copy:
// only the excluded .recycle folders and .strata-versions count as empty.
func effectivelyEmpty(dir string) (bool, error) {
	empty := true
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		if d.IsDir() && (d.Name() == ".recycle" || (filepath.Dir(p) == dir && d.Name() == ".strata-versions")) {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return nil
	})
	return empty, err
}

// syncArgs builds the rsync command line of SyncDirTo.
func syncArgs(key, knownHosts, peer, clean, rel string, recursive bool) []string {
	ssh := fmt.Sprintf("ssh -i %s -o IdentitiesOnly=yes -o BatchMode=yes -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile=%s -o ConnectTimeout=15", key, knownHosts)
	mode := []string{"-aHAX"}
	if !recursive {
		mode = []string{"-dlptgoDHAX"} // -a without recursion
	}
	return append(mode, "--numeric-ids", "--delete", "--max-delete="+strconv.Itoa(maxDelete), "--partial", "--mkpath", "--exclude=.recycle/", "--exclude=/.strata-versions/", "-e", ssh, "--", clean+"/", "root@"+bracket(peer)+":"+rel+"/")
}

// SyncDirTo is SyncDir to another path on the peer (volumes named differently).
func SyncDirTo(ctx context.Context, key, knownHosts, peer, path, dst string, recursive bool, logf func(string, ...any)) error {
	clean := filepath.Clean(path)
	if _, ok := strings.CutPrefix(clean, StorageRoot+"/"); !ok {
		return fmt.Errorf("%s is not inside the storage", path)
	}
	rel, ok := strings.CutPrefix(filepath.Clean(dst), StorageRoot+"/")
	if !ok || rel == "" || strings.HasPrefix(rel, "..") {
		return fmt.Errorf("%s is not inside the storage", dst)
	}
	if err := checkSource(clean, recursive); err != nil {
		return err
	}
	args := syncArgs(key, knownHosts, peer, clean, rel, recursive)
	if err := preflightDeletes(ctx, rel, args); err != nil {
		return err
	}
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 24 * time.Hour, AllowCodes: []int{24}}, "rsync", args...) // 24: files vanished meanwhile
	if err != nil {
		if ce, ok := err.(*sys.CmdError); ok && ce.Code == 25 {
			return fmt.Errorf("rsync %s: deletions stopped at the safety limit of %d entries (the source changed during the run — check that it is really mounted and complete; the next run refuses before deleting if more than the limit is still pending)", rel, maxDelete)
		}
		return fmt.Errorf("rsync %s: %s", rel, lastLine(out+" "+err.Error()))
	}
	if recursive {
		logf("%s synced", rel)
	}
	return nil
}

func bracket(h string) string {
	if strings.Contains(h, ":") {
		return "[" + h + "]"
	}
	return h
}

func lastLine(s string) string {
	l := strings.Split(strings.TrimSpace(s), "\n")
	return l[len(l)-1]
}

// MapPath translates a path through a volume mapping (longest prefix first);
// paths outside every mapped volume are kept.
func MapPath(p string, m map[string]string) string {
	best := ""
	for from := range m {
		if (p == from || strings.HasPrefix(p, from+"/")) && len(from) > len(best) {
			best = from
		}
	}
	if best == "" {
		return p
	}
	return m[best] + strings.TrimPrefix(p, best)
}

// Reverse returns the mapping the other way round.
func Reverse(m map[string]string) map[string]string {
	r := make(map[string]string, len(m))
	for k, v := range m {
		r[v] = k
	}
	return r
}
