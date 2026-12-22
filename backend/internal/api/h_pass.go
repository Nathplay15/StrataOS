package api

// Family password vault (internal/pass): Vaultwarden set up by StrataOS.
// Everyone signed in reads how to connect the Bitwarden apps; the
// administrators install it, turn it on or off, invite family members
// from the NAS accounts and keep its data in a backup. The vault is served
// over HTTPS on its own port with the NAS certificate (passServe), or
// under a published app domain.

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/pass"
	"strataos/internal/proxy"
	"strataos/internal/restore"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// passStatus is what the Passwords page shows.
type passStatus struct {
	Installed bool `json:"installed"`
	// Managed: set up by StrataOS (an older Vaultwarden from the plain
	// catalog is installed but not managed: the page offers to take it over).
	Managed bool   `json:"managed"`
	Running bool   `json:"running"`
	URL     string `json:"url,omitempty"`
	// Trusted: the certificate served for URL is trusted by phones and
	// browsers as is; when false, the NAS certificate must be installed
	// on each device (or an app domain published).
	Trusted bool         `json:"trusted"`
	Version string       `json:"version,omitempty"`
	Me      passMe       `json:"me"`
	Admin   *passAdminSt `json:"admin,omitempty"`
}

type passMe struct {
	Email string `json:"email,omitempty"`
	State string `json:"state"` // none | invited | active | disabled | unknown
}

type passAdminSt struct {
	Members []passMember  `json:"members"`
	Others  []passAccount `json:"others"`
	// Error: the vault did not answer (stopped, starting).
	Error          string       `json:"error,omitempty"`
	DataDir        string       `json:"dataDir,omitempty"`
	DefaultDataDir string       `json:"defaultDataDir"`
	Backups        []passBackup `json:"backups"`
	LastCopy       *time.Time   `json:"lastCopy,omitempty"`
	Published      string       `json:"published,omitempty"`
	// Address: the address the vault should announce now; Stale when it
	// is not the one it was given (a domain was published since…).
	Address        string `json:"address"`
	Stale          bool   `json:"stale"`
	Image          string `json:"image,omitempty"`
	UpdateReady    bool   `json:"updateReady"`
	HTTPSPort      int    `json:"httpsPort"`
	DockerReady    bool   `json:"dockerReady"`
	DockerDormant  bool   `json:"dockerDormant"`
	DockerProblems string `json:"dockerProblems,omitempty"`
}

type passMember struct {
	Username string `json:"username"`
	FullName string `json:"fullName,omitempty"`
	Email    string `json:"email,omitempty"`
	State    string `json:"state"`
	ID       string `json:"id,omitempty"` // vault account, to cancel an invitation
}

type passAccount struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	State string `json:"state"`
}

type passBackup struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Covers bool   `json:"covers"`
	// Addable: a backup of folders of this NAS, to which the vault folder can be added.
	Addable bool `json:"addable"`
}

var (
	passAdminMu  sync.Mutex
	passAdminCli *pass.Admin
	// passPort is the container's local port while the vault runs (0: off).
	passPort atomic.Int32
	// passAccounts caches the account list a few seconds (every page load
	// of every family member reads it).
	passAccMu    sync.Mutex
	passAccList  []pass.Account
	passAccAt    time.Time
	passAccErr   error
	passSyncKick = make(chan struct{}, 1)
)

// passRunning reports whether the vault serves (a variable for tests).
var passRunning = func(ctx context.Context) bool {
	return passPort.Load() != 0 && docker.Available() && docker.StackRunning(ctx, pass.Stack)
}

// passEnv reads the vault stack: installed, managed, its settings.
func passEnv() (installed, managed bool, env pass.Env) {
	data, err := os.ReadFile(filepath.Join(docker.StacksDir, pass.Stack, ".env"))
	if _, e := os.Stat(filepath.Join(docker.StacksDir, pass.Stack, "compose.yaml")); e != nil {
		return false, false, env
	}
	if err == nil {
		env = pass.ParseEnv(string(data))
	}
	return true, env.TokenHash != "" && env.Token != "" && env.WebPort > 0, env
}

