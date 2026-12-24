package api

// Syncthing as a package (internal/syncthing): one instance for the NAS,
// installed from Syncthing's signed repository (the "syncthing"
// component), run in a sandbox where only the shared folders given to it
// are visible, each one made a Syncthing folder; devices added from its
// page; the move from an App Center container keeping its settings and
// device ID; updates. Its web interface is served to administrators by
// h_syncthing_gui.go. Everything that changes the system runs as a job.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"strataos/internal/docker"
	"strataos/internal/events"
	"strataos/internal/jobs"
	"strataos/internal/mediasrv"
	"strataos/internal/sso"
	"strataos/internal/store"
	"strataos/internal/syncthing"
	"strataos/internal/sys"
)

// Variables for tests: whether the package is installed, its service
// runs, where its API answers and its home.
var (
	syncthingInstalled = syncthing.Installed
	syncthingActive    = func() bool {
		out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{-2}}, "systemctl", "is-active", syncthing.Service)
		return strings.TrimSpace(out) == "active"
	}
	syncthingBase = "http://" + syncthing.GUIAddr
	syncthingHome = syncthing.Home
)

// syncthingStack is the App Center stack running Syncthing ("" when none).
func syncthingStack() string { return storeApps()["syncthing"] }

func (s *Server) syncthingState() store.Syncthing {
	var m store.Syncthing
	s.store.Read(func(st *store.State) {
		if st.Syncthing != nil {
			m = *st.Syncthing
			m.Binds = slices.Clone(st.Syncthing.Binds)
			m.Folders = map[string]string{}
			for k, v := range st.Syncthing.Folders {
				m.Folders[k] = v
			}
		}
	})
	return m
}

func (s *Server) syncthingUpdate(fn func(m *store.Syncthing)) error {
	return s.store.Update(func(st *store.State) error {
		if st.Syncthing == nil {
			st.Syncthing = &store.Syncthing{}
		}
		fn(st.Syncthing)
		return nil
	})
}

// syncthingConfig reads the instance's config.xml.
func syncthingConfig() (syncthing.Config, error) {
	b, err := os.ReadFile(filepath.Join(syncthingHome, "config.xml"))
	if err != nil {
		return syncthing.Config{}, err
	}
	return syncthing.ParseConfig(b)
}

// syncthingClient is a client of the instance with its API key.
func syncthingClient() (*syncthing.Client, error) {
	c, err := syncthingConfig()
	if err != nil {
		return nil, fmt.Errorf("Syncthing's settings cannot be read: %w", err)
	}
	if c.GUI.APIKey == "" {
		return nil, errors.New("Syncthing has no API key yet")
	}
	return &syncthing.Client{Base: syncthingBase, APIKey: c.GUI.APIKey}, nil
}

// syncthingShares are the shared folders Syncthing may be given (the
// encrypted ones are left out: locked, they are not there).
func (s *Server) syncthingShares() []mediasrv.Share {
	out := []mediasrv.Share{}
	for _, m := range s.mediaShares() {
		if mediasrv.ValidPath(m.Path) == nil {
			out = append(out, mediasrv.Share{Name: m.Name, Path: m.Path})
		}
	}
	return out
}

type syncthingFolderView struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	Path    string `json:"path"`
	Type    string `json:"type"`
	Share   string `json:"share,omitempty"` // the shared folder it is
	Devices int    `json:"devices"`         // devices it is shared with (the NAS left out)
}

type syncthingDeviceView struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
}

type syncthingView struct {
	Installed bool                  `json:"installed"`
	Supported bool                  `json:"supported"` // Syncthing publishes packages for this processor
	Container string                `json:"container,omitempty"`
	Running   bool                  `json:"running"`
	Version   string                `json:"version,omitempty"`
	DeviceID  string                `json:"deviceID,omitempty"`
	Binds     []store.MediaBind     `json:"binds"`
	Shares    []mediasrv.Share      `json:"shares"`
	Folders   []syncthingFolderView `json:"folders"`
	Devices   []syncthingDeviceView `json:"devices"`
	Pending   []syncthing.Pending   `json:"pending"`
	GUIPort   int                   `json:"guiPort"`
	SetupAt   time.Time             `json:"setupAt,omitzero"`
	Problem   string                `json:"problem,omitempty"`
	Migrated  string                `json:"migratedFrom,omitempty"`
	// CanMigrate: in a container, and the package is available here.
	CanMigrate bool `json:"canMigrate"`
}

