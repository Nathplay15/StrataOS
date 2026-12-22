// Package pass is the family password vault: Vaultwarden (a server the
// official Bitwarden apps and browser extensions speak to) installed and
// looked after by StrataOS. No password crypto is written here: the vault is
// encrypted by the Bitwarden clients with each person's master password,
// which the NAS never sees and cannot recover.
//
// What StrataOS adds around the container: a pinned image (updated with
// StrataOS, applied through the App Center updates), HTTPS with the NAS
// certificate on its own port (Bitwarden clients refuse plain HTTP), sign-ups
// closed (family members are invited from the NAS accounts), the admin token
// generated and kept with the other app secrets, and a daily consistent copy
// of the database inside the data folder for the backups.
package pass

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	// Stack is the compose stack (and App Center app) of the vault.
	Stack = "vaultwarden"
	// Repo is the image repository; Image the version StrataOS ships,
	// pinned by digest (a multi-arch index: amd64 and arm64). A newer
	// StrataOS may pin a newer one: the App Center then offers the update.
	Repo  = "vaultwarden/server"
	Tag   = "1.37.5"
	Image = Repo + ":" + Tag + "@sha256:4fe17f415f90087377d37c755e0ea3cf189dcc6794e49cdd2a9adbb4937d9e1f"
	// HTTPSPort is where the NAS serves the vault over HTTPS (its own
	// port: another origin than the NAS interface on 7443).
	HTTPSPort = 7446
	// DefaultWebPort is the container's HTTP port on 127.0.0.1 only.
	DefaultWebPort = 8222
	// SnapshotDir (in the data folder) holds the daily database copies.
	SnapshotDir = "strata-backups"
	// KeepSnapshots is how many daily copies are kept.
	KeepSnapshots = 7
)

// Compose is the compose file of the vault. The image is literal (the
// update check reads it); everything else comes from .env.
func Compose(image string) string {
	return `services:
  vaultwarden:
    image: ` + image + `
    restart: unless-stopped
    ports:
      - 127.0.0.1:${WEB_PORT}:80
    volumes:
      - ${DATA_DIR}:/data
    environment:
      - DOMAIN=${DOMAIN}
      - SIGNUPS_ALLOWED=false
      - INVITATIONS_ALLOWED=true
      - SHOW_PASSWORD_HINT=false
      - ADMIN_TOKEN=${ADMIN_TOKEN_HASH}
      - IP_HEADER=X-Real-IP
      - TZ=${TZ:-Europe/Paris}
`
}

var imageLineRe = regexp.MustCompile(`(?m)^(\s*image:\s*)` + regexp.QuoteMeta(Repo) + `[^\s]*\s*$`)

// ComposeImage returns the vaultwarden image a compose file uses ("" if none).
func ComposeImage(compose string) string {
	m := imageLineRe.FindString(compose)
	if m == "" {
		return ""
	}
	_, v, _ := strings.Cut(m, "image:")
	return strings.TrimSpace(v)
}

// WithImage replaces the vaultwarden image of a compose file.
func WithImage(compose, image string) (string, bool) {
	if ComposeImage(compose) == "" {
		return compose, false
	}
	return imageLineRe.ReplaceAllString(compose, "${1}"+image), true
}

// Env is the .env of the vault stack.
type Env struct {
	WebPort int
	DataDir string
	Domain  string
	// Token is the admin token, kept by the NAS to manage invitations; the
	// container only gets its Argon2 hash.
	Token     string
	TokenHash string
}

// Render writes the .env file. Values are checked: no quote, newline or
// dollar can reach compose interpolation except in the hash, which is
// single-quoted (compose takes single-quoted values literally).
func (e Env) Render() (string, error) {
	if e.WebPort < 1024 || e.WebPort > 65535 {
		return "", fmt.Errorf("invalid port")
	}
	if !filepath.IsAbs(e.DataDir) || filepath.Clean(e.DataDir) != e.DataDir || e.DataDir == "/" {
		return "", fmt.Errorf("the data folder must be an absolute path")
	}
	if _, err := CheckDomain(e.Domain); err != nil {
		return "", err
	}
	if !tokenRe.MatchString(e.Token) {
		return "", fmt.Errorf("invalid admin token")
	}
	if !hashRe.MatchString(e.TokenHash) {
		return "", fmt.Errorf("invalid admin token hash")
	}
	for _, v := range []string{e.DataDir, e.Domain} {
		if strings.ContainsAny(v, "\n\r\"'$`\\") {
			return "", fmt.Errorf("forbidden characters")
		}
	}
	return fmt.Sprintf("WEB_PORT=\"%d\"\nDATA_DIR=\"%s\"\nDOMAIN=\"%s\"\nADMIN_TOKEN=\"%s\"\nADMIN_TOKEN_HASH='%s'\n",
		e.WebPort, e.DataDir, e.Domain, e.Token, e.TokenHash), nil
}

