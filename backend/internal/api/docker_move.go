package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"strataos/internal/confbackup"
	"strataos/internal/docker"
	"strataos/internal/jobs"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// Moving Docker's data to another volume (Docker › Settings, App Center
// settings): Docker's folder (images, containers, volumes) and the data
// folders of the App Center apps. A job stops the apps and Docker, copies
// and checks everything (rsync, then a checksum dry run that must list
// nothing), switches daemon.json's data-root and the stacks' folders,
// starts Docker and the apps that ran, and checks they run again. Any
// failure puts everything back as it was. The old copy stays, renamed,
// until deleted from the page (password asked again).

// dockerMoving is set during a move: the other Docker and App Center
// actions are refused meanwhile, and Docker is not woken up.
var dockerMoving atomic.Bool

// dockerOldDeleting is set while the old copy is deleted.
var dockerOldDeleting atomic.Bool

var errDockerMoving = &Error{Status: http.StatusConflict, Msg: "Docker's data is being moved to another volume: wait for the end of the move"}

// dockerMoveJournal records a move in progress: when StrataOS stops in the
// middle (power cut, restart), the next start puts everything back.
func (s *Server) dockerMoveJournal() string { return filepath.Join(s.dataDir, "docker-move.json") }

// Test seams: the system side of a move.
var (
	dockerSystemctl = func(args ...string) error {
		out, err := sys.Run("systemctl", args...)
		if err != nil {
			return fmt.Errorf("systemctl %s: %s %v", strings.Join(args, " "), strings.TrimSpace(out), err)
		}
		return nil
	}
	dockerDiskUsage    = docker.DiskUsage
	dockerProbeOverlay = docker.ProbeOverlay
	dockerFreeSpace    = freeSpace
	dockerIsInstalled  = dockerInstalled
	// dockerSystemRoot is Docker's folder on the system disk (a move back
	// to the system disk puts it there).
	dockerSystemRoot = docker.DefaultDataRoot
	// dockerAppsDefault is where the apps' folders go on a move back to the
	// system disk: where new apps go when no volume is chosen.
	dockerAppsDefault = (*Server).defaultAppDataRoot
)

// dockerVolumeView is a volume Docker's data may go to.
type dockerVolumeView struct {
	Path string `json:"path"`
	Name string `json:"name"`
	FS   string `json:"fs,omitempty"`
	Free int64  `json:"free"`
}

// dockerVolumes are the data volumes (not USB disks) and ZFS pools mounted.
func (s *Server) dockerVolumes() []dockerVolumeView {
	out := []dockerVolumeView{}
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if !v.USB && v.MountPoint != "" && filepath.Dir(v.MountPoint) == storage.MountRoot {
				out = append(out, dockerVolumeView{Path: v.MountPoint, Name: v.Name, FS: v.FSType})
			}
		}
	})
	if storage.ZFSAvailable() {
		if pools, err := storage.ListZPools(false); err == nil {
			for _, p := range pools {
				out = append(out, dockerVolumeView{Path: storage.MountRoot + "/" + p.Name, Name: p.Name, FS: "zfs"})
			}
		}
	}
	mounted := out[:0]
	for _, v := range out {
		if storage.IsMountpoint(v.Path) {
			v.Free = dockerFreeSpace(v.Path)
			mounted = append(mounted, v)
		}
	}
	return mounted
}

// stackEnvs are the .env files of the stacks, by stack name.
func stackEnvs() map[string]string {
	out := map[string]string{}
	for _, n := range docker.StackNames() {
		b, _ := os.ReadFile(filepath.Join(docker.StacksDir, n, ".env"))
		out[n] = string(b)
	}
	return out
}

// dockerDataVolume is the volume holding Docker's folder ("" for the system disk).
func dockerDataVolume(root string, vols []dockerVolumeView) string {
	for _, v := range vols {
		if root == v.Path || strings.HasPrefix(root, v.Path+"/") {
			return v.Path
		}
	}
	return ""
}

