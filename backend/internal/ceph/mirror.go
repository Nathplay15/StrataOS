package ceph

// Asynchronous mirroring between two Ceph clusters (one per site), for
// sites whose link is too slow or too far for a stretched cluster:
//
//   - RBD snapshot mirroring (rbd-mirror daemon): the volumes and VM disks of
//     a pool are copied to the other site's pool of the same name, from
//     mirror snapshots StrataOS takes at a set interval.
//   - CephFS snapshot mirroring (cephfs-mirror daemon, manager module
//     "mirroring"): folders of a filesystem are copied from their snapshots.
//
// The two sites exchange a bootstrap token (made by Ceph, holding a key):
// it is checked here before it is written to a root-only file for the tools.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"strataos/internal/sys"
)

var (
	tokenClientRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	tokenMonRe    = regexp.MustCompile(`^[\[\]0-9A-Za-z:.,/ _-]+$`)
)

// MirrorToken is what a bootstrap token says (never its key).
type MirrorToken struct {
	FSID     string `json:"fsid"`
	Client   string `json:"client"`
	SiteName string `json:"siteName,omitempty"`
	FS       string `json:"fs,omitempty"`
}

func decodeToken(tok string) ([]byte, error) {
	tok = strings.TrimSpace(tok)
	if len(tok) < 40 || len(tok) > 8192 {
		return nil, fmt.Errorf("invalid mirroring token")
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(tok); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("invalid mirroring token")
}

// CheckRBDToken validates the token of `rbd mirror pool peer bootstrap
// create` and returns it in its canonical form (the only form written).
func CheckRBDToken(tok string) (string, MirrorToken, error) {
	raw, err := decodeToken(tok)
	if err != nil {
		return "", MirrorToken{}, err
	}
	var t struct {
		FSID    string `json:"fsid"`
		Client  string `json:"client_id"`
		Key     string `json:"key"`
		MonHost string `json:"mon_host"`
	}
	if json.Unmarshal(raw, &t) != nil || ValidFSID(t.FSID) != nil || !tokenClientRe.MatchString(t.Client) || ValidKey(t.Key) != nil || !tokenMonRe.MatchString(t.MonHost) || len(t.MonHost) > 1024 {
		return "", MirrorToken{}, fmt.Errorf("invalid mirroring token")
	}
	b, _ := json.Marshal(map[string]string{"fsid": t.FSID, "client_id": t.Client, "key": t.Key, "mon_host": t.MonHost})
	return base64.StdEncoding.EncodeToString(b), MirrorToken{FSID: t.FSID, Client: t.Client}, nil
}

// CheckFSToken validates the token of `ceph fs snapshot mirror
// peer_bootstrap create` and returns it in its canonical form.
func CheckFSToken(tok string) (string, MirrorToken, error) {
	raw, err := decodeToken(tok)
	if err != nil {
		return "", MirrorToken{}, err
	}
	var t struct {
		FSID     string `json:"fsid"`
		FS       string `json:"filesystem"`
		User     string `json:"user"`
		SiteName string `json:"site_name"`
		Key      string `json:"key"`
		MonHost  string `json:"mon_host"`
	}
	if json.Unmarshal(raw, &t) != nil || ValidFSID(t.FSID) != nil || ValidPool(t.FS) != nil || !strings.HasPrefix(t.User, "client.") ||
		!tokenClientRe.MatchString(strings.TrimPrefix(t.User, "client.")) || ValidSiteName(t.SiteName) != nil || ValidKey(t.Key) != nil || !tokenMonRe.MatchString(t.MonHost) || len(t.MonHost) > 1024 {
		return "", MirrorToken{}, fmt.Errorf("invalid mirroring token")
	}
	b, _ := json.Marshal(map[string]string{"fsid": t.FSID, "filesystem": t.FS, "user": t.User, "site_name": t.SiteName, "key": t.Key, "mon_host": t.MonHost})
	return base64.StdEncoding.EncodeToString(b), MirrorToken{FSID: t.FSID, Client: t.User, SiteName: t.SiteName, FS: t.FS}, nil
}

// MirrorPeer is the other site of a mirrored pool.
type MirrorPeer struct {
	UUID      string `json:"uuid"`
	SiteName  string `json:"siteName"`
	Direction string `json:"direction"`
}

// MirrorImage is the mirroring state of one image.
type MirrorImage struct {
	Name        string `json:"name"`
	State       string `json:"state"` // up+replaying, up+stopped…
	Description string `json:"description"`
	Primary     bool   `json:"primary"`
	PeerState   string `json:"peerState,omitempty"`
}

// MirrorPool is the mirroring state of an RBD pool.
type MirrorPool struct {
	Pool         string         `json:"pool"`
	Mode         string         `json:"mode"` // disabled | image | pool
	SiteName     string         `json:"siteName"`
	Peers        []MirrorPeer   `json:"peers"`
	Health       string         `json:"health"` // OK | WARNING | ERROR | UNKNOWN
	DaemonHealth string         `json:"daemonHealth"`
	ImageHealth  string         `json:"imageHealth"`
	States       map[string]int `json:"states"`
	Images       []MirrorImage  `json:"images"`
}

// ParseMirrorInfo reads `rbd mirror pool info --format json`.
func ParseMirrorInfo(data []byte, p *MirrorPool) error {
	var raw struct {
		Mode     string `json:"mode"`
		SiteName string `json:"site_name"`
		Peers    []struct {
			UUID      string `json:"uuid"`
			SiteName  string `json:"site_name"`
			Direction string `json:"direction"`
		} `json:"peers"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("unexpected answer of rbd mirror pool info: %w", err)
	}
	p.Mode, p.SiteName = raw.Mode, raw.SiteName
	p.Peers = []MirrorPeer{}
	for _, x := range raw.Peers {
		p.Peers = append(p.Peers, MirrorPeer{UUID: x.UUID, SiteName: x.SiteName, Direction: x.Direction})
	}
	return nil
}

// ParseMirrorStatus reads `rbd mirror pool status --verbose --format json`.
func ParseMirrorStatus(data []byte, p *MirrorPool) error {
	var raw struct {
		Summary struct {
			Health       string         `json:"health"`
			DaemonHealth string         `json:"daemon_health"`
			ImageHealth  string         `json:"image_health"`
			States       map[string]int `json:"states"`
		} `json:"summary"`
		Images []struct {
			Name        string `json:"name"`
			State       string `json:"state"`
			Description string `json:"description"`
			PeerSites   []struct {
				State string `json:"state"`
			} `json:"peer_sites"`
		} `json:"images"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("unexpected answer of rbd mirror pool status: %w", err)
	}
	p.Health, p.DaemonHealth, p.ImageHealth = raw.Summary.Health, raw.Summary.DaemonHealth, raw.Summary.ImageHealth
	p.States = raw.Summary.States
	if p.States == nil {
		p.States = map[string]int{}
	}
	p.Images = []MirrorImage{}
	for _, i := range raw.Images {
		m := MirrorImage{Name: i.Name, State: i.State, Description: i.Description, Primary: strings.Contains(i.Description, "local image is primary")}
		if len(i.PeerSites) > 0 {
			m.PeerState = i.PeerSites[0].State
		}
		p.Images = append(p.Images, m)
	}
	sort.Slice(p.Images, func(a, b int) bool { return p.Images[a].Name < p.Images[b].Name })
	return nil
}

// ImageMirroring reads the mirroring part of `rbd info --format json`:
// whether mirroring is on for the image, and whether this site holds the
// primary (writable) copy.
func ImageMirroring(data []byte) (enabled, primary bool, err error) {
	var raw struct {
		Mirroring *struct {
			State   string `json:"state"`
			Primary bool   `json:"primary"`
		} `json:"mirroring"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return false, false, fmt.Errorf("unexpected answer of rbd info: %w", err)
	}
	if raw.Mirroring == nil {
		return false, false, nil
	}
	return raw.Mirroring.State == "enabled", raw.Mirroring.Primary, nil
}

// FSMirrorPeer is a peer of a mirrored filesystem.
type FSMirrorPeer struct {
	UUID     string `json:"uuid"`
	SiteName string `json:"siteName"`
	FS       string `json:"fs"`
}

// ParseFSPeers reads `ceph fs snapshot mirror peer_list <fs> -f json`.
func ParseFSPeers(data []byte) ([]FSMirrorPeer, error) {
	var raw map[string]struct {
		ClientName string `json:"client_name"`
		SiteName   string `json:"site_name"`
		FSName     string `json:"fs_name"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("unexpected answer of ceph fs snapshot mirror peer_list: %w", err)
	}
	out := []FSMirrorPeer{}
	for id, p := range raw {
		out = append(out, FSMirrorPeer{UUID: id, SiteName: p.SiteName, FS: p.FSName})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SiteName < out[j].SiteName })
	return out, nil
}

