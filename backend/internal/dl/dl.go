// Package dl drives the optional download manager of StrataOS: aria2, run
// by strata-dl.service with its JSON-RPC API on the loopback interface only
// (127.0.0.1:6800, secret token in a 0600 configuration file). StrataOS
// exposes it as the Downloads page: queue (add by address, magnet or .torrent
// file, pause, resume, remove), global limits with a night window, optional
// yt-dlp resolution of video pages, and watched RSS/Atom feeds. The download
// folder must be a folder of a share the user can write to.
package dl

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"strataos/internal/store"
	"strataos/internal/sys"
)

// Unit is the systemd unit running aria2.
const Unit = "strata-dl.service"

var (
	// RPCURL, ConfPath and StateDir are variables so tests can point them elsewhere.
	RPCURL = "http://127.0.0.1:6800/jsonrpc"
	// aria2 runs as Account and reads its configuration, so it lives outside
	// the daemon's 0700 /var/lib/strata (0.18.7; before, /var/lib/strata/dl).
	ConfPath = "/var/lib/strata-dl/aria2.conf"
	StateDir = "/var/lib/strata-dl"
	// LegacyStateDir held the configuration while aria2 ran as root.
	LegacyStateDir = "/var/lib/strata/dl"
	// httpDo performs the RPC HTTP call (a variable for tests).
	httpDo = func(ctx context.Context, body []byte) ([]byte, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, RPCURL, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	}
)

// Installed reports whether the aria2 binary is present (component "dl").
// A variable so tests can stub it.
var Installed = func() bool { return sys.Has("aria2c") }

// YTDLPInstalled reports whether yt-dlp is present (component "ytdlp").
var YTDLPInstalled = func() bool { return sys.Has("yt-dlp") }

// Running reports whether the aria2 service is active (a variable for tests).
var Running = func() bool {
	_, err := sys.Run("systemctl", "is-active", "--quiet", Unit)
	return err == nil
}

// Status is one download as aria2 reports it (the fields the Downloads page shows).
type Status struct {
	GID string `json:"gid"`
	// Owner is filled by the API layer from the state (who added the
	// download); administrators see it, other users only get their own.
	Owner           string `json:"owner,omitempty"`
	Status          string `json:"status"` // active | waiting | paused | error | complete | removed
	TotalLength     Num    `json:"totalLength"`
	CompletedLength Num    `json:"completedLength"`
	UploadLength    Num    `json:"uploadLength"`
	DownloadSpeed   Num    `json:"downloadSpeed"`
	UploadSpeed     Num    `json:"uploadSpeed"`
	Dir             string `json:"dir"`
	ErrorCode       string `json:"errorCode,omitempty"`
	ErrorMessage    string `json:"errorMessage,omitempty"`
	InfoHash        string `json:"infoHash,omitempty"`
	// FollowedBy/Following link a magnet's metadata download to the real
	// download aria2 spawns for it (ownership follows the chain).
	FollowedBy []string `json:"followedBy,omitempty"`
	Following  string   `json:"following,omitempty"`
	Files      []File   `json:"files"`
	Bittorrent *BT      `json:"bittorrent,omitempty"`
}

// File is one file of a download.
type File struct {
	Path            string `json:"path"`
	Length          Num    `json:"length"`
	CompletedLength Num    `json:"completedLength"`
	Selected        string `json:"selected"`
}

// Num is a number of aria2's JSON-RPC answers: aria2 sends every number as
// a string ("totalLength":"7"), which a plain int64 refuses, so every queue
// listing failed. Accepts both forms; written as a JSON number for the
// pages.
type Num int64

func (n *Num) UnmarshalJSON(b []byte) error {
	str := strings.Trim(string(b), "\"")
	if str == "" || str == "null" {
		*n = 0
		return nil
	}
	v, err := strconv.ParseInt(str, 10, 64)
	if err != nil {
		return fmt.Errorf("aria2 number %s: %w", b, err)
	}
	*n = Num(v)
	return nil
}

// BT is the BitTorrent information of a download, when there is one.
type BT struct {
	Info struct {
		Name string `json:"name"`
	} `json:"info"`
}

// Name is the display name of a download (the torrent's name, else the file name).
func (s Status) Name() string {
	if s.Bittorrent != nil && s.Bittorrent.Info.Name != "" {
		return s.Bittorrent.Info.Name
	}
	for _, f := range s.Files {
		if f.Path != "" {
			return filepath.Base(f.Path)
		}
	}
	return s.GID
}