// dockerMovePlan is everything a move does, and what it needs to undo it
// (it is also the journal).
type dockerMovePlan struct {
	Volume string `json:"volume"` // "" with System
	// System: back to the system disk (0.25): Docker's folder to
	// /var/lib/docker, the apps' folders to AppsVolume.
	System bool               `json:"system,omitempty"`
	From   string             `json:"from"` // Docker's folder now
	To     string             `json:"to"`   // "" when it stays (already on the volume)
	Driver string             `json:"driver,omitempty"`
	Apps   []docker.AppFolder `json:"apps"`
	// Size, Need, Free: what moves to the volume (the system disk with
	// System) and its room.
	Size int64 `json:"size"`
	Need int64 `json:"need"`
	Free int64 `json:"free"`
	// With System, when the apps' folders go to a data volume: that volume
	// ("" = the system disk, counted above) and its room.
	AppsVolume string `json:"appsVolume,omitempty"`
	AppsSize   int64  `json:"appsSize,omitempty"`
	AppsNeed   int64  `json:"appsNeed,omitempty"`
	AppsFree   int64  `json:"appsFree,omitempty"`
	Estimate   int64  `json:"estimate"` // seconds the apps stay stopped
	// Stacks: the stacks whose containers stop during the move.
	Stacks []string `json:"stacks"`
	// Others: the other running containers that stop (Docker moves).
	Others int `json:"others"`
	// Backups: backup tasks that copy a folder that moves (to point at the
	// new place afterwards).
	Backups []string `json:"backups,omitempty"`

	// Filled by the job.
	Phase         string                       `json:"phase,omitempty"` // copy | switched
	DaemonOld     []byte                       `json:"daemonOld,omitempty"`
	DaemonExisted bool                         `json:"daemonExisted,omitempty"`
	DropInOld     []byte                       `json:"dropInOld,omitempty"`
	StackFiles    map[string]map[string]string `json:"stackFiles,omitempty"` // stack → file → content before
	RunningStacks []string                     `json:"runningStacks,omitempty"`
	Containers    []string                     `json:"containers,omitempty"` // other running containers
	WasRunning    bool                         `json:"wasRunning,omitempty"`
	OldRoot       string                       `json:"oldRoot,omitempty"`
	OldApps       map[string]string            `json:"oldApps,omitempty"` // from → old copy
}

// moves are the folders that change place, old → new.
func (p *dockerMovePlan) moves() map[string]string {
	m := map[string]string{}
	for _, a := range p.Apps {
		m[a.From] = a.To
	}
	return m
}

// dockerBusy says why a move cannot start now ("" when it can): another
// Docker or App Center job, or a backup of the folders that move.
func (s *Server) dockerBusy(folders []string) string {
	for _, j := range s.jobs.List() {
		if j.Status != jobs.Running {
			continue
		}
		switch j.Type {
		case "app", "stack", "docker", "uninstall", "restore", "sysbackup":
			return "wait for the end of this task: " + j.Title
		case "install":
			if strings.Contains(j.Title, "Docker") {
				return "wait for the end of this task: " + j.Title
			}
		}
	}
	var tasks []store.BackupTask
	s.store.Read(func(st *store.State) {
		for _, b := range st.Backups {
			tasks = append(tasks, *b)
		}
	})
	for _, t := range tasks {
		if s.runningJob("backup-"+t.ID) == "" {
			continue
		}
		if overlaps(t.Sources, folders) {
			return "the backup " + t.Name + " is copying these folders: wait for its end"
		}
	}
	return ""
}

// overlaps tells whether a folder of a is inside one of b or holds one.
func overlaps(a, b []string) bool {
	for _, x := range a {
		x = filepath.Clean(x)
		for _, y := range b {
			y = filepath.Clean(y)
			if x == y || strings.HasPrefix(x, y+"/") || strings.HasPrefix(y, x+"/") {
				return true
			}
		}
	}
	return false
}