// FSMirrorDaemon is what a cephfs-mirror daemon reports of a filesystem.
type FSMirrorDaemon struct {
	FS          string `json:"fs"`
	Directories int    `json:"directories"`
	Failed      int    `json:"failed"`
	Recovering  int    `json:"recovering"`
}

// ParseFSMirrorDaemons reads `ceph fs snapshot mirror daemon status -f json`.
func ParseFSMirrorDaemons(data []byte) ([]FSMirrorDaemon, error) {
	var raw []struct {
		Filesystems []struct {
			Name           string `json:"name"`
			DirectoryCount int    `json:"directory_count"`
			Peers          []struct {
				Stats struct {
					Failure  int `json:"failure_count"`
					Recovery int `json:"recovery_count"`
				} `json:"stats"`
			} `json:"peers"`
		} `json:"filesystems"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("unexpected answer of ceph fs snapshot mirror daemon status: %w", err)
	}
	out := []FSMirrorDaemon{}
	for _, d := range raw {
		for _, f := range d.Filesystems {
			x := FSMirrorDaemon{FS: f.Name, Directories: f.DirectoryCount}
			for _, p := range f.Peers {
				x.Failed += p.Stats.Failure
				x.Recovering += p.Stats.Recovery
			}
			out = append(out, x)
		}
	}
	return out, nil
}

// Mirror daemons of this node.
const (
	MirrorRBD = "rbd"
	MirrorFS  = "cephfs"
)

// MirrorPackage is the Debian package of a mirror daemon.
func MirrorPackage(kind string) string {
	if kind == MirrorFS {
		return "cephfs-mirror"
	}
	return "rbd-mirror"
}

// MirrorInstalled reports whether the daemon of kind is installed.
func MirrorInstalled(kind string) bool { return sys.Has(MirrorPackage(kind)) }

// mirrorDaemon names the cephx user (without "client."), the systemd unit
// and the keyring of the mirror daemon of kind on host.
func mirrorDaemon(kind, host string) (id, unit, keyring string) {
	if kind == MirrorFS {
		id = "cephfs-mirror." + host
		unit = "cephfs-mirror@" + id + ".service"
	} else {
		id = "rbd-mirror." + host
		unit = "ceph-rbd-mirror@" + id + ".service"
	}
	return id, unit, filepath.Join("/etc/ceph", "ceph.client."+id+".keyring")
}

// MirrorCaps are the rights of the mirror daemons (Ceph's documentation).
func MirrorCaps(kind string) []string {
	if kind == MirrorFS {
		return []string{"mon", "profile cephfs-mirror", "mds", "allow r", "osd", "allow rw tag cephfs metadata=*, allow r tag cephfs data=*", "mgr", "allow r"}
	}
	return []string{"mon", "profile rbd-mirror", "osd", "profile rbd"}
}

// MirrorUnit is the systemd unit of the mirror daemon of kind on host.
func MirrorUnit(kind, host string) string {
	_, unit, _ := mirrorDaemon(kind, host)
	return unit
}

// StartMirrorDaemon creates the key of the mirror daemon of this node (once)
// and starts it. The key never appears in an error.
func StartMirrorDaemon(ctx context.Context, kind, host string) error {
	if err := validDaemon(host); err != nil {
		return err
	}
	id, unit, keyring := mirrorDaemon(kind, host)
	args := append([]string{"auth", "get-or-create", "client." + id}, MirrorCaps(kind)...)
	out, err := Local.Ceph(ctx, args...)
	if err != nil {
		return fmt.Errorf("cannot create the key of client.%s: %w", id, redact(err))
	}
	if KeyOf(out, "client."+id) == "" {
		return fmt.Errorf("cannot create the key of client.%s", id)
	}
	if err := writeSecret(keyring, out); err != nil {
		return err
	}
	if _, err := sys.Run("chown", "ceph:ceph", keyring); err != nil {
		return err
	}
	target := "ceph-rbd-mirror.target"
	if kind == MirrorFS {
		target = "cephfs-mirror.target"
	}
	_ = systemctl("enable", target)
	return systemctl("enable", "--now", unit)
}

// StopMirrorDaemon stops the mirror daemon of kind on this node and deletes
// its key.
func StopMirrorDaemon(ctx context.Context, kind, host string) error {
	if err := validDaemon(host); err != nil {
		return err
	}
	id, unit, keyring := mirrorDaemon(kind, host)
	_ = systemctl("disable", "--now", unit)
	_, _ = Local.Ceph(ctx, "auth", "del", "client."+id)
	if err := os.Remove(keyring); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// MirrorDaemonActive reports whether the mirror daemon of kind runs here.
func MirrorDaemonActive(kind, host string) bool {
	out, _ := sys.Run("systemctl", "is-active", MirrorUnit(kind, host))
	return strings.TrimSpace(out) == "active"
}

// purgeMirrorDaemons stops the mirror daemons of this node and removes
// their keyrings (best effort: the packages may not be installed).
func purgeMirrorDaemons() {
	for _, kind := range []string{MirrorRBD, MirrorFS} {
		_, _, pattern := mirrorDaemon(kind, "*")
		files, _ := filepath.Glob(pattern)
		for _, f := range files {
			id := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(f), "ceph.client."), ".keyring")
			_, host, _ := strings.Cut(id, ".")
			if validDaemon(host) != nil {
				continue
			}
			_, _ = sys.Run("systemctl", "disable", "--now", MirrorUnit(kind, host))
			_ = os.Remove(f)
		}
	}
}

// WriteToken writes a checked token to a root-only temporary file for the
// tools, and returns it with its clean-up.
func WriteToken(token string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "strata-mirror")
	if err != nil {
		return "", func() {}, err
	}
	_ = os.Chmod(dir, 0o700)
	p := filepath.Join(dir, "token")
	if err := os.WriteFile(p, []byte(token), 0o600); err != nil {
		os.RemoveAll(dir)
		return "", func() {}, err
	}
	return p, func() { os.RemoveAll(dir) }, nil
}

// MirrorEvery bounds the interval of mirror snapshots (minutes).
func MirrorEvery(min int) time.Duration {
	if min < 5 {
		min = 5
	}
	if min > 24*60 {
		min = 24 * 60
	}
	return time.Duration(min) * time.Minute
}
