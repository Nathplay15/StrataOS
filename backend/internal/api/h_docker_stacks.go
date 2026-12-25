package api

// Compose stacks, advanced: validation with the line of the error, import
// from a file, an address or a Git repository (auto-pull schedule, deploy
// webhook), per-service status, logs and actions, deploy options, compose
// history and rollback, automatic image updates per stack, conversion of a
// docker run command or of a container, adoption of compose projects made
// elsewhere, backup, restore and clone of a stack, container edit and
// private registries.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/backup"
	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/scheduler"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// stackExists checks a stack name and that the stack is there.
func stackExists(name string) error {
	if err := docker.ValidStack(name); err != nil {
		return badErr(err)
	}
	if _, err := os.Stat(filepath.Join(docker.StacksDir, name, "compose.yaml")); err != nil {
		return notFound("stack not found")
	}
	return nil
}

// shareFolders are the folders of the shares (left out of stack backups and
// clones: they hold the user's files).
func (s *Server) shareFolders() []string {
	var out []string
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			out = append(out, filepath.Clean(sh.Path))
		}
	})
	return out
}

// loadRegistries gives Docker the saved registry logins.
func (s *Server) loadRegistries() {
	var l []docker.RegistryLogin
	s.store.Read(func(st *store.State) {
		for _, r := range st.DockerRegistries {
			l = append(l, docker.RegistryLogin{Server: r.Server, Username: r.Username, Password: r.Password})
		}
	})
	if err := docker.SetLogins(l); err != nil {
		slog.Warn("docker registries", "err", err)
	}
}

// deployStack runs compose up (after the community app check).
func (s *Server) deployStack(ctx context.Context, name string, o docker.DeployOptions, w io.Writer) error {
	if err := s.revalidateCommunityStack(ctx, name); err != nil {
		return err
	}
	return docker.Deploy(ctx, name, o, w)
}

