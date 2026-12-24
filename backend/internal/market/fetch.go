package market

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"strataos/internal/netguard"
	"strataos/internal/sys"
)

// Source kinds.
const (
	KindHTTPS = "https" // the address of catalog.json
	KindGit   = "git"   // a Git repository with catalog.json at its root
	KindZip   = "zip"   // a .zip archive of such a repository (CasaOS AppStore)
)

// MaxArchiveSize bounds a downloaded .zip archive of an app store. It is
// written to a temporary file, not kept in memory: the archive of the
// official CasaOS store is about 250 MB (screenshots), and only its compose
// files are read. GitHub archives are read with a sparse Git clone instead
// when git is installed (a few MB).
const MaxArchiveSize = 400 << 20

// Location is a parsed source address.
type Location struct {
	Kind string
	URL  string // index address, or repository address for git
	Ref  string // git branch or tag ("" = default branch)
}

// allowFileURLs lets tests clone local repositories.
var allowFileURLs = false

// loopbackHost tells whether plain http is acceptable for host (a local
// mirror or a test server: the content is verified by its signature or
// checksum either way).
func loopbackHost(h string) bool {
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// ParseLocation checks a source address: https://…/catalog.json, a Git
// repository (git+https://… or an https address ending in .git, with an
// optional #branch), or plain http on the NAS itself.
func ParseLocation(raw string) (Location, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) > 512 || strings.ContainsAny(raw, " \t\r\n\"'<>`\\") {
		return Location{}, errors.New("bad address")
	}
	kind := KindHTTPS
	if strings.HasPrefix(raw, "git+") {
		kind, raw = KindGit, strings.TrimPrefix(raw, "git+")
	}
	ref := ""
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw, ref = raw[:i], raw[i+1:]
		if kind != KindGit && !strings.HasSuffix(raw, ".git") {
			return Location{}, errors.New("a #branch is for Git repositories")
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" && u.Scheme != "file" || u.User != nil || u.RawQuery != "" && kind == KindGit {
		return Location{}, errors.New("bad address")
	}
	if strings.HasSuffix(u.Path, ".git") {
		kind = KindGit
	}
	// The addresses people copy from GitHub: a file page (…/blob/<ref>/x)
	// is its raw file, a repository page (…/owner/repo or …/tree/<ref>)
	// the repository itself.
	if u.Scheme == "https" && u.Host == "github.com" && kind == KindHTTPS && u.RawQuery == "" {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		switch {
		case len(parts) >= 5 && (parts[2] == "blob" || parts[2] == "raw"):
			u = &url.URL{Scheme: "https", Host: "raw.githubusercontent.com", Path: "/" + strings.Join(append(parts[:2:2], parts[3:]...), "/")}
		case len(parts) == 2 && parts[0] != "" && parts[1] != "":
			kind, u.Path = KindGit, "/"+parts[0]+"/"+parts[1]+".git"
		case len(parts) == 4 && parts[2] == "tree" && ref == "":
			kind, u.Path, ref = KindGit, "/"+parts[0]+"/"+parts[1]+".git", parts[3]
		}
	}
	if kind == KindHTTPS && strings.HasSuffix(strings.ToLower(u.Path), ".zip") {
		kind = KindZip
	}
	switch {
	case u.Scheme == "https":
	case u.Scheme == "http" && loopbackHost(u.Hostname()):
	case u.Scheme == "file" && allowFileURLs && kind == KindGit:
	default:
		return Location{}, errors.New("the address must start with https:// (http:// only on the NAS itself)")
	}
	if ref != "" && (strings.HasPrefix(ref, "-") || !refRe.MatchString(ref)) {
		return Location{}, errors.New("bad branch or tag")
	}
	return Location{Kind: kind, URL: u.String(), Ref: ref}, nil
}

// String is the address as the user typed it, normalized.
func (l Location) String() string {
	s := l.URL
	if l.Kind == KindGit && !strings.HasSuffix(s, ".git") {
		s = "git+" + s
	}
	if l.Ref != "" {
		s += "#" + l.Ref
	}
	return s
}

// Fetched is an index and its signature as downloaded.
type Fetched struct {
	Index  []byte
	Sig    []byte // nil when there is none
	SHA256 string
	Commit string // git only
	// SigErr: the signature next to the index could not be downloaded (an
	// error other than "not found"); matters only for a source with a key.
	SigErr error
	// Converted: Index is a conversion (Portainer list, with the compose
	// files of its stacks fetched elsewhere): a signature of the original
	// list does not cover all of it.
	Converted bool
}

func httpClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "https" && !(req.URL.Scheme == "http" && loopbackHost(req.URL.Hostname())) {
				return errors.New("redirect to a non-https address")
			}
			return nil
		},
	}
}

// indexClient fetches the indexes and archives of https sources.
var indexClient = netguard.Client(netguard.Options{Timeout: 2 * time.Minute, HTTPSOnly: true, MaxRedirects: 5})

// lanIndexClient fetches a source an administrator hosts on the LAN (a
// mirror on another server at home): private addresses are reachable, the
// NAS itself, loopback and link-local (cloud metadata) stay refused.
var lanIndexClient = netguard.Client(netguard.Options{Timeout: 2 * time.Minute, HTTPSOnly: true, MaxRedirects: 5, AllowPrivate: true})

// lanHost reports whether every address of host is a private LAN address
// that a LAN client may reach. A public source keeps the public-only client,
// so it cannot redirect to a server of the LAN.
func lanHost(ctx context.Context, host string) bool {
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		addrs, _ = net.DefaultResolver.LookupNetIP(rctx, "ip", host)
	}
	for _, a := range addrs {
		if a = a.Unmap(); !a.IsPrivate() || netguard.BlockedLAN(a) {
			return false
		}
	}
	return len(addrs) > 0
}

// guardedClient is the client for an https address: public-only, or the LAN
// one for a source on the LAN.
func guardedClient(ctx context.Context, u *url.URL, public, lan *http.Client) *http.Client {
	if lanHost(ctx, u.Hostname()) {
		return lan
	}
	return public
}

func get(ctx context.Context, u string, limit int64) ([]byte, int, error) {
	var buf bytes.Buffer
	_, code, err := getTo(ctx, u, limit, &buf)
	if err != nil {
		return nil, code, err
	}
	return buf.Bytes(), code, nil
}

// getTo downloads u into w, limit bytes at most; it returns the size.
func getTo(ctx context.Context, u string, limit int64, w io.Writer) (int64, int, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("User-Agent", "StrataOS-AppCenter")
	// https: public addresses, or private ones for a source on the LAN,
	// checked on the address connected to (netguard); plain http is only for
	// the NAS itself (a local mirror).
	client := httpClient(30 * time.Second)
	if req.URL.Scheme == "https" {
		client = guardedClient(ctx, req.URL, indexClient, lanIndexClient)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return 0, resp.StatusCode, fmt.Errorf("%s: %s", u, resp.Status)
	}
	if resp.ContentLength > limit {
		return 0, 200, fmt.Errorf("%s is too large", u)
	}
	n, err := io.Copy(w, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return 0, 200, err
	}
	if n > limit {
		return 0, 200, fmt.Errorf("%s is too large", u)
	}
	return n, 200, nil
}

// Fetch downloads the index of a source (and catalog.json.sig next to it,
// when there is one).
func Fetch(ctx context.Context, l Location) (*Fetched, error) {
	var f Fetched
	switch l.Kind {
	case KindHTTPS:
		index := l.URL
		// A ZimaOS store (protocol v2) is given by its store.json, which only
		// names it: the list of apps is index.json next to it.
		if dir, ok := strings.CutSuffix(index, "/store.json"); ok {
			index = dir + "/index.json"
		}
		b, code, err := get(ctx, index, MaxCatalogSize)
		if err != nil && index != l.URL && (code == 404 || code == 403) {
			return nil, errors.New("this ZimaOS store has no index.json next to its store.json")
		}
		// The address of a ZimaOS store (its folder, not its index.json):
		// the index is next to it.
		if base := strings.TrimSuffix(l.URL, "/"); !strings.HasSuffix(strings.ToLower(base), ".json") &&
			(err != nil && (code == 400 || code == 404) || err == nil && looksHTML(b)) {
			if b2, _, err2 := get(ctx, base+"/index.json", MaxCatalogSize); err2 == nil && !looksHTML(b2) {
				b, err, index = b2, nil, base+"/index.json"
			}
		}
		if err != nil {
			return nil, err
		}
		f.Index = b
		// Most stores are not signed: a missing signature is normal, and an
		// error fetching it matters only when a key was given (fetchVerified).
		sig, code, err := get(ctx, index+".sig", 4096)
		switch {
		// A raw signature is 64 random bytes: it may well start with "<",
		// so only a longer answer (base64 or a web page) is checked for HTML.
		case err == nil && (len(sig) == ed25519.SignatureSize || !looksHTML(sig)):
			f.Sig = sig
		case err == nil, code == 404 || code == 403 || code == 410 || code == 400:
		default:
			f.SigErr = err
		}
	case KindGit:
		if err := fetchGit(ctx, l, &f); err != nil {
			return nil, err
		}
	case KindZip:
		// The archive of a GitHub repository: a sparse clone of the same
		// branch reads only the compose files (the archive of the official
		// CasaOS store is 250 MB of screenshots). The archive itself when
		// git is missing or the clone fails.
		if gl, ok := githubArchiveRepo(l.URL); ok && sys.Has("git") {
			if err := fetchGit(ctx, gl, &f); err == nil {
				f.Commit = "" // the source is the archive: no commit to show
				break
			}
		}
		if err := fetchZip(ctx, l.URL, &f); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unknown source kind")
	}
	sum := sha256.Sum256(f.Index)
	f.SHA256 = hex.EncodeToString(sum[:])
	return &f, nil
}