func passCompose() string {
	b, _ := os.ReadFile(filepath.Join(docker.StacksDir, pass.Stack, "compose.yaml"))
	return string(b)
}

// passAdmin returns the admin API client of the installed vault.
func passAdmin(env pass.Env) *pass.Admin {
	passAdminMu.Lock()
	defer passAdminMu.Unlock()
	base := "http://127.0.0.1:" + strconv.Itoa(env.WebPort)
	if passAdminCli == nil || passAdminCli.Base != base || passAdminCli.Token != env.Token {
		passAdminCli = &pass.Admin{Base: base, Token: env.Token}
	}
	return passAdminCli
}

func passAccountsCached(ctx context.Context, env pass.Env, fresh bool) ([]pass.Account, error) {
	passAccMu.Lock()
	defer passAccMu.Unlock()
	if !fresh && time.Since(passAccAt) < 10*time.Second {
		return passAccList, passAccErr
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	passAccList, passAccErr = passAdmin(env).Accounts(ctx)
	passAccAt = time.Now()
	return passAccList, passAccErr
}

func passForget() {
	passAccMu.Lock()
	passAccAt = time.Time{}
	passAccMu.Unlock()
}

// passCertDomain is the NAS's own domain with a Let's Encrypt certificate ("" if none).
func (s *Server) passCertDomain() string {
	if s.certs == nil {
		return ""
	}
	_, d, _ := s.certs.Status()
	if d == "" {
		if dd, notAfter, ok := s.certs.DNSCert(); ok && time.Now().Before(notAfter) {
			d = dd
		}
	}
	return d
}

// passHost is the NAS name the vault address uses on the local network.
func (s *Server) passHost(r *http.Request) string {
	host, _ := hostname()
	reqHost := ""
	if r != nil {
		reqHost = r.Host
	}
	return pass.NASHost(reqHost, host, s.passCertDomain())
}

// passPublished is the app domain the administrator published for the vault.
func (s *Server) passPublished() string {
	var hosts []string
	s.store.Read(func(st *store.State) {
		for _, d := range st.Remote.Proxy.Domains {
			if d.Kind == "app" && d.App == pass.Stack {
				if h, err := proxy.ValidHost(d.Host); err == nil {
					hosts = append(hosts, h)
				}
			}
		}
	})
	slices.Sort(hosts)
	if len(hosts) == 0 {
		return ""
	}
	return hosts[0]
}

// passAddress is the address the vault should announce: a published app
// domain, else the NAS's own domain, else the NAS name on the vault port.
// A name given before (current) is kept in the last case: an administrator
// opening the NAS by another name must not change every family member's
// settings.
func (s *Server) passAddress(r *http.Request, current string) string {
	if p := s.passPublished(); p != "" {
		return pass.Address(p, "")
	}
	if d := s.passCertDomain(); d != "" {
		return pass.Address("", d)
	}
	if strings.HasPrefix(current, "https://") && strings.HasSuffix(current, ":"+strconv.Itoa(pass.HTTPSPort)) {
		return current
	}
	return pass.Address("", s.passHost(r))
}

// passTrusted reports whether the certificate served for url is trusted
// by the system's authorities (Let's Encrypt, an imported certificate).
func (s *Server) passTrusted(url string) bool {
	if s.certs == nil || url == "" {
		return false
	}
	host := strings.TrimPrefix(url, "https://")
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if s.passPublished() != "" && strings.TrimPrefix(url, "https://") == s.passPublished() {
		return true // the app domain proxy gets a Let's Encrypt certificate
	}
	c, err := s.certs.GetCertificate(&tls.ClientHelloInfo{ServerName: host})
	if err != nil || c == nil || len(c.Certificate) == 0 {
		return false
	}
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		return false
	}
	inter := x509.NewCertPool()
	for _, der := range c.Certificate[1:] {
		if x, err := x509.ParseCertificate(der); err == nil {
			inter.AddCert(x)
		}
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter})
	return err == nil
}