// planDockerMove checks a move to volume and returns its plan: refused
// (with a plain reason) when the volume is not a data volume, everything is
// already there, Docker keeps its images in a way a copy would break, a
// target folder exists, the volume is too small, or something is busy.
func (s *Server) planDockerMove(ctx context.Context, volume string) (*dockerMovePlan, error) {
	if !dockerIsInstalled() {
		return nil, badRequest("Docker is not installed")
	}
	vols := s.dockerVolumes()
	system := volume == docker.SystemTarget
	// vol: where Docker's folder goes ("" = the system disk); appsTo: where
	// the apps' folders go ("" = /srv/strata/apps on the system disk).
	var vol, appsTo string
	if system {
		appsTo = dockerAppsDefault(s)
	} else {
		vol = filepath.Clean(volume)
		if volume == "" || !slices.ContainsFunc(vols, func(v dockerVolumeView) bool { return v.Path == vol }) {
			return nil, badRequest("choose a mounted data volume")
		}
		appsTo = vol
	}
	freeOf := func(path string) int64 {
		if i := slices.IndexFunc(vols, func(v dockerVolumeView) bool { return v.Path == path }); i >= 0 {
			return vols[i].Free
		}
		return dockerFreeSpace(path)
	}
	daemon, _, err := docker.ReadDaemonConfig()
	if err != nil {
		return nil, err
	}
	if docker.ContainerdImages(daemon) {
		return nil, badRequest("Docker keeps its images with containerd here: they cannot be moved with its folder")
	}
	p := &dockerMovePlan{Volume: vol, System: system, From: docker.DataRoot()}
	switch {
	case system && p.From != dockerSystemRoot:
		p.To = dockerSystemRoot
	case !system && dockerDataVolume(p.From, vols) != vol:
		p.To = filepath.Join(vol, docker.DataFolder)
	}
	if system && p.To == "" {
		return nil, badRequest("Docker's data is already on the system disk")
	}
	if p.To != "" {
		p.Driver = docker.RootDriver(p.From)
		if !docker.MovableDriver(p.Driver) {
			return nil, badRequest(fmt.Sprintf("Docker keeps its images with the %s driver here: they cannot be copied to another volume", p.Driver))
		}
		// An empty folder (left by a package or a previous move) is fine.
		if !docker.EmptyOrMissing(p.To) {
			if system {
				return nil, &Error{Status: http.StatusConflict, Msg: "the system disk already has a Docker folder (" + p.To + "): move or delete it first"}
			}
			return nil, &Error{Status: http.StatusConflict, Msg: "that volume already has a Docker folder (" + p.To + "): move or delete it first"}
		}
	}
	isVol := func(x string) bool {
		return slices.ContainsFunc(vols, func(v dockerVolumeView) bool { return v.Path == x })
	}
	for _, a := range docker.PlanAppFolders(stackEnvs(), appsTo, isVol) {
		if fi, err := os.Stat(a.From); err != nil || !fi.IsDir() {
			continue // not made yet: nothing to move
		}
		if !docker.EmptyOrMissing(a.To) {
			return nil, &Error{Status: http.StatusConflict, Msg: "that volume already has a folder " + a.To + ": move or delete it first"}
		}
		p.Apps = append(p.Apps, a)
	}
	if p.To == "" && len(p.Apps) == 0 {
		return nil, badRequest("Docker's data and the apps' are already on this volume")
	}
	if len(p.Apps) > 0 && !dockerAnswers() {
		return nil, badRequest("Docker is not running: start it first, so that the apps can be stopped and started again")
	}
	folders := []string{}
	if p.To != "" {
		folders = append(folders, p.From)
	}
	for _, a := range p.Apps {
		folders = append(folders, a.From)
	}
	targets := []string{}
	if p.To != "" {
		targets = append(targets, p.To)
	}
	for _, a := range p.Apps {
		targets = append(targets, a.To)
	}
	if why := s.dockerBusy(append(slices.Clone(folders), targets...)); why != "" {
		return nil, &Error{Status: http.StatusConflict, Msg: why}
	}
	var rootSize, appsSize int64
	if p.To != "" {
		if rootSize, err = dockerDiskUsage(p.From); err != nil {
			return nil, err
		}
	}
	for _, a := range p.Apps {
		n, err := dockerDiskUsage(a.From)
		if err != nil {
			return nil, err
		}
		appsSize += n
	}
	switch {
	case !system:
		p.Size, p.Free = rootSize+appsSize, freeOf(vol)
	case appsTo == "":
		// Docker's folder and the apps' all go to the system disk.
		p.Size, p.Free = rootSize+appsSize, dockerFreeSpace(filepath.Dir(dockerSystemRoot))
	default:
		p.Size, p.Free = rootSize, dockerFreeSpace(filepath.Dir(dockerSystemRoot))
		if len(p.Apps) > 0 {
			p.AppsVolume, p.AppsSize, p.AppsFree = appsTo, appsSize, freeOf(appsTo)
			p.AppsNeed = docker.RoomNeeded(appsSize)
		}
	}
	p.Need = docker.RoomNeeded(p.Size)
	room := docker.MoveRoom
	if system {
		room = docker.MoveRoomSystem
	}
	if err := room(p.Size, p.Free); err != nil {
		return nil, &Error{Status: http.StatusInsufficientStorage, Msg: err.Error()}
	}
	if p.AppsNeed > 0 {
		if err := docker.MoveRoom(p.AppsSize, p.AppsFree); err != nil {
			return nil, &Error{Status: http.StatusInsufficientStorage, Msg: err.Error()}
		}
	}
	if !system && p.To != "" && (p.Driver == "overlay2" || p.Driver == "") {
		if err := dockerProbeOverlay(vol); err != nil {
			return nil, badRequest(err.Error())
		}
	}
	p.Estimate = int64(docker.MoveEstimate(rootSize+appsSize) / time.Second)
	// The apps that stop: the running stacks (all of them when Docker
	// itself moves, else those whose folders move) and other containers.
	changed := map[string]bool{}
	for _, a := range p.Apps {
		for _, n := range a.Stacks {
			changed[n] = true
		}
	}
	if dockerAnswers() {
		list, _ := s.runningContainers(ctx)
		seen := map[string]bool{}
		for _, c := range list {
			pr := c.Labels["com.docker.compose.project"]
			switch {
			case pr != "" && slices.Contains(docker.StackNames(), pr):
				if (p.To != "" || changed[pr]) && !seen[pr] {
					seen[pr] = true
					p.Stacks = append(p.Stacks, pr)
				}
			case p.To != "":
				p.Others++
			}
		}
	}
	sort.Strings(p.Stacks)
	s.store.Read(func(st *store.State) {
		for _, b := range st.Backups {
			if overlaps(b.Sources, folders) {
				p.Backups = append(p.Backups, b.Name)
			}
		}
	})
	return p, nil
}

