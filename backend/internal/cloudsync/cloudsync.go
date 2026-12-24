// Package cloudsync keeps NAS folders in sync with cloud storage through rclone:
// one-way upload or download, or two-way (rclone bisync).
package cloudsync

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strataos/internal/i18n"
	"strconv"
	"strings"
	"time"

	"strataos/internal/backup"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tlstrust"
)

// Dir holds the per-task rclone configuration files and the bisync state.
var Dir = "/var/lib/strata/cloudsync"

const remote = "strata"

func Installed() bool { return sys.Has("rclone") }

// Provider describes a supported cloud: its rclone backend and the fields the UI asks for.
type Provider struct {
	ID      string  `json:"id"`
	Label   string  `json:"label"`
	Backend string  `json:"-"`
	Fields  []Field `json:"fields"`
	// OAuth providers need a token obtained with `rclone authorize <name>` on a computer with a browser.
	Authorize string `json:"authorize,omitempty"`
	// Bucket means the remote path starts with a bucket name.
	Bucket bool `json:"bucket,omitempty"`
}

type Field struct {
	Key      string   `json:"key"`
	Label    string   `json:"label"`
	Secret   bool     `json:"secret,omitempty"`
	Required bool     `json:"required,omitempty"`
	Options  []string `json:"options,omitempty"`
	Hint     string   `json:"hint,omitempty"`
}

var Providers = []Provider{
	{ID: "s3", Label: "Amazon S3 / S3-compatible (Wasabi, MinIO, Cloudflare R2, OVH…)", Backend: "s3", Bucket: true, Fields: []Field{
		{Key: "provider", Label: "Provider", Required: true, Options: []string{"AWS", "Wasabi", "Minio", "Cloudflare", "Scaleway", "Other"}},
		{Key: "access_key_id", Label: "Access key", Required: true},
		{Key: "secret_access_key", Label: "Secret key", Secret: true, Required: true},
		{Key: "region", Label: "Region", Hint: "e.g. eu-west-3"},
		{Key: "endpoint", Label: "Endpoint", Hint: "Empty for AWS, otherwise the service URL"},
	}},
	{ID: "b2", Label: "Backblaze B2", Backend: "b2", Bucket: true, Fields: []Field{
		{Key: "account", Label: "Key ID", Required: true},
		{Key: "key", Label: "Application key", Secret: true, Required: true},
	}},
	{ID: "drive", Label: "Google Drive", Backend: "drive", Authorize: "drive", Fields: []Field{
		{Key: "token", Label: "Token", Secret: true, Required: true},
	}},
	{ID: "onedrive", Label: "Microsoft OneDrive", Backend: "onedrive", Authorize: "onedrive", Fields: []Field{
		{Key: "token", Label: "Token", Secret: true, Required: true},
	}},
	{ID: "dropbox", Label: "Dropbox", Backend: "dropbox", Authorize: "dropbox", Fields: []Field{
		{Key: "token", Label: "Token", Secret: true, Required: true},
		// The app key of a sign-in made by the migration assistant (PKCE, no
		// secret): rclone renews the token with it.
		{Key: "client_id", Label: "App key", Hint: "Empty unless the token came from a Dropbox app of your own"},
	}},
	{ID: "webdav", Label: "WebDAV (Nextcloud, ownCloud, another NAS…)", Backend: "webdav", Fields: []Field{
		{Key: "url", Label: "URL", Required: true, Hint: "Nextcloud: https://cloud.example.com/remote.php/dav/files/<user>"},
		{Key: "vendor", Label: "Server", Options: []string{"nextcloud", "owncloud", "sharepoint", "other"}},
		{Key: "user", Label: "User"},
		{Key: "pass", Label: "Password", Secret: true},
	}},
	{ID: "sftp", Label: "SFTP server", Backend: "sftp", Fields: []Field{
		{Key: "host", Label: "Host", Required: true},
		{Key: "port", Label: "Port", Hint: "22"},
		{Key: "user", Label: "User", Required: true},
		{Key: "pass", Label: "Password", Secret: true, Hint: "Empty to use the StrataOS SSH key (Backup)"},
	}},
}