func (s *Server) dockerStackRoutes() {
	backup.StackShares = s.shareFolders
	backup.StackStaging = s.appDataRoot
	s.loadRegistries()

	s.admin("POST /api/docker/stacks/validate", func(r *http.Request) (any, error) {
		var req struct {
			Name    string `json:"name"`
			Compose string `json:"compose"`
			Env     string `json:"env"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		is := docker.ValidateCompose(ctx, req.Name, req.Compose, req.Env)
		return map[string]any{"ok": is == nil, "issue": is}, nil
	})

	// ---- Services ----
	s.admin("GET /api/docker/stacks/{name}/services", func(r *http.Request) (any, error) {
		if err := stackExists(r.PathValue("name")); err != nil {
			return nil, err
		}
		if s.dockerDormant() {
			return &docker.StackServices{Services: []docker.StackService{}, Profiles: []string{}, Active: []string{}}, nil
		}
		return docker.Services(r.Context(), s.docker, r.PathValue("name"))
	})
	s.admin("POST /api/docker/stacks/{name}/services/{service}/{action}", func(r *http.Request) (any, error) {
		name, svc, action := r.PathValue("name"), r.PathValue("service"), r.PathValue("action")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		if err := docker.ValidService(svc); err != nil {
			return nil, badErr(err)
		}
		switch action {
		case "start", "stop", "restart":
		default:
			return nil, badRequest("unknown action")
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, action+" "+svc))
		return s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, action+" "+svc), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if action != "stop" {
				if err := s.revalidateCommunityStack(ctx, name); err != nil {
					return err
				}
			}
			return docker.ServiceAction(ctx, name, svc, action, j)
		}), nil
	})

	// ---- Deploy options ----
	s.admin("POST /api/docker/stacks/{name}/deploy", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var o docker.DeployOptions
		if err := decode(r, &o); err != nil {
			return nil, err
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "deploy"))
		return s.jobs.Start("stack", "Deploy stack "+name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.deployStack(ctx, name, o, j)
		}), nil
	})
	s.admin("POST /api/docker/stacks/{name}/down", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Volumes bool `json:"volumes"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		action := "down"
		if req.Volumes {
			action = "down -v"
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, action))
		return s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, action), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return docker.Down(ctx, name, req.Volumes, j)
		}), nil
	})
	s.admin("PUT /api/docker/stacks/{name}/profiles", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Profiles []string `json:"profiles"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := docker.ValidProfiles(req.Profiles); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "profiles "+strings.Join(req.Profiles, ",")))
		return nil, docker.UpdateMeta(name, func(m *docker.StackMeta) error { m.Profiles = req.Profiles; return nil })
	})
	s.admin("PUT /api/docker/stacks/{name}/dockerfile", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Dockerfile string `json:"dockerfile"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := docker.SaveDockerfile(name, req.Dockerfile); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "Dockerfile"))
		return nil, nil
	})

	// ---- History ----
	s.admin("GET /api/docker/stacks/{name}/history", func(r *http.Request) (any, error) {
		if err := stackExists(r.PathValue("name")); err != nil {
			return nil, err
		}
		return docker.History(r.PathValue("name")), nil
	})
	s.admin("GET /api/docker/stacks/{name}/history/{id}", func(r *http.Request) (any, error) {
		if err := stackExists(r.PathValue("name")); err != nil {
			return nil, err
		}
		y, e, err := docker.HistoryVersion(r.PathValue("name"), r.PathValue("id"))
		if err != nil {
			return nil, notFound("version not found")
		}
		return map[string]string{"compose": y, "env": e}, nil
	})
	s.admin("POST /api/docker/stacks/{name}/history/{id}/restore", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Deploy bool `json:"deploy"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		y, e, err := docker.HistoryVersion(name, r.PathValue("id"))
		if err != nil {
			return nil, notFound("version not found")
		}
		if err := docker.SaveStack(r.Context(), name, y, e, ""); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "rollback"))
		if !req.Deploy {
			return nil, nil
		}
		return s.jobs.Start("stack", "Deploy stack "+name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.deployStack(ctx, name, docker.DeployOptions{}, j)
		}), nil
	})

	// ---- Automatic updates and Git source ----
	s.admin("PUT /api/docker/stacks/{name}/autoupdate", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Enabled    bool   `json:"enabled"`
			Cron       string `json:"cron"`
			NotifyOnly bool   `json:"notifyOnly"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Enabled {
			if _, err := scheduler.ParseCron(req.Cron); err != nil {
				return nil, badErr(err)
			}
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "auto-update"))
		return nil, docker.UpdateMeta(name, func(m *docker.StackMeta) error {
			if !req.Enabled {
				m.AutoUpdate = nil
				return nil
			}
			au := &docker.StackAutoUpdate{}
			if m.AutoUpdate != nil {
				*au = *m.AutoUpdate
			}
			au.Cron, au.NotifyOnly = req.Cron, req.NotifyOnly
			m.AutoUpdate = au
			return nil
		})
	})
	s.admin("PUT /api/docker/stacks/{name}/source", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			AutoPull string `json:"autoPull"`
			Webhook  string `json:"webhook"` // keep | new | off
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.AutoPull != "" {
			if _, err := scheduler.ParseCron(req.AutoPull); err != nil {
				return nil, badErr(err)
			}
		}
		secret := ""
		err := docker.UpdateMeta(name, func(m *docker.StackMeta) error {
			if m.Source == nil {
				m.Source = &docker.StackSource{Type: "file"}
			}
			if m.Source.Type == "git" || m.Source.Type == "url" {
				m.Source.AutoPull = req.AutoPull
			}
			switch req.Webhook {
			case "new":
				secret = docker.NewSecret()
				m.Source.Webhook = secret
			case "off":
				m.Source.Webhook = ""
			}
			if m.Source.Type == "file" && m.Source.Webhook == "" {
				m.Source = nil
			}
			return nil
		})
		if err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "source"))
		return map[string]string{"secret": secret}, nil
	})
	s.admin("POST /api/docker/stacks/{name}/pull-source", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "pull source"))
		return s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, "pull source"), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.refreshStackSource(ctx, name, true, j)
		}), nil
	})
	s.public("POST /api/docker/hooks/{name}", s.stackWebhook)

	// ---- Import ----
	s.admin("POST /api/docker/stacks/import", func(r *http.Request) (any, error) {
		var req struct {
			Name     string `json:"name"`
			Type     string `json:"type"` // file | url | git
			URL      string `json:"url"`
			Branch   string `json:"branch"`
			Path     string `json:"path"`
			Compose  string `json:"compose"` // type file
			Env      string `json:"env"`
			AutoPull string `json:"autoPull"`
			Webhook  bool   `json:"webhook"`
			Deploy   bool   `json:"deploy"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := docker.ValidStack(req.Name); err != nil {
			return nil, badErr(err)
		}
		if _, err := os.Stat(filepath.Join(docker.StacksDir, req.Name)); err == nil {
			return nil, badRequest("a stack with this name already exists")
		}
		if req.AutoPull != "" {
			if _, err := scheduler.ParseCron(req.AutoPull); err != nil {
				return nil, badErr(err)
			}
		}
		src := &docker.StackSource{Type: req.Type, URL: req.URL, Branch: req.Branch, Path: req.Path, AutoPull: req.AutoPull}
		switch req.Type {
		case "file":
			src.URL, src.Branch, src.Path, src.AutoPull = "", "", "", ""
			if len(req.Compose) > docker.MaxComposeSize {
				return nil, badRequest("the file is too large (1 MiB at most)")
			}
		case "url":
			src.Branch, src.Path = "", ""
		case "git":
			if err := docker.GitSource(src); err != nil {
				return nil, badErr(err)
			}
		default:
			return nil, badRequest("unknown import type")
		}
		secret := ""
		if req.Webhook {
			secret = docker.NewSecret()
			src.Webhook = secret
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", req.Name, "import ("+req.Type+")"))
		j := s.jobs.Start("stack", "Import stack "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return s.importStack(ctx, req.Name, src, req.Compose, req.Env, req.Deploy, j)
		})
		return map[string]any{"job": j, "secret": secret}, nil
	})

	// ---- Conversion and adoption ----
	s.admin("POST /api/docker/convert-run", func(r *http.Request) (any, error) {
		var req struct {
			Command string `json:"command"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Command) > 64*1024 {
			return nil, badRequest("the command is too long")
		}
		yml, warnings, err := docker.ConvertRun(req.Command)
		if err != nil {
			return nil, badErr(err)
		}
		return map[string]any{"compose": yml, "warnings": nonNil(warnings)}, nil
	})
	s.admin("POST /api/docker/containers/{id}/to-stack", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		var req struct {
			Name   string `json:"name"`
			Deploy bool   `json:"deploy"` // replace the container by the stack now
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := docker.ValidStack(req.Name); err != nil {
			return nil, badErr(err)
		}
		if _, err := os.Stat(filepath.Join(docker.StacksDir, req.Name)); err == nil {
			return nil, badRequest("a stack with this name already exists")
		}
		ctr, err := s.inspectContainer(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if p, _ := asMap(asMap(ctr["Config"])["Labels"])["com.docker.compose.project"].(string); p != "" {
			return nil, badRequest("this container already belongs to a compose project")
		}
		img, _ := s.inspectImage(r.Context(), str(ctr, "Image"))
		yml, _, warnings, err := docker.ContainerCompose(ctr, img)
		if err != nil {
			return nil, err
		}
		if err := docker.SaveStack(r.Context(), req.Name, yml, "", ""); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", req.Name, "from container "+strings.TrimPrefix(str(ctr, "Name"), "/")))
		out := map[string]any{"warnings": nonNil(warnings)}
		if req.Deploy {
			id := str(ctr, "Id")
			out["job"] = s.jobs.Start("stack", "Deploy stack "+req.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
				// The container gives way to the stack (same name, ports, volumes).
				j.Logf("Removing container %s", shortName(id))
				if err := s.docker.Call(ctx, "DELETE", "/containers/"+url.PathEscape(id), url.Values{"force": {"1"}}, nil, nil); err != nil {
					return err
				}
				return docker.Deploy(ctx, req.Name, docker.DeployOptions{}, j)
			})
		}
		return out, nil
	})
	s.admin("GET /api/docker/compose-projects", func(r *http.Request) (any, error) {
		if s.dockerDormant() {
			return []docker.ForeignProject{}, nil
		}
		return docker.ForeignProjects(r.Context(), s.docker)
	})
	s.admin("POST /api/docker/compose-projects/{name}/adopt", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		warnings, err := docker.Adopt(r.Context(), s.docker, name)
		if err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "adopted"))
		return map[string]any{"warnings": nonNil(warnings)}, nil
	})

	// ---- Backup, restore, clone ----
	s.admin("POST /api/docker/stacks/{name}/clone", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Name string `json:"name"`
			Data bool   `json:"data"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := docker.ValidStack(req.Name); err != nil {
			return nil, badErr(err)
		}
		if _, err := os.Stat(filepath.Join(docker.StacksDir, req.Name)); err == nil {
			return nil, badRequest("a stack with this name already exists")
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "clone as "+req.Name))
		return s.jobs.Start("stack", fmt.Sprintf("Clone stack %s as %s", name, req.Name), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			res, err := docker.CloneStack(ctx, s.docker, name, req.Name, req.Data, s.shareFolders(), j.Logf)
			if err != nil {
				return err
			}
			if len(res.Ports) > 0 {
				j.Logf("Change these ports before starting %s: %s", req.Name, joinInts(res.Ports))
			}
			if len(res.ContainerNames) > 0 {
				j.Logf("Change these container names before starting %s: %s", req.Name, strings.Join(res.ContainerNames, ", "))
			}
			if len(res.Shared) > 0 {
				j.Logf("Folders shared with %s: %s", name, strings.Join(res.Shared, ", "))
			}
			return nil
		}), nil
	})
	s.admin("POST /api/docker/stacks/{name}/backup", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := stackExists(name); err != nil {
			return nil, err
		}
		var req struct {
			Path string `json:"path"` // a folder of the NAS
			Live bool   `json:"live"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		dest, err := nasFolder(req.Path)
		if err != nil {
			return nil, err
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "backup to "+dest))
		return s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, "backup"), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			m, err := docker.ExportStack(ctx, s.docker, name, dest, s.shareFolders(), !req.Live, j.Logf)
			if err != nil {
				return err
			}
			j.Logf("Stack %s: %d volumes, %d folders (left out: %d)", name, len(m.Volumes), len(m.Binds), len(m.Skipped))
			return nil
		}), nil
	})
	s.admin("POST /api/docker/stacks/restore", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		var req struct {
			Path      string `json:"path"` // the <stack> folder of a backup
			Name      string `json:"name"`
			Overwrite bool   `json:"overwrite"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		dir, err := nasFolder(req.Path)
		if err != nil {
			return nil, err
		}
		m, err := docker.ReadManifest(dir)
		if err != nil {
			return nil, badErr(err)
		}
		name := firstNonEmpty(req.Name, m.Stack)
		if err := docker.ValidStack(name); err != nil {
			return nil, badErr(err)
		}
		if _, err := os.Stat(filepath.Join(docker.StacksDir, name)); err == nil {
			return nil, badRequest("a stack with this name already exists")
		}
		s.audit(r, "docker", fmt.Sprintf("Stack %s: %s", name, "restore from "+dir))
		return s.jobs.Start("stack", "Restore stack "+name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			return docker.RestoreStack(ctx, s.docker, dir, name, req.Overwrite, j.Logf)
		}), nil
	})

	// ---- Containers: edit, duplicate, devices ----
	s.admin("GET /api/docker/containers/{id}/spec", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		ctr, err := s.inspectContainer(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		img, _ := s.inspectImage(r.Context(), str(ctr, "Image"))
		spec := docker.SpecFromInspect(ctr, img)
		p, _ := asMap(asMap(ctr["Config"])["Labels"])["com.docker.compose.project"].(string)
		return map[string]any{"spec": spec, "stack": p}, nil
	})
	s.admin("PUT /api/docker/containers/{id}", func(r *http.Request) (any, error) {
		if err := s.requireDocker(); err != nil {
			return nil, err
		}
		var req docker.CreateReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := req.Check(); err != nil {
			return nil, badErr(err)
		}
		ctr, err := s.inspectContainer(r.Context(), r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if p, _ := asMap(asMap(ctr["Config"])["Labels"])["com.docker.compose.project"].(string); p != "" {
			return nil, badRequest("this container belongs to a compose stack: edit the stack instead")
		}
		name := strings.TrimPrefix(str(ctr, "Name"), "/")
		s.audit(r, "docker", fmt.Sprintf("Container %s: %s…", name, "edit"))
		return s.jobs.Start("docker", fmt.Sprintf("Container %s: %s…", name, "edit"), userOf(r), func(ctx context.Context, j *jobs.Job) error {
			if req.Image != str(ctr, "Config", "Image") {
				j.Logf("Pulling %s", req.Image)
				if err := s.docker.Pull(ctx, req.Image, func(line string, _ float64) {
					if line != "" {
						j.Logf("%s", line)
					}
				}); err != nil {
					return err
				}
			}
			oldImg, _ := s.inspectImage(ctx, str(ctr, "Image"))
			base, extra := docker.RecreateSpec(ctr, oldImg)
			body, extra, err := docker.EditBody(base, extra, req)
			if err != nil {
				return err
			}
			if _, err := s.replaceContainer(ctx, j, ctr, body, extra, "Change of container %s failed, previous version restored: %v"); err != nil {
				return fmt.Errorf("change failed, previous version restored: %w", err)
			}
			j.Logf(">> %s changed", name)
			return nil
		}), nil
	})
	s.admin("GET /api/docker/devices", func(r *http.Request) (any, error) {
		return docker.Devices(), nil
	})

	// ---- Private registries ----
	type registryView struct {
		ID        string    `json:"id"`
		Server    string    `json:"server"`
		Username  string    `json:"username"`
		CreatedAt time.Time `json:"createdAt"`
	}
	s.admin("GET /api/docker/registries", func(r *http.Request) (any, error) {
		out := []registryView{}
		s.store.Read(func(st *store.State) {
			for _, x := range st.DockerRegistries {
				out = append(out, registryView{x.ID, x.Server, x.Username, x.CreatedAt})
			}
		})
		return out, nil
	})
	saveRegistry := func(r *http.Request, id string) (any, error) {
		var req struct {
			Server   string `json:"server"`
			Username string `json:"username"`
			Password string `json:"password"` // "" keeps the saved one (edit)
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		host, err := docker.RegistryHost(req.Server)
		if err != nil {
			return nil, badErr(err)
		}
		req.Username = strings.TrimSpace(req.Username)
		if req.Username == "" || len(req.Username) > 256 || len(req.Password) > 4096 || strings.ContainsAny(req.Username, ":\n") {
			return nil, badRequest("give the user name and the password or access token")
		}
		var cur *store.DockerRegistry
		s.store.Read(func(st *store.State) {
			for _, x := range st.DockerRegistries {
				if x.ID == id {
					c := x
					cur = &c
				}
				if x.ID != id && x.Server == host {
					err = badRequest("this registry is already saved")
				}
			}
		})
		if err != nil {
			return nil, err
		}
		if id != "" && cur == nil {
			return nil, notFound("registry not found")
		}
		if req.Password == "" {
			if cur == nil {
				return nil, badRequest("give the user name and the password or access token")
			}
			req.Password = cur.Password
		}
		if docker.Available() && !s.dockerDormant() {
			ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
			defer cancel()
			if err := s.docker.Login(ctx, docker.RegistryLogin{Server: host, Username: req.Username, Password: req.Password}); err != nil {
				return nil, &Error{Status: http.StatusBadRequest, Msg: "the registry refused this login: " + err.Error(), Err: err}
			}
		}
		err = s.store.Update(func(st *store.State) error {
			if id == "" {
				st.DockerRegistries = append(st.DockerRegistries, store.DockerRegistry{ID: shortID(), Server: host, Username: req.Username, Password: req.Password, CreatedAt: time.Now()})
				return nil
			}
			for i := range st.DockerRegistries {
				if st.DockerRegistries[i].ID == id {
					st.DockerRegistries[i].Server, st.DockerRegistries[i].Username, st.DockerRegistries[i].Password = host, req.Username, req.Password
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.loadRegistries()
		s.audit(r, "docker", "Saved registry login "+host)
		return nil, nil
	}
	s.admin("POST /api/docker/registries", func(r *http.Request) (any, error) { return saveRegistry(r, "") })
	s.admin("PUT /api/docker/registries/{id}", func(r *http.Request) (any, error) { return saveRegistry(r, r.PathValue("id")) })
	s.admin("DELETE /api/docker/registries/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		host := ""
		err := s.store.Update(func(st *store.State) error {
			st.DockerRegistries = slices.DeleteFunc(st.DockerRegistries, func(x store.DockerRegistry) bool {
				if x.ID == id {
					host = x.Server
					return true
				}
				return false
			})
			return nil
		})
		if err != nil {
			return nil, err
		}
		if host == "" {
			return nil, notFound("registry not found")
		}
		s.loadRegistries()
		s.audit(r, "docker", "Removed registry login "+host)
		return nil, nil
	})
}

// nasFolder checks a folder of the NAS given by the interface (under the
// data volumes).
func nasFolder(p string) (string, error) {
	c := filepath.Clean(strings.TrimSpace(p))
	if !filepath.IsAbs(c) || !strings.HasPrefix(c, storage.MountRoot+"/") {
		return "", badRequest("choose a folder of the NAS")
	}
	if r, err := filepath.EvalSymlinks(c); err != nil || !strings.HasPrefix(r, storage.MountRoot+"/") {
		return "", badRequest("choose a folder of the NAS")
	}
	return c, nil
}

func joinInts(l []int) string {
	s := make([]string, len(l))
	for i, v := range l {
		s[i] = fmt.Sprint(v)
	}
	return strings.Join(s, ", ")
}

// importStack creates a stack from a file, an address or a Git repository.
func (s *Server) importStack(ctx context.Context, name string, src *docker.StackSource, yml, env string, deploy bool, j *jobs.Job) error {
	dir := filepath.Join(docker.StacksDir, name)
	fail := func(err error) error {
		_ = os.RemoveAll(dir)
		return err
	}
	pdir := ""
	switch src.Type {
	case "url":
		j.Logf("Downloading %s", src.URL)
		var err error
		if yml, err = docker.FetchCompose(ctx, src.URL); err != nil {
			return err
		}
	case "git":
		j.Logf("Cloning %s", src.URL)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return err
		}
		y, sub, commit, err := docker.GitCheckout(ctx, src, filepath.Join(dir, docker.GitDir))
		if err != nil {
			return fail(err)
		}
		yml, src.Commit, src.Pulled = y, commit, time.Now()
		pdir = filepath.ToSlash(filepath.Join(docker.GitDir, sub))
		j.Logf("Commit %s, file %s", shortName(commit), src.Path)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	if err := docker.UpdateMeta(name, func(m *docker.StackMeta) error {
		if src.Type != "file" || src.Webhook != "" {
			m.Source = src
		}
		m.ProjectDir = pdir
		return nil
	}); err != nil {
		return fail(err)
	}
	vctx, cancel := context.WithTimeout(ctx, time.Minute)
	is := docker.ValidateCompose(vctx, name, yml, env)
	cancel()
	if is != nil {
		return fail(is)
	}
	if err := docker.SaveStack(ctx, name, yml, env, ""); err != nil {
		return fail(err)
	}
	j.Logf("Stack %s saved", name)
	if !deploy {
		return nil
	}
	return s.deployStack(ctx, name, docker.DeployOptions{Pull: true}, j)
}

// refreshStackSource fetches the source of a stack again and deploys it when it
// changed (always when force: a webhook or the button asks to redeploy).
func (s *Server) refreshStackSource(ctx context.Context, name string, force bool, w io.Writer) error {
	m := docker.ReadMeta(name)
	logf := func(f string, a ...any) { fmt.Fprintf(w, f+"\n", a...) }
	changed := false
	if m.Source != nil {
		switch m.Source.Type {
		case "git":
			logf("Fetching %s", m.Source.URL)
			c, err := docker.PullGit(ctx, name)
			if err != nil {
				return err
			}
			changed = c
		case "url":
			logf("Downloading %s", m.Source.URL)
			yml, err := docker.FetchCompose(ctx, m.Source.URL)
			if err != nil {
				_ = docker.UpdateMeta(name, func(m *docker.StackMeta) error {
					if m.Source != nil {
						m.Source.Error = err.Error()
					}
					return nil
				})
				return err
			}
			cur, _ := os.ReadFile(filepath.Join(docker.StacksDir, name, "compose.yaml"))
			env, _ := os.ReadFile(filepath.Join(docker.StacksDir, name, ".env"))
			if string(cur) != yml {
				if err := docker.SaveStack(ctx, name, yml, string(env), ""); err != nil {
					return err
				}
				changed = true
			}
			_ = docker.UpdateMeta(name, func(m *docker.StackMeta) error {
				if m.Source != nil {
					m.Source.Pulled, m.Source.Error = time.Now(), ""
				}
				return nil
			})
		}
	}
	if !changed && !force {
		logf("No change")
		return nil
	}
	logf("Deploying %s", name)
	return s.deployStack(ctx, name, docker.DeployOptions{Pull: true}, w)
}

// webhookLast spaces the webhook calls of a stack (one per 10 seconds).
var webhookLast sync.Map

// stackWebhook redeploys a stack from outside (a Git host after a push, a
// CI job): POST /api/docker/hooks/<stack>?token=<secret>, or the
// X-Strata-Token header, or a GitHub/Gitea signature of the body
// (X-Hub-Signature-256). An unknown stack and a wrong secret answer the same.
func (s *Server) stackWebhook(r *http.Request) (any, error) {
	name := r.PathValue("name")
	denied := notFound("not found")
	if docker.ValidStack(name) != nil {
		return nil, denied
	}
	m := docker.ReadMeta(name)
	if m.Source == nil || m.Source.Webhook == "" {
		return nil, denied
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	token := firstNonEmpty(r.Header.Get("X-Strata-Token"), r.URL.Query().Get("token"))
	if !docker.WebhookAllowed(m.Source.Webhook, token, r.Header.Get("X-Hub-Signature-256"), body) {
		return nil, denied
	}
	if last, ok := webhookLast.Load(name); ok && time.Since(last.(time.Time)) < 10*time.Second {
		return nil, &Error{Status: http.StatusTooManyRequests, Msg: "too many requests"}
	}
	if dockerMoving.Load() {
		return nil, errDockerMoving
	}
	webhookLast.Store(name, time.Now())
	s.store.Log("info", "docker", "", fmt.Sprintf("Stack %s: %s", name, "webhook"))
	j := s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, "webhook"), "", func(ctx context.Context, j *jobs.Job) error {
		return s.refreshStackSource(ctx, name, true, j)
	})
	return map[string]string{"job": j.ID}, nil
}

// dockerStacksLoop runs the automatic updates and source pulls of the
// stacks at their schedule (checked every minute).
func (s *Server) dockerStacksLoop() {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-s.loopStop:
			return
		case now := <-t.C:
			if dockerMoving.Load() || s.dockerDormant() || !docker.Available() {
				continue
			}
			for _, name := range docker.StackNames() {
				m := docker.ReadMeta(name)
				if m.Source != nil && m.Source.AutoPull != "" && cronMatch(m.Source.AutoPull, now) {
					s.jobs.Start("stack", fmt.Sprintf("Stack %s: %s", name, "pull source"), "", func(ctx context.Context, j *jobs.Job) error {
						return s.refreshStackSource(ctx, name, false, j)
					})
				}
				if m.AutoUpdate != nil && cronMatch(m.AutoUpdate.Cron, now) {
					s.jobs.Start("stack", "Automatic update of stack "+name, "", func(ctx context.Context, j *jobs.Job) error {
						return s.autoUpdateStack(ctx, name, j)
					})
				}
			}
		}
	}
}

func cronMatch(expr string, t time.Time) bool {
	c, err := scheduler.ParseCron(expr)
	return err == nil && c.Match(t)
}

// autoUpdateStack checks the images of a stack and updates it (or only
// notifies). updateStack rolls back to the previous images when the
// containers do not come back running and healthy.
func (s *Server) autoUpdateStack(ctx context.Context, name string, j *jobs.Job) error {
	m := docker.ReadMeta(name)
	if m.AutoUpdate == nil {
		return nil
	}
	if !dockerUpdating.TryLock() {
		j.Logf("Another update is running: skipped")
		return nil
	}
	defer dockerUpdating.Unlock()
	ids, _, err := s.stackContainers(ctx, name)
	if err != nil {
		return err
	}
	digests := map[string][2]string{}
	var avail []string
	for _, id := range ids {
		if cu := s.checkContainer(ctx, id, digests); cu.Status == updAvailable {
			avail = append(avail, cu.Image+"@"+cu.Remote)
		}
	}
	slices.Sort(avail)
	result := "current"
	defer func() {
		_ = docker.UpdateMeta(name, func(m *docker.StackMeta) error {
			if m.AutoUpdate != nil {
				m.AutoUpdate.Last, m.AutoUpdate.Result = time.Now(), result
			}
			return nil
		})
	}()
	if len(avail) == 0 {
		j.Logf("%s is up to date", name)
		return nil
	}
	key := "available:" + strings.Join(avail, ",")
	if m.AutoUpdate.NotifyOnly {
		result = key
		if m.AutoUpdate.Result != key {
			msg := fmt.Sprintf("An update is available for stack %s", name)
			s.store.Log("info", "docker", "", msg)
			s.notify("info", "Container updates available", msg)
		}
		return nil
	}
	if err := s.updateStack(ctx, name, j); err != nil {
		result = "failed"
		msg := fmt.Sprintf("Automatic update of stack %s failed, previous images restored", name)
		s.notify("warning", "Automatic update failed", msg)
		return err
	}
	result = "updated"
	return nil
}
