package agent

// The NAS sees this computer's backup (Backup → Computers on the NAS): the
// app reports where it stands every few minutes and after each run, and
// fetches in the answer the files an administrator asked to restore here
// from the NAS. They are put back where they were, next to the current
// file when there is one (nothing is overwritten), like a restore from the
// window. Since 0.21 the answer also brings the backup plan the
// administrator set for this computer (folders, schedule, versions,
// exclusions), the folder to back up to when the computer has none, and
// "back up now"; and a restore may be a whole computer, at a date, or the
// backup of another computer (a new computer gets the old one's files).

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"strataos-sync/internal/api"
	"strataos-sync/internal/backup"
	"strataos-sync/internal/config"
	"strataos-sync/internal/platform"
)

// reportEvery: time between two reports (and fetches of restores).
var reportEvery = 5 * time.Minute

// backupReport is what the NAS gets (POST /api/sync/backup-report).
type backupReport struct {
	Name    string    `json:"name"`
	App     string    `json:"app"`
	OS      string    `json:"os,omitempty"`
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
	// Since 0.21.
	Plans    bool      `json:"plans"` // backup plans of the NAS are followed
	Policy   string    `json:"policy,omitempty"`
	Rev      string    `json:"rev,omitempty"`
	Running  bool      `json:"running,omitempty"`
	Waiting  string    `json:"waiting,omitempty"`
	NextRun  time.Time `json:"nextRun,omitzero"`
	Failed   int       `json:"failed,omitempty"`
	Cloud    int       `json:"cloud,omitempty"`
	InUse    int       `json:"inUse,omitempty"`
	EveryMin int       `json:"everyMin,omitempty"`
	KeepDays int       `json:"keepDays,omitempty"`
	// Restores: whole computers, dates and other computers' backups.
	Restores bool `json:"restores"`
}

// reportAnswer is what the NAS answers.
type reportAnswer struct {
	Restores []nasRestore `json:"restores"`
	// Plans: the NAS has backup plans (an older one does not: Plan nil
	// then says nothing).
	Plans bool           `json:"plans"`
	Plan  *backup.Policy `json:"plan"`
	// Dest: the folder to back up to, when the report had none.
	Dest string `json:"dest"`
	Run  bool   `json:"run"` // "Back up now" on the NAS
}

// nasRestore is a restore asked from the NAS.
type nasRestore struct {
	ID   string `json:"id"`
	Path string `json:"path"` // the copy on the NAS, inside the backup's folder (the folder itself: all of it)
	// Source: the backup Path is in, when it is not this computer's (the
	// files of another computer of the account come here).
	Source string `json:"source,omitempty"`
	At     string `json:"at,omitempty"` // RFC 3339: as it was then ("": the latest copies)
}