// fetchGit clones the repository (shallow, no hooks, no submodules, no
// symlinks) in a temporary folder and reads catalog.json from it.
func fetchGit(ctx context.Context, l Location, f *Fetched) error {
	if !sys.Has("git") {
		return errors.New("git is not installed on the NAS (apt install git), or give the https address of catalog.json")
	}
	tmp, err := os.MkdirTemp("", "strata-catalog-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	dir := filepath.Join(tmp, "repo")
	protocols := "https"
	if allowFileURLs {
		protocols = "https:file"
	} else if strings.HasPrefix(l.URL, "http://") {
		protocols = "http"
	}
	// Sparse and partial: only the index, its signature and the compose
	// files and icons of a CasaOS store are downloaded (a store repository
	// often holds hundreds of MB of screenshots).
	args := []string{"-c", "core.symlinks=false", "-c", "core.hooksPath=/dev/null",
		"clone", "--quiet", "--depth", "1", "--no-tags", "--single-branch", "--no-recurse-submodules",
		"--filter=blob:none", "--no-checkout"}
	if l.Ref != "" {
		args = append(args, "--branch", l.Ref)
	}
	args = append(args, "--", l.URL, dir)
	env := []string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "HOME=" + tmp,
		"GIT_ALLOW_PROTOCOL=" + protocols, "GIT_LFS_SKIP_SMUDGE=1", "GIT_ASKPASS=/bin/false", "SSH_ASKPASS=/bin/false"}
	gitErr := func(err error) error {
		var ce *sys.CmdError
		if errors.As(err, &ce) {
			return fmt.Errorf("git clone failed: %s", strings.TrimSpace(lastLine(ce.Stderr)))
		}
		return fmt.Errorf("git clone failed: %v", err)
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Env: env, Timeout: 2 * time.Minute, Dir: tmp}, "git", args...); err != nil {
		return gitErr(err)
	}
	sparse := []string{"-c", "core.symlinks=false", "-c", "core.hooksPath=/dev/null", "sparse-checkout", "set", "--no-cone",
		"/catalog.json", "/catalog.json.sig", "/templates.json", "/Apps/*/docker-compose.yml", "/Apps/*/icon.svg", "/Apps/*/icon.png", "/Apps/*/thumbnail.png"}
	if _, err := sys.RunOpts(ctx, sys.Opts{Env: env, Timeout: 2 * time.Minute, Dir: dir}, "git", sparse...); err != nil {
		return gitErr(err)
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Env: env, Timeout: 3 * time.Minute, Dir: dir}, "git", "-c", "core.symlinks=false", "-c", "core.hooksPath=/dev/null", "checkout", "--quiet"); err != nil {
		return gitErr(err)
	}
	read := func(name string, limit int64) ([]byte, error) {
		p := filepath.Join(dir, name)
		st, err := os.Lstat(p)
		if err != nil {
			return nil, err
		}
		if !st.Mode().IsRegular() {
			return nil, fmt.Errorf("%s is not a regular file", name)
		}
		if st.Size() > limit {
			return nil, fmt.Errorf("%s is too large", name)
		}
		return os.ReadFile(p)
	}
	b, err := read("catalog.json", MaxCatalogSize)
	if err != nil {
		// The repository of a Portainer template list: its templates.json
		// (converted by Convert, like its raw address).
		b, err = read("templates.json", MaxCatalogSize)
	}
	if err != nil {
		// No catalog.json: a CasaOS AppStore repository (Apps/<name>/
		// docker-compose.yml) is converted into a catalog on the fly. Its
		// generated index is pinned by its checksum, like any unsigned source.
		cat, cerr := casaosCatalog(dir, repoName(l.URL), rawBase(l))
		if cerr != nil {
			return fmt.Errorf("the repository has no catalog.json at its root")
		}
		if b, err = json.Marshal(cat); err != nil {
			return err
		}
	}
	f.Index = b
	if sig, err := read("catalog.json.sig", 4096); err == nil {
		f.Sig = sig
	}
	if out, err := sys.RunOpts(ctx, sys.Opts{Env: env, Dir: dir}, "git", "rev-parse", "HEAD"); err == nil {
		f.Commit = strings.TrimSpace(out)
	}
	return nil
}

