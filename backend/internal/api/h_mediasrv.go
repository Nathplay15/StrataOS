package api

// Media servers integrated with the NAS (Jellyfin, Plex; internal/mediasrv),
// installed from their makers' signed APT repositories (the "jellyfin" and
// "plex" components) or as App Center containers: the shares they see,
// their libraries, hardware transcoding, the first-run wizard and accounts
// (Jellyfin), the claim (Plex), the move from the container to the
// package, and updates. Everything that changes the system runs as a job.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"strataos/internal/docker"
	"strataos/internal/events"
	"strataos/internal/gpu"
	"strataos/internal/jobs"
	"strataos/internal/mediasrv"
	"strataos/internal/sso"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// mediaNativeInstalled: the server's package is installed (dpkg's file
// list, cheap enough for the TV and the App Center).
var mediaNativeInstalled = func(d *mediasrv.Def) bool {
	m, _ := filepath.Glob("/var/lib/dpkg/info/" + d.Package + "*.list")
	for _, p := range m {
		base := strings.TrimSuffix(filepath.Base(p), ".list")
		if base == d.Package || strings.HasPrefix(base, d.Package+":") {
			return true
		}
	}
	return false
}

// mediaNativePort is the port of a media server installed as a package (0
// when it is not): the TV opens it like the container's.
func mediaNativePort(id string) int {
	if d := mediasrv.Find(id); d != nil && mediaNativeInstalled(d) {
		return d.Port
	}
	return 0
}

// mediaServiceActive tells whether the package's service runs.
var mediaServiceActive = func(d *mediasrv.Def) bool {
	out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{-2}}, "systemctl", "is-active", d.Service)
	return strings.TrimSpace(out) == "active"
}

func dpkgArch() string {
	if out, err := sys.Run("dpkg", "--print-architecture"); err == nil {
		return strings.TrimSpace(out)
	}
	return runtime.GOARCH
}

// mediaPlace is where a media server runs now.
type mediaPlace struct {
	Mode  string // native | container | ""
	Stack string
	Port  int
}

func (s *Server) mediaPlaceOf(d *mediasrv.Def) mediaPlace {
	if mediaNativeInstalled(d) {
		return mediaPlace{mediasrv.ModeNative, "", d.Port}
	}
	if stack := storeApps()[d.ID]; stack != "" {
		p := 0
		fmt.Sscan(docker.AppWebPort(stack), &p)
		if p == 0 {
			p = d.Port
		}
		return mediaPlace{mediasrv.ModeContainer, stack, p}
	}
	return mediaPlace{}
}

// mediaShareList is every shared folder a media server may be given.
func (s *Server) mediaShareList() []mediasrv.Share {
	var out []mediasrv.Share
	for _, m := range s.mediaShares() {
		if mediasrv.ValidPath(m.Path) == nil {
			out = append(out, mediasrv.Share{Name: m.Name, Path: m.Path})
		}
	}
	return out
}

func toBinds(in []store.MediaBind) []mediasrv.Bind {
	out := make([]mediasrv.Bind, 0, len(in))
	for _, b := range in {
		out = append(out, mediasrv.Bind{Share: b.Share, Src: b.Src, Dst: b.Dst, RW: b.RW})
	}
	return out
}

func fromBinds(in []mediasrv.Bind) []store.MediaBind {
	out := make([]store.MediaBind, 0, len(in))
	for _, b := range in {
		out = append(out, store.MediaBind{Share: b.Share, Src: b.Src, Dst: b.Dst, RW: b.RW})
	}
	return out
}

// mediaState returns a copy of the integration state of a server.
func (s *Server) mediaState(id string) store.MediaServer {
	var m store.MediaServer
	s.store.Read(func(st *store.State) {
		if x := st.MediaServers[id]; x != nil {
			m = *x
			m.Binds = slices.Clone(x.Binds)
		}
	})
	return m
}

func (s *Server) mediaUpdate(id string, fn func(m *store.MediaServer)) error {
	return s.store.Update(func(st *store.State) error {
		if st.MediaServers == nil {
			st.MediaServers = map[string]*store.MediaServer{}
		}
		m := st.MediaServers[id]
		if m == nil {
			m = &store.MediaServer{}
			st.MediaServers[id] = m
		}
		fn(m)
		return nil
	})
}