func passDefaultDir(root string) string {
	if root == "" {
		return "/srv/strata/apps/vaultwarden"
	}
	return root + "/apps/vaultwarden"
}

func (s *Server) passStatusOf(r *http.Request) (passStatus, error) {
	installed, managed, env := passEnv()
	st := passStatus{Installed: installed, Managed: managed, Me: passMe{State: pass.StateNone}}
	user := userOf(r)
	var users []store.User
	s.store.Read(func(x *store.State) {
		for _, u := range x.Users {
			if u.Source == "" || u.Email != "" {
				users = append(users, store.User{Username: u.Username, FullName: u.FullName, Email: u.Email, Disabled: u.Disabled})
			}
		}
	})
	for _, u := range users {
		if u.Username == user {
			st.Me.Email = strings.ToLower(u.Email)
		}
	}
	ctx := r.Context()
	var accounts []pass.Account
	var accErr error
	if managed {
		st.URL = env.Domain
		st.Trusted = s.passTrusted(env.Domain)
		if img := pass.ComposeImage(passCompose()); img != "" {
			if ref, err := docker.ParseRef(img); err == nil {
				st.Version = ref.Tag
			}
		}
		st.Running = passRunning(ctx)
		if st.Running {
			accounts, accErr = passAccountsCached(ctx, env, false)
		} else {
			accErr = errors.New("the password vault is turned off")
		}
		if st.Me.Email != "" {
			st.Me.State = pass.StateNone
			if accErr != nil {
				st.Me.State = "unknown"
			}
			for _, a := range accounts {
				if strings.EqualFold(a.Email, st.Me.Email) {
					st.Me.State = a.State()
				}
			}
		}
	}
	if !isAdmin(r) {
		return st, nil
	}
	root := s.appDataRoot()
	ad := &passAdminSt{Members: []passMember{}, Others: []passAccount{}, Backups: []passBackup{}, DefaultDataDir: passDefaultDir(root),
		HTTPSPort: pass.HTTPSPort, Published: s.passPublished()}
	ad.DockerReady = docker.Available() || s.dockerDormant()
	ad.DockerDormant = s.dockerDormant()
	if !dockerInstalled() {
		ad.DockerProblems = "Docker is not installed"
	}
	if installed {
		ad.DataDir = env.DataDir
		if ad.DataDir == "" {
			ad.DataDir = docker.EnvValue(pass.Stack, "DATA_DIR")
		}
		ad.Image = pass.ComposeImage(passCompose())
		ad.UpdateReady = managed && ad.Image != "" && ad.Image != pass.Image
	}
	ad.Address = s.passAddress(r, env.Domain)
	ad.Stale = managed && ad.Address != env.Domain
	if accErr != nil && managed {
		ad.Error = accErr.Error()
	}
	seen := map[string]bool{}
	for _, u := range users {
		m := passMember{Username: u.Username, FullName: u.FullName, Email: strings.ToLower(u.Email), State: pass.StateNone}
		if accErr != nil {
			m.State = "unknown"
		}
		for _, a := range accounts {
			if m.Email != "" && strings.EqualFold(a.Email, m.Email) {
				m.State, m.ID = a.State(), a.ID
				seen[strings.ToLower(a.Email)] = true
			}
		}
		ad.Members = append(ad.Members, m)
	}
	for _, a := range accounts {
		if !seen[strings.ToLower(a.Email)] {
			ad.Others = append(ad.Others, passAccount{ID: a.ID, Email: a.Email, State: a.State()})
		}
	}
	if ad.DataDir != "" {
		if t, ok := passLastCopy(ad.DataDir); ok {
			ad.LastCopy = &t
		}
		s.store.Read(func(x *store.State) {
			for _, b := range x.Backups {
				pb := passBackup{ID: b.ID, Name: b.Name, Addable: passAddable(b)}
				if b.SourceType == "" {
					for _, src := range b.Sources {
						if pass.Covers(src, ad.DataDir) {
							pb.Covers = true
						}
					}
				}
				if pb.Covers || pb.Addable {
					ad.Backups = append(ad.Backups, pb)
				}
			}
		})
	}
	st.Admin = ad
	return st, nil
}