// repoName gives a display name from a Git address (last path segment).
func repoName(u string) string {
	s := strings.TrimSuffix(strings.TrimSuffix(strings.Split(u, "#")[0], "/"), ".git")
	if i := strings.LastIndexByte(s, '/'); i >= 0 {
		s = s[i+1:]
	}
	return s
}

// rawBase is the base of the raw file URLs of a GitHub repository (icons of
// a CasaOS AppStore); "" for other hosts.
func rawBase(l Location) string {
	u, err := url.Parse(l.URL)
	if err != nil || u.Host != "github.com" {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return ""
	}
	ref := l.Ref
	if ref == "" {
		ref = "HEAD"
	}
	return "https://raw.githubusercontent.com/" + parts[0] + "/" + parts[1] + "/" + ref + "/Apps"
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}

// ParsePublicKey reads an Ed25519 public key: "ed25519:<base64>", the bare
// base64 of the 32 bytes, or a PEM "PUBLIC KEY" (openssl pkey -pubout).
func ParsePublicKey(s string) (ed25519.PublicKey, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "-----BEGIN") {
		blk, _ := pem.Decode([]byte(s))
		if blk == nil {
			return nil, errors.New("bad PEM public key")
		}
		k, err := x509.ParsePKIXPublicKey(blk.Bytes)
		if err != nil {
			return nil, errors.New("bad PEM public key")
		}
		pk, ok := k.(ed25519.PublicKey)
		if !ok {
			return nil, errors.New("the public key must be an Ed25519 key")
		}
		return pk, nil
	}
	s = strings.TrimPrefix(s, "ed25519:")
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("bad public key (ed25519:<base64 of 32 bytes>, or a PEM public key)")
	}
	return ed25519.PublicKey(b), nil
}

// FormatPublicKey is the canonical form of a key ("ed25519:<base64>").
func FormatPublicKey(k ed25519.PublicKey) string {
	return "ed25519:" + base64.StdEncoding.EncodeToString(k)
}

// Verify checks the signature of an index: 64 bytes, raw or in base64.
func Verify(k ed25519.PublicKey, index, sig []byte) error {
	if len(sig) == 0 {
		return errors.New("the catalog is not signed (catalog.json.sig missing)")
	}
	if len(sig) != ed25519.SignatureSize {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
		if err != nil {
			return errors.New("bad signature file")
		}
		sig = b
	}
	if len(sig) != ed25519.SignatureSize || !ed25519.Verify(k, index, sig) {
		return errors.New("the signature of the catalog does not match its key")
	}
	return nil
}

var refRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)

// looksHTML tells a web page from a JSON list.
func looksHTML(b []byte) bool {
	t := bytes.TrimLeft(b, " \t\r\n\ufeff")
	return len(t) > 0 && t[0] == '<'
}

// githubArchiveRepo turns the address of a GitHub archive
// (github.com/<owner>/<repo>/archive/refs/heads/<ref>.zip, …/refs/tags/…,
// …/archive/<ref>.zip) into its repository and branch.
func githubArchiveRepo(u string) (Location, bool) {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.Host != "github.com" {
		return Location{}, false
	}
	parts := strings.Split(strings.Trim(p.Path, "/"), "/")
	if len(parts) < 4 || parts[2] != "archive" || !strings.HasSuffix(parts[len(parts)-1], ".zip") {
		return Location{}, false
	}
	ref := strings.Join(parts[3:], "/")
	if r, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		ref = r
	} else if r, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		ref = r
	}
	ref = strings.TrimSuffix(ref, ".zip")
	if parts[0] == "" || parts[1] == "" || !refRe.MatchString(ref) || strings.HasPrefix(ref, "-") {
		return Location{}, false
	}
	return Location{Kind: KindGit, URL: "https://github.com/" + parts[0] + "/" + parts[1] + ".git", Ref: ref}, true
}