func (s *Server) syncthingView(ctx context.Context) syncthingView {
	m := s.syncthingState()
	v := syncthingView{Installed: syncthingInstalled(), Supported: syncthing.Supported(dpkgArch()), Container: syncthingStack(),
		Binds: m.Binds, Shares: s.syncthingShares(), Folders: []syncthingFolderView{}, Devices: []syncthingDeviceView{}, Pending: []syncthing.Pending{},
		GUIPort: syncthing.GUIPort, SetupAt: m.SetupAt, Problem: m.Problem, Migrated: m.MigratedFrom, DeviceID: m.DeviceID}
	if v.Binds == nil {
		v.Binds = []store.MediaBind{}
	}
	v.CanMigrate = v.Container != "" && v.Supported && !v.Installed
	if !v.Installed {
		return v
	}
	v.Running = syncthingActive()
	c, err := syncthingClient()
	if !v.Running || err != nil {
		return v
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if st, err := c.Status(ctx); err == nil {
		v.DeviceID = st.MyID
	}
	v.Version, _ = c.Version(ctx)
	names := map[string]string{}
	if devs, err := c.Devices(ctx); err == nil {
		conn, _ := c.Connected(ctx)
		for _, d := range devs {
			names[d.DeviceID] = d.Name
			if d.DeviceID != v.DeviceID {
				v.Devices = append(v.Devices, syncthingDeviceView{ID: d.DeviceID, Name: d.Name, Connected: conn[d.DeviceID]})
			}
		}
	}
	if folders, err := c.Folders(ctx); err == nil {
		for _, f := range folders {
			fv := syncthingFolderView{ID: f.ID, Label: f.Label, Path: f.Path, Type: f.Type}
			for _, d := range f.Devices {
				if d.DeviceID != v.DeviceID {
					fv.Devices++
				}
			}
			for _, b := range m.Binds {
				if b.Share != "" && b.Dst == f.Path {
					fv.Share = b.Share
				}
			}
			v.Folders = append(v.Folders, fv)
		}
	}
	if p, err := c.PendingDevices(ctx); err == nil {
		for _, x := range p {
			if _, known := names[x.DeviceID]; !known {
				v.Pending = append(v.Pending, x)
			}
		}
		slices.SortFunc(v.Pending, func(a, b syncthing.Pending) int { return strings.Compare(a.DeviceID, b.DeviceID) })
	}
	return v
}

// syncthingApplyBinds writes the sandbox and (re)starts the service.
func syncthingApplyBinds(ctx context.Context, j *jobs.Job, binds []mediasrv.Bind) error {
	content, err := syncthing.SandboxDropIn(binds)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(syncthing.DropIn), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(syncthing.DropIn, []byte(content), 0o644); err != nil {
		return err
	}
	j.Logf("Sandbox of Syncthing written (%d folders)", len(binds))
	if err := os.MkdirAll(syncthingHome, 0o750); err != nil {
		return err
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "chown", syncthing.User+":"+syncthing.User, syncthingHome); err != nil {
		return err
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "daemon-reload"); err != nil {
		return err
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "enable", syncthing.Service); err != nil {
		return err
	}
	_, err = sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "restart", syncthing.Service)
	return err
}