// passAddable: a backup of folders of this NAS (rsync or restic).
func passAddable(b *store.BackupTask) bool {
	return b.SourceType == "" && (b.Kind == "rsync" || b.Kind == "restic") && b.DestType != "" && b.Datastore == ""
}

// passLastCopy is the time of the newest database copy.
func passLastCopy(dataDir string) (time.Time, bool) {
	entries, err := os.ReadDir(filepath.Join(dataDir, pass.SnapshotDir))
	if err != nil {
		return time.Time{}, false
	}
	var last time.Time
	for _, e := range entries {
		if !pass.SnapshotName(e.Name()) {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last, !last.IsZero()
}

// passFreePort finds a free local port for the container from 8222.
func passFreePort(taken map[int]bool) int {
	for p := pass.DefaultWebPort; p < pass.DefaultWebPort+200; p++ {
		if taken[p] {
			continue
		}
		l, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(p))
		if err != nil {
			continue
		}
		_ = l.Close()
		return p
	}
	return 0
}

// passWaitAlive waits for the vault to answer on its local port.
func passWaitAlive(ctx context.Context, port int, d time.Duration) error {
	c := &http.Client{Timeout: 5 * time.Second}
	deadline := time.Now().Add(d)
	for {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:"+strconv.Itoa(port)+"/alive", nil)
		if resp, err := c.Do(req); err == nil {
			resp.Body.Close()
			if resp.StatusCode == 200 {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("the password vault did not start")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// passWrite writes the stack of the vault (compose with the pinned image, .env).
func passWrite(ctx context.Context, env pass.Env, image string) error {
	envText, err := env.Render()
	if err != nil {
		return err
	}
	return docker.SaveStack(ctx, pass.Stack, pass.Compose(image), envText, pass.Stack)
}

// passKick asks the listener to follow the vault's state now.
func passKick() {
	select {
	case passSyncKick <- struct{}{}:
	default:
	}
}

// passSync updates passPort from the stack: the container's port while
// the vault is managed and its containers run.
func passSync(ctx context.Context) {
	installed, managed, env := passEnv()
	if !installed || !managed || !docker.Available() || !docker.StackRunning(ctx, pass.Stack) {
		passPort.Store(0)
		return
	}
	passPort.Store(int32(env.WebPort))
}

// passLoop serves the vault over HTTPS while it is installed, and makes the
// daily database copy.
func (s *Server) passLoop() {
	var srv *http.Server
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	lastCopy := time.Time{}
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		installed, managed, env := passEnv()
		if installed && managed && !s.dockerDormant() {
			passSync(ctx)
		} else {
			passPort.Store(0)
		}
		cancel()
		switch {
		case installed && managed && srv == nil:
			srv = s.passServe()
		case !(installed && managed) && srv != nil:
			_ = srv.Close()
			srv = nil
		}
		// One database copy a day, at night (or at the first round after
		// a day without one).
		if p := passPort.Load(); p != 0 && time.Since(lastCopy) > 20*time.Hour {
			if h := time.Now().Hour(); h >= 2 && h < 5 || !passCopyRecent(env.DataDir, 26*time.Hour) {
				if err := s.passCopy(context.Background(), env); err != nil {
					slog.Warn("password vault database copy", "err", err)
				}
				lastCopy = time.Now()
			}
		}
		select {
		case <-s.loopStop:
			if srv != nil {
				_ = srv.Close()
			}
			return
		case <-t.C:
		case <-passSyncKick:
		}
	}
}

func passCopyRecent(dataDir string, d time.Duration) bool {
	t, ok := passLastCopy(dataDir)
	return ok && time.Since(t) < d
}

// passServe starts the HTTPS listener of the vault.
func (s *Server) passServe() *http.Server {
	addr := ":" + strconv.Itoa(pass.HTTPSPort)
	if a := os.Getenv("STRATA_PASS_HTTPS"); a != "" {
		addr = a
	}
	off := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, "The password vault of this NAS is turned off.\n")
	})
	inner := pass.Proxy(func() int { return int(passPort.Load()) }, off)
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Address blocking of the NAS applies here too.
		if ap, err := netip.ParseAddrPort(r.RemoteAddr); err == nil && !s.guardAllows(ap.Addr().Unmap()) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		inner.ServeHTTP(w, r)
	})
	var getCert func(*tls.ClientHelloInfo) (*tls.Certificate, error)
	if s.certs != nil {
		getCert = s.certs.GetCertificate
	}
	srv := &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 15 * time.Second, IdleTimeout: 2 * time.Minute,
		TLSConfig: &tls.Config{GetCertificate: getCert, MinVersion: tls.VersionTLS12}}
	if getCert == nil {
		return srv
	}
	go func() {
		if err := srv.ListenAndServeTLS("", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("password vault https", "addr", addr, "err", err)
		}
	}()
	return srv
}