func (s *Server) writeDockerJournal(p *dockerMovePlan) {
	b, err := json.Marshal(p)
	if err == nil {
		err = os.WriteFile(s.dockerMoveJournal(), b, 0o600)
	}
	if err != nil {
		slog.Warn("docker move journal", "err", err)
	}
}

// dockerStop stops Docker (its socket too, or a request would start it).
func dockerStop() error {
	if err := dockerSystemctl("stop", "docker.socket", "docker.service"); err != nil {
		return err
	}
	for i := 0; i < 30 && dockerAnswers(); i++ {
		time.Sleep(time.Second)
	}
	if dockerAnswers() {
		return errors.New("Docker did not stop")
	}
	return nil
}

// dockerStart starts Docker and waits until it answers.
func (s *Server) dockerStart(ctx context.Context) error {
	if err := dockerSystemctl("start", "docker.socket", "docker.service"); err != nil {
		return err
	}
	for i := 0; i < 120 && !dockerAnswers(); i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if !dockerAnswers() {
		return errors.New("Docker did not start")
	}
	return nil
}

type movedContainer struct {
	ID     string            `json:"Id"`
	Labels map[string]string `json:"Labels"`
}

// runningContainers lists the running containers.
func (s *Server) runningContainers(ctx context.Context) ([]movedContainer, error) {
	var list []movedContainer
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := s.docker.Call(c, "GET", "/containers/json", nil, nil, &list)
	return list, err
}

// dockerMoveRun is the job of a move.
func (s *Server) dockerMoveRun(ctx context.Context, p *dockerMovePlan, j *jobs.Job) (err error) {
	// Started from now on: nothing may stop it half-way.
	j.SetCancellable(false, "Docker's data is being moved: stopping now would leave it half-way")
	p.WasRunning = dockerAnswers()
	p.DaemonOld, p.DaemonExisted, err = docker.ReadDaemonConfig()
	if err != nil {
		return err
	}
	p.DropInOld = docker.ReadDataDropIn()
	p.StackFiles = map[string]map[string]string{}
	changed := map[string]bool{}
	for _, a := range p.Apps {
		for _, n := range a.Stacks {
			changed[n] = true
		}
	}
	for n := range changed {
		files := map[string]string{}
		for _, f := range docker.StackFiles {
			if b, err := os.ReadFile(filepath.Join(docker.StacksDir, n, f)); err == nil {
				files[f] = string(b)
			}
		}
		p.StackFiles[n] = files
	}

	// 1. Stop the apps, then Docker (when its folder moves).
	if p.WasRunning {
		list, err := s.runningContainers(ctx)
		if err != nil {
			return fmt.Errorf("list the containers: %v", err)
		}
		stacks := docker.StackNames()
		running := map[string]bool{}
		p.Containers, p.RunningStacks = nil, nil
		for _, c := range list {
			if pr := c.Labels["com.docker.compose.project"]; pr != "" && slices.Contains(stacks, pr) {
				running[pr] = true
			} else if p.To != "" {
				p.Containers = append(p.Containers, c.ID)
			}
		}
		for n := range running {
			if p.To != "" || changed[n] {
				p.RunningStacks = append(p.RunningStacks, n)
			}
		}
		sort.Strings(p.RunningStacks)
		s.writeDockerJournal(p)
		j.SetProgress(2)
		for _, n := range stacks {
			// Containers of stacks whose folders move are made again from
			// the new folders; the others are only stopped.
			switch {
			case changed[n]:
				j.Logf("stopping %s", n)
				if err := docker.ComposeDown(ctx, n); err != nil {
					s.dockerMoveUndo(p, j)
					return fmt.Errorf("stop %s: %v", n, err)
				}
			case running[n] && p.To != "":
				j.Logf("stopping %s", n)
				if err := docker.ComposeStop(ctx, n); err != nil {
					s.dockerMoveUndo(p, j)
					return fmt.Errorf("stop %s: %v", n, err)
				}
			}
		}
		if p.To != "" {
			for _, id := range p.Containers {
				c, cancel := context.WithTimeout(ctx, 90*time.Second)
				_ = s.docker.Call(c, "POST", "/containers/"+id+"/stop", nil, nil, nil)
				cancel()
			}
			j.Logf("stopping Docker")
			if err := dockerStop(); err != nil {
				s.dockerMoveUndo(p, j)
				return err
			}
		}
	}
	p.Phase = "copy"
	s.writeDockerJournal(p)
	j.SetProgress(5)

	// 2. Copy and check.
	type item struct{ from, to string }
	var items []item
	if p.To != "" {
		items = append(items, item{p.From, p.To})
	}
	for _, a := range p.Apps {
		items = append(items, item{a.From, a.To})
	}
	for i, it := range items {
		if err := ctx.Err(); err != nil {
			s.dockerMoveUndo(p, j)
			return err
		}
		if err := docker.CopyVerified(ctx, it.from, docker.MovingName(it.to), j.Logf); err != nil {
			s.dockerMoveUndo(p, j)
			return err
		}
		j.SetProgress(5 + float64(i+1)*80/float64(len(items)))
	}

	// 3. Switch to the copies.
	p.Phase = "switched"
	now := time.Now()
	p.OldApps = map[string]string{}
	for _, a := range p.Apps {
		p.OldApps[a.From] = docker.FreeName(docker.OldAppName(a.From), now)
	}
	if p.To != "" {
		p.OldRoot = docker.FreeName(docker.OldRootName(p.From), now)
	}
	s.writeDockerJournal(p)
	if err := s.dockerMoveSwitch(p); err != nil {
		s.dockerMoveUndo(p, j)
		return err
	}
	if p.System {
		j.Logf("Docker's data is now on the system disk")
	} else {
		j.Logf("Docker's data is now in %s", p.Volume)
	}
	j.SetProgress(88)

	// 4. Start Docker and the apps that ran, and check they run.
	if p.WasRunning {
		if err := s.dockerMoveStart(ctx, p, j, true); err != nil {
			j.Logf("%v: putting everything back", err)
			s.dockerMoveUndo(p, j)
			return err
		}
	}

	// 5. Done: the old copies stay until deleted from the page.
	var old []string
	if p.OldRoot != "" {
		old = append(old, p.OldRoot)
	}
	for _, a := range p.Apps {
		old = append(old, p.OldApps[a.From])
	}
	if err := s.store.Update(func(st *store.State) error {
		st.DockerData.Volume = p.Volume
		st.DockerData.OldCopy = append(st.DockerData.OldCopy, old...)
		st.DockerData.MovedAt = time.Now().UTC()
		return nil
	}); err != nil {
		slog.Warn("docker move: saving the volume", "err", err)
	}
	_ = os.Remove(s.dockerMoveJournal())
	j.SetProgress(100)
	if len(old) > 0 {
		j.Logf("the old copy stays until you delete it: %s", strings.Join(old, ", "))
	}
	return nil
}