// mediaView is a media server on its page.
type mediaView struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	License   string             `json:"license"`
	Mode      string             `json:"mode"` // in use: native | container | ""
	Stack     string             `json:"stack,omitempty"`
	Port      int                `json:"port"`
	Running   bool               `json:"running"`
	Advice    mediasrv.Advice    `json:"advice"`
	Native    bool               `json:"nativeSupported"` // upstream has packages for this NAS
	Binds     []store.MediaBind  `json:"binds"`
	Shares    []mediasrv.Share   `json:"shares"`
	Plan      []mediasrv.Library `json:"plan"`
	Libraries []string           `json:"libraries"`
	HW        string             `json:"hw"`
	GPU       bool               `json:"gpu"`
	SetupAt   time.Time          `json:"setupAt,omitzero"`
	Problem   string             `json:"problem,omitempty"`
	Migrated  string             `json:"migratedFrom,omitempty"`
	// CanMigrate: in a container, and the package is available here.
	CanMigrate bool `json:"canMigrate"`
	// Jellyfin: its administrator account made by StrataOS, signed in
	// (API key), directory sign-in available / on, accounts made.
	Admin     string   `json:"admin,omitempty"`
	Connected bool     `json:"connected"`
	Directory bool     `json:"directory"`
	LDAP      bool     `json:"ldap"`
	Accounts  []string `json:"accounts"`
	// Plex: linked to a Plex account.
	Claimed bool `json:"claimed"`
}

func subdirs(p string) []string {
	ents, err := os.ReadDir(p)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") && !strings.HasPrefix(e.Name(), "@") {
			out = append(out, e.Name())
		}
	}
	return out
}

// mediaBindsOrDefault: the folders chosen, or the media shares.
func (s *Server) mediaBindsOrDefault(id string) []mediasrv.Bind {
	if m := s.mediaState(id); m.Binds != nil {
		return toBinds(m.Binds)
	}
	return mediasrv.DefaultBinds(s.mediaShareList())
}

// mediaPlan is the libraries of the shares a server sees.
func (s *Server) mediaPlan(binds []mediasrv.Bind) []mediasrv.Library {
	var given []mediasrv.Share
	for _, sh := range s.mediaShareList() {
		if mediasrv.LibraryPath(binds, sh.Path) != "" {
			given = append(given, sh)
		}
	}
	return mediasrv.PlanLibraries(given, subdirs)
}

func (s *Server) mediaViewOf(d *mediasrv.Def) mediaView {
	pl := s.mediaPlaceOf(d)
	m := s.mediaState(d.ID)
	arch, suite := dpkgArch(), mediasrv.Suite()
	v := mediaView{ID: d.ID, Name: d.Name, License: d.License, Mode: pl.Mode, Stack: pl.Stack, Port: pl.Port,
		Native: d.Supported(arch, suite), Shares: s.mediaShareList(), Libraries: m.Libraries, HW: m.HW, GPU: len(gpu.Scan()) > 0,
		SetupAt: m.SetupAt, Problem: m.Problem, Migrated: m.MigratedFrom, Admin: m.Admin, Connected: m.APIKey != "", LDAP: m.LDAP, Accounts: m.Accounts}
	if v.Libraries == nil {
		v.Libraries = []string{}
	}
	if v.Accounts == nil {
		v.Accounts = []string{}
	}
	if v.Port == 0 {
		v.Port = d.Port
	}
	v.Advice = mediasrv.Advise(d, mediasrv.Facts{Arch: arch, Suite: suite, Native: pl.Mode == mediasrv.ModeNative, Container: pl.Mode == mediasrv.ModeContainer, Docker: true})
	binds := s.mediaBindsOrDefault(d.ID)
	v.Binds = fromBinds(binds)
	v.Plan = s.mediaPlan(binds)
	if v.Plan == nil {
		v.Plan = []mediasrv.Library{}
	}
	if v.Shares == nil {
		v.Shares = []mediasrv.Share{}
	}
	switch pl.Mode {
	case mediasrv.ModeNative:
		v.Running = mediaServiceActive(d)
	case mediasrv.ModeContainer:
		v.Running = true // the App Center shows the stack's own state
		v.CanMigrate = v.Native
	}
	s.store.Read(func(st *store.State) { v.Directory = st.Directory.Type == "ldap" && st.Directory.URI != "" })
	if d.ID == "plex" && pl.Mode != "" {
		if p, err := s.plexPrefs(pl); err == nil {
			v.Claimed = p.Claimed()
		}
	}
	return v
}

// plexDataDir is the Plex data folder of a place (package or container).
func plexDataDir(pl mediaPlace) string {
	if pl.Mode == mediasrv.ModeContainer {
		return docker.EnvValue(pl.Stack, "CONFIG_DIR")
	}
	return "/var/lib/plexmediaserver"
}

func (s *Server) plexPrefs(pl mediaPlace) (mediasrv.Prefs, error) {
	dir := plexDataDir(pl)
	if dir == "" {
		return nil, errors.New("Plex's data folder is unknown")
	}
	b, err := os.ReadFile(mediasrv.PlexPrefsPath(dir))
	if err != nil {
		return nil, err
	}
	return mediasrv.ParsePrefs(b)
}

