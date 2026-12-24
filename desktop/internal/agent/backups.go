package agent

// "Back up this computer": the backup of each account (internal/backup)
// run in the background, its settings, browsing the copies by date and
// restoring them.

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
	"sync"
	"time"

	"strataos-sync/internal/api"
	"strataos-sync/internal/backup"
	"strataos-sync/internal/config"
	"strataos-sync/internal/engine"
	"strataos-sync/internal/platform"
)

// backupFirstWait: the first backup after the app starts.
var backupFirstWait = time.Minute

// onBattery is platform.OnBattery (replaced in tests).
var onBattery = platform.OnBattery

type backupRun struct {
	runner *backup.Runner
	kick   chan struct{}
	// cache of the destination's listing for browsing (a few seconds)
	mu      sync.Mutex
	listing *backup.Listing
	listed  time.Time
	lastErr string
	// reported: a run ended, the NAS is told (backup_report.go);
	// handled: the restores asked from the NAS already started.
	reported chan struct{}
	handled  map[string]bool
	// manual: the next run was asked (window of the plan ignored).
	manual bool
	// others: listings of other computers' backups (restore to this one).
	others map[string]otherListing
}

type otherListing struct {
	l  backup.Listing
	at time.Time
}

func (a *Agent) backupOf(x *account) *backupRun {
	a.mu.Lock()
	defer a.mu.Unlock()
	if x.backup == nil {
		x.backup = &backupRun{
			runner:   &backup.Runner{DB: filepath.Join(x.app.Store.Dir, "backup.db"), Settle: 5 * time.Second, ErrText: a.message},
			kick:     make(chan struct{}, 1),
			reported: make(chan struct{}, 1),
		}
	}
	return x.backup
}