// dockerMoveSwitch puts the copies in place: the copies get their final
// names, the stacks name the new folders, the old folders are set aside,
// and daemon.json names Docker's new folder. Docker is stopped.
func (s *Server) dockerMoveSwitch(p *dockerMovePlan) error {
	for _, a := range p.Apps {
		if err := os.Rename(docker.MovingName(a.To), a.To); err != nil {
			return err
		}
	}
	if p.To != "" {
		if err := os.Rename(docker.MovingName(p.To), p.To); err != nil {
			return err
		}
	}
	moves := p.moves()
	for n, files := range p.StackFiles {
		for f, content := range files {
			if nc := docker.RewritePaths(content, moves); nc != content {
				if err := os.WriteFile(filepath.Join(docker.StacksDir, n, f), []byte(nc), 0o600); err != nil {
					return err
				}
			}
		}
	}
	for _, a := range p.Apps {
		old := p.OldApps[a.From]
		if err := os.MkdirAll(filepath.Dir(old), 0o700); err != nil {
			return err
		}
		if err := os.Rename(a.From, old); err != nil {
			return fmt.Errorf("the old folder %s could not be set aside: %v", a.From, err)
		}
	}
	if p.To != "" {
		content, err := docker.WithDataRoot(p.DaemonOld, p.To, p.Driver)
		if err != nil {
			return err
		}
		if err := docker.WriteDaemonConfig(content); err != nil {
			return err
		}
		// Docker waits for the volume holding its folder; on the system
		// disk it waits for nothing.
		var dropIn []byte
		if !p.System {
			dropIn = []byte(docker.DataDropInText(p.Volume))
		}
		if err := docker.WriteDataDropIn(dropIn); err != nil {
			return err
		}
		if err := os.Rename(p.From, p.OldRoot); err != nil {
			return fmt.Errorf("the old Docker folder could not be set aside: %v", err)
		}
	}
	return nil
}