// writeKeepOwner writes a file keeping its owner and mode.
func writeKeepOwner(path string, data []byte) error {
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	tmp := path + ".strataos"
	if err := os.WriteFile(tmp, data, fi.Mode().Perm()); err != nil {
		return err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		_ = os.Chown(tmp, int(st.Uid), int(st.Gid))
	}
	return os.Rename(tmp, path)
}

// mediaReadyWait is how long a media server is given to answer after a
// start: the first start of Jellyfin (database, migrations of a moved
// install) took more than 5 minutes on a small or busy machine.
const mediaReadyWait = 10 * time.Minute

// mediaStop and mediaStart stop or start the server where it runs.
func mediaStop(ctx context.Context, d *mediasrv.Def, pl mediaPlace, j *jobs.Job) error {
	if pl.Mode == mediasrv.ModeContainer {
		return docker.StackAction(ctx, pl.Stack, "stop", j)
	}
	_, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "stop", d.Service)
	return err
}

func mediaStart(ctx context.Context, d *mediasrv.Def, pl mediaPlace, j *jobs.Job) error {
	if pl.Mode == mediasrv.ModeContainer {
		return docker.StackAction(ctx, pl.Stack, "up", j)
	}
	// A service that failed to start repeatedly (the package's own start
	// while the container still held the port) is refused by systemd
	// ("start of the service was attempted too often") until reset.
	_, _ = sys.RunOpts(ctx, sys.Opts{AllowCodes: []int{1, 5}}, "systemctl", "reset-failed", d.Service)
	_, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "restart", d.Service)
	return err
}

// mediaApplyBinds writes the folders (and the graphics card) of a server:
// the sandbox of the package, or the overrides of the container; the
// server is restarted.
func (s *Server) mediaApplyBinds(ctx context.Context, j *jobs.Job, d *mediasrv.Def, pl mediaPlace, binds []mediasrv.Bind) error {
	hasGPU := len(gpu.Scan()) > 0
	switch pl.Mode {
	case mediasrv.ModeNative:
		content, err := mediasrv.SandboxDropIn(d, binds, hasGPU)
		if err != nil {
			return err
		}
		for _, b := range binds {
			// A path the container used (/media): its mount point.
			if !strings.HasPrefix(b.Dst, "/srv/strata/") {
				_ = os.MkdirAll(b.Dst, 0o755)
			}
		}
		if err := os.MkdirAll(filepath.Dir(d.DropIn()), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(d.DropIn(), []byte(content), 0o644); err != nil {
			return err
		}
		j.Logf("Sandbox of %s written (%d shared folders)", d.Name, len(binds))
		if _, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "daemon-reload"); err != nil {
			return err
		}
		return mediaStart(ctx, d, pl, j)
	case mediasrv.ModeContainer:
		content, err := mediasrv.ContainerOverride(d, binds)
		if err != nil {
			return err
		}
		if err := docker.WriteMediaOverride(pl.Stack, content); err != nil {
			return err
		}
		if hasGPU {
			gov, err := gpuOverride(d.ContainerService, renderGIDs())
			if err != nil {
				return err
			}
			if err := docker.WriteGPUOverride(pl.Stack, gov); err != nil {
				return err
			}
			_ = s.store.Update(func(st *store.State) error {
				if !slices.Contains(st.Transcoding.Apps, pl.Stack) {
					st.Transcoding.Apps = append(st.Transcoding.Apps, pl.Stack)
				}
				return nil
			})
			j.Logf("Graphics card given to %s", d.Name)
		}
		return docker.StackAction(ctx, pl.Stack, "up", j)
	}
	return errors.New("this media server is not installed")
}

// mediaHW is the hardware transcoding the graphics card allows.
func mediaHW() mediasrv.HW {
	gpus, _, _ := gpuDetect(false)
	a := appSettingsFor(gpus)
	return mediasrv.HW{Method: a.Method, Device: a.Device, Decode: a.Decode, HEVC: a.HEVC, LowPower: a.LowPower}
}