// syncthingWaitClient waits for the instance to write its config.xml (its
// API key, made at the first start) and to answer.
func syncthingWaitClient(ctx context.Context, max time.Duration) (*syncthing.Client, error) {
	deadline := time.Now().Add(max)
	for {
		c, err := syncthingClient()
		if err == nil {
			if err = c.WaitReady(ctx, time.Until(deadline)); err == nil {
				return c, nil
			}
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// syncthingSetup applies the integration: the sandbox with the folders
// given, the web interface closed to anyone but StrataOS (a password
// nobody types: the NAS's administrators come in through StrataOS), no
// usage report, no default folder, and a Syncthing folder for each shared
// folder given (send only when read-only). Only the sandbox must succeed;
// what else fails is logged and kept as the problem shown.
func (s *Server) syncthingSetup(ctx context.Context, j *jobs.Job) error {
	if !syncthingInstalled() {
		return errors.New("Syncthing is not installed as a package")
	}
	if stack := syncthingStack(); stack != "" && docker.StackRunning(ctx, stack) {
		return fmt.Errorf("Syncthing also runs as the app %q: move it to the package from its page, or stop that app first", stack)
	}
	m := s.syncthingState()
	binds := toBinds(m.Binds)
	if err := syncthingApplyBinds(ctx, j, binds); err != nil {
		return err
	}
	syncthingGUIKick()
	problem := s.syncthingConfigure(ctx, j, binds, m.Folders)
	msg := ""
	if problem != nil {
		msg = problem.Error()
		j.Logf("Not done: %s", msg)
	}
	_ = s.syncthingUpdate(func(x *store.Syncthing) { x.SetupAt, x.Problem = time.Now(), msg })
	events.Publish(events.Components, "syncthing")
	return nil
}

func (s *Server) syncthingConfigure(ctx context.Context, j *jobs.Job, binds []mediasrv.Bind, ids map[string]string) error {
	j.Logf("Waiting for Syncthing to start...")
	c, err := syncthingWaitClient(ctx, 3*time.Minute)
	if err != nil {
		return err
	}
	var problems []string
	if user, pw, err := c.GUI(ctx); err == nil && (user == "" || !pw) {
		j.Logf("Web interface: closed to anyone but the administrators of the NAS")
		if err := c.PatchGUI(ctx, map[string]any{"user": "strataos", "password": sso.Random(24)}); err != nil {
			problems = append(problems, "web interface password: "+err.Error())
		}
	}
	if ur, err := c.URAccepted(ctx); err == nil && ur == 0 {
		_ = c.PatchOptions(ctx, map[string]any{"urAccepted": -1})
	}
	existing, err := c.Folders(ctx)
	if err != nil {
		return fmt.Errorf("folders: %w", err)
	}
	for _, f := range existing {
		if syncthing.DefaultFolder(f) {
			_ = c.RemoveFolder(ctx, f.ID)
		}
	}
	for _, id := range syncthing.Stale(binds, ids, existing) {
		j.Logf("Folder %s no longer synced (its files stay)", id)
		if err := c.RemoveFolder(ctx, id); err != nil {
			problems = append(problems, fmt.Sprintf("folder %s: %v", id, err))
		}
	}
	made := map[string]string{}
	for _, w := range syncthing.PlanFolders(binds, ids, existing) {
		// The marker Syncthing looks for, made here: a read-only share
		// cannot get it from Syncthing itself.
		_ = os.Mkdir(filepath.Join(w.Path, ".stfolder"), 0o755)
		var src string
		for _, b := range binds {
			if b.Dst == w.Path {
				src = b.Src
			}
		}
		if slices.ContainsFunc(existing, func(f syncthing.Folder) bool { return f.ID == w.ID }) {
			err = c.PatchFolder(ctx, w.ID, map[string]any{"type": w.Type})
		} else {
			j.Logf("Folder %s (%s)", w.Label, w.Type)
			err = c.AddFolder(ctx, syncthing.Folder{ID: w.ID, Label: w.Label, Path: w.Path, Type: w.Type, IgnorePerms: true})
		}
		if err != nil {
			problems = append(problems, fmt.Sprintf("folder %s: %v", w.Label, err))
			continue
		}
		made[src] = w.ID
	}
	st, err := c.Status(ctx)
	if err != nil {
		problems = append(problems, err.Error())
	}
	_ = s.syncthingUpdate(func(x *store.Syncthing) { x.Folders, x.DeviceID = made, st.MyID })
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// containerMounts reads the bind mounts of a compose service.
func (s *Server) containerMounts(ctx context.Context, stack, service, name string) ([]mediasrv.Mount, error) {
	var list []struct {
		Mounts []struct {
			Type        string `json:"Type"`
			Source      string `json:"Source"`
			Destination string `json:"Destination"`
			RW          bool   `json:"RW"`
		} `json:"Mounts"`
	}
	filters := fmt.Sprintf(`{"label":["com.docker.compose.project=%s","com.docker.compose.service=%s"]}`, stack, service)
	if err := s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}, "filters": {filters}}, nil, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errors.New("the container of " + name + " was not found")
	}
	var out []mediasrv.Mount
	for _, m := range list[0].Mounts {
		if m.Type == "bind" {
			out = append(out, mediasrv.Mount{Source: m.Source, Destination: m.Destination, RW: m.RW})
		}
	}
	return out, nil
}

// syncthingMigrate moves an App Center container to the package keeping
// its settings, device ID and database: the package is installed, both
// are stopped, the files are copied (what the fresh package made is kept
// aside), the paths of its folders become their paths on the NAS, and the
// package is given those folders. The container stays stopped, with its
// data, until it is uninstalled from the App Center.
func (s *Server) syncthingMigrate(ctx context.Context, j *jobs.Job) error {
	stack := syncthingStack()
	if stack == "" {
		return errors.New("Syncthing is not installed as an app")
	}
	mounts, err := s.containerMounts(ctx, stack, "syncthing", "Syncthing")
	if err != nil {
		return err
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	home := syncthing.FindHome(mounts, exists)
	if home == "" {
		return errors.New("the settings of Syncthing are not in a folder of the NAS: they cannot be moved")
	}
	b, err := os.ReadFile(filepath.Join(home, "config.xml"))
	if err != nil {
		return err
	}
	conf, err := syncthing.ParseConfig(b)
	if err != nil {
		return err
	}
	mig, _ := syncthing.PlanMigration(mounts, conf, home, s.syncthingShares(), exists)
	for _, l := range mig.Lost {
		j.Logf("Warning: the folder %s was inside the container, not in a folder of the NAS: it is not moved", l)
	}
	for _, l := range mig.Refuse {
		j.Logf("Warning: the folder %s cannot be given to Syncthing (a system folder)", l)
	}
	if !syncthingInstalled() {
		j.Logf("Installing Syncthing from its official repository...")
		componentMu.Lock()
		_, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: aptEnv}, "/bin/bash", scriptsDir+"/"+syncthing.Script)
		componentMu.Unlock()
		if err != nil {
			return err
		}
	}
	j.Logf("Stopping the container and the package...")
	if err := docker.StackAction(ctx, stack, "stop", j); err != nil {
		return err
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j}, "systemctl", "stop", syncthing.Service); err != nil {
		return err
	}
	stamp := time.Now().Format("20060102-150405")
	if err := os.MkdirAll(syncthingHome, 0o750); err != nil {
		return err
	}
	for _, c := range mig.Copies {
		to := filepath.Join(syncthingHome, filepath.Base(c.To))
		if _, err := os.Stat(to); err == nil {
			aside := to + ".strataos-" + stamp
			j.Logf("Keeping the package's fresh %s as %s", to, aside)
			if err := os.Rename(to, aside); err != nil {
				return err
			}
		}
		j.Logf("Copying %s...", c.From)
		if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: 2 * time.Hour}, "cp", "-a", "--reflink=auto", c.From, to); err != nil {
			return err
		}
	}
	cfg := filepath.Join(syncthingHome, "config.xml")
	if b, err := os.ReadFile(cfg); err == nil {
		if err := os.WriteFile(cfg, syncthing.RewritePaths(b, mig.Paths), 0o600); err != nil {
			return err
		}
	}
	for from, to := range mig.Paths {
		j.Logf("Folder %s is now %s", from, to)
	}
	if _, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour}, "chown", "-R", syncthing.User+":"+syncthing.User, syncthingHome); err != nil {
		return err
	}
	// Its folders, plus the shared folders given before.
	binds := mig.Binds
	ids := mig.IDs
	cur := s.syncthingState()
	for _, x := range toBinds(cur.Binds) {
		if !slices.ContainsFunc(binds, func(b mediasrv.Bind) bool { return b.Dst == x.Dst }) {
			binds = append(binds, x)
		}
	}
	for k, v := range cur.Folders {
		if _, ok := ids[k]; !ok {
			ids[k] = v
		}
	}
	if err := s.syncthingUpdate(func(x *store.Syncthing) {
		x.Binds, x.Folders, x.MigratedFrom = fromBinds(binds), ids, stack
	}); err != nil {
		return err
	}
	j.Logf("Syncthing now runs from its package with the same device ID; the container %s stays stopped with its data", stack)
	if err := s.syncthingSetup(ctx, j); err != nil {
		return err
	}
	if len(mig.Lost)+len(mig.Refuse) > 0 {
		lost := strings.Join(slices.Concat(mig.Lost, mig.Refuse), ", ")
		_ = s.syncthingUpdate(func(x *store.Syncthing) {
			x.Problem = strings.TrimPrefix(x.Problem+"; folders not moved: "+lost, "; ")
		})
	}
	return nil
}