// dockerMoveStart starts Docker and the apps that ran before the move,
// and (check) waits until they all run again.
func (s *Server) dockerMoveStart(ctx context.Context, p *dockerMovePlan, j *jobs.Job, check bool) error {
	j.Logf("starting Docker")
	if err := s.dockerStart(ctx); err != nil {
		return err
	}
	if check && p.To != "" {
		var info struct{ DockerRootDir string }
		if err := s.docker.Call(ctx, "GET", "/info", nil, nil, &info); err != nil {
			return err
		}
		if filepath.Clean(info.DockerRootDir) != p.To {
			return fmt.Errorf("Docker uses %s instead of %s", info.DockerRootDir, p.To)
		}
	}
	var errs []string
	for _, n := range p.RunningStacks {
		j.Logf("starting %s", n)
		if err := docker.ComposeUp(ctx, n); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", n, err))
		}
	}
	for _, id := range p.Containers {
		c, cancel := context.WithTimeout(ctx, 60*time.Second)
		err := s.docker.Call(c, "POST", "/containers/"+id+"/start", nil, nil, nil)
		cancel()
		if err != nil && !strings.Contains(err.Error(), "already started") {
			errs = append(errs, fmt.Sprintf("container %.12s: %v", id, err))
		}
	}
	if !check {
		return nil
	}
	if len(errs) > 0 {
		return fmt.Errorf("the apps did not start again: %s", strings.Join(errs, "; "))
	}
	// They must still run a little later (an app failing on its folders
	// stops at once).
	deadline := time.Now().Add(3 * time.Minute)
	for {
		var down []string
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
		for _, n := range p.RunningStacks {
			if !docker.StackRunning(ctx, n) {
				down = append(down, n)
			}
		}
		for _, id := range p.Containers {
			var c struct{ State struct{ Running bool } }
			if err := s.docker.Call(ctx, "GET", "/containers/"+id+"/json", nil, nil, &c); err != nil || !c.State.Running {
				down = append(down, id[:min(12, len(id))])
			}
		}
		if len(down) == 0 {
			j.Logf("the apps run again")
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("these apps did not start again: %s", strings.Join(down, ", "))
		}
	}
}

// dockerMoveUndo puts everything back as before the move (whatever step
// it reached) and starts Docker and the apps again as they were.
func (s *Server) dockerMoveUndo(p *dockerMovePlan, j *jobs.Job) {
	logf := func(f string, a ...any) {
		if j != nil {
			j.Logf(f, a...)
		}
		slog.Info("docker move: " + fmt.Sprintf(f, a...))
	}
	logf("putting Docker's data back in its place")
	if p.Phase == "switched" {
		if dockerAnswers() {
			// The containers made on the new folders go: made again on
			// the old ones below.
			for n := range p.StackFiles {
				_ = docker.ComposeDown(context.Background(), n)
			}
			if p.To != "" {
				_ = dockerStop()
			}
		}
		if p.To != "" {
			if err := docker.WriteDaemonConfig(daemonContent(p)); err != nil {
				logf("daemon.json: %v", err)
			}
			if err := docker.WriteDataDropIn(p.DropInOld); err != nil {
				logf("daemon.json: %v", err)
			}
			if _, err := os.Lstat(p.From); err != nil && p.OldRoot != "" {
				if err := os.Rename(p.OldRoot, p.From); err != nil {
					logf("%s: %v", p.From, err)
				}
			}
		}
		for n, files := range p.StackFiles {
			for f, content := range files {
				if err := os.WriteFile(filepath.Join(docker.StacksDir, n, f), []byte(content), 0o600); err != nil {
					logf("%s: %v", n, err)
				}
			}
		}
		for _, a := range p.Apps {
			if old := p.OldApps[a.From]; old != "" {
				if _, err := os.Lstat(a.From); err != nil {
					_ = os.MkdirAll(filepath.Dir(a.From), 0o755)
					if err := os.Rename(old, a.From); err != nil && !errors.Is(err, os.ErrNotExist) {
						logf("%s: %v", a.From, err)
					}
					// An empty .strata-apps.old folder goes.
					_ = os.Remove(filepath.Dir(old))
				}
			}
		}
	}
	// The copies are removed, only once the originals are back.
	ok := func(x string) bool { _, err := os.Lstat(x); return err == nil }
	if p.To != "" && ok(p.From) {
		_ = os.RemoveAll(docker.MovingName(p.To))
		if p.Phase == "switched" {
			_ = os.RemoveAll(p.To)
		}
	}
	for _, a := range p.Apps {
		if ok(a.From) {
			_ = os.RemoveAll(docker.MovingName(a.To))
			if p.Phase == "switched" {
				_ = os.RemoveAll(a.To)
			}
		}
	}
	if p.WasRunning {
		p2 := *p
		if err := s.dockerMoveStart(context.Background(), &p2, j, false); err != nil {
			logf("%v", err)
		}
	}
	_ = os.Remove(s.dockerMoveJournal())
}