func (b *backupRun) poke() {
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// pokeNow asks a backup now: "Back up now" here or on the NAS (it runs
// outside the time window of the plan).
func (b *backupRun) pokeNow() {
	b.mu.Lock()
	b.manual = true
	b.mu.Unlock()
	select {
	case b.kick <- struct{}{}:
	default:
	}
}

// remote is the NAS of the account as the backup sees it.
func remoteOf(x *account) engine.Remote {
	c := x.app.Client()
	if c == nil {
		return nil
	}
	return engine.APIRemote{C: c}
}

// runBackups runs the backup of an account when due.
func (a *Agent) runBackups(ctx context.Context, x *account) {
	b := a.backupOf(x)
	wait := backupFirstWait
	for {
		select {
		case <-ctx.Done():
			return
		case <-b.kick:
		case <-time.After(wait):
		}
		wait = a.backupOnce(ctx, x, b)
	}
}

// backupOnce runs one backup when allowed, and returns when to look again.
func (a *Agent) backupOnce(ctx context.Context, x *account, b *backupRun) time.Duration {
	b.mu.Lock()
	manual := b.manual
	b.manual = false
	b.mu.Unlock()
	cfg := x.app.Config().Backup
	if cfg != nil {
		e := cfg.Effective()
		cfg = &e
	}
	if cfg == nil || !cfg.Enabled || len(cfg.Folders) == 0 {
		b.runner.SetWaiting("", time.Time{})
		return time.Hour
	}
	if cfg.Dest == "" {
		// A plan of the NAS turned it on, no folder to back up to yet: the
		// NAS answers one at the next report.
		b.runner.SetWaiting("nodest", time.Time{})
		return time.Hour
	}
	now := time.Now()
	rm := remoteOf(x)
	switch {
	case rm == nil:
		b.runner.SetWaiting("signedout", time.Time{})
		a.events.add(Event{Kind: "changed", Account: x.id})
		return 5 * time.Minute
	case cfg.Paused:
		b.runner.SetWaiting("paused", time.Time{})
		a.events.add(Event{Kind: "changed", Account: x.id})
		return time.Hour
	case !cfg.OnBattery && onBattery():
		b.runner.SetWaiting("battery", time.Time{})
		a.events.add(Event{Kind: "changed", Account: x.id})
		return 5 * time.Minute
	case !manual && !cfg.InWindow(now):
		next := cfg.NextWindow(now)
		b.runner.SetWaiting("window", next)
		a.events.add(Event{Kind: "changed", Account: x.id})
		return min(time.Until(next)+time.Second, time.Hour)
	}
	b.runner.Remote = rm
	a.events.add(Event{Kind: "changed", Account: x.id})
	if b.runner.Status().LastOK.IsZero() {
		// First backup: the destination is made first, so the first run
		// does not show a "not found" (an error here shows in the run).
		_ = a.makeDest(ctx, x, cfg.Dest)
	}
	err := b.runner.Run(ctx, *cfg)
	if errors.Is(err, engine.ErrNotFound) {
		// The destination does not exist yet: created, then the backup.
		if err = a.makeDest(ctx, x, cfg.Dest); err == nil {
			err = b.runner.Run(ctx, *cfg)
		}
	}
	b.mu.Lock()
	b.listing = nil
	prev := b.lastErr
	b.lastErr = ""
	if err != nil {
		b.lastErr = err.Error()
	}
	b.mu.Unlock()
	next := time.Now().Add(cfg.Every())
	if !cfg.InWindow(next) {
		next = cfg.NextWindow(next)
	}
	b.runner.SetWaiting("", next)
	a.events.add(Event{Kind: "backup", Account: x.id})
	select {
	case b.reported <- struct{}{}:
	default:
	}
	// One notification when the backup starts failing, not at every run.
	if err != nil && ctx.Err() == nil && prev == "" && !x.app.Config().NoNotify {
		a.events.add(Event{Kind: "notify", Account: x.id, Title: a.T("backup.failed"), Body: a.message(err), Page: "computer"})
	}
	if err != nil {
		return 15 * time.Minute
	}
	return time.Until(next)
}

// makeDest creates the destination folder inside its shared folder.
func (a *Agent) makeDest(ctx context.Context, x *account, dest string) error {
	c := x.app.Client()
	if c == nil {
		return errors.New(a.T("err.notpaired"))
	}
	shares, err := c.Shares(ctx)
	if err != nil {
		return err
	}
	for _, s := range shares {
		if dest == s.Path {
			return nil
		}
		if strings.HasPrefix(dest, s.Path+"/") {
			if !s.Writable {
				return errors.New(a.T("backup.readonly", s.Name))
			}
			_, err := c.Mkdir(ctx, s.Path, strings.TrimPrefix(dest, s.Path+"/"))
			return err
		}
	}
	return errors.New(a.T("backup.noshare"))
}

// homeShare picks the shared folder a computer's backup goes to by
// default: only one the user may write to and that no other account reads
// (the NAS says so: an older NAS does not, and nothing is picked), named
// after the account first, then "<user>-backups".
func homeShare(shares []api.Share, user string) (api.Share, bool) {
	var best *api.Share
	rank := 3
	for i := range shares {
		s := &shares[i]
		if !s.Writable || !s.IsPrivate() {
			continue
		}
		r := 2
		switch {
		case strings.EqualFold(s.Name, user):
			r = 0
		case strings.EqualFold(s.Name, user+"-backups"):
			r = 1
		}
		if r < rank {
			best, rank = s, r
		}
	}
	if best == nil {
		return api.Share{}, false
	}
	return *best, true
}

// photoShare picks the shared folder photos are imported to: "Photos"
// when there is one the user may write to, else Photos in the home share.
func photoDest(shares []api.Share, user string) string {
	for _, s := range shares {
		if s.Writable && (strings.EqualFold(s.Name, "Photos") || strings.EqualFold(s.Name, "Pictures")) {
			return s.Path
		}
	}
	if h, ok := homeShare(shares, user); ok {
		return h.Path + "/Photos"
	}
	return ""
}

// computerName names the computer's folder on the NAS.
func computerName(c config.Config) string {
	n := strings.TrimSpace(c.DeviceName)
	if n == "" {
		n, _ = os.Hostname()
	}
	n = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 0x20 || r == ':' {
			return '-'
		}
		return r
	}, n)
	n = strings.TrimLeft(strings.TrimSpace(n), ".")
	if n == "" {
		n = "Computer"
	}
	return n
}