// ParseEnv reads the values of a .env file.
func ParseEnv(s string) Env {
	var e Env
	for _, l := range strings.Split(s, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		switch strings.TrimSpace(k) {
		case "WEB_PORT":
			e.WebPort, _ = strconv.Atoi(v)
		case "DATA_DIR":
			e.DataDir = v
		case "DOMAIN":
			e.Domain = v
		case "ADMIN_TOKEN":
			e.Token = v
		case "ADMIN_TOKEN_HASH":
			e.TokenHash = v
		}
	}
	return e
}

var (
	tokenRe = regexp.MustCompile(`^[A-Za-z0-9_-]{32,128}$`)
	hashRe  = regexp.MustCompile(`^\$argon2id\$v=19\$m=[0-9]+,t=[0-9]+,p=[0-9]+\$[A-Za-z0-9+/]+\$[A-Za-z0-9+/]+$`)
)

// NewToken generates an admin token (256 random bits).
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is the Argon2id PHC string Vaultwarden checks the admin token
// against (OWASP parameters, those of `vaultwarden hash --preset owasp`).
func HashToken(token string) string {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	const m, t, p = 19456, 2, 1
	key := argon2.IDKey([]byte(token), salt, t, m, p, 32)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", m, t, p, enc.EncodeToString(salt), enc.EncodeToString(key))
}

// CheckDomain checks the address Vaultwarden is told it is reached at:
// https, a host name or an address, an optional port, no path.
func CheckDomain(d string) (string, error) {
	u, err := url.Parse(d)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("the vault address must be an https:// address")
	}
	host := u.Hostname()
	if host == "" || strings.ContainsAny(host, " \"'$`\\") {
		return "", fmt.Errorf("the vault address must be an https:// address")
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", fmt.Errorf("the vault address must be an https:// address")
		}
	}
	return strings.TrimSuffix(u.String(), "/"), nil
}

// Address is the HTTPS address of the vault: a published app domain when
// there is one (a trusted certificate, reachable from outside), else the
// NAS host name on the vault's own port.
func Address(published, host string) string {
	if published != "" {
		return "https://" + published
	}
	h := host
	if strings.Contains(h, ":") && net.ParseIP(h) != nil {
		h = "[" + h + "]"
	}
	return "https://" + h + ":" + strconv.Itoa(HTTPSPort)
}

// NASHost picks the host name the vault address uses on the local network:
// the host the administrator reached the NAS with when it is a name, else
// the machine name with .local (the name the NAS certificate carries).
func NASHost(requestHost, hostname, certDomain string) string {
	if certDomain != "" {
		return certDomain
	}
	h := requestHost
	if hh, _, err := net.SplitHostPort(h); err == nil {
		h = hh
	}
	h = strings.Trim(strings.ToLower(h), "[]")
	if h != "" && net.ParseIP(h) == nil && h != "localhost" && validName(h) {
		return h
	}
	hostname = strings.ToLower(strings.TrimSpace(hostname))
	if hostname == "" || !validName(hostname) {
		return "strataos.local"
	}
	if !strings.Contains(hostname, ".") {
		hostname += ".local"
	}
	return hostname
}

var nameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*$`)

func validName(h string) bool { return len(h) <= 253 && nameRe.MatchString(h) }

// CheckEmail validates an e-mail address for an invitation (a Bitwarden
// account is named by its e-mail; no message is ever sent to it).
func CheckEmail(e string) (string, error) {
	e = strings.ToLower(strings.TrimSpace(e))
	a, err := mail.ParseAddress(e)
	if err != nil || a.Address != e || len(e) > 254 || !strings.Contains(e[strings.LastIndex(e, "@")+1:], ".") {
		return "", fmt.Errorf("enter a valid e-mail address")
	}
	return e, nil
}

// SnapshotName reports whether name is a database copy Vaultwarden wrote
// (db_20261222_031500.sqlite3).
func SnapshotName(name string) bool { return snapRe.MatchString(name) }

var snapRe = regexp.MustCompile(`^db_[0-9]{8}_[0-9]{6}\.sqlite3$`)

// Prune returns the database copies to delete: all but the newest keep
// (the names sort by time).
func Prune(names []string, keep int) []string {
	var snaps []string
	for _, n := range names {
		if SnapshotName(n) {
			snaps = append(snaps, n)
		}
	}
	slices.Sort(snaps)
	if len(snaps) <= keep {
		return nil
	}
	return snaps[:len(snaps)-keep]
}

// SQLiteHeader is how every SQLite database file starts.
const SQLiteHeader = "SQLite format 3\x00"

// Covers reports whether a backup source folder holds dir.
func Covers(source, dir string) bool {
	source, dir = filepath.Clean(source), filepath.Clean(dir)
	return source == dir || strings.HasPrefix(dir, strings.TrimSuffix(source, "/")+"/")
}