// Stats is aria2's global statistic.
type Stats struct {
	NumActive     string `json:"numActive"`
	NumWaiting    string `json:"numWaiting"`
	NumStopped    string `json:"numStopped"`
	DownloadSpeed string `json:"downloadSpeed"`
	UploadSpeed   string `json:"uploadSpeed"`
}

var statusKeys = []string{"gid", "status", "totalLength", "completedLength", "uploadLength",
	"downloadSpeed", "uploadSpeed", "dir", "errorCode", "errorMessage", "infoHash", "files", "bittorrent", "followedBy", "following"}

// rpc calls one aria2 method. params are the method parameters after the token.
func rpc(ctx context.Context, method string, params ...any) (json.RawMessage, error) {
	tok, err := token()
	if err != nil {
		return nil, err
	}
	p := append([]any{"token:" + tok}, params...)
	body, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0", "id": "strataos", "method": "aria2." + method, "params": p,
	})
	if err != nil {
		return nil, err
	}
	raw, err := httpDo(ctx, body)
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("invalid answer from the download manager: %v", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("the download manager refused %s: %s", method, resp.Error.Message)
	}
	return resp.Result, nil
}

// token reads the RPC secret from the configuration file (created by WriteConf).
func token() (string, error) {
	data, err := os.ReadFile(ConfPath)
	if err != nil {
		return "", fmt.Errorf("the download manager is not configured: %v", err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "rpc-secret="); ok {
			return strings.TrimSpace(v), nil
		}
	}
	return "", fmt.Errorf("no RPC secret in %s", ConfPath)
}

// newToken returns a fresh random RPC secret.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// WriteConf writes the aria2 configuration (0600, owned by Account, which
// reads it; it holds the RPC secret) with the limits. The token is created
// once and kept. Every download names its own staging folder (NewStage):
// the global folder is only aria2's state folder.
func WriteConf(set store.DLSettings) error {
	uid, gid, err := AccountIDs()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(StateDir, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(StateDir, 0o700)
	if uid >= 0 {
		if err := os.Lchown(StateDir, uid, gid); err != nil {
			return err
		}
	}
	tok, err := token()
	if err != nil || tok == "" {
		if tok, err = newToken(); err != nil {
			return err
		}
	}
	limit := func(kib int) string {
		if kib <= 0 {
			return "0"
		}
		return strconv.Itoa(kib) + "K"
	}
	mc := set.MaxConcurrent
	if mc <= 0 || mc > 20 {
		mc = 5
	}
	var b strings.Builder
	b.WriteString("# Managed by StrataOS (download manager)\n")
	fmt.Fprintf(&b, "dir=%s\n", StateDir)
	// enable-rpc: the unit starts aria2 with this file alone, no URI;
	// without it aria2 exits ("Specify at least one URL") and the
	// download manager never ran (0.18.0 to 0.18.6).
	fmt.Fprintf(&b, "enable-rpc=true\nrpc-secret=%s\nrpc-listen-port=6800\nrpc-listen-all=false\n", tok)
	// All HTTP(S) traffic (the addresses, the redirects, the trackers) goes
	// through the validating proxy of this daemon: internal addresses are
	// refused at connect time (SSRF). If the proxy is down, downloads fail:
	// fail closed, never unfiltered.
	proxyURL, err := ProxyURL()
	if err != nil {
		return err
	}
	fmt.Fprintf(&b, "all-proxy=%s\n", proxyURL)
	// Local peer discovery would contact LAN peers directly, outside the
	// proxy: off. (DHT and peer connections remain direct by nature of
	// BitTorrent; only HTTP(S) trackers go through the proxy.)
	b.WriteString("bt-enable-lpd=false\n")
	fmt.Fprintf(&b, "max-concurrent-downloads=%d\n", mc)
	fmt.Fprintf(&b, "max-overall-download-limit=%s\n", limit(set.DownloadLimit))
	fmt.Fprintf(&b, "max-overall-upload-limit=%s\n", limit(set.UploadLimit))
	b.WriteString("continue=true\nfile-allocation=none\ncheck-integrity=true\ndisk-cache=16M\nmax-tries=10\nretry-wait=5\nsummary-interval=0\nlog-level=warn\n")
	// Each download has a fresh staging folder: nothing to overwrite or
	// resume there but its own files. A torrent stops seeding once its files
	// are complete, so they are delivered to the user's folder right away.
	b.WriteString("allow-overwrite=false\nauto-file-renaming=true\nseed-time=0\n")
	// BitTorrent peer discovery stays on the trackers named by the torrent
	// or magnet (HTTP(S) trackers go through the validating proxy above):
	// DHT and local peer discovery are off, so a magnet cannot make the
	// NAS probe the LAN or the DHT swarm looking for peers; UDP trackers
	// named by a magnet are stripped in AddURI (aria2 has no switch for
	// them, and UDP cannot go through the proxy). Trade-off: a magnet
	// without a working HTTP(S) tracker finds no peers. Peer connections
	// themselves remain direct TCP (aria2 has no option to refuse private
	// peer addresses), so this does not claim to block a torrent whose
	// tracker hands out LAN peer addresses; .torrent files keep the
	// trackers embedded in their metadata.
	b.WriteString("enable-dht=false\nenable-dht6=false\nbt-enable-lpd=false\nbt-tracker-connect-timeout=10\n")
	if err := sys.WriteFileAtomic(ConfPath, []byte(b.String()), 0o600); err != nil {
		return err
	}
	if uid >= 0 {
		if err := os.Lchown(ConfPath, uid, gid); err != nil {
			return err
		}
	}
	// The configuration of the root-run aria2 of 0.18.6 and before.
	_ = os.Remove(filepath.Join(LegacyStateDir, "aria2.conf"))
	_ = os.Remove(LegacyStateDir)
	return nil
}

// Service starts, stops, enables or disables the aria2 unit (a variable so
// tests can stub systemctl).
var Service = func(ctx context.Context, action string) error {
	switch action {
	case "start", "stop", "restart", "enable", "disable":
	default:
		return fmt.Errorf("unknown service action %q", action)
	}
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 30 * time.Second}, "systemctl", action, Unit)
	return err
}