// BackupView is what the window shows of the backup of an account.
type BackupView struct {
	Config backup.Config `json:"config"`
	// Effective: the settings the backup runs with (a plan of the NAS over
	// the computer's own).
	Effective backup.Config  `json:"effective"`
	Status    backup.Status  `json:"status"`
	Suggested []string       `json:"suggested"` // Documents, Desktop, Pictures that exist
	Computer  string         `json:"computer"`
	Share     string         `json:"share,omitempty"` // name of the share of the destination
	Shared    bool           `json:"shared"`          // others may read that share (or the NAS does not say)
	Folders   []BackupFolder `json:"folders"`
}

// BackupFolder is a folder of the backup with whether it exists here.
type BackupFolder struct {
	backup.Folder
	Missing bool `json:"missing,omitempty"`
}

func (a *Agent) backupView(ctx context.Context, x *account) (BackupView, error) {
	cfg := x.app.Config()
	v := BackupView{Computer: computerName(cfg), Suggested: []string{}, Folders: []BackupFolder{}}
	if cfg.Backup != nil {
		v.Config = *cfg.Backup
	}
	if v.Config.KeepDays == 0 {
		v.Config.KeepDays = backup.DefaultKeepDays
	}
	v.Effective = v.Config.Effective()
	if v.Effective.KeepDays == 0 {
		v.Effective.KeepDays = backup.DefaultKeepDays
	}
	v.Status = a.backupOf(x).runner.Status()
	for _, p := range platform.UserFolders() {
		if st, err := os.Stat(p); err == nil && st.IsDir() {
			v.Suggested = append(v.Suggested, p)
		}
	}
	for _, f := range v.Config.Folders {
		_, err := os.Stat(f.Local)
		v.Folders = append(v.Folders, BackupFolder{Folder: f, Missing: err != nil})
	}
	if c := x.app.Client(); c != nil {
		if shares, err := c.Shares(ctx); err == nil {
			if v.Config.Dest == "" {
				if h, ok := homeShare(shares, cfg.User); ok {
					v.Config.Dest = h.Path + "/Backups/" + v.Computer
				}
			}
			for _, s := range shares {
				if v.Config.Dest == s.Path || strings.HasPrefix(v.Config.Dest, s.Path+"/") {
					v.Share, v.Shared = s.Name, !s.IsPrivate()
				}
			}
		}
	}
	return v, nil
}

// privateFolder asks the NAS for a private shared folder and makes it the
// destination of the backup.
func (a *Agent) privateFolder(ctx context.Context, x *account) (map[string]string, error) {
	c := x.app.Client()
	if c == nil {
		return nil, errors.New(a.T("err.notpaired"))
	}
	sh, err := c.PrivateFolder(ctx)
	var he *api.Error
	if errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusMethodNotAllowed) {
		return nil, errors.New(a.T("backup.oldnas"))
	}
	if err != nil {
		return nil, err
	}
	dest := sh.Path + "/Backups/" + computerName(x.app.Config())
	if err := a.setBackup(x, BackupSettings{Dest: &dest}); err != nil {
		return nil, err
	}
	return map[string]string{"name": sh.Name, "path": sh.Path, "dest": dest}, nil
}

// BackupSettings changes the backup (nil fields unchanged).
type BackupSettings struct {
	Enabled   *bool     `json:"enabled"`
	Dest      *string   `json:"dest"`
	Folders   *[]string `json:"folders"` // local folders, in order
	Paused    *bool     `json:"paused"`
	OnBattery *bool     `json:"onBattery"`
	KeepDays  *int      `json:"keepDays"`
	EveryMin  *int      `json:"everyMin"`
	// Exclude: the computer's own exclusions (a plan's are added).
	Exclude      *[]string `json:"exclude"`
	FromHour     *int      `json:"fromHour"`
	ToHour       *int      `json:"toHour"`
	KeepVersions *int      `json:"keepVersions"`
}

// planned: the setting is decided by the plan of the NAS.
func (s BackupSettings) planned() bool {
	return s.OnBattery != nil || s.KeepDays != nil || s.EveryMin != nil || s.FromHour != nil || s.ToHour != nil || s.KeepVersions != nil
}

