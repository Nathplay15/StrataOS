package agent

// The NAS sees this computer's backup (Backup → Computers on the NAS): the
// app reports where it stands every few minutes and after each run, and
// fetches in the answer the files an administrator asked to restore here
// from the NAS. They are put back where they were, next to the current
// file when there is one (nothing is overwritten), like a restore from the
// window.

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"strataos-sync/internal/api"
	"strataos-sync/internal/backup"
)

// reportEvery: time between two reports (and fetches of restores).
var reportEvery = 5 * time.Minute

// backupReport is what the NAS gets (POST /api/sync/backup-report).
type backupReport struct {
	Name    string    `json:"name"`
	App     string    `json:"app"`
	Dest    string    `json:"dest"`
	Folders []string  `json:"folders"`
	Enabled bool      `json:"enabled"`
	Paused  bool      `json:"paused"`
	LastRun time.Time `json:"lastRun,omitzero"`
	LastOK  time.Time `json:"lastOk,omitzero"`
	Error   string    `json:"error,omitempty"`
	Files   int       `json:"files"`
	Bytes   int64     `json:"bytes"`
	Restore bool      `json:"restore"` // restores asked from the NAS are done
}

// nasRestore is a restore asked from the NAS.
type nasRestore struct {
	ID   string `json:"id"`
	Path string `json:"path"` // the copy on the NAS, inside the backup's folder
}

func makeReport(name, version string, cfg backup.Config, st backup.Status) backupReport {
	r := backupReport{Name: name, App: version, Dest: cfg.Dest, Folders: []string{}, Enabled: cfg.Enabled, Paused: cfg.Paused,
		LastRun: st.LastRun, LastOK: st.LastOK, Error: st.Error, Files: st.Files, Bytes: st.Bytes, Restore: true}
	for _, f := range cfg.Folders {
		r.Folders = append(r.Folders, f.Name)
	}
	return r
}

// nasRestoreTarget finds the backed-up folder and the path inside it of a
// copy on the NAS (<dest>/<folder name>/<rel>).
func nasRestoreTarget(cfg backup.Config, nasPath string) (backup.Folder, string, bool) {
	p := path.Clean(nasPath)
	if cfg.Dest == "" || !strings.HasPrefix(p, cfg.Dest+"/") {
		return backup.Folder{}, "", false
	}
	rel := strings.TrimPrefix(p, cfg.Dest+"/")
	name, inside, _ := strings.Cut(rel, "/")
	if name == backup.HistoryDir {
		return backup.Folder{}, "", false
	}
	for _, f := range cfg.Folders {
		if f.Name == name {
			return f, inside, true
		}
	}
	return backup.Folder{}, "", false
}

// runReports reports the backup of an account to its NAS until ctx ends.
func (a *Agent) runReports(ctx context.Context, x *account) {
	wait := backupFirstWait / 2
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.backupOf(x).reported:
		case <-time.After(wait):
		}
		wait = a.reportOnce(ctx, x)
	}
}

// reportOnce sends one report and starts the restores it brings back.
func (a *Agent) reportOnce(ctx context.Context, x *account) time.Duration {
	cfg := x.app.Config()
	c := x.app.Client()
	if cfg.Backup == nil || cfg.Backup.Dest == "" || c == nil {
		return reportEvery
	}
	b := a.backupOf(x)
	rep := makeReport(computerName(cfg), a.Version, *cfg.Backup, b.runner.Status())
	var out struct {
		Restores []nasRestore `json:"restores"`
	}
	cctx, cancel := context.WithTimeout(ctx, time.Minute)
	err := c.Call(cctx, "POST", "/api/sync/backup-report", nil, rep, &out)
	cancel()
	var he *api.Error
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusMethodNotAllowed) {
		return 6 * time.Hour // a NAS older than StrataOS 0.19.1
	}
	if err != nil {
		return reportEvery
	}
	for _, r := range out.Restores {
		b.mu.Lock()
		if b.handled == nil {
			b.handled = map[string]bool{}
		}
		seen := b.handled[r.ID]
		b.handled[r.ID] = true
		b.mu.Unlock()
		if !seen {
			go a.restoreFromNAS(ctx, x, r)
		}
	}
	return reportEvery
}

// restoreFromNAS does a restore asked from the NAS and answers it.
func (a *Agent) restoreFromNAS(ctx context.Context, x *account, r nasRestore) {
	answer := func(ok bool, msg string) {
		if c := x.app.Client(); c != nil {
			cctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			_ = c.Call(cctx, "POST", "/api/sync/backup-restores/"+r.ID, nil, map[string]any{"ok": ok, "message": msg}, nil)
		}
	}
	cfg := x.app.Config().Backup
	if cfg == nil {
		answer(false, a.T("backup.none"))
		return
	}
	f, rel, ok := nasRestoreTarget(*cfg, r.Path)
	if !ok {
		answer(false, a.T("backup.none"))
		return
	}
	res, err := a.restore(ctx, x, restoreReq{Folder: f.ID, Paths: []string{rel}, IfExists: "keep"})
	if err != nil {
		answer(false, a.message(err))
		return
	}
	id, _ := res.(map[string]any)["transfer"].(string)
	a.xfers.mu.Lock()
	tr := a.xfers.list[id]
	a.xfers.mu.Unlock()
	if tr == nil {
		answer(false, "transfer not found")
		return
	}
	select {
	case <-tr.finished:
	case <-ctx.Done():
		return // the app stops: asked again at the next start
	}
	a.xfers.mu.Lock()
	state, msg, local := tr.State, tr.Error, tr.Local
	a.xfers.mu.Unlock()
	if state != "done" {
		answer(false, msg)
		return
	}
	answer(true, "")
	if !x.app.Config().NoNotify {
		a.events.add(Event{Kind: "notify", Account: x.id, Title: a.T("backup.fromnas"), Body: local, Page: "computer"})
	}
}