func makeReport(name, version, osName string, cfg backup.Config, st backup.Status) backupReport {
	e := cfg.Effective()
	r := backupReport{Name: name, App: version, OS: osName, Dest: cfg.Dest, Folders: []string{}, Enabled: e.Enabled, Paused: e.Paused,
		LastRun: st.LastRun, LastOK: st.LastOK, Error: st.Error, Files: st.Files, Bytes: st.Bytes, Restore: true,
		Plans: true, Running: st.Running, Waiting: st.Waiting, NextRun: st.NextRun, Failed: len(st.Failed), Cloud: st.Cloud, InUse: st.InUse,
		EveryMin: int(e.Every() / time.Minute), KeepDays: int(e.Keep() / (24 * time.Hour)), Restores: true}
	if p := cfg.Policy; p != nil {
		r.Policy, r.Rev = p.ID, p.Rev
	}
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

// osName is platform.OSName (replaced in tests).
var osName = platform.OSName

// reportOnce sends one report, follows the plan it brings back and starts
// the restores. A computer reports without a backup too: the NAS may have
// a plan for it.
func (a *Agent) reportOnce(ctx context.Context, x *account) time.Duration {
	cfg := x.app.Config()
	c := x.app.Client()
	if c == nil {
		return reportEvery
	}
	bc := backup.Config{}
	if cfg.Backup != nil {
		bc = *cfg.Backup
	}
	b := a.backupOf(x)
	rep := makeReport(computerName(cfg), a.Version, osName(), bc, b.runner.Status())
	var out reportAnswer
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
	if out.Plans {
		if err := a.followPlan(ctx, x, out.Plan, out.Dest); err != nil {
			a.events.add(Event{Kind: "changed", Account: x.id})
		}
	}
	if out.Run {
		b.pokeNow()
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

// nasRestoreReqs turns a restore asked from the NAS into restores of the
// window: one folder or file, or every folder (the path is the backup's
// own folder: the whole computer).
func (a *Agent) nasRestoreReqs(ctx context.Context, x *account, r nasRestore) ([]restoreReq, error) {
	cfg := x.app.Config().Backup
	own := backup.Config{}
	if cfg != nil {
		own = *cfg
	}
	p := path.Clean(r.Path)
	if r.Source == "" || r.Source == own.Dest {
		if own.Dest == "" {
			return nil, errors.New(a.T("backup.none"))
		}
		if p == own.Dest {
			var out []restoreReq
			for _, f := range own.Folders {
				out = append(out, restoreReq{Folder: f.ID, At: r.At, IfExists: "keep"})
			}
			return out, nil
		}
		f, rel, ok := nasRestoreTarget(own, p)
		if !ok {
			return nil, errors.New(a.T("backup.none"))
		}
		return []restoreReq{{Folder: f.ID, Paths: []string{rel}, At: r.At, IfExists: "keep"}}, nil
	}
	src := path.Clean(r.Source)
	if p != src && !strings.HasPrefix(p, src+"/") {
		return nil, errors.New(a.T("backup.none"))
	}
	s, err := a.sourceOf(ctx, x, src, "")
	if err != nil {
		return nil, err
	}
	names := backupFolders(s.l)
	if p == src {
		var out []restoreReq
		for _, n := range names {
			out = append(out, restoreReq{Source: src, Folder: n, At: r.At, IfExists: "keep"})
		}
		return out, nil
	}
	name, rel, _ := strings.Cut(strings.TrimPrefix(p, src+"/"), "/")
	if !slices.Contains(names, name) {
		return nil, errors.New(a.T("backup.none"))
	}
	return []restoreReq{{Source: src, Folder: name, Paths: []string{rel}, At: r.At, IfExists: "keep"}}, nil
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
	reqs, err := a.nasRestoreReqs(ctx, x, r)
	if err != nil {
		answer(false, a.message(err))
		return
	}
	var started []*Transfer
	var failed []string
	for _, q := range reqs {
		res, err := a.restore(ctx, x, q)
		if err != nil {
			if len(reqs) == 1 || err.Error() != a.T("backup.nothing") {
				failed = append(failed, a.message(err))
			}
			continue
		}
		id, _ := res.(map[string]any)["transfer"].(string)
		a.xfers.mu.Lock()
		tr := a.xfers.list[id]
		a.xfers.mu.Unlock()
		if tr != nil {
			started = append(started, tr)
		}
	}
	if len(started) == 0 && len(failed) == 0 {
		failed = append(failed, a.T("backup.nothing"))
	}
	local := ""
	for _, tr := range started {
		select {
		case <-tr.finished:
		case <-ctx.Done():
			return // the app stops: asked again at the next start
		}
		a.xfers.mu.Lock()
		state, msg := tr.State, tr.Error
		if local == "" {
			local = tr.Local
		}
		a.xfers.mu.Unlock()
		if state != "done" {
			failed = append(failed, msg)
		}
	}
	if len(failed) > 0 {
		if len(failed) > 3 {
			failed = append(failed[:3], fmt.Sprintf("+%d", len(failed)-3))
		}
		answer(false, strings.Join(failed, "; "))
		return
	}
	answer(true, "")
	if len(started) > 1 {
		local = a.T("backup.fromnas.all", len(started))
	}
	if !x.app.Config().NoNotify {
		a.events.add(Event{Kind: "notify", Account: x.id, Title: a.T("backup.fromnas"), Body: local, Page: "computer"})
	}
}

// followPlan applies the backup plan of the NAS (nil: none any more).
// A new or changed plan adds its folders and turns the backup on; a
// locked one keeps them and keeps it on. dest is the folder the NAS gives
// when this computer has none.
func (a *Agent) followPlan(ctx context.Context, x *account, p *backup.Policy, dest string) error {
	cur := x.app.Config().Backup
	if p == nil && (cur == nil || cur.Policy == nil) {
		return nil
	}
	if dest == "" && p != nil && (cur == nil || cur.Dest == "") {
		// The default place when the NAS gives none (an older NAS, or no
		// folder created for the user): the private share, as in the window.
		if c := x.app.Client(); c != nil {
			if shares, err := c.Shares(ctx); err == nil {
				if h, ok := homeShare(shares, x.app.Config().User); ok {
					dest = h.Path + "/Backups/" + computerName(x.app.Config())
				}
			}
		}
	}
	var forget []string
	changed := false
	_, err := x.app.UpdateConfig(func(c *config.Config) error {
		b := backup.Config{}
		if c.Backup != nil {
			b = *c.Backup
		}
		forget, changed = applyPlan(&b, p, dest, platform.KnownFolder, a.checkLocal)
		c.Backup = &b
		return nil
	})
	if err != nil {
		return err
	}
	br := a.backupOf(x)
	for _, id := range forget {
		_ = backup.Forget(br.runner.DB, id)
	}
	if changed {
		br.poke()
		a.events.add(Event{Kind: "changed", Account: x.id})
	}
	return nil
}

// applyPlan changes the backup b for the plan p (see followPlan); it
// returns the folders dropped and whether anything changed.
func applyPlan(b *backup.Config, p *backup.Policy, dest string, known func(string) string, check func(string) error) (forget []string, changed bool) {
	if p == nil {
		// No plan any more: the folders and settings stay, the computer's own.
		b.Policy = nil
		for i := range b.Folders {
			b.Folders[i].Policy = false
		}
		return nil, true
	}
	isNew := b.Policy == nil || b.Policy.ID != p.ID || b.Policy.Rev != p.Rev
	pc := *p
	b.Policy = &pc
	if b.Dest == "" && dest != "" {
		b.Dest, changed = dest, true
	}
	if !isNew && !p.Locked {
		return nil, changed // the user's changes since the plan stay
	}
	// The plan's folders that exist here.
	var want []string
	for _, k := range p.Folders {
		l := known(k)
		if l == "" {
			continue
		}
		l = filepath.Clean(l)
		if st, err := os.Stat(l); err != nil || !st.IsDir() || check(l) != nil {
			continue
		}
		want = append(want, l)
	}
	var out []backup.Folder
	var names []string
	for _, f := range b.Folders {
		if f.Policy && !slices.Contains(want, filepath.Clean(f.Local)) && isNew {
			forget = append(forget, f.ID) // left the plan
			changed = true
			continue
		}
		out = append(out, f)
		names = append(names, f.Name)
	}
	for _, l := range want {
		i := slices.IndexFunc(out, func(f backup.Folder) bool { return filepath.Clean(f.Local) == l })
		if i >= 0 {
			if !out[i].Policy {
				out[i].Policy, changed = true, true
			}
			continue
		}
		if slices.ContainsFunc(out, func(f backup.Folder) bool { return within(l, f.Local) || within(f.Local, l) }) {
			continue // inside a folder already backed up (or holding one)
		}
		f := backup.Folder{ID: config.NewID(), Local: l, Name: backup.NameFor(l, names), Policy: true}
		names = append(names, f.Name)
		out = append(out, f)
		changed = true
	}
	b.Folders = out
	if isNew {
		changed = true
		if len(b.Folders) > 0 {
			b.Enabled, b.Paused = true, false
		}
	}
	return forget, changed
}