// mediaSetup applies the integration: folders, libraries, hardware
// transcoding and, for Jellyfin, the first-run wizard. Only the folders
// must succeed; what else fails is logged and kept as the problem shown.
func (s *Server) mediaSetup(ctx context.Context, j *jobs.Job, d *mediasrv.Def, admin string) error {
	pl := s.mediaPlaceOf(d)
	if pl.Mode == "" {
		return errors.New("this media server is not installed")
	}
	binds := s.mediaBindsOrDefault(d.ID)
	if err := s.mediaUpdate(d.ID, func(m *store.MediaServer) {
		m.Mode, m.Stack, m.Binds = pl.Mode, pl.Stack, fromBinds(binds)
	}); err != nil {
		return err
	}
	if err := s.mediaApplyBinds(ctx, j, d, pl, binds); err != nil {
		return err
	}
	base := fmt.Sprintf("http://127.0.0.1:%d", pl.Port)
	var problem error
	switch d.ID {
	case "jellyfin":
		problem = s.jellyfinSetup(ctx, j, d, base, binds, admin)
	case "plex":
		problem = s.plexSetup(ctx, j, pl, base, binds)
	}
	msg := ""
	if problem != nil {
		msg = problem.Error()
		j.Logf("Not done: %s", msg)
	}
	_ = s.mediaUpdate(d.ID, func(m *store.MediaServer) { m.SetupAt, m.Problem = time.Now(), msg })
	events.Publish(events.Components, d.ID)
	return nil
}

func (s *Server) mediaLang() (string, string) {
	var lang string
	s.store.Read(func(st *store.State) { lang = st.MessageLang() })
	return mediasrv.Culture(lang)
}