func (a *Agent) setBackup(x *account, s BackupSettings) error {
	var forget []string
	_, err := x.app.UpdateConfig(func(c *config.Config) error {
		b := backup.Config{}
		if c.Backup != nil {
			b = *c.Backup
		}
		if p := b.Policy; p != nil {
			if s.planned() {
				return &httpError{http.StatusForbidden, a.T("backup.policy", p.Name)}
			}
			if p.Locked && (s.Enabled != nil && !*s.Enabled || s.Paused != nil && *s.Paused || s.Dest != nil && b.Dest != "") {
				return &httpError{http.StatusForbidden, a.T("backup.locked", p.Name)}
			}
		}
		if s.Dest != nil {
			d := path.Clean("/" + strings.TrimSpace(*s.Dest))
			if d == "/" || strings.Contains(*s.Dest, "..") {
				return errors.New(a.T("backup.dest"))
			}
			b.Dest = d
		}
		if s.Folders != nil {
			old := map[string]backup.Folder{}
			for _, f := range b.Folders {
				old[filepath.Clean(f.Local)] = f
			}
			var out []backup.Folder
			var names []string
			for _, l := range *s.Folders {
				l = filepath.Clean(strings.TrimSpace(l))
				if !filepath.IsAbs(l) {
					return errors.New(a.T("err.local.absolute"))
				}
				if st, err := os.Stat(l); err != nil || !st.IsDir() {
					return errors.New(a.T("backup.nofolder", l))
				}
				if err := a.checkLocal(l); err != nil {
					return err
				}
				for _, o := range out {
					if within(l, o.Local) || within(o.Local, l) {
						return errors.New(a.T("backup.nested", l, o.Local))
					}
				}
				f, ok := old[l]
				if !ok {
					f = backup.Folder{ID: config.NewID(), Local: l, Name: backup.NameFor(l, names)}
				}
				delete(old, l)
				names = append(names, f.Name)
				out = append(out, f)
			}
			for _, f := range old {
				if f.Policy && b.Locked() {
					return &httpError{http.StatusForbidden, a.T("backup.locked", b.Policy.Name)}
				}
				forget = append(forget, f.ID)
			}
			b.Folders = out
		}
		if s.Paused != nil {
			b.Paused = *s.Paused
		}
		if s.OnBattery != nil {
			b.OnBattery = *s.OnBattery
		}
		if s.KeepDays != nil {
			b.KeepDays = min(max(*s.KeepDays, 1), 3650)
		}
		if s.EveryMin != nil {
			b.EveryMin = min(max(*s.EveryMin, 5), 24*60)
		}
		if s.Exclude != nil {
			b.Exclude = backup.CleanPatterns(*s.Exclude)
		}
		if s.FromHour != nil {
			b.FromHour = min(max(*s.FromHour, 0), 23)
		}
		if s.ToHour != nil {
			b.ToHour = min(max(*s.ToHour, 0), 23)
		}
		if s.KeepVersions != nil {
			b.KeepVersions = min(max(*s.KeepVersions, 0), 1000)
		}
		if s.Enabled != nil {
			b.Enabled = *s.Enabled
		}
		if b.Enabled && b.Dest == "" {
			return errors.New(a.T("backup.dest"))
		}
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
	if s.Enabled != nil && *s.Enabled || s.Folders != nil || s.Paused != nil && !*s.Paused || s.Exclude != nil {
		br.poke()
	}
	return nil
}

// within: p is dir or below it.
func within(p, dir string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// listing returns the destination's listing (cached a few seconds).
func (a *Agent) listing(ctx context.Context, x *account) (backup.Listing, backup.Config, error) {
	cfg := x.app.Config().Backup
	if cfg == nil || cfg.Dest == "" {
		return backup.Listing{}, backup.Config{}, &httpError{http.StatusNotFound, a.T("backup.none")}
	}
	b := a.backupOf(x)
	b.mu.Lock()
	if b.listing != nil && time.Since(b.listed) < 20*time.Second {
		l := *b.listing
		b.mu.Unlock()
		return l, *cfg, nil
	}
	b.mu.Unlock()
	rm := remoteOf(x)
	if rm == nil {
		return backup.Listing{}, *cfg, errors.New(a.T("err.notpaired"))
	}
	l, err := backup.List(ctx, rm, cfg.Dest)
	if errors.Is(err, engine.ErrNotFound) {
		l, err = backup.Listing{Files: map[string]engine.RemoteEntry{}}, nil // nothing backed up yet
	}
	if err != nil {
		return l, *cfg, err
	}
	b.mu.Lock()
	b.listing, b.listed = &l, time.Now()
	b.mu.Unlock()
	return l, *cfg, nil
}

// restoreSource is the backup a restore reads: this computer's, or another
// computer's backup on the NAS (a new computer gets the files of the old
// one: its folders go to the same folders here, Documents to Documents).
type restoreSource struct {
	l      backup.Listing
	dest   string
	folder backup.Folder
	other  bool
}

// sourceOf finds the listing and the folder of a restore: source "" is
// this computer's backup (folder: its ID), else the NAS folder of another
// backup (folder: its name there).
func (a *Agent) sourceOf(ctx context.Context, x *account, source, folder string) (restoreSource, error) {
	cfg := x.app.Config().Backup
	if source == "" || cfg != nil && source == cfg.Dest {
		l, cfg, err := a.listing(ctx, x)
		if err != nil {
			return restoreSource{}, err
		}
		f, ok := folderByID(cfg, folder)
		if !ok {
			return restoreSource{l: l, dest: cfg.Dest}, &httpError{http.StatusNotFound, a.T("backup.none")}
		}
		return restoreSource{l: l, dest: cfg.Dest, folder: f}, nil
	}
	src := path.Clean("/" + source)
	if src == "/" || strings.Contains(source, "..") {
		return restoreSource{}, errors.New(a.T("backup.dest"))
	}
	l, err := a.otherListing(ctx, x, src)
	if err != nil {
		return restoreSource{}, err
	}
	out := restoreSource{l: l, dest: src, other: true}
	if folder == "" {
		return out, nil
	}
	if !slices.Contains(backupFolders(l), folder) {
		return out, &httpError{http.StatusNotFound, a.T("backup.none")}
	}
	out.folder = backup.Folder{Name: folder, Local: otherLocal(folder, a.T("backup.restoredfrom", computerName(config.Config{DeviceName: path.Base(src)})))}
	return out, nil
}

// otherListing reads another computer's backup (cached a minute).
func (a *Agent) otherListing(ctx context.Context, x *account, src string) (backup.Listing, error) {
	b := a.backupOf(x)
	b.mu.Lock()
	if o, ok := b.others[src]; ok && time.Since(o.at) < time.Minute {
		b.mu.Unlock()
		return o.l, nil
	}
	b.mu.Unlock()
	rm := remoteOf(x)
	if rm == nil {
		return backup.Listing{}, errors.New(a.T("err.notpaired"))
	}
	l, err := backup.List(ctx, rm, src)
	if errors.Is(err, engine.ErrNotFound) {
		return l, &httpError{http.StatusNotFound, a.T("backup.none")}
	}
	if err != nil {
		return l, err
	}
	b.mu.Lock()
	if b.others == nil || len(b.others) > 8 {
		b.others = map[string]otherListing{}
	}
	b.others[src] = otherListing{l, time.Now()}
	b.mu.Unlock()
	return l, nil
}

// backupFolders are the backed-up folders of a listing (its first level,
// not the history).
func backupFolders(l backup.Listing) []string {
	var out []string
	for p := range l.Files {
		name, _, ok := strings.Cut(p, "/")
		if ok && name != backup.HistoryDir && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// otherLocal is where a folder of another computer's backup goes back
// here: the folder of the same name (Documents, Desktop, Pictures…), else
// <restored>/<folder> in the home ("Restored from <computer>").
func otherLocal(name, restored string) string {
	for _, k := range platform.KnownFolders {
		if p := platform.KnownFolder(k); p != "" && strings.EqualFold(filepath.Base(p), name) {
			return p
		}
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, restored, name)
}

// BackupSource is a backup of this account on the NAS: this computer's
// and those of the other computers next to it.
type BackupSource struct {
	Dest    string   `json:"dest"`
	Name    string   `json:"name"`
	Current bool     `json:"current,omitempty"`
	Folders []string `json:"folders"`
}

// sources lists the backups next to this computer's (the other folders of
// <share>/Backups), or in the default place when this one has none yet.
func (a *Agent) sources(ctx context.Context, x *account) ([]BackupSource, error) {
	c := x.app.Client()
	if c == nil {
		return nil, errors.New(a.T("err.notpaired"))
	}
	v, err := a.backupView(ctx, x)
	if err != nil {
		return nil, err
	}
	out := []BackupSource{}
	if v.Config.Dest == "" {
		return out, nil
	}
	parent := path.Dir(v.Config.Dest)
	ents, err := c.List(ctx, parent)
	if err != nil {
		if api.StatusOf(err) == http.StatusNotFound {
			return out, nil
		}
		return nil, err
	}
	for _, e := range ents {
		if !e.Dir || e.Encrypted || len(out) >= 50 {
			continue
		}
		d := path.Join(parent, e.Name)
		s := BackupSource{Dest: d, Name: e.Name, Current: d == v.Config.Dest, Folders: []string{}}
		sub, err := c.List(ctx, d)
		if err != nil {
			continue
		}
		hist := false
		for _, f := range sub {
			if f.Dir && f.Name == backup.HistoryDir {
				hist = true
			} else if f.Dir {
				s.Folders = append(s.Folders, f.Name)
			}
		}
		// A backup of the app has its history folder (made at the first
		// change); the current one is listed even before.
		if hist || s.Current {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(p, q BackupSource) int {
		if p.Current != q.Current {
			if p.Current {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(p.Name), strings.ToLower(q.Name))
	})
	return out, nil
}

func folderByID(cfg backup.Config, id string) (backup.Folder, bool) {
	for _, f := range cfg.Folders {
		if f.ID == id {
			return f, true
		}
	}
	return backup.Folder{}, false
}

func parseAt(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339, s)
}

// restoreReq is a restore asked by the window.
type restoreReq struct {
	// Source: "" this computer's backup; else the NAS folder of another
	// computer's backup (Folder is then the name of one of its folders).
	Source string   `json:"source"`
	Folder string   `json:"folder"` // ID of the backed-up folder
	At     string   `json:"at"`     // RFC 3339; "": the latest copies
	Paths  []string `json:"paths"`  // files or folders of it ("" = all)
	To     string   `json:"to"`     // "": where they were; else a folder of this computer
	// IfExists: "ask" (409 with the files that exist), "keep" (both:
	// the restored one gets another name), "replace".
	IfExists string `json:"ifExists"`
	// Version: one earlier copy of one file (its NAS path), from Versions.
	Version string `json:"version"`
}

type restoreFile struct {
	nas, local string
	size       int64
	mtime      time.Time
}

// restorePlan maps the chosen copies to files of this computer.
func restorePlan(items []backup.Item, f backup.Folder, sel []string, to string) []restoreFile {
	var out []restoreFile
	seen := map[string]bool{}
	if len(sel) == 0 {
		sel = []string{""}
	}
	for _, s := range sel {
		s = strings.Trim(s, "/")
		for _, it := range backup.Within(items, s) {
			if seen[it.NAS] {
				continue
			}
			seen[it.NAS] = true
			var local string
			if to == "" {
				local = filepath.Join(f.Local, filepath.FromSlash(it.Rel))
			} else {
				// Into another folder: the chosen item keeps its name.
				base := path.Dir(s)
				if s == "" {
					base = "."
				}
				rel := it.Rel
				if base != "." {
					rel = strings.TrimPrefix(it.Rel, base+"/")
				}
				if s == "" {
					rel = path.Join(f.Name, it.Rel)
				}
				local = filepath.Join(to, filepath.FromSlash(rel))
			}
			out = append(out, restoreFile{nas: it.NAS, local: local, size: it.Size, mtime: it.MTime})
		}
	}
	return out
}

// keepBothName is the name of a restored file next to an existing one:
// "report (restored 2026-12-09).docx", numbered when taken too.
func keepBothName(p string, day time.Time, exists func(string) bool) string {
	dir, name := filepath.Split(p)
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; ; i++ {
		suffix := fmt.Sprintf(" (restored %s)", day.Format("2006-01-02"))
		if i > 1 {
			suffix = fmt.Sprintf(" (restored %s, %d)", day.Format("2006-01-02"), i)
		}
		q := filepath.Join(dir, stem+suffix+ext)
		if !exists(q) {
			return q
		}
	}
}

func fileExists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// restore starts a restore (a transfer of the Transfers page).
func (a *Agent) restore(ctx context.Context, x *account, req restoreReq) (any, error) {
	src, err := a.sourceOf(ctx, x, req.Source, req.Folder)
	if err != nil {
		return nil, err
	}
	l, f, dest := src.l, src.folder, src.dest
	if req.To != "" {
		req.To = filepath.Clean(req.To)
		if st, err := os.Stat(req.To); err != nil || !st.IsDir() || !filepath.IsAbs(req.To) {
			return nil, errors.New(a.T("backup.nofolder", req.To))
		}
	}
	var plan []restoreFile
	if req.Version != "" {
		// One earlier copy of one file.
		vs := backup.Versions(l, f.Name, strings.Trim(firstOr(req.Paths), "/"))
		for _, v := range vs {
			if v.NAS == req.Version {
				it := backup.Item{Rel: strings.Trim(firstOr(req.Paths), "/"), NAS: v.NAS, Size: v.Size, MTime: v.MTime}
				plan = restorePlan([]backup.Item{it}, f, req.Paths, req.To)
			}
		}
		if plan == nil {
			return nil, &httpError{http.StatusNotFound, a.T("backup.none")}
		}
	} else {
		at, err := parseAt(req.At)
		if err != nil {
			return nil, errors.New("invalid date")
		}
		plan = restorePlan(backup.TreeAt(l, f.Name, at), f, req.Paths, req.To)
	}
	if len(plan) == 0 {
		return nil, errors.New(a.T("backup.nothing"))
	}
	var exist []string
	for _, p := range plan {
		if fileExists(p.local) {
			exist = append(exist, p.local)
		}
	}
	switch req.IfExists {
	case "keep", "replace":
	default:
		if len(exist) > 0 {
			ex := exist
			if len(ex) > 5 {
				ex = ex[:5]
			}
			return map[string]any{"conflicts": len(exist), "examples": ex, "files": len(plan)}, nil
		}
	}
	rm := remoteOf(x)
	if rm == nil {
		return nil, errors.New(a.T("err.notpaired"))
	}
	var total int64
	for _, p := range plan {
		total += p.size
	}
	name := filepath.Base(plan[0].local)
	if len(plan) > 1 {
		name = fmt.Sprintf("%s (+%d)", name, len(plan)-1)
	}
	day := time.Now()
	tr := a.xfers.start(x, "download", name, plan[0].local, dest, total, func(ctx context.Context, tr *Transfer) error {
		var done int64
		var failed []string
		for i, p := range plan {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			dst := p.local
			if fileExists(dst) && req.IfExists != "replace" {
				dst = keepBothName(dst, day, fileExists)
			}
			before := done
			err := restoreOne(ctx, rm, dest, p, dst, func(n int64) { a.xfers.progress(tr, before+n) })
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				failed = append(failed, filepath.Base(p.local)+": "+err.Error())
			}
			done += p.size
			a.xfers.progress(tr, done)
			a.xfers.mu.Lock()
			tr.Files = i + 1
			a.xfers.mu.Unlock()
		}
		if len(failed) > 0 {
			if len(failed) > 3 {
				failed = append(failed[:3], fmt.Sprintf("+%d", len(failed)-3))
			}
			return errors.New(strings.Join(failed, "; "))
		}
		return nil
	})
	return map[string]any{"transfer": tr.ID, "files": len(plan)}, nil
}

func firstOr(l []string) string {
	if len(l) == 0 {
		return ""
	}
	return l[0]
}

// restoreOne downloads one copy to dst (through a temporary file).
func restoreOne(ctx context.Context, rm engine.Remote, dest string, p restoreFile, dst string, progress func(int64)) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".strataos-restore"
	fh, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, _, err = rm.Download(ctx, dest, p.nas, "", 0, &countWriter{w: fh, f: progress})
	if cerr := fh.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		_ = os.Chtimes(part, p.mtime, p.mtime)
		err = os.Rename(part, dst)
	}
	if err != nil {
		os.Remove(part)
	}
	return err
}

type countWriter struct {
	w interface{ Write([]byte) (int, error) }
	n int64
	f func(int64)
}

func (c *countWriter) Write(b []byte) (int, error) {
	n, err := c.w.Write(b)
	c.n += int64(n)
	if c.f != nil {
		c.f(c.n)
	}
	return n, err
}

// backupRoutes are the routes of the backup.
func (a *Agent) backupRoutes(acc func(string, func(*http.Request, *account) (any, error)), handle func(string, func(*http.Request) (any, error))) {
	acc("GET /v1/accounts/{id}/backup", func(r *http.Request, x *account) (any, error) {
		return a.backupView(r.Context(), x)
	})
	acc("PUT /v1/accounts/{id}/backup", func(r *http.Request, x *account) (any, error) {
		var s BackupSettings
		if err := decodeBody(r, &s); err != nil {
			return nil, err
		}
		return nil, a.setBackup(x, s)
	})
	// "Create a private folder for my backups" (administrators): the NAS
	// makes the shared folder, the backup goes to <it>/Backups/<computer>.
	acc("POST /v1/accounts/{id}/backup/private-folder", func(r *http.Request, x *account) (any, error) {
		return a.privateFolder(r.Context(), x)
	})
	acc("POST /v1/accounts/{id}/backup/run", func(r *http.Request, x *account) (any, error) {
		a.backupOf(x).pokeNow()
		return nil, nil
	})
	// The backups of this account's computers (restore another one here).
	acc("GET /v1/accounts/{id}/backup/sources", func(r *http.Request, x *account) (any, error) {
		return a.sources(r.Context(), x)
	})
	// One folder of the backup as it was at a moment ("at", RFC 3339; none:
	// now, with the files deleted since).
	acc("GET /v1/accounts/{id}/backup/browse", func(r *http.Request, x *account) (any, error) {
		q := r.URL.Query()
		src, err := a.sourceOf(r.Context(), x, q.Get("source"), q.Get("folder"))
		var he *httpError
		if errors.As(err, &he) && he.status == http.StatusNotFound && src.dest != "" {
			err = nil // no such folder: the moments only
		}
		if err != nil {
			return nil, err
		}
		l := src.l
		at, err := parseAt(q.Get("at"))
		if err != nil {
			return nil, errors.New("invalid date")
		}
		type dir struct {
			Name  string `json:"name"`
			Files int    `json:"files"`
		}
		out := map[string]any{"moments": backup.Moments(l, 200), "files": []backup.Item{}, "dirs": []dir{}}
		if src.other {
			out["folders"] = backupFolders(l)
		}
		if src.folder.Name == "" {
			return out, nil
		}
		files, dirs := backup.Under(backup.TreeAt(l, src.folder.Name, at), q.Get("path"))
		if files != nil {
			out["files"] = files
		}
		ds := []dir{}
		for n, c := range dirs {
			ds = append(ds, dir{n, c})
		}
		out["dirs"] = ds
		return out, nil
	})
	acc("GET /v1/accounts/{id}/backup/versions", func(r *http.Request, x *account) (any, error) {
		q := r.URL.Query()
		src, err := a.sourceOf(r.Context(), x, q.Get("source"), q.Get("folder"))
		var he *httpError
		if errors.As(err, &he) && he.status == http.StatusNotFound {
			return []backup.Version{}, nil
		}
		if err != nil {
			return nil, err
		}
		return backup.Versions(src.l, src.folder.Name, strings.Trim(q.Get("rel"), "/")), nil
	})
	acc("POST /v1/accounts/{id}/backup/restore", func(r *http.Request, x *account) (any, error) {
		var req restoreReq
		if err := decodeBody(r, &req); err != nil {
			return nil, err
		}
		return a.restore(r.Context(), x, req)
	})
	// Pause or resume every backup (tray menu).
	handle("POST /v1/backup/pause", func(r *http.Request) (any, error) {
		var req struct{ On bool }
		if err := decodeBody(r, &req); err != nil {
			return nil, err
		}
		for _, x := range a.sorted() {
			if c := x.app.Config().Backup; c != nil && c.Enabled && !c.Locked() {
				if err := a.setBackup(x, BackupSettings{Paused: &req.On}); err != nil {
					return nil, err
				}
			}
		}
		return nil, nil
	})
	handle("POST /v1/backup/run", func(r *http.Request) (any, error) {
		for _, x := range a.sorted() {
			a.backupOf(x).pokeNow()
		}
		return nil, nil
	})
}