// Apply starts or stops the service following the settings, after rewriting
// the configuration.
func Apply(ctx context.Context, set store.DLSettings) error {
	if err := WriteConf(set); err != nil {
		return err
	}
	if set.Enabled {
		if err := ServeProxy(); err != nil {
			// Never start aria2 pointing at a port we do not hold.
			_ = Service(ctx, "stop")
			return fmt.Errorf("download proxy unavailable, downloads stay off: %w", err)
		}
		_ = Service(ctx, "enable")
		return Service(ctx, "restart")
	}
	_ = Service(ctx, "disable")
	return Service(ctx, "stop")
}

// AddURI adds one download by its addresses (several addresses = mirrors of the
// same file) into dir (absolute path), with an optional output name.
func AddURI(ctx context.Context, uris []string, dir, out string) (string, error) {
	if err := proxyReady(); err != nil {
		return "", err
	}
	if len(uris) == 0 {
		return "", fmt.Errorf("no address given")
	}
	if len(uris) > 10 {
		return "", fmt.Errorf("10 addresses at most per download (mirrors of the same file)")
	}
	for i, u := range uris {
		uris[i] = sanitizeMagnet(u)
	}
	opts := map[string]string{}
	if dir != "" {
		opts["dir"] = dir
	}
	if out != "" {
		opts["out"] = out
	}
	raw, err := rpc(ctx, "addUri", uris, opts)
	if err != nil {
		return "", err
	}
	var gid string
	if err := json.Unmarshal(raw, &gid); err != nil {
		return "", err
	}
	return gid, nil
}

// sanitizeMagnet strips what would let a magnet reach past the validating
// proxy: trackers that are not HTTP(S) (UDP trackers are contacted
// directly, unfiltered) and embedded peer addresses (x.pe). Everything
// else (info hash, name, HTTP(S) trackers) is kept. A magnet that does
// not parse is returned unchanged: aria2 will refuse it.
func sanitizeMagnet(u string) string {
	if !strings.HasPrefix(u, "magnet:") {
		return u
	}
	parsed, err := url.Parse(u)
	if err != nil {
		return u
	}
	q := parsed.Query()
	trackers := q["tr"][:0]
	for _, tr := range q["tr"] {
		if strings.HasPrefix(tr, "http://") || strings.HasPrefix(tr, "https://") {
			trackers = append(trackers, tr)
		}
	}
	if len(trackers) == 0 {
		q.Del("tr")
	} else {
		q["tr"] = trackers
	}
	q.Del("x.pe")
	parsed.RawQuery = q.Encode()
	return parsed.String()
}