// passCopy writes a consistent copy of the vault database in the data
// folder (Vaultwarden's own `backup` command: SQLite VACUUM INTO), moves it
// to strata-backups/ and keeps the last few.
func (s *Server) passCopy(ctx context.Context, env pass.Env) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	ids, _, err := s.stackContainers(ctx, pass.Stack)
	if err != nil || len(ids) == 0 {
		return errors.New("the password vault is not running")
	}
	out, err := sys.RunCtx(ctx, "docker", "exec", ids[0], "/vaultwarden", "backup")
	if err != nil {
		return fmt.Errorf("database copy failed: %s", strings.TrimSpace(out))
	}
	dir := filepath.Join(env.DataDir, pass.SnapshotDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	entries, _ := os.ReadDir(env.DataDir)
	for _, e := range entries {
		if pass.SnapshotName(e.Name()) {
			if err := os.Rename(filepath.Join(env.DataDir, e.Name()), filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	kept, _ := os.ReadDir(dir)
	var names []string
	for _, e := range kept {
		names = append(names, e.Name())
	}
	for _, n := range pass.Prune(names, pass.KeepSnapshots) {
		_ = os.Remove(filepath.Join(dir, n))
	}
	return nil
}

// passUpdate brings a managed vault to the image this StrataOS pins (the
// App Center update): the compose file gets the new image, the previous
// one comes back when the vault does not start on it.
func (s *Server) passUpdate(ctx context.Context, j *jobs.Job) (handled bool, err error) {
	installed, managed, env := passEnv()
	if !installed || !managed {
		return false, nil
	}
	prev := passCompose()
	if pass.ComposeImage(prev) == pass.Image {
		return false, nil
	}
	next, _ := pass.WithImage(prev, pass.Image)
	j.Logf(">> Password vault: new version %s", pass.Tag)
	if err := os.WriteFile(filepath.Join(docker.StacksDir, pass.Stack, "compose.yaml"), []byte(next), 0o640); err != nil {
		return true, err
	}
	if err := s.passCopy(ctx, env); err != nil {
		j.Logf("warning: %v", err)
	}
	err = docker.StackAction(ctx, pass.Stack, "up", j)
	if err == nil {
		err = passWaitAlive(ctx, env.WebPort, 3*time.Minute)
	}
	if err != nil {
		j.Logf(">> %v: rolling back to the previous images", err)
		_ = os.WriteFile(filepath.Join(docker.StacksDir, pass.Stack, "compose.yaml"), []byte(prev), 0o640)
		if e := docker.StackAction(context.Background(), pass.Stack, "up", j); e != nil {
			j.Logf("warning: %v", e)
		}
		s.store.Log("error", "docker", j.User, fmt.Sprintf("Update of stack %s failed, previous images restored: %v", pass.Stack, err))
		return true, fmt.Errorf("update failed, previous images restored: %w", err)
	}
	docker.PruneDanglingImages(ctx)
	s.setDockerUpdates(func(st *dockerUpdateState) {
		st.Containers = slices.DeleteFunc(st.Containers, func(c containerUpdate) bool { return c.Stack == pass.Stack })
	})
	s.store.Log("info", "docker", j.User, fmt.Sprintf("Stack %s updated", pass.Stack))
	passKick()
	return true, nil
}

// passPinned is the update state of a vault container whose image is
// pinned by digest: an update when StrataOS pins another one.
func passPinned(stack, image string) (string, string, bool) {
	if stack != pass.Stack {
		return "", "", false
	}
	if _, managed, _ := passEnv(); !managed {
		return "", "", false
	}
	if image == pass.Image {
		return updCurrent, "", true
	}
	ref, _ := docker.ParseRef(pass.Image)
	return updAvailable, ref.Digest, true
}

// passRestoreCheck: when a backup holds the vault folder, its newest
// database copy is read back from the latest version and must be a SQLite
// database (part of the monthly restore test).
func (s *Server) passRestoreCheck(ctx context.Context, src restore.Source, sources []string, logf func(string, ...any)) error {
	_, managed, env := passEnv()
	if !managed || env.DataDir == "" {
		return nil
	}
	covered := false
	for _, x := range sources {
		if pass.Covers(x, env.DataDir) {
			covered = true
		}
	}
	if !covered {
		return nil
	}
	points, err := src.Points(ctx)
	if err != nil || len(points) == 0 {
		return nil // already reported by the restore test itself
	}
	pt := points[0]
	for _, x := range points {
		if x.Time.After(pt.Time) {
			pt = x
		}
	}
	dir := filepath.Join(env.DataDir, pass.SnapshotDir)
	list, _, err := src.List(ctx, pt.ID, dir, false)
	if err != nil {
		return fmt.Errorf("password vault: the database copies are not in the backup: %v", err)
	}
	newest := ""
	for _, e := range list {
		if n := filepath.Base(e.Path); !e.Dir && pass.SnapshotName(n) && n > filepath.Base(newest) {
			newest = e.Path
		}
	}
	if newest == "" {
		return errors.New("password vault: no database copy in the backup yet")
	}
	hw := &headWriter{}
	if err := src.Dump(ctx, pt.ID, newest, hw); err != nil {
		return fmt.Errorf("password vault: the database copy cannot be restored: %v", err)
	}
	if !strings.HasPrefix(string(hw.head), pass.SQLiteHeader) || hw.n < 4096 {
		return errors.New("password vault: the restored database copy is damaged")
	}
	logf("Password vault: database copy %s restored and readable", filepath.Base(newest))
	return nil
}

// headWriter keeps the first bytes written and counts the rest.
type headWriter struct {
	head []byte
	n    int64
}

func (h *headWriter) Write(p []byte) (int, error) {
	if len(h.head) < 64 {
		h.head = append(h.head, p[:min(len(p), 64-len(h.head))]...)
	}
	h.n += int64(len(p))
	return len(p), nil
}

func (s *Server) passRoutes() {
	s.user("GET /api/pass", func(r *http.Request) (any, error) {
		return s.passStatusOf(r)
	})
	// The NAS certificate, to install on a phone when it is self-signed.
	s.userRaw("GET /api/pass/certificate", func(w http.ResponseWriter, r *http.Request) {
		_, managed, env := passEnv()
		if !managed || s.certs == nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		host := strings.TrimPrefix(env.Domain, "https://")
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		c, err := s.certs.GetCertificate(&tls.ClientHelloInfo{ServerName: host})
		if err != nil || c == nil || len(c.Certificate) == 0 {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="strataos-nas.crt"`)
		_ = pem.Encode(w, &pem.Block{Type: "CERTIFICATE", Bytes: c.Certificate[0]})
	})
	s.admin("POST /api/pass/install", func(r *http.Request) (any, error) {
		var req struct {
			DataDir string `json:"dataDir"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		installed, managed, old := passEnv()
		if managed {
			return nil, badRequest("the password vault is already installed")
		}
		dir := req.DataDir
		if installed {
			// An older Vaultwarden from the plain catalog: taken over with
			// its data (its accounts and passwords are kept).
			dir = old.DataDir
			if dir == "" {
				dir = docker.EnvValue(pass.Stack, "DATA_DIR")
			}
		}
		if dir == "" {
			dir = passDefaultDir(s.appDataRoot())
		}
		if _, err := cleanAbs(dir); err != nil || !strings.HasPrefix(dir, "/srv/strata/") {
			return nil, badRequest("the data folder must be a folder under /srv/strata")
		}
		if fi, err := os.Lstat(dir); err == nil && !fi.IsDir() {
			return nil, badRequest("the data folder must be a folder under /srv/strata")
		}
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		taken := map[int]bool{}
		for _, st := range docker.StackNames() {
			if st == pass.Stack {
				continue
			}
			if p, err := strconv.Atoi(docker.AppWebPort(st)); err == nil {
				taken[p] = true
			}
		}
		port := passFreePort(taken)
		if installed && old.WebPort > 0 {
			port = old.WebPort
		}
		if port == 0 {
			return nil, badRequest("no free port for the password vault")
		}
		tok := pass.NewToken()
		env := pass.Env{WebPort: port, DataDir: dir, Domain: s.passAddress(r, ""), Token: tok, TokenHash: pass.HashToken(tok)}
		if _, err := env.Render(); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "apps", "Installing the password vault")
		return s.jobs.Start("app", "Install the password vault", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if installed {
				j.Logf("Stopping the previous Vaultwarden (its data is kept)")
				_ = docker.StackAction(ctx, pass.Stack, "down", j)
			}
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			_ = os.Chmod(dir, 0o700)
			if err := passWrite(ctx, env, pass.Image); err != nil {
				return err
			}
			j.Logf("Deploying %s...", "Vaultwarden")
			if err := docker.StackAction(ctx, pass.Stack, "up", j); err != nil {
				return err
			}
			if err := passWaitAlive(ctx, port, 3*time.Minute); err != nil {
				return err
			}
			passKick()
			s.store.Log("info", "apps", j.User, "Password vault installed")
			return nil
		}), nil
	})
	s.admin("POST /api/pass/power", func(r *http.Request) (any, error) {
		var req struct {
			On bool `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		title, msg := "Turn off the password vault", "Password vault turned off"
		if req.On {
			title, msg = "Turn on the password vault", "Password vault turned on"
		}
		s.audit(r, "apps", msg)
		return s.jobs.Start("app", title, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			defer passKick()
			defer passForget()
			if !req.On {
				passPort.Store(0)
				return docker.StackAction(ctx, pass.Stack, "stop", j)
			}
			if err := docker.StackAction(ctx, pass.Stack, "up", j); err != nil {
				return err
			}
			return passWaitAlive(ctx, env.WebPort, 2*time.Minute)
		}), nil
	})
	s.admin("POST /api/pass/address", func(r *http.Request) (any, error) {
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		// A fresh choice from the host the administrator uses now.
		env.Domain = s.passAddress(r, "")
		if _, err := env.Render(); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "apps", "Password vault address: "+env.Domain)
		return s.jobs.Start("app", "Update the password vault address", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if err := passWrite(ctx, env, pass.ComposeImage(passCompose())); err != nil {
				return err
			}
			if err := docker.StackAction(ctx, pass.Stack, "up", j); err != nil {
				return err
			}
			passKick()
			return passWaitAlive(ctx, env.WebPort, 2*time.Minute)
		}), nil
	})
	s.admin("POST /api/pass/invite", func(r *http.Request) (any, error) {
		var req struct {
			Username string `json:"username"`
			Email    string `json:"email"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		var userEmail string
		found := false
		s.store.Read(func(st *store.State) {
			if u := st.User(req.Username); u != nil {
				found, userEmail = true, u.Email
			}
		})
		if !found {
			return nil, notFound("user not found")
		}
		email := req.Email
		if email == "" {
			email = userEmail
		}
		email, err := pass.CheckEmail(email)
		if err != nil {
			return nil, badErr(err)
		}
		if userEmail != "" && !strings.EqualFold(userEmail, email) {
			return nil, badRequest("this account already has another e-mail address: change it on the Users page")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		if _, err := passAdmin(env).Invite(ctx, email); err != nil {
			if errors.Is(err, pass.ErrExists) {
				return nil, &Error{Status: http.StatusConflict, Msg: err.Error(), Err: err}
			}
			return nil, err
		}
		passForget()
		if userEmail == "" {
			// The address typed for the invitation becomes the account's.
			_ = s.store.Update(func(st *store.State) error {
				if u := st.User(req.Username); u != nil && u.Email == "" {
					u.Email = email
				}
				return nil
			})
		}
		s.audit(r, "apps", "Password vault: invited "+req.Username)
		return map[string]string{"email": email}, nil
	})
	s.admin("POST /api/pass/cancel", func(r *http.Request) (any, error) {
		var req struct {
			ID string `json:"id"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		list, err := passAccountsCached(ctx, env, true)
		if err != nil {
			return nil, err
		}
		var acc *pass.Account
		for i := range list {
			if list[i].ID == req.ID {
				acc = &list[i]
			}
		}
		if acc == nil {
			return nil, notFound("invitation not found")
		}
		// Only an unused invitation: an account in use holds passwords
		// only its owner can read; deleting it is done in the vault's own
		// admin page, on purpose.
		if acc.State() != pass.StateInvited {
			return nil, badRequest("only an invitation not used yet can be cancelled here")
		}
		if err := passAdmin(env).Cancel(ctx, acc.ID); err != nil {
			return nil, err
		}
		passForget()
		s.audit(r, "apps", "Password vault: invitation cancelled")
		return nil, nil
	})
	s.admin("POST /api/pass/backup", func(r *http.Request) (any, error) {
		var req struct {
			Task string `json:"task"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		_, managed, env := passEnv()
		if !managed || env.DataDir == "" {
			return nil, notFound("the password vault is not installed")
		}
		name := ""
		err := s.store.Update(func(st *store.State) error {
			b := st.Backup(req.Task)
			if b == nil {
				return notFound("backup task not found")
			}
			if !passAddable(b) {
				return badRequest("this backup cannot hold the password vault (it must back up folders of this NAS)")
			}
			for _, src := range b.Sources {
				if pass.Covers(src, env.DataDir) {
					name = b.Name
					return nil
				}
			}
			b.Sources = append(b.Sources, env.DataDir)
			name = b.Name
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", "Password vault added to the backup "+name)
		return nil, nil
	})
	s.admin("POST /api/pass/copy", func(r *http.Request) (any, error) {
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		if err := s.passCopy(ctx, env); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Password vault: database copy made")
		return nil, nil
	})
	// The admin token, to open Vaultwarden's own admin page (advanced).
	s.admin("GET /api/pass/admin-token", func(r *http.Request) (any, error) {
		_, managed, env := passEnv()
		if !managed {
			return nil, notFound("the password vault is not installed")
		}
		s.audit(r, "apps", "Password vault: admin token shown")
		return map[string]string{"token": env.Token, "url": env.Domain + "/admin"}, nil
	})
}