func (s *Server) syncthingRoutes() {
	installed := func() error {
		if !syncthingInstalled() {
			return badRequest("Syncthing is not installed as a package")
		}
		return nil
	}
	s.admin("GET /api/syncthing", func(r *http.Request) (any, error) {
		return s.syncthingView(r.Context()), nil
	})
	// Applies the integration again.
	s.admin("POST /api/syncthing/setup", func(r *http.Request) (any, error) {
		if err := installed(); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Syncthing set up")
		return s.jobs.Start("app", "Set up Syncthing", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.syncthingSetup(ctx, j)
		}), nil
	})
	// The shared folders it syncs, read-only (send only) unless rw.
	s.admin("PUT /api/syncthing/folders", func(r *http.Request) (any, error) {
		if err := installed(); err != nil {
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
		cur := toBinds(s.syncthingState().Binds)
		shares := s.syncthingShares()
		binds := []mediasrv.Bind{}
		for _, f := range req.Folders {
			if i := slices.IndexFunc(cur, func(x mediasrv.Bind) bool { return x.Src == f.Src }); i >= 0 {
				x := cur[i]
				x.RW = f.RW
				binds = append(binds, x)
				continue
			}
			i := slices.IndexFunc(shares, func(x mediasrv.Share) bool { return x.Path == f.Src })
			if i < 0 {
				return nil, badRequest("only shared folders can be given to Syncthing")
			}
			binds = append(binds, mediasrv.Bind{Share: shares[i].Name, Src: f.Src, Dst: f.Src, RW: f.RW})
		}
		if err := mediasrv.ValidateBinds(binds); err != nil {
			return nil, badErr(err)
		}
		if err := s.syncthingUpdate(func(m *store.Syncthing) { m.Binds = fromBinds(binds) }); err != nil {
			return nil, err
		}
		s.audit(r, "apps", fmt.Sprintf("Syncthing: %d shared folders", len(binds)))
		return s.jobs.Start("app", "Set up Syncthing", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.syncthingSetup(ctx, j)
		}), nil
	})
	// Adds a device (a phone, a computer) and shares folders with it; a
	// device that asked to connect is accepted the same way.
	s.admin("POST /api/syncthing/devices", func(r *http.Request) (any, error) {
		if err := installed(); err != nil {
			return nil, err
		}
		var req struct {
			ID      string   `json:"id"`
			Name    string   `json:"name"`
			Folders []string `json:"folders"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id, err := syncthing.NormalizeDeviceID(req.ID)
		if err != nil {
			return nil, badErr(err)
		}
		req.Name = strings.TrimSpace(req.Name)
		if len(req.Name) > 100 || strings.ContainsAny(req.Name, "\r\n\t") {
			return nil, badRequest("invalid name")
		}
		c, err := syncthingClient()
		if err != nil {
			return nil, badErr(err)
		}
		folders, err := c.Folders(r.Context())
		if err != nil {
			return nil, err
		}
		for _, fid := range req.Folders {
			if !slices.ContainsFunc(folders, func(f syncthing.Folder) bool { return f.ID == fid }) {
				return nil, badRequest("unknown folder " + fid)
			}
		}
		if err := c.AddDevice(r.Context(), syncthing.Device{DeviceID: id, Name: req.Name}); err != nil {
			return nil, badErr(err)
		}
		for _, fid := range req.Folders {
			if err := c.ShareFolder(r.Context(), fid, id); err != nil {
				return nil, err
			}
		}
		s.audit(r, "apps", fmt.Sprintf("Syncthing: device %s added (%d folders)", req.Name, len(req.Folders)))
		return nil, nil
	})
	// Moves the container install to the package.
	s.admin("POST /api/syncthing/migrate", func(r *http.Request) (any, error) {
		if syncthingStack() == "" {
			return nil, badRequest("Syncthing is not installed as an app")
		}
		if !syncthing.Supported(dpkgArch()) {
			return nil, badRequest("Syncthing publishes no package for this NAS")
		}
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Syncthing moved to its package")
		return s.jobs.Start("install", "Move Syncthing to its package", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.syncthingMigrate(ctx, j)
		}), nil
	})
	// Updates the package from its repository.
	s.admin("POST /api/syncthing/update", func(r *http.Request) (any, error) {
		if err := installed(); err != nil {
			return nil, err
		}
		s.audit(r, "apps", "Syncthing updated")
		return s.jobs.Start("install", "Update Syncthing", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			_, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: aptEnv}, "/bin/bash", scriptsDir+"/"+syncthing.Script, "update")
			return err
		}), nil
	})
	// A one-time link to its web interface (h_syncthing_gui.go).
	s.admin("POST /api/syncthing/open", func(r *http.Request) (any, error) {
		if err := installed(); err != nil {
			return nil, err
		}
		if !syncthingGUIServing() {
			return nil, &Error{Status: http.StatusServiceUnavailable, Msg: "the web interface of Syncthing is not served yet: try again in a minute"}
		}
		s.audit(r, "apps", "Syncthing web interface opened")
		return map[string]string{"path": "/strataos-open?t=" + syncthingGUITicket(userOf(r)), "port": fmt.Sprint(syncthing.GUIPort)}, nil
	})
}