// AddTorrent adds a .torrent file (base64) into dir.
func AddTorrent(ctx context.Context, b64, dir string) (string, error) {
	if err := proxyReady(); err != nil {
		return "", err
	}
	opts := map[string]string{}
	if dir != "" {
		opts["dir"] = dir
	}
	raw, err := rpc(ctx, "addTorrent", b64, []string{}, opts)
	if err != nil {
		return "", err
	}
	var gid string
	if err := json.Unmarshal(raw, &gid); err != nil {
		return "", err
	}
	return gid, nil
}

// tell lists downloads of one state.
func tell(ctx context.Context, method string, offset, num int) ([]Status, error) {
	raw, err := rpc(ctx, method, offset, num, statusKeys)
	if err != nil {
		return nil, err
	}
	var out []Status
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Status{}
	}
	return out, nil
}

// Active, Waiting and Stopped list the queue of each state.
func Active(ctx context.Context) ([]Status, error) {
	raw, err := rpc(ctx, "tellActive", statusKeys)
	if err != nil {
		return nil, err
	}
	var out []Status
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []Status{}
	}
	return out, nil
}

func Waiting(ctx context.Context, offset, num int) ([]Status, error) {
	return tell(ctx, "tellWaiting", offset, num)
}
func Stopped(ctx context.Context, offset, num int) ([]Status, error) {
	return tell(ctx, "tellStopped", offset, num)
}

// Pause, Unpause, Remove act on one download (gid); Remove uses forceRemove
// when the download is still active.
func Pause(ctx context.Context, gid string) error {
	_, err := rpc(ctx, "pause", gid)
	return err
}

func Unpause(ctx context.Context, gid string) error {
	_, err := rpc(ctx, "unpause", gid)
	return err
}

func Remove(ctx context.Context, gid string, force bool) error {
	if force {
		_, err := rpc(ctx, "forceRemove", gid)
		return err
	}
	_, err := rpc(ctx, "remove", gid)
	return err
}

// Purge removes the finished/error/removed results from the stopped list.
func Purge(ctx context.Context) error {
	_, err := rpc(ctx, "purgeDownloadResult")
	return err
}

// RemoveResult removes one finished/error/removed entry (gid) from the
// stopped list.
func RemoveResult(ctx context.Context, gid string) error {
	_, err := rpc(ctx, "removeDownloadResult", gid)
	return err
}

// PauseAll and UnpauseAll pause or resume the whole queue (scheduled tasks).
func PauseAll(ctx context.Context) error {
	_, err := rpc(ctx, "pauseAll")
	return err
}

func UnpauseAll(ctx context.Context) error {
	_, err := rpc(ctx, "unpauseAll")
	return err
}

// GlobalStats returns the global statistics.
func GlobalStats(ctx context.Context) (*Stats, error) {
	raw, err := rpc(ctx, "getGlobalStat")
	if err != nil {
		return nil, err
	}
	var st Stats
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// SetGlobalLimit sets one global speed limit (KiB/s, 0 = unlimited): applied
// live, without restarting aria2. Used for the night window.
func SetGlobalLimit(ctx context.Context, kib int) error {
	v := "0"
	if kib > 0 {
		v = strconv.Itoa(kib) + "K"
	}
	_, err := rpc(ctx, "changeGlobalOption", map[string]string{"max-overall-download-limit": v})
	return err
}

// Version checks the RPC endpoint answers.
func Version(ctx context.Context) (string, error) {
	raw, err := rpc(ctx, "getVersion")
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	return v.Version, nil
}

// InNightWindow tells whether t is inside the "HH:MM"–"HH:MM" window (an
// overnight window such as 22:00–08:00 wraps past midnight).
func InNightWindow(start, end string, t time.Time) bool {
	parse := func(s string) (int, bool) {
		h, m, ok := strings.Cut(s, ":")
		if !ok {
			return 0, false
		}
		hh, err1 := strconv.Atoi(h)
		mm, err2 := strconv.Atoi(m)
		if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
			return 0, false
		}
		return hh*60 + mm, true
	}
	s, ok1 := parse(start)
	e, ok2 := parse(end)
	if !ok1 || !ok2 || s == e {
		return false
	}
	now := t.Hour()*60 + t.Minute()
	if s < e {
		return now >= s && now < e
	}
	return now >= s || now < e
}

// TellStatus returns one download's status (ownership of a magnet's real
// gid is resolved through its Following link).
func TellStatus(ctx context.Context, gid string) (Status, error) {
	raw, err := rpc(ctx, "tellStatus", gid, statusKeys)
	if err != nil {
		return Status{}, err
	}
	var out Status
	if err := json.Unmarshal(raw, &out); err != nil {
		return Status{}, err
	}
	return out, nil
}