// daemonContent is daemon.json as it was before the move (nil: no file).
func daemonContent(p *dockerMovePlan) []byte {
	if !p.DaemonExisted {
		return nil
	}
	if p.DaemonOld == nil {
		return []byte{}
	}
	return p.DaemonOld
}

// dockerMoveRecover puts back a move StrataOS stopped in the middle of.
func (s *Server) dockerMoveRecover() {
	b, err := os.ReadFile(s.dockerMoveJournal())
	if err != nil {
		return
	}
	var p dockerMovePlan
	if err := json.Unmarshal(b, &p); err != nil {
		_ = os.Remove(s.dockerMoveJournal())
		return
	}
	if !dockerMoving.CompareAndSwap(false, true) {
		return
	}
	s.store.Log("warning", "docker", "", "A move of Docker's data was cut short: putting everything back")
	s.jobs.Start("docker", "Put back Docker's data after an interrupted move", "", func(ctx context.Context, j *jobs.Job) error {
		defer dockerMoving.Store(false)
		s.dockerMoveUndo(&p, j)
		return nil
	})
}

// oldCopySizes caches the size of the old copies (du is slow on big folders).
var oldCopySizes sync.Map // path → int64

func oldCopySize(p string) int64 {
	if v, ok := oldCopySizes.Load(p); ok {
		return v.(int64)
	}
	n, err := dockerDiskUsage(p)
	if err != nil {
		return 0
	}
	oldCopySizes.Store(p, n)
	return n
}

type dockerOldCopy struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func (s *Server) dockerMoveRoutes() {
	go s.dockerMoveRecover()

	// Where Docker's data and the apps' are, the volumes they may go to,
	// and the old copy left by a move.
	s.admin("GET /api/docker/data", func(r *http.Request) (any, error) {
		var d store.DockerData
		s.store.Read(func(st *store.State) { d = st.DockerData })
		vols := s.dockerVolumes()
		root := docker.DataRoot()
		isVol := func(x string) bool {
			return slices.ContainsFunc(vols, func(v dockerVolumeView) bool { return v.Path == x })
		}
		// All the app folders: planned towards no volume.
		apps := []docker.AppFolder{}
		for _, a := range docker.PlanAppFolders(stackEnvs(), "\x00", isVol) {
			apps = append(apps, docker.AppFolder{From: a.From, Stacks: a.Stacks})
		}
		old := []dockerOldCopy{}
		for _, p := range d.OldCopy {
			old = append(old, dockerOldCopy{Path: p, Size: oldCopySize(p)})
		}
		return map[string]any{
			"installed":  dockerIsInstalled(),
			"root":       root,
			"rootVolume": dockerDataVolume(root, vols),
			"appsVolume": s.appDataRoot(),
			// A move back to the system disk: Docker's folder there, the
			// apps' to where new apps go when no volume is chosen.
			"systemRoot":        dockerSystemRoot,
			"systemFree":        dockerFreeSpace(filepath.Dir(dockerSystemRoot)),
			"defaultAppsVolume": dockerAppsDefault(s),
			"apps":              apps,
			"volumes":           vols,
			"oldCopy":           old,
			"moving":            dockerMoving.Load(),
			"deleting":          dockerOldDeleting.Load(),
			"movedAt":           d.MovedAt,
		}, nil
	})

	// What a move to a volume would do: the room it needs and has, how long
	// the apps stop, the apps stopped, the backups to update. Refused like
	// the move itself.
	s.admin("POST /api/docker/data/check", func(r *http.Request) (any, error) {
		var req struct {
			Volume string `json:"volume"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if dockerMoving.Load() {
			return nil, errDockerMoving
		}
		return s.planDockerMove(r.Context(), req.Volume)
	})

	// Moves Docker's data and the apps' to a volume (a job).
	s.admin("POST /api/docker/data/move", func(r *http.Request) (any, error) {
		var req struct {
			Volume string `json:"volume"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if dockerOldDeleting.Load() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the old copy is being deleted: wait for the end"}
		}
		if !dockerMoving.CompareAndSwap(false, true) {
			return nil, errDockerMoving
		}
		release := true
		defer func() {
			if release {
				dockerMoving.Store(false)
			}
		}()
		// No update of the apps meanwhile.
		if !dockerUpdating.TryLock() {
			return nil, &Error{Status: http.StatusConflict, Msg: "an update of the apps is running: wait for its end"}
		}
		p, err := s.planDockerMove(r.Context(), req.Volume)
		if err != nil {
			dockerUpdating.Unlock()
			return nil, err
		}
		release = false
		run := func(ctx context.Context, j *jobs.Job) error {
			defer dockerMoving.Store(false)
			defer dockerUpdating.Unlock()
			err := s.dockerMoveRun(ctx, p, j)
			switch {
			case err != nil && p.System:
				s.store.Log("warning", "docker", userOf(r), "Moving Docker's data back to the system disk failed; everything was put back: "+err.Error())
			case err != nil:
				s.store.Log("warning", "docker", userOf(r), "Moving Docker's data to "+p.Volume+" failed; everything was put back: "+err.Error())
			case p.System:
				s.store.Log("info", "docker", userOf(r), "Docker's data moved back to the system disk")
			default:
				s.store.Log("info", "docker", userOf(r), "Docker's data moved to "+p.Volume)
			}
			return err
		}
		if p.System {
			s.audit(r, "docker", "Moving Docker's data back to the system disk")
			return s.jobs.Start("docker", "Move Docker's data back to the system disk", userOf(r), run), nil
		}
		s.audit(r, "docker", "Moving Docker's data to "+p.Volume)
		return s.jobs.Start("docker", "Move Docker's data to "+p.Volume, userOf(r), run), nil
	})

	// Deletes the copy a move left in the previous place (password asked
	// again: the data is gone for good).
	s.admin("DELETE /api/docker/data/old-copy", func(r *http.Request) (any, error) {
		var req struct {
			Password string `json:"password"`
		}
		_ = decode(r, &req)
		if err := s.requireConfirm(r, req.Password); err != nil {
			return nil, err
		}
		var old []string
		s.store.Read(func(st *store.State) { old = slices.Clone(st.DockerData.OldCopy) })
		if len(old) == 0 {
			return nil, notFound("no old copy")
		}
		if dockerMoving.Load() {
			return nil, errDockerMoving
		}
		if !dockerOldDeleting.CompareAndSwap(false, true) {
			return nil, &Error{Status: http.StatusConflict, Msg: "the old copy is being deleted"}
		}
		s.audit(r, "docker", "Deleting the old copy of Docker's data ("+strings.Join(old, ", ")+")")
		return s.jobs.Start("docker", "Delete the old copy of Docker's data", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			defer dockerOldDeleting.Store(false)
			var failed []string
			for _, p := range old {
				if docker.OldCopyOK(p) {
					j.Logf("deleting %s", p)
					if err := os.RemoveAll(p); err != nil {
						failed = append(failed, p)
						continue
					}
				}
				oldCopySizes.Delete(p)
				_ = s.store.Update(func(st *store.State) error {
					st.DockerData.OldCopy = slices.DeleteFunc(st.DockerData.OldCopy, func(x string) bool { return x == p })
					return nil
				})
				// An empty .strata-apps.old folder goes too.
				if dir := filepath.Dir(p); strings.HasPrefix(filepath.Base(dir), docker.OldAppsFolder) {
					_ = os.Remove(dir)
				}
			}
			if len(failed) > 0 {
				return fmt.Errorf("could not delete %s", strings.Join(failed, ", "))
			}
			return nil
		}), nil
	})
}