func provider(id string) *Provider {
	for i := range Providers {
		if Providers[i].ID == id {
			return &Providers[i]
		}
	}
	return nil
}

// Fields rclone wants obscured in its configuration file.
var obscured = map[string]bool{"pass": true}

var (
	bwRe = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?[KMG]?$`)
	// appKeyRe: an OAuth app key (Dropbox: 15 letters and digits).
	appKeyRe = regexp.MustCompile(`^[A-Za-z0-9]{8,40}$`)
	hostRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.\-:]{0,252}$`)
)

// Validate checks and normalises a task.
func Validate(t *store.CloudSync) error {
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("name is required")
	}
	p := provider(t.Provider)
	if p == nil {
		return fmt.Errorf("unknown cloud provider")
	}
	if t.Import {
		// An import only brings files in, and never over a file of the NAS.
		t.Direction, t.Mirror, t.Encrypted = "download", false, false
	}
	known := map[string]bool{}
	// The encryption keys travel in Secrets too, outside the provider fields.
	known["crypt_pass"], known["crypt_salt"] = true, true
	for _, f := range p.Fields {
		known[f.Key] = true
		v := t.Params[f.Key]
		if f.Secret {
			v = t.Secrets[f.Key]
		}
		if f.Required && strings.TrimSpace(v) == "" {
			return fmt.Errorf("%s is required", f.Label)
		}
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("invalid %s", f.Label)
		}
		if len(f.Options) > 0 && v != "" && !contains(f.Options, v) {
			return fmt.Errorf("invalid %s", f.Label)
		}
	}
	for k := range t.Params {
		if !known[k] {
			delete(t.Params, k)
		}
	}
	for k := range t.Secrets {
		if !known[k] {
			delete(t.Secrets, k)
		}
	}
	if id := t.Params["client_id"]; id != "" && !appKeyRe.MatchString(id) {
		return fmt.Errorf("invalid App key")
	}
	if p.Authorize != "" {
		var tok map[string]any
		if err := json.Unmarshal([]byte(t.Secrets["token"]), &tok); err != nil || tok["access_token"] == nil {
			return fmt.Errorf("the token must be the JSON printed by rclone authorize \"%s\"", p.Authorize)
		}
	}
	if u := t.Params["url"]; u != "" {
		if pu, err := url.Parse(u); err != nil || (pu.Scheme != "https" && pu.Scheme != "http") {
			return fmt.Errorf("the URL must start with https://")
		}
	}
	if e := t.Params["endpoint"]; e != "" && !strings.HasPrefix(e, "http") {
		t.Params["endpoint"] = "https://" + e
	}
	if tlsAddress(t) != "" {
		if err := tlstrust.Normalize(&t.TLSTrust, true); err != nil {
			return err
		}
	} else {
		t.TLSTrust = store.TLSTrust{} // providers at a fixed public address
	}
	if h, ok := t.Params["host"]; ok && !hostRe.MatchString(h) {
		return fmt.Errorf("invalid host")
	}
	if port := t.Params["port"]; port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("invalid port")
		}
	}
	c := filepath.Clean(t.LocalPath)
	if !strings.HasPrefix(c, storage.MountRoot+"/") || strings.ContainsAny(c, "\n\r") {
		return fmt.Errorf("the local folder must be inside a volume (/srv/strata/...)")
	}
	t.LocalPath = c
	t.RemotePath = strings.Trim(strings.TrimSpace(t.RemotePath), "/")
	if strings.ContainsAny(t.RemotePath, "\n\r") || strings.Contains("/"+t.RemotePath+"/", "/../") {
		return fmt.Errorf("invalid remote folder")
	}
	if p.Bucket && t.RemotePath == "" {
		return fmt.Errorf("the remote folder must start with the bucket name (bucket/folder)")
	}
	switch t.Direction {
	case "upload", "download", "bisync":
	default:
		return fmt.Errorf("invalid direction")
	}
	for _, e := range t.Excludes {
		if strings.ContainsAny(e, "\n\r") || strings.HasPrefix(e, "-") {
			return fmt.Errorf("invalid exclude pattern %q", e)
		}
	}
	if t.BWLimit != "" && !bwRe.MatchString(t.BWLimit) {
		return fmt.Errorf("invalid bandwidth limit (e.g. 10M)")
	}
	// End-to-end encryption: a passphrase is required, a salt is generated on
	// the first save. Turning encryption off forgets both keys for good.
	if t.Encrypted {
		if len(strings.TrimSpace(t.Secrets["crypt_pass"])) < 8 || strings.ContainsAny(t.Secrets["crypt_pass"], "\n\r") {
			return fmt.Errorf("the encryption password must be at least 8 characters")
		}
		if t.Secrets["crypt_salt"] == "" {
			b := make([]byte, 16)
			if _, err := rand.Read(b); err != nil {
				return fmt.Errorf("cannot generate the encryption salt: %w", err)
			}
			t.Secrets["crypt_salt"] = hex.EncodeToString(b)
		}
	} else {
		delete(t.Secrets, "crypt_pass")
		delete(t.Secrets, "crypt_salt")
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

func confPath(id string) string { return filepath.Join(Dir, id+".conf") }

// writeConfig renders the rclone configuration of a task (mode 0600).
func writeConfig(ctx context.Context, t *store.CloudSync) (string, error) {
	p := provider(t.Provider)
	if p == nil {
		return "", fmt.Errorf("unknown cloud provider")
	}
	if err := os.MkdirAll(Dir, 0o700); err != nil {
		return "", err
	}
	var b strings.Builder
	backend := remote
	if t.Encrypted {
		backend = remote + "-cloud"
	}
	fmt.Fprintf(&b, "[%s]\ntype = %s\n", backend, p.Backend)
	for _, f := range p.Fields {
		v := t.Params[f.Key]
		if f.Secret {
			v = t.Secrets[f.Key]
		}
		if v == "" {
			continue
		}
		if obscured[f.Key] {
			var err error
			if v, err = obscure(ctx, v); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&b, "%s = %s\n", f.Key, v)
	}
	switch t.Provider {
	case "drive":
		b.WriteString("scope = drive\n")
	case "onedrive":
		id, kind, err := oneDrive(ctx, t.Secrets["token"])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "drive_id = %s\ndrive_type = %s\n", id, kind)
	case "sftp":
		if t.Secrets["pass"] == "" {
			if _, err := backup.PublicKey(); err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "key_file = %s\n", filepath.Join(backup.KeyDir, "id_ed25519"))
		}
		kh, err := knownHost(ctx, t.Params["host"], t.Params["port"])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "known_hosts_file = %s\n", kh)
		if algos := backup.HostKeyAlgorithms(t.Params["host"], t.Params["port"]); algos != "" {
			fmt.Fprintf(&b, "host_key_algorithms = %s\n", algos)
		}
	case "s3":
		b.WriteString("env_auth = false\nno_check_bucket = true\n")
	}
	// The crypt view sits on top of the provider remote: what leaves the NAS
	// through it is unreadable in the cloud, names included.
	if t.Encrypted {
		pass, err := obscure(ctx, t.Secrets["crypt_pass"])
		if err != nil {
			return "", err
		}
		salt, err := obscure(ctx, t.Secrets["crypt_salt"])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "\n[%s]\ntype = crypt\nremote = %s:%s\npassword = %s\npassword2 = %s\nfilename_encryption = standard\ndirectory_name_encryption = true\n",
			remote, backend, t.RemotePath, pass, salt)
	}
	path := confPath(t.ID)
	if err := sys.WriteFileAtomic(path, []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// obscure asks rclone to scramble a secret for its configuration file.
func obscure(ctx context.Context, v string) (string, error) {
	out, err := sys.RunOpts(ctx, sys.Opts{Stdin: v}, "rclone", "obscure", "-")
	if err != nil {
		return "", fmt.Errorf("rclone obscure: %w", err)
	}
	return strings.TrimSpace(out), nil
}

func knownHost(ctx context.Context, host, port string) (string, error) {
	return backup.KnownHost(ctx, host, port)
}

// oneDrive asks Microsoft Graph for the default drive of the account behind the token
// (rclone needs its id and type, which `rclone config` normally looks up interactively).
func oneDrive(ctx context.Context, token string) (string, string, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal([]byte(token), &tok); err != nil {
		return "", "", fmt.Errorf("invalid OneDrive token")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://graph.microsoft.com/v1.0/me/drive", nil)
	req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("OneDrive: %w", err)
	}
	defer resp.Body.Close()
	var d struct {
		ID        string `json:"id"`
		DriveType string `json:"driveType"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&d) != nil || d.ID == "" {
		return "", "", fmt.Errorf("OneDrive refused the token (HTTP %d): generate a new one with rclone authorize \"onedrive\"", resp.StatusCode)
	}
	return d.ID, d.DriveType, nil
}

// RefreshedToken returns the OAuth token rclone saved after refreshing it, if it changed.
func RefreshedToken(t *store.CloudSync) string {
	data, err := os.ReadFile(confPath(t.ID))
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(l, "token = "); ok && v != t.Secrets["token"] {
			return v
		}
	}
	return ""
}

func target(t *store.CloudSync) string { return remote + ":" + t.RemotePath }

// tlsAddress is the server of a task whose certificate the administrator
// may trust: a WebDAV URL or a custom S3 endpoint over HTTPS.
func tlsAddress(t *store.CloudSync) string {
	for _, k := range []string{"url", "endpoint"} {
		if v := t.Params[k]; strings.HasPrefix(v, "https://") {
			return v
		}
	}
	return ""
}

// rcArgs prefixes rclone arguments with the configuration of t and the
// options for its server's certificate (for this invocation only).
func rcArgs(t *store.CloudSync, conf string, args ...string) []string {
	out := []string{"--config", conf}
	if tlsAddress(t) != "" && t.TLSTrust.Set() {
		ca, err := tlstrust.CAFile(t.TLSTrust)
		if err != nil {
			slog.Warn("rclone CA file", "err", err)
		}
		out = append(out, tlstrust.RcloneFlags(t.TLSTrust, ca)...)
	}
	return append(out, args...)
}

// explainTLS says what to do about a certificate error of rclone (nil
// when msg is about something else).
func explainTLS(t *store.CloudSync, msg string) error {
	addr := tlsAddress(t)
	if addr == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return tlstrust.Explain(ctx, addr, t.TLSTrust, msg)
}

// failure is the error of a failed rclone command.
func failure(t *store.CloudSync, err error) error {
	if ex := explainTLS(t, err.Error()); ex != nil {
		return ex
	}
	return fmt.Errorf("%s", lastLine(err.Error()))
}

func commonArgs(conf string, t *store.CloudSync) []string {
	args := rcArgs(t, conf, "--stats", "2s", "--stats-one-line", "--stats-log-level", "NOTICE", "-v", "--retries", "3", "--low-level-retries", "10")
	if t.BWLimit != "" {
		args = append(args, "--bwlimit", t.BWLimit)
	}
	for _, e := range t.Excludes {
		args = append(args, "--exclude", e)
	}
	// Never sync the recycle bin of SMB shares or Synology/macOS metadata.
	args = append(args, "--exclude", ".recycle/**", "--exclude", "#recycle/**", "--exclude", ".DS_Store", "--exclude", "**/@eaDir/**")
	if t.Provider == "s3" || t.Provider == "b2" {
		args = append(args, "--fast-list")
	}
	if t.Import {
		// Files already on the NAS (a previous run, or the user's own) are
		// skipped, never replaced: a second run resumes the import.
		args = append(args, "--ignore-existing")
	}
	return args
}

type Progress struct {
	Set func(float64)
	Log func(string, ...any)
}

var (
	pctRe = regexp.MustCompile(`, ([0-9]{1,3})%`)
	// rclone prefixes its lines with a syslog level when it runs under systemd.
	levelRe = regexp.MustCompile(`^(<[0-9]>)?(DEBUG|INFO|NOTICE|ERROR|CRITICAL)? *: *`)
)

type lineWriter struct {
	buf  []byte
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.buf = append(w.buf, p...)
	for {
		i := strings.IndexAny(string(w.buf), "\r\n")
		if i < 0 {
			break
		}
		if l := strings.TrimSpace(string(w.buf[:i])); l != "" {
			w.line(l)
		}
		w.buf = w.buf[i+1:]
	}
	return len(p), nil
}

// maxDeleteCap bounds how many files a mirror (sync) run may delete: past
// that, rclone aborts the sync before deleting. A mirror whose source is
// suddenly empty (unmounted volume, wrong path) can never empty the other
// side silently.
const maxDeleteCap = 1000

// MaxDeleteOverrideCap bounds the one-shot administrator override of the
// deletion cap: large enough for a legitimate mass deletion, still a cap
// (never unlimited), and only ever set for a single manual run.
const MaxDeleteOverrideCap = 1000000

// bisyncMaxDeletePercent bounds, in percent of the tracked files, the
// deletions one bisync run may propagate on either side. The bisync
// --max-delete is a percentage, not the file count of rclone sync:
// passing the count cap (1000) was at best no cap at all and is refused
// by recent rclone. The rclone default is 50, tightened here so a
// partially unmounted source is caught too. An administrator override
// raises it to 100 for one run; the empty-side guard still applies.
const bisyncMaxDeletePercent = 25

// isMountpoint is storage.IsMountpoint, replaced in tests.
var isMountpoint = storage.IsMountpoint

// maxDeleteArg is the --max-delete value of a run: a file count for a
// mirror (sync), a percentage for bisync.
func maxDeleteArg(t *store.CloudSync, maxDelete int, override bool) string {
	if t.Direction == "bisync" {
		if override {
			return "100"
		}
		return strconv.Itoa(bisyncMaxDeletePercent)
	}
	return strconv.Itoa(maxDelete)
}

// RunOptions carries the per-run choices of one synchronisation. The zero
// value is the safe default every scheduled run uses.
type RunOptions struct {
	// MaxDelete overrides maxDeleteCap for this run only (0 = default).
	// Set by an administrator who confirmed a mass deletion in the UI;
	// never persisted on the task.
	MaxDelete int
}

// maxDelete resolves the deletion cap of a run, rejecting nonsense values.
func (o RunOptions) maxDelete() (int, error) {
	if o.MaxDelete == 0 {
		return maxDeleteCap, nil
	}
	if o.MaxDelete < maxDeleteCap || o.MaxDelete > MaxDeleteOverrideCap {
		return 0, fmt.Errorf("the deletion limit must be between %d and %d files", maxDeleteCap, MaxDeleteOverrideCap)
	}
	return o.MaxDelete, nil
}

// listEffectiveEmpty lists one side with the sync's own excludes applied
// and reports whether nothing would be synced from it: an empty folder, a
// wrong path, or a source entirely covered by the exclude filters all look
// the same to a mirror — and all must refuse. A listing error is an error,
// never "probably fine": a mirror that cannot see its source must not
// delete from the other side.
func listEffectiveEmpty(ctx context.Context, t *store.CloudSync, conf, side string) (bool, error) {
	if side == t.LocalPath {
		return localEffectiveEmpty(t)
	}
	args := rcArgs(t, conf, "lsf", "-R", "--files-only")
	for _, e := range t.Excludes {
		args = append(args, "--exclude", e)
	}
	args = append(args, "--exclude", ".recycle/**", "--exclude", "#recycle/**", "--exclude", ".DS_Store", "--exclude", "**/@eaDir/**", side)
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 5 * time.Minute}, "rclone", args...)
	if err != nil {
		return false, err
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			return false, nil
		}
	}
	return true, nil
}

// localEffectiveEmpty walks the local folder applying the exclude filters
// (user patterns plus the built-ins): a source whose every file is excluded
// is as empty, for a mirror, as a bare mount point.
func localEffectiveEmpty(t *store.CloudSync) (bool, error) {
	excludes := append(append([]string{}, t.Excludes...), ".recycle/**", "#recycle/**", ".DS_Store", "**/@eaDir/**")
	empty := true
	err := filepath.WalkDir(t.LocalPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(t.LocalPath, path)
		if rerr != nil || rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		for _, pat := range excludes {
			if matchExclude(pat, rel) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if !d.IsDir() {
			empty = false
			return filepath.SkipAll
		}
		return nil
	})
	return empty, err
}

// matchExclude reads an exclude pattern like the backup mirror guard:
// no slash matches the base name at any depth, a slash anchors at the
// root, and "**" segments match zero or more whole segments — so
// **/*.tmp matches at the top and at any depth below, and **/@eaDir/**
// matches a nested @eaDir. Under-matching here would read a fully
// excluded source as non-empty and let the mirror empty the other side.
func matchExclude(pat, rel string) bool {
	anchored := strings.HasPrefix(pat, "/")
	pat = strings.TrimSuffix(strings.TrimPrefix(pat, "/"), "/")
	if pat == "" {
		return false
	}
	if !anchored && !strings.Contains(pat, "/") {
		ok, _ := path.Match(pat, path.Base(rel))
		return ok
	}
	return matchSegments(strings.Split(pat, "/"), strings.Split(rel, "/"))
}

func matchSegments(pat, rel []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(rel); i++ {
				if matchSegments(pat[1:], rel[i:]) {
					return true
				}
			}
			return false
		}
		if len(rel) == 0 {
			return false
		}
		ok, _ := path.Match(pat[0], rel[0])
		if !ok {
			return false
		}
		pat, rel = pat[1:], rel[1:]
	}
	return len(rel) == 0
}

// mirrorGuard refuses a mirror/bisync run whose source side is effectively
// empty (unmounted volume, wrong cloud path, everything excluded) or cannot
// be listed. Bisync checks both sides once initialised: an empty remote
// would otherwise propagate the deletion of the whole local side, which
// the percentage --max-delete alone would only bound, not explain.
func mirrorGuard(ctx context.Context, t *store.CloudSync, conf string) error {
	if !t.Mirror && t.Direction != "bisync" {
		return nil
	}
	source := t.LocalPath
	if t.Direction == "download" {
		source = target(t)
	}
	empty, err := listEffectiveEmpty(ctx, t, conf, source)
	if err != nil {
		return fmt.Errorf("cannot list the source of the mirror sync, refusing to sync (nothing was deleted): %v", err)
	}
	if empty {
		return fmt.Errorf("the source of the mirror sync is empty: refusing to empty the other side (is the volume mounted? is the cloud path correct? do the exclude filters cover everything?)")
	}
	if t.Direction == "bisync" && t.Synced {
		empty, err := listEffectiveEmpty(ctx, t, conf, target(t))
		if err != nil {
			return fmt.Errorf("cannot list the cloud side of the two-way sync, refusing to sync (nothing was deleted): %v", err)
		}
		if empty {
			return fmt.Errorf("the cloud side of the two-way sync is empty: refusing to delete the local side (is the cloud path correct?)")
		}
	}
	return nil
}

// Run performs one synchronisation with the default deletion cap.
func Run(ctx context.Context, t store.CloudSync, p Progress) (string, error) {
	return RunWithOptions(ctx, t, p, RunOptions{})
}

// RunWithOptions performs one synchronisation. resync initialises a
// two-way sync (t.Synced false).
func RunWithOptions(ctx context.Context, t store.CloudSync, p Progress, opts RunOptions) (string, error) {
	maxDelete, err := opts.maxDelete()
	if err != nil {
		return "", err
	}
	if !Installed() {
		return "", fmt.Errorf("rclone is not installed")
	}
	// The local volume must be mounted: otherwise the folder is an empty
	// directory of the system disk, a mirror/bisync would propagate that
	// emptiness as deletions, and a download would land on the system disk.
	if vol := storage.VolumeMountpoint(storage.MountRoot, t.LocalPath); vol != "" && !isMountpoint(vol) {
		return "", fmt.Errorf("refusing to sync %s: the volume %s is not mounted (nothing was deleted)", t.LocalPath, vol)
	}
	if fi, err := os.Stat(t.LocalPath); err != nil || !fi.IsDir() {
		if t.Direction == "upload" || t.Direction == "bisync" {
			return "", fmt.Errorf("%s does not exist", t.LocalPath)
		}
		if err := os.MkdirAll(t.LocalPath, 0o770); err != nil {
			return "", err
		}
	}
	conf, err := writeConfig(ctx, &t)
	if err != nil {
		return "", err
	}
	if err := mirrorGuard(ctx, &t, conf); err != nil {
		return "", err
	}
	args := commonArgs(conf, &t)
	if t.Mirror || t.Direction == "bisync" {
		// Second guard: bounded deletions per run (the default cap, or
		// the administrator's one-shot override); a percentage for
		// bisync, a file count for a mirror.
		args = append(args, "--max-delete", maxDeleteArg(&t, maxDelete, opts.MaxDelete != 0))
	}
	verb := "copy"
	if t.Mirror {
		verb = "sync"
	}
	switch t.Direction {
	case "upload":
		args = append([]string{verb, t.LocalPath, target(&t)}, args...)
	case "download":
		args = append([]string{verb, target(&t), t.LocalPath}, args...)
	case "bisync":
		work := filepath.Join(Dir, "bisync-"+t.ID)
		args = append([]string{"bisync", t.LocalPath, target(&t), "--workdir", work}, args...)
		if !t.Synced {
			// First run: rclone merges both sides (nothing is deleted) and records the state.
			p.Log("First sync: both sides are merged (nothing is deleted)")
			if err := os.RemoveAll(work); err != nil {
				return "", err
			}
			args = append(args, "--resync")
		}
	}
	var transferred, last, firstErr string
	out := &lineWriter{line: func(l string) {
		isErr := strings.Contains(l, "ERROR")
		l = levelRe.ReplaceAllString(l, "")
		if m := pctRe.FindStringSubmatch(l); m != nil && strings.Contains(l, "ETA") {
			if n, err := strconv.Atoi(m[1]); err == nil {
				p.Set(float64(n))
			}
			transferred = l
			return
		}
		if isErr && firstErr == "" && !strings.HasPrefix(l, "Attempt ") {
			firstErr = l
		}
		last = l
		p.Log("%s", l)
	}}
	if _, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour, Output: out}, "rclone", args...); err != nil {
		if ctx.Err() == nil {
			if ex := explainTLS(&t, firstErr+"\n"+last+"\n"+err.Error()); ex != nil {
				return "", ex
			}
		}
		if all := firstErr + last + err.Error(); strings.Contains(all, "max-delete") || strings.Contains(all, "max deletion") || strings.Contains(all, "maxDelete") {
			if t.Direction == "bisync" {
				return "", fmt.Errorf("the sync would delete more than %s%% of the files on one side: refused — check that the source folder is mounted and the cloud path is correct; an administrator can confirm a larger one-time deletion limit from the Cloud sync page", maxDeleteArg(&t, maxDelete, opts.MaxDelete != 0))
			}
			return "", fmt.Errorf("the mirror would delete more than %d files: refused — check that the source folder is mounted and the cloud path is correct; an administrator can confirm a larger one-time deletion limit from the Cloud sync page", maxDelete)
		}
		if strings.Contains(firstErr+last, "modification time support is missing") {
			return "", fmt.Errorf("this cloud does not keep file modification times, which a two-way sync needs: choose a one-way sync (for WebDAV, pick Nextcloud or ownCloud if that is the server)")
		}
		if strings.Contains(last, "--resync") {
			return "", fmt.Errorf("%s (the two-way sync must be initialised again: use « Resynchroniser »)", last)
		}
		if firstErr != "" {
			return "", fmt.Errorf("%s", firstErr)
		}
		if last != "" {
			return "", fmt.Errorf("%s", last)
		}
		return "", err
	}
	p.Set(100)
	if transferred == "" {
		return "Synced (nothing to transfer)", nil
	}
	return "Synced: " + transferred, nil
}

// Test checks that the cloud answers with the given settings.
func Test(ctx context.Context, t store.CloudSync) (string, error) {
	if !Installed() {
		return "", fmt.Errorf("rclone is not installed")
	}
	if t.ID == "" {
		t.ID = "test"
	}
	conf, err := writeConfig(ctx, &t)
	if err != nil {
		return "", err
	}
	if t.ID == "test" {
		defer os.Remove(conf)
	}
	path := t.RemotePath
	if p := provider(t.Provider); p != nil && p.Bucket {
		path, _, _ = strings.Cut(path, "/")
	}
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 45 * time.Second}, "rclone", rcArgs(&t, conf, "lsf", "--max-depth", "1", "--dirs-only", remote+":"+path)...)
	if err != nil {
		if strings.Contains(err.Error(), "directory not found") {
			return "Connection successful (the remote folder will be created)", nil
		}
		return "", failure(&t, err)
	}
	n := 0
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l != "" {
			n++
		}
	}
	return fmt.Sprintf(i18n.Plural(n, "Connection successful (%d folder at this location)", "Connection successful (%d folders at this location)"), n), nil
}

// Browse lists the folders of the cloud below path (for the folder picker).
func Browse(ctx context.Context, t store.CloudSync, path string) ([]string, error) {
	if t.ID == "" {
		t.ID = "browse"
	}
	conf, err := writeConfig(ctx, &t)
	if err != nil {
		return nil, err
	}
	if t.ID == "browse" {
		defer os.Remove(conf)
	}
	path = strings.Trim(path, "/")
	if strings.Contains("/"+path+"/", "/../") || strings.ContainsAny(path, "\n\r") {
		return nil, fmt.Errorf("invalid path")
	}
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 45 * time.Second}, "rclone", rcArgs(&t, conf, "lsf", "--dirs-only", "--max-depth", "1", remote+":"+path)...)
	if err != nil {
		return nil, failure(&t, err)
	}
	dirs := []string{}
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSuffix(strings.TrimSpace(l), "/"); l != "" {
			dirs = append(dirs, l)
		}
	}
	return dirs, nil
}

// Remove deletes the files StrataOS keeps for a task.
func Remove(id string) {
	_ = os.Remove(confPath(id))
	_ = os.RemoveAll(filepath.Join(Dir, "bisync-"+id))
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	l := lines[len(lines)-1]
	if i := strings.Index(l, "ERROR : "); i >= 0 {
		l = l[i+8:]
	}
	if len(l) > 400 {
		l = l[:400]
	}
	return l
}