// archiveTmpDir holds downloaded archives: on disk (/tmp is in memory on
// Debian 13, and an archive may be hundreds of MB).
var archiveTmpDir = "/var/tmp"

// fetchZip downloads a .zip archive to a temporary file and reads its
// catalog from it.
func fetchZip(ctx context.Context, u string, f *Fetched) error {
	dir := archiveTmpDir
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		dir = ""
	}
	tmp, err := os.CreateTemp(dir, "strata-store-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	n, _, err := getTo(ctx, u, MaxArchiveSize, tmp)
	if err != nil {
		if strings.HasSuffix(err.Error(), "is too large") {
			return fmt.Errorf("the archive is larger than %d MiB: give the address of the repository (…/name.git) instead", MaxArchiveSize>>20)
		}
		return err
	}
	zr, err := zip.NewReader(tmp, n)
	if err != nil {
		return errors.New("the address does not give a .zip archive")
	}
	f.Index, err = zipCatalogFS(zr, u)
	return err
}

// zipCatalog reads a .zip archive held in memory (tests).
func zipCatalog(b []byte, u string) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, errors.New("the address does not give a .zip archive")
	}
	return zipCatalogFS(zr, u)
}

// zipCatalogFS reads an app store archive: its catalog.json, or its CasaOS
// Apps/ folder converted. The store may be the archive's top folder (GitHub
// archives put everything in <repo>-<ref>/) or deeper (the archive CasaOS
// itself downloads keeps it in build/sysroot/var/lib/casaos/appstore/…/):
// the shallowest folder holding catalog.json or Apps/ is the store. Nothing
// is written to disk; only regular files are read.
func zipCatalogFS(zr *zip.Reader, u string) ([]byte, error) {
	root := storeRoot(zr)
	var fsys fs.FS = zr
	if root != "." {
		sub, err := fs.Sub(zr, root)
		if err != nil {
			return nil, errors.New("the archive has no catalog.json nor CasaOS Apps/ folder")
		}
		fsys = sub
	}
	if st, err := fs.Stat(fsys, "catalog.json"); err == nil && st.Mode().IsRegular() && st.Size() <= MaxCatalogSize {
		return fs.ReadFile(fsys, "catalog.json")
	}
	cat, err := casaosCatalogFS(fsys, zipRepoName(u), zipRawBase(u, root))
	if err != nil {
		return nil, errors.New("the archive has no catalog.json nor CasaOS Apps/ folder")
	}
	return json.Marshal(cat)
}

// storeRoot finds the folder of the store in an archive: the shallowest one
// with a catalog.json or an Apps/<name>/docker-compose.yml ("." for the top).
func storeRoot(zr *zip.Reader) string {
	best, depth := ".", -1
	consider := func(dir string) {
		d := 0
		if dir != "." {
			d = strings.Count(dir, "/") + 1
		}
		if depth < 0 || d < depth || d == depth && dir < best {
			best, depth = dir, d
		}
	}
	for _, f := range zr.File {
		name := strings.TrimPrefix(path.Clean("/"+f.Name), "/")
		if !f.Mode().IsRegular() || strings.Contains(f.Name, "..") {
			continue
		}
		parts := strings.Split(name, "/")
		switch {
		case parts[len(parts)-1] == "catalog.json":
			consider(path.Dir(name))
		case len(parts) >= 3 && parts[len(parts)-1] == "docker-compose.yml" && parts[len(parts)-3] == "Apps":
			consider(path.Dir(path.Dir(path.Dir(name))))
		}
	}
	return best
}

// zipRepoName names a source from its archive address
// (github.com/<owner>/<repo>/archive/…zip → repo, else the file name).
func zipRepoName(u string) string {
	if p, err := url.Parse(u); err == nil {
		parts := strings.Split(strings.Trim(p.Path, "/"), "/")
		if p.Host == "github.com" && len(parts) >= 3 && parts[2] == "archive" {
			return parts[1]
		}
		return strings.TrimSuffix(parts[len(parts)-1], ".zip")
	}
	return "archive"
}

// zipRawBase is the raw file base of the Apps folder of a GitHub archive
// (…/archive/refs/heads/<ref>.zip or …/archive/<ref>.zip), for the icons; ""
// for other archives, or a store that is not at the top of the archive.
func zipRawBase(u, root string) string {
	l, ok := githubArchiveRepo(u)
	if !ok || strings.Contains(root, "/") {
		return ""
	}
	return rawBase(Location{Kind: KindGit, URL: strings.TrimSuffix(l.URL, ".git"), Ref: l.Ref})
}