func (s *Server) jellyfinSetup(ctx context.Context, j *jobs.Job, d *mediasrv.Def, base string, binds []mediasrv.Bind, admin string) error {
	c := &mediasrv.Jellyfin{Base: base}
	j.Logf("Waiting for Jellyfin to start...")
	info, err := c.WaitReady(ctx, mediaReadyWait)
	if err != nil {
		return err
	}
	m := s.mediaState(d.ID)
	if !info.StartupWizardCompleted {
		if admin == "" {
			admin = "admin"
		}
		pw := sso.Random(12)
		culture, country := s.mediaLang()
		j.Logf("First-run wizard: language %s, administrator account %s", culture, admin)
		if err := c.CompleteStartup(ctx, mediasrv.Startup{Culture: culture, Country: country, Admin: admin, Password: pw}); err != nil {
			return err
		}
		if err := s.mediaUpdate(d.ID, func(x *store.MediaServer) { x.Admin, x.AdminPassword, x.APIKey = admin, pw, "" }); err != nil {
			return err
		}
		m.Admin, m.AdminPassword, m.APIKey = admin, pw, ""
	}
	if m.APIKey == "" {
		if m.Admin == "" || m.AdminPassword == "" {
			return errors.New("Jellyfin was set up by hand: give StrataOS an API key (Jellyfin → Dashboard → API keys) on its page")
		}
		tok, err := c.Login(ctx, m.Admin, m.AdminPassword)
		if err != nil {
			return fmt.Errorf("sign-in to Jellyfin: %w", err)
		}
		c.Token = tok
		key, err := c.EnsureAPIKey(ctx)
		if err != nil {
			return err
		}
		if err := s.mediaUpdate(d.ID, func(x *store.MediaServer) { x.APIKey = key }); err != nil {
			return err
		}
		m.APIKey = key
	}
	c.Token = m.APIKey
	var problems []string
	have, err := c.Libraries(ctx)
	if err != nil {
		return fmt.Errorf("libraries: %w", err)
	}
	made := slices.Clone(m.Libraries)
	for _, l := range mediasrv.MissingLibraries(have, s.mediaPlan(binds), func(p string) string { return mediasrv.LibraryPath(binds, p) }) {
		var paths []string
		for _, p := range l.Paths {
			paths = append(paths, mediasrv.LibraryPath(binds, p))
		}
		j.Logf("Library %s (%s): %s", l.Name, l.Kind, strings.Join(paths, ", "))
		if err := c.AddLibrary(ctx, l.Name, l.Kind, paths); err != nil {
			problems = append(problems, fmt.Sprintf("library %s: %v", l.Name, err))
			continue
		}
		made = append(made, l.Name)
	}
	hw := mediaHW()
	if err := c.SetHW(ctx, hw); err != nil {
		problems = append(problems, fmt.Sprintf("hardware transcoding: %v", err))
	} else if hw.Method != "" {
		j.Logf("Hardware transcoding: %s on %s", hw.Method, hw.Device)
	}
	_ = s.mediaUpdate(d.ID, func(x *store.MediaServer) { x.Libraries, x.HW = made, hw.Method })
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

func (s *Server) plexSetup(ctx context.Context, j *jobs.Job, pl mediaPlace, base string, binds []mediasrv.Bind) error {
	c := &mediasrv.Plex{Base: base}
	j.Logf("Waiting for Plex to start...")
	if err := c.WaitReady(ctx, mediaReadyWait); err != nil {
		return err
	}
	prefs, err := s.plexPrefs(pl)
	if err != nil {
		return err
	}
	if !prefs.Claimed() {
		j.Logf("Plex is ready: link it to your Plex account on its page (claim code)")
		return nil
	}
	c.Token = prefs.Get("PlexOnlineToken")
	have, err := c.Sections(ctx)
	if err != nil {
		return fmt.Errorf("libraries: %w", err)
	}
	m := s.mediaState("plex")
	made := slices.Clone(m.Libraries)
	culture, _ := s.mediaLang()
	var problems []string
	for _, l := range mediasrv.MissingSections(have, s.mediaPlan(binds), func(p string) string { return mediasrv.LibraryPath(binds, p) }) {
		var paths []string
		for _, p := range l.Paths {
			paths = append(paths, mediasrv.LibraryPath(binds, p))
		}
		j.Logf("Library %s (%s): %s", l.Name, l.Kind, strings.Join(paths, ", "))
		if err := c.AddSection(ctx, l.Name, l.Kind, culture, paths); err != nil {
			problems = append(problems, fmt.Sprintf("library %s: %v", l.Name, err))
			continue
		}
		made = append(made, l.Name)
	}
	hw := mediaHW()
	if err := c.SetHW(ctx, hw.Method != ""); err != nil {
		problems = append(problems, fmt.Sprintf("hardware transcoding: %v", err))
	}
	_ = s.mediaUpdate("plex", func(x *store.MediaServer) { x.Libraries, x.HW = made, hw.Method })
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// plexClaim links Plex to the account of a claim code: the token is asked
// from plex.tv, then written into Preferences.xml while Plex is stopped.
func (s *Server) plexClaim(ctx context.Context, j *jobs.Job, claim string) error {
	d := mediasrv.Find("plex")
	pl := s.mediaPlaceOf(d)
	prefs, err := s.plexPrefs(pl)
	if err != nil {
		return err
	}
	tok, err := mediasrv.ExchangeClaim(ctx, nil, prefs, claim)
	if err != nil {
		return err
	}
	j.Logf("Plex account linked: restarting Plex")
	if err := mediaStop(ctx, d, pl, j); err != nil {
		return err
	}
	path := mediasrv.PlexPrefsPath(plexDataDir(pl))
	b, err := os.ReadFile(path)
	if err == nil {
		if prefs, err = mediasrv.ParsePrefs(b); err == nil {
			err = writeKeepOwner(path, prefs.Set("PlexOnlineToken", tok).Bytes())
		}
	}
	if err != nil {
		_ = mediaStart(ctx, d, pl, j)
		return err
	}
	if err := mediaStart(ctx, d, pl, j); err != nil {
		return err
	}
	return s.mediaSetup(ctx, j, d, "")
}

// mediaContainerMounts reads the mounts of the server's container.
func (s *Server) mediaContainerMounts(ctx context.Context, d *mediasrv.Def, stack string) ([]mediasrv.Mount, error) {
	var list []struct {
		Mounts []struct {
			Type        string `json:"Type"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
			RW          bool   `json:"RW"`
		} `json:"Mounts"`
	}
	filters := fmt.Sprintf(`{"label":["com.docker.compose.project=%s","com.docker.compose.service=%s"]}`, stack, d.ContainerService)
	if err := s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}, "filters": {filters}}, nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("the container of " + d.Name + " was not found")
	}
	var out []mediasrv.Mount
	for _, m := range list[0].Mounts {
		if m.Type == "bind" {
			out = append(out, mediasrv.Mount{Source: m.Source, Destination: m.Destination, RW: m.RW})
		}
	}
	return out, nil
}

// mediaMigrate moves a container install to the package keeping its data:
// the package is installed, both are stopped, the data is copied (what
// the fresh package made is kept aside), the shares are given at the paths
// the container used, then the package starts. The container stays
// stopped, with its data, until it is uninstalled from the App Center.
func (s *Server) mediaMigrate(ctx context.Context, j *jobs.Job, d *mediasrv.Def) error {
	pl := s.mediaPlaceOf(d)
	stack := storeApps()[d.ID]
	if stack == "" {
		return errors.New(d.Name + " is not installed as an app")
	}
	mounts, err := s.mediaContainerMounts(ctx, d, stack)
	if err != nil {
		return err
	}
	mig, ok := mediasrv.PlanMigration(d, mounts, func(p string) bool { _, err := os.Stat(p); return err == nil })
	if !ok {
		return errors.New("the settings of " + d.Name + " are not in a folder of the NAS: they cannot be moved")
	}
	// The container is stopped first: the package starts its service as it
	// installs, and with the container holding the port that service fails
	// again and again until systemd refuses to start it at all.
	j.Logf("Stopping the container...")
	if err := docker.StackAction(ctx, stack, "stop", j); err != nil {
		return err
	}
	if pl.Mode != mediasrv.ModeNative {
		j.Logf("Installing %s from its official repository...", d.Name)
		componentMu.Lock()
		_, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: aptEnv}, "/bin/bash", scriptsDir+"/"+d.Script)
		componentMu.Unlock()
		if err != nil {
			j.Logf("The package could not be installed: starting the container again")
			if uerr := docker.StackAction(context.WithoutCancel(ctx), stack, "up", j); uerr != nil {
				j.Logf("The container did not start again: %v", uerr)
			}
			return err
		}
	}
	native := mediaPlace{mediasrv.ModeNative, "", d.Port}
	j.Logf("Stopping the package before its data is replaced...")
	if err := mediaStop(ctx, d, native, j); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	for _, c := range mig.Copies {
		if _, err := os.Stat(c.From); err != nil {
			continue
		}
		if _, err := os.Stat(c.To); err == nil {
			aside := c.To + ".strataos-" + stamp
			j.Logf("Keeping the package's fresh %s as %s", c.To, aside)
			if err := os.Rename(c.To, aside); err != nil {
				return err
			}
		}
		if err := os.MkdirAll(filepath.Dir(c.To), 0o755); err != nil {
			return err
		}
		j.Logf("Copying %s to %s...", c.From, c.To)
		if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: 6 * time.Hour}, "cp", "-a", "--reflink=auto", c.From, c.To); err != nil {
			return err
		}
		if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour}, "chown", "-R", d.User+":"+d.User, c.To); err != nil {
			return err
		}
	}
	if d.ID == "plex" {
		path := mediasrv.PlexPrefsPath("/var/lib/plexmediaserver")
		if b, err := os.ReadFile(path); err == nil {
			if p, err := mediasrv.ParsePrefs(b); err == nil {
				_ = writeKeepOwner(path, p.FixContainerPaths().Bytes())
			}
		}
	}
	// The shares at the container's paths, plus the media shares not given yet.
	binds := mig.Binds
	for _, b := range s.mediaBindsOrDefault(d.ID) {
		if mediasrv.LibraryPath(binds, b.Src) == "" && !slices.ContainsFunc(binds, func(x mediasrv.Bind) bool { return x.Dst == b.Dst }) {
			binds = append(binds, b)
		}
	}
	for i := range binds {
		for _, sh := range s.mediaShareList() {
			if sh.Path == binds[i].Src {
				binds[i].Share = sh.Name
			}
		}
	}
	if err := s.mediaUpdate(d.ID, func(m *store.MediaServer) {
		m.Mode, m.Stack, m.Binds, m.MigratedFrom = mediasrv.ModeNative, "", fromBinds(binds), stack
	}); err != nil {
		return err
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Transcoding.Apps = slices.DeleteFunc(st.Transcoding.Apps, func(x string) bool { return x == stack })
		return nil
	})
	j.Logf("%s now runs from its package; the container %s stays stopped with its data", d.Name, stack)
	return s.mediaSetup(ctx, j, d, "")
}

// mediaAfterComponentInstall sets a media server up once its package is
// installed (the generic component install).
func (s *Server) mediaAfterComponentInstall(ctx context.Context, j *jobs.Job, name, user string) error {
	d := mediasrv.Find(name)
	if d == nil {
		return nil
	}
	return s.mediaSetup(ctx, j, d, s.mediaAdminName(user))
}

// mediaAfterAppInstall sets a media server up once its catalog container
// runs; a failure is logged only (the app is installed).
func (s *Server) mediaAfterAppInstall(ctx context.Context, j *jobs.Job, app, user string) {
	d := mediasrv.Find(app)
	if d == nil || mediaNativeInstalled(d) {
		return
	}
	if err := s.mediaSetup(ctx, j, d, s.mediaAdminName(user)); err != nil {
		j.Logf("The integration of %s was not finished: %v", d.Name, err)
	}
}

// mediaAdminName is the name of the media server's first administrator:
// the NAS administrator who installs it.
func (s *Server) mediaAdminName(user string) string {
	ok := false
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Username == user && u.Role == "admin" {
				ok = true
			}
		}
	})
	if ok {
		return user
	}
	return "admin"
}

func (s *Server) mediaServerRoutes() {
	s.mediaRestoreRoutes()
	find := func(r *http.Request) (*mediasrv.Def, error) {
		d := mediasrv.Find(r.PathValue("id"))
		if d == nil {
			return nil, notFound("unknown media server")
		}
		return d, nil
	}
	installed := func(d *mediasrv.Def) (mediaPlace, error) {
		pl := s.mediaPlaceOf(d)
		if pl.Mode == "" {
			return pl, badRequest("this media server is not installed")
		}
		return pl, nil
	}
	s.admin("GET /api/mediaservers", func(r *http.Request) (any, error) {
		out := []mediaView{}
		for i := range mediasrv.Servers {
			out = append(out, s.mediaViewOf(&mediasrv.Servers[i]))
		}
		return out, nil
	})
	// Applies the integration again (folders, libraries, transcoding).
	s.admin("POST /api/mediaservers/{id}/setup", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		if _, err := installed(d); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Media server set up: "+d.Name)
		user := userOf(r)
		return s.jobs.Start("app", "Set up "+d.Name, user, func(ctx context.Context, j *jobs.Job) error {
			return s.mediaSetup(ctx, j, d, s.mediaAdminName(user))
		}), nil
	})
	// The shared folders it sees, read-only unless rw.
	s.admin("PUT /api/mediaservers/{id}/folders", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		if _, err := installed(d); err != nil {
			return nil, err
		}
		var req struct {
			Folders []struct {
				Src string `json:"src"`
				RW  bool   `json:"rw"`
			} `json:"folders"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cur := s.mediaBindsOrDefault(d.ID)
		shares := s.mediaShareList()
		binds := []mediasrv.Bind{}
		for _, f := range req.Folders {
			// A folder it has keeps the paths it is shown at (a migrated
			// container's /media too); a shared folder is added at its own path.
			had := false
			for _, x := range cur {
				if x.Src == f.Src {
					x.RW = f.RW
					binds = append(binds, x)
					had = true
				}
			}
			if had {
				continue
			}
			i := slices.IndexFunc(shares, func(x mediasrv.Share) bool { return x.Path == f.Src })
			if i < 0 {
				return nil, badRequest("only shared folders can be given to a media server")
			}
			binds = append(binds, mediasrv.Bind{Share: shares[i].Name, Src: f.Src, Dst: f.Src, RW: f.RW})
		}
		if err := mediasrv.ValidateBinds(binds); err != nil {
			return nil, badErr(err)
		}
		if err := s.mediaUpdate(d.ID, func(m *store.MediaServer) { m.Binds = fromBinds(binds) }); err != nil {
			return nil, err
		}
		s.audit(r, "apps", fmt.Sprintf("Media server %s: %d shared folders", d.Name, len(binds)))
		user := userOf(r)
		return s.jobs.Start("app", "Set up "+d.Name, user, func(ctx context.Context, j *jobs.Job) error {
			return s.mediaSetup(ctx, j, d, s.mediaAdminName(user))
		}), nil
	})
	// Moves the container install to the package.
	s.admin("POST /api/mediaservers/{id}/migrate", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		if storeApps()[d.ID] == "" {
			return nil, badRequest("this media server is not installed as an app")
		}
		if !d.Supported(dpkgArch(), mediasrv.Suite()) {
			return nil, badRequest("its maker publishes no package for this NAS")
		}
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Media server moved to its package: "+d.Name)
		return s.jobs.Start("install", "Move "+d.Name+" to its package", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.mediaMigrate(ctx, j, d)
		}), nil
	})
	// Updates the package from its repository.
	s.admin("POST /api/mediaservers/{id}/update", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		if !mediaNativeInstalled(d) {
			return nil, badRequest("this media server is not installed as a package")
		}
		s.audit(r, "apps", "Media server updated: "+d.Name)
		return s.jobs.Start("install", "Update "+d.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			_, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: aptEnv}, "/bin/bash", scriptsDir+"/"+d.Script, "update")
			return err
		}), nil
	})
	// Plex: links the server to a Plex account with a code of plex.tv/claim.
	s.admin("POST /api/mediaservers/plex/claim", func(r *http.Request) (any, error) {
		var req struct {
			Code string `json:"code"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Code = strings.TrimSpace(req.Code)
		if mediasrv.ValidClaim(req.Code) != nil {
			return nil, badRequest("paste the code shown on plex.tv/claim (it starts with claim-)")
		}
		if _, err := installed(mediasrv.Find("plex")); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Plex linked to a Plex account")
		return s.jobs.Start("app", "Link Plex to your account", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.plexClaim(ctx, j, req.Code)
		}), nil
	})
	// Jellyfin: the administrator account StrataOS made (to sign in once).
	s.admin("GET /api/mediaservers/jellyfin/admin", func(r *http.Request) (any, error) {
		m := s.mediaState("jellyfin")
		if m.Admin == "" || m.AdminPassword == "" {
			return nil, notFound("StrataOS did not create the Jellyfin administrator account")
		}
		s.audit(r, "apps", "Jellyfin administrator password shown")
		return map[string]string{"user": m.Admin, "password": m.AdminPassword}, nil
	})
	// Jellyfin: an API key made in Jellyfin, when it was set up by hand.
	s.admin("PUT /api/mediaservers/jellyfin/apikey", func(r *http.Request) (any, error) {
		var req struct {
			Key string `json:"key"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Key = strings.TrimSpace(req.Key)
		d := mediasrv.Find("jellyfin")
		pl, err := installed(d)
		if err != nil {
			return nil, err
		}
		if len(req.Key) < 16 || len(req.Key) > 128 || strings.ContainsAny(req.Key, "\" \t\r\n") {
			return nil, badRequest("invalid API key")
		}
		c := &mediasrv.Jellyfin{Base: fmt.Sprintf("http://127.0.0.1:%d", pl.Port), Token: req.Key}
		if _, err := c.Users(r.Context()); err != nil {
			return nil, badRequest("Jellyfin refused this API key")
		}
		if err := s.mediaUpdate(d.ID, func(m *store.MediaServer) { m.APIKey = req.Key }); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Jellyfin API key saved")
		return nil, nil
	})
	// Jellyfin: accounts for NAS users, each with a first password shown once.
	s.admin("POST /api/mediaservers/jellyfin/accounts", func(r *http.Request) (any, error) {
		var req struct {
			Users []string `json:"users"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		d := mediasrv.Find("jellyfin")
		pl, err := installed(d)
		if err != nil {
			return nil, err
		}
		m := s.mediaState(d.ID)
		if m.APIKey == "" {
			return nil, badRequest("StrataOS is not connected to Jellyfin yet: set it up first")
		}
		known := map[string]bool{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if !u.Disabled {
					known[u.Username] = true
				}
			}
		})
		c := &mediasrv.Jellyfin{Base: fmt.Sprintf("http://127.0.0.1:%d", pl.Port), Token: m.APIKey}
		have, err := c.Users(r.Context())
		if err != nil {
			return nil, err
		}
		type account struct {
			User     string `json:"user"`
			Password string `json:"password,omitempty"`
			Existed  bool   `json:"existed,omitempty"`
		}
		out := []account{}
		var made []string
		for _, u := range req.Users {
			if !known[u] {
				return nil, badRequest("unknown user " + u)
			}
			if slices.ContainsFunc(have, func(x mediasrv.JellyfinUser) bool { return strings.EqualFold(x.Name, u) }) {
				out = append(out, account{User: u, Existed: true})
				continue
			}
			pw := sso.Random(6)
			if err := c.CreateUser(r.Context(), u, pw); err != nil {
				return nil, err
			}
			out = append(out, account{User: u, Password: pw})
			made = append(made, u)
		}
		_ = s.mediaUpdate(d.ID, func(x *store.MediaServer) {
			for _, u := range made {
				if !slices.Contains(x.Accounts, u) {
					x.Accounts = append(x.Accounts, u)
				}
			}
		})
		s.audit(r, "apps", fmt.Sprintf("Jellyfin accounts created: %d", len(made)))
		return map[string]any{"accounts": out}, nil
	})
	// Jellyfin: sign-in with the accounts of the LDAP directory the NAS is
	// joined to (Jellyfin's official LDAP plugin).
	s.admin("POST /api/mediaservers/jellyfin/ldap", func(r *http.Request) (any, error) {
		d := mediasrv.Find("jellyfin")
		pl, err := installed(d)
		if err != nil {
			return nil, err
		}
		m := s.mediaState(d.ID)
		if m.APIKey == "" {
			return nil, badRequest("StrataOS is not connected to Jellyfin yet: set it up first")
		}
		var dir store.Directory
		s.store.Read(func(st *store.State) { dir = st.Directory })
		if dir.Type != "ldap" || dir.URI == "" {
			return nil, badRequest("the NAS is not joined to an LDAP directory")
		}
		conf, err := mediasrv.LDAPConfig(mediasrv.LDAP{URI: strings.Fields(dir.URI)[0], BaseDN: dir.BaseDN, BindDN: dir.BindDN, BindPassword: dir.BindPassword, StartTLS: dir.StartTLS, Verify: dir.TLSVerify})
		if err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "apps", "Jellyfin signs in with the directory")
		return s.jobs.Start("app", "Jellyfin: sign-in with the directory", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			c := &mediasrv.Jellyfin{Base: fmt.Sprintf("http://127.0.0.1:%d", pl.Port), Token: m.APIKey}
			restart, err := c.InstallLDAP(ctx)
			if err != nil {
				return err
			}
			if restart {
				j.Logf("LDAP plugin installed: restarting Jellyfin")
				if err := c.Restart(ctx); err != nil {
					return err
				}
				time.Sleep(5 * time.Second)
				if _, err := c.WaitReady(ctx, mediaReadyWait); err != nil {
					return err
				}
			}
			if err := c.ConfigureLDAP(ctx, conf); err != nil {
				return err
			}
			return s.mediaUpdate(d.ID, func(x *store.MediaServer) { x.LDAP = true })
		}), nil
	})
}