// dockerData imports the volume of Docker's data: new apps go there, and
// so does Docker's folder when Docker is not installed yet (it is then
// made there at the install). Data already somewhere is never moved.
func (im *importer) dockerData() {
	d := im.p.full.DockerData
	if d == nil {
		return
	}
	im.each("dockerData", func(it confbackup.Item) error {
		return im.s.importDockerData(d.Volume, im.j.Logf)
	})
}

func (s *Server) importDockerData(vol string, logf func(string, ...any)) error {
	vol = filepath.Clean(vol)
	if !strings.HasPrefix(vol, storage.MountRoot+"/") || !pathOnVolumeFn(s, vol) {
		return fmt.Errorf("the volume %s is not mounted here", vol)
	}
	if err := s.store.Update(func(st *store.State) error { st.DockerData.Volume = vol; return nil }); err != nil {
		return err
	}
	cur, _, err := docker.ReadDaemonConfig()
	if err != nil {
		return err
	}
	if dockerIsInstalled() || docker.DataRootOf(cur) != docker.DefaultDataRoot {
		logf("docker: new apps go to %s; Docker's data stays in %s (Docker › Settings moves it)", vol, docker.DataRootOf(cur))
		return nil
	}
	content, err := docker.WithDataRoot(cur, filepath.Join(vol, docker.DataFolder), "")
	if err != nil {
		return err
	}
	if err := docker.WriteDaemonConfig(content); err != nil {
		return err
	}
	if err := docker.WriteDataDropIn([]byte(docker.DataDropInText(vol))); err != nil {
		return err
	}
	logf("docker: Docker's data will be kept in %s once Docker is installed", filepath.Join(vol, docker.DataFolder))
	return nil
}
