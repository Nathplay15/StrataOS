// Package backup copies folders of this computer to the NAS, one way:
// "Back up my Documents, Desktop and Pictures" in one click.
//
// Why not the two-way engine with a flag: the engine's three-way plan
// decides downloads, NAS deletions and conflicts at every step, and a
// backup must do none of them; a separate runner of a few hundred lines is
// easier to check than a mode threaded through the sync plan, and it still
// talks to the NAS through the engine's Remote (the Sync API: resumable,
// conditional uploads, rate limits, the pinned certificate). Why not the
// NAS's snapshots for the history: they exist only on Btrfs and ZFS
// volumes with snapshots set up, and their times are the NAS's schedule,
// not the moments files changed here. So the history is kept next to the
// backup, in plain files any NAS volume holds and the file manager shows:
//
//	<dest>/<Folder>/<rel>                              the latest copy
//	<dest>/StrataOS versions/<Folder>/<rel>/<stamp> <name>          a copy replaced at <stamp>
//	<dest>/StrataOS versions/<Folder>/<rel>/<stamp> deleted <name>  deleted here at <stamp>
//
// Nothing on the NAS is deleted when it changes or disappears here: the
// old copy moves into the history and stays KeepDays days (then it goes to
// the recycle bin of the shared folder when it has one). TreeAt rebuilds a
// folder as it was at any moment of that period (restore.go).
package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"strataos-sync/internal/engine"
)

// HistoryDir is the folder of the earlier copies, inside the destination.
const HistoryDir = "StrataOS versions"

// DefaultKeepDays: deleted files and earlier copies are kept this long.
const DefaultKeepDays = 30

// Folder is a folder of this computer backed up to <dest>/<Name>.
type Folder struct {
	ID    string `json:"id"`
	Local string `json:"local"`
	Name  string `json:"name"` // its folder on the NAS (unique, never HistoryDir)
	// Policy: added by the backup plan of the NAS (it goes with the plan).
	Policy bool `json:"policy,omitempty"`
}

// Config is the backup of one account (in its config.json).
type Config struct {
	Enabled   bool     `json:"enabled,omitempty"`
	Dest      string   `json:"dest,omitempty"` // absolute NAS folder of this computer
	Folders   []Folder `json:"folders,omitempty"`
	Paused    bool     `json:"paused,omitempty"`
	OnBattery bool     `json:"onBattery,omitempty"` // also run on battery
	KeepDays  int      `json:"keepDays,omitempty"`  // 0: DefaultKeepDays
	EveryMin  int      `json:"everyMin,omitempty"`  // 0: 60
	// Exclude: files and folders left out (patterns, see matcher).
	Exclude []string `json:"exclude,omitempty"`
	// FromHour, ToHour: backups start in that window only (equal: any time).
	FromHour int `json:"fromHour,omitempty"`
	ToHour   int `json:"toHour,omitempty"`
	// KeepVersions: earlier copies kept per file at most (0: no limit,
	// only KeepDays).
	KeepVersions int `json:"keepVersions,omitempty"`
	// Policy: the backup plan of the NAS this computer follows (policy.go).
	Policy *Policy `json:"policy,omitempty"`
}

// Keep is the retention of the history.
func (c Config) Keep() time.Duration {
	d := c.KeepDays
	if d <= 0 {
		d = DefaultKeepDays
	}
	return time.Duration(d) * 24 * time.Hour
}

// Every is the time between two backups.
func (c Config) Every() time.Duration {
	if c.EveryMin <= 0 {
		return time.Hour
	}
	return time.Duration(max(c.EveryMin, 5)) * time.Minute
}

// NameFor picks the NAS folder name of a local folder: its own name, made
// unique among taken and never the history folder.
func NameFor(local string, taken []string) string {
	base := strings.TrimSpace(filepath.Base(filepath.Clean(local)))
	if base == "" || base == "." || base == string(filepath.Separator) || strings.HasPrefix(base, ".") || strings.ContainsAny(base, `/\:`) {
		base = "Folder"
	}
	used := map[string]bool{strings.ToLower(HistoryDir): true}
	for _, t := range taken {
		used[strings.ToLower(t)] = true
	}
	name := base
	for i := 2; used[strings.ToLower(name)]; i++ {
		name = fmt.Sprintf("%s (%d)", base, i)
	}
	return name
}

// Stamp is the time written in the names of the history (UTC, to the second).
const stampLayout = "20060102T150405Z"

func stamp(t time.Time) string { return t.UTC().Format(stampLayout) }

// historyName is the name of an earlier copy of the file name.
func historyName(t time.Time, name string, deleted bool) string {
	if deleted {
		return stamp(t) + " deleted " + name
	}
	return stamp(t) + " " + name
}

// parseHistoryName reads a name of the history ("" stamp: not one).
func parseHistoryName(n string) (t time.Time, deleted bool, ok bool) {
	s, rest, found := strings.Cut(n, " ")
	if !found || len(s) != len(stampLayout) {
		return time.Time{}, false, false
	}
	t, err := time.Parse(stampLayout, s)
	if err != nil {
		return time.Time{}, false, false
	}
	return t, strings.HasPrefix(rest, "deleted "), true
}

// historyOf is where the copies of rel (in folder name) go, relative to dest.
func historyOf(name, rel string) string {
	return path.Join(HistoryDir, name, rel)
}

// Status is what the window shows.
type Status struct {
	Running   bool      `json:"running"`
	LastRun   time.Time `json:"lastRun,omitzero"`
	LastOK    time.Time `json:"lastOk,omitzero"`
	Error     string    `json:"error,omitempty"`
	Waiting   string    `json:"waiting,omitempty"` // why it does not run now: paused, battery
	Files     int       `json:"files"`             // files backed up
	Bytes     int64     `json:"bytes"`
	Pending   int       `json:"pending"` // files to send in this run
	Done      int       `json:"done"`
	Current   string    `json:"current,omitempty"`
	Failed    []string  `json:"failed,omitempty"` // files not sent in the last run, and why
	NextRun   time.Time `json:"nextRun,omitzero"`
	Versioned int       `json:"versioned"` // copies moved into the history in the last run
	// Cloud: files left out because their content is in the cloud only
	// (OneDrive or iCloud files not on this computer).
	Cloud int `json:"cloud,omitempty"`
	// InUse: files another program kept open (tried again next time).
	InUse int `json:"inUse,omitempty"`
}

// fileState is what was sent of a file.
type fileState struct {
	Size    int64  `json:"s"`
	MTime   int64  `json:"m"` // ns
	Version string `json:"v"`
}

// Runner backs up the folders of one account.
type Runner struct {
	Remote engine.Remote
	DB     string   // bbolt file of what was sent
	Ignore []string // name patterns always left out (defaultIgnore when nil)
	Now    func() time.Time
	// ErrText words the error of one file for the user (nil: err.Error()).
	ErrText func(error) string
	// Settle: files changed more recently than this are left for the next run.
	Settle time.Duration

	mu     sync.Mutex
	status Status
	loaded bool // the last run's outcome read from <DB>.json
}

// statusFile keeps the outcome of the last run across restarts.
func (r *Runner) statusFile() string { return r.DB + ".json" }

// loadLocked reads the last run's outcome once (r.mu held).
func (r *Runner) loadLocked() {
	if r.loaded || r.DB == "" {
		return
	}
	r.loaded = true
	var s Status
	if b, err := os.ReadFile(r.statusFile()); err == nil && json.Unmarshal(b, &s) == nil {
		r.status.LastRun, r.status.LastOK, r.status.Files, r.status.Bytes, r.status.Error, r.status.Failed = s.LastRun, s.LastOK, s.Files, s.Bytes, s.Error, s.Failed
		r.status.Cloud, r.status.InUse = s.Cloud, s.InUse
	}
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Status returns the state of the backup.
func (r *Runner) Status() Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.loadLocked()
	s := r.status
	s.Failed = append([]string(nil), s.Failed...)
	return s
}

func (r *Runner) set(f func(*Status)) {
	r.mu.Lock()
	r.loadLocked()
	f(&r.status)
	r.mu.Unlock()
}

// SetWaiting tells why the backup is not running ("" when it may).
func (r *Runner) SetWaiting(why string, next time.Time) {
	r.set(func(s *Status) { s.Waiting, s.NextRun = why, next })
}

// defaultIgnore: the sync's ignored names, and the iCloud placeholders of
// older macOS (".name.icloud": the file is in iCloud only).
var defaultIgnore = append(slices.Clone(engine.DefaultIgnore), ".*.icloud")

func (r *Runner) matcher(c Config) matcher {
	pats := r.Ignore
	if pats == nil {
		pats = defaultIgnore
	}
	return newMatcher(pats, c.Exclude)
}

func (r *Runner) text(err error) string {
	if r.ErrText != nil {
		return r.ErrText(err)
	}
	return err.Error()
}

type localFile struct {
	size  int64
	mtime time.Time
}

// scan lists the files of a local folder (slash paths), skipping links,
// special files, the files left out and those in the cloud only (counted).
func (r *Runner) scan(root string, m matcher) (map[string]localFile, int, error) {
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		return nil, 0, engine.ErrLocalMissing
	}
	out := map[string]localFile{}
	cloud := 0
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			return nil // an unreadable folder: skipped, not deleted
		}
		if p == root {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		rel = filepath.ToSlash(rel)
		if m.match(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		t := d.Type()
		if t&fs.ModeSymlink != 0 || (!t.IsDir() && !t.IsRegular()) {
			return nil
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		if cloudOnly(fi) {
			cloud++
			return nil
		}
		out[rel] = localFile{fi.Size(), fi.ModTime()}
		return nil
	})
	if err != nil {
		return nil, 0, engine.ErrLocalMissing
	}
	return out, cloud, nil
}

// Listing is the destination on the NAS: current files and history.
type Listing struct {
	Files map[string]engine.RemoteEntry // by path relative to dest
}

// List reads the destination folder (the full listing of the change feed).
func List(ctx context.Context, rm engine.Remote, dest string) (Listing, error) {
	l := Listing{Files: map[string]engine.RemoteEntry{}}
	cursor := ""
	for {
		ch, err := rm.Changes(ctx, dest, cursor, 0)
		if err != nil {
			return l, err
		}
		if ch.Reset {
			clear(l.Files)
		}
		for _, e := range ch.Entries {
			if !e.Dir {
				l.Files[e.Path] = e
			} else {
				delete(l.Files, e.Path)
			}
		}
		for _, d := range ch.Deleted {
			delete(l.Files, d)
		}
		cursor = ch.Cursor
		if !ch.More {
			return l, nil
		}
	}
}

// Run backs up every folder of c once.
func (r *Runner) Run(ctx context.Context, c Config) error {
	if c.Dest == "" || len(c.Folders) == 0 {
		return nil
	}
	c = c.Effective()
	start := r.now()
	r.set(func(s *Status) {
		s.Running, s.Error, s.Pending, s.Done, s.Current, s.Failed, s.Versioned, s.Waiting, s.Cloud, s.InUse = true, "", 0, 0, "", nil, 0, "", 0, 0
	})
	files, bytes, failed, err := r.run(ctx, c)
	r.set(func(s *Status) {
		s.Running, s.Current, s.LastRun = false, "", start
		if len(failed) > 0 {
			sort.Strings(failed)
			s.Failed = failed
		}
		if err != nil {
			s.Error = err.Error()
			return
		}
		s.LastOK, s.Files, s.Bytes = start, files, bytes
	})
	if r.DB != "" {
		if b, jerr := json.Marshal(r.Status()); jerr == nil {
			_ = os.WriteFile(r.statusFile(), b, 0o600)
		}
	}
	return err
}

func (r *Runner) run(ctx context.Context, c Config) (files int, bytes int64, failed []string, err error) {
	db, err := bolt.Open(r.DB, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return 0, 0, nil, err
	}
	defer db.Close()
	listing, err := List(ctx, r.Remote, c.Dest)
	if err != nil {
		return 0, 0, nil, err
	}
	now := r.now()
	ensured := map[string]bool{}
	mkdir := func(rel string) error {
		if rel == "." || rel == "" || ensured[rel] {
			return nil
		}
		if _, err := r.Remote.Mkdir(ctx, c.Dest, rel); err != nil {
			return err
		}
		ensured[rel] = true
		return nil
	}
	// keep moves the NAS copy of rel into the history (version: the one
	// expected; "": any). A copy already gone is not an error.
	keep := func(f Folder, rel, version string, deleted bool) error {
		from := path.Join(f.Name, rel)
		hdir := historyOf(f.Name, rel)
		if err := mkdir(hdir); err != nil {
			return err
		}
		// Whatever the NAS holds goes into the history (any version: a copy
		// changed on the NAS is kept too).
		_ = version
		name := historyName(now, path.Base(rel), deleted)
		for i := 2; ; i++ {
			moved, err := r.Remote.Move(ctx, c.Dest, from, path.Join(hdir, name), "*")
			var cf *engine.Conflict
			switch {
			case err == nil:
				r.set(func(s *Status) { s.Versioned++ })
				// Counted by the version limit of this run.
				moved.Path = path.Join(hdir, name)
				listing.Files[moved.Path] = moved
				return nil
			case errors.Is(err, engine.ErrNotFound), errors.As(err, &cf) && cf.Current == nil:
				return nil // gone on the NAS
			case errors.As(err, &cf) && i < 10:
				name = historyName(now, fmt.Sprintf("(%d) %s", i, path.Base(rel)), deleted) // same second twice
			default:
				return err
			}
		}
	}

	type job struct {
		f   Folder
		rel string
		lf  localFile
		ifm string // version to replace ("": a new file)
	}
	var jobs []job
	var deletions []func() error
	m := r.matcher(c)
	for _, f := range c.Folders {
		local, cloud, err := r.scan(f.Local, m)
		if err != nil {
			failed = append(failed, f.Local+": "+r.text(err))
			continue // a missing folder deletes nothing on the NAS
		}
		r.set(func(s *Status) { s.Cloud += cloud })
		var states map[string]fileState
		states, err = loadStates(db, f.ID)
		if err != nil {
			return 0, 0, nil, err
		}
		for rel, lf := range local {
			files++
			bytes += lf.size
			if st, ok := states[rel]; ok && st.Size == lf.size && st.MTime == lf.mtime.UnixNano() {
				if _, on := listing.Files[path.Join(f.Name, rel)]; on {
					continue // sent and still there
				}
			}
			if r.Settle > 0 && now.Sub(lf.mtime) < r.Settle && now.After(lf.mtime) {
				continue // being written: next run
			}
			remote, on := listing.Files[path.Join(f.Name, rel)]
			if on && remote.Size == lf.size && remote.MTime == lf.mtime.UnixMilli() {
				// Already there (a backup made before this state, or a reinstall).
				if err := saveState(db, f.ID, rel, &fileState{lf.size, lf.mtime.UnixNano(), remote.Version}); err != nil {
					return 0, 0, nil, err
				}
				continue
			}
			j := job{f: f, rel: rel, lf: lf}
			if on {
				j.ifm = remote.Version
			}
			jobs = append(jobs, j)
		}
		// Deleted here: into the history, never deleted on the NAS.
		for rel := range states {
			if _, ok := local[rel]; ok {
				continue
			}
			f, rel := f, rel
			deletions = append(deletions, func() error {
				remote, on := listing.Files[path.Join(f.Name, rel)]
				if on {
					if err := keep(f, rel, remote.Version, true); err != nil {
						return fmt.Errorf("%s: %w", path.Join(f.Name, rel), err)
					}
				}
				return saveState(db, f.ID, rel, nil)
			})
		}
	}
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].lf.mtime.After(jobs[j].lf.mtime) }) // newest first
	r.set(func(s *Status) { s.Pending = len(jobs) })
	for i, j := range jobs {
		if ctx.Err() != nil {
			return files, bytes, failed, ctx.Err()
		}
		nasRel := path.Join(j.f.Name, j.rel)
		r.set(func(s *Status) { s.Current, s.Done = nasRel, i })
		if err := r.send(ctx, c.Dest, j.f, j.rel, j.lf, j.ifm, keep, db); err != nil {
			if ctx.Err() != nil {
				return files, bytes, failed, ctx.Err()
			}
			if errors.Is(err, engine.ErrUnauthorized) {
				return files, bytes, failed, err
			}
			if errors.Is(err, ErrInUse) {
				r.set(func(s *Status) { s.InUse++ })
			}
			failed = append(failed, nasRel+": "+r.text(err))
		}
	}
	r.set(func(s *Status) { s.Done, s.Current = len(jobs), "" })
	for _, d := range deletions {
		if err := d(); err != nil {
			failed = append(failed, err.Error())
		}
	}
	// The history past its time goes (to the recycle bin of the share).
	expire(ctx, r.Remote, c.Dest, listing, now.Add(-c.Keep()), c.KeepVersions)
	if len(failed) > 20 {
		failed = append(failed[:20], fmt.Sprintf("+%d", len(failed)-20))
	}
	return files, bytes, failed, nil
}

// send uploads one file, keeping the copy it replaces.
func (r *Runner) send(ctx context.Context, dest string, f Folder, rel string, lf localFile, ifm string, keep func(Folder, string, string, bool) error, db *bolt.DB) error {
	local := filepath.Join(f.Local, filepath.FromSlash(rel))
	fh, err := os.Open(local)
	if inUse(err) {
		return ErrInUse
	}
	if err != nil {
		return err
	}
	defer fh.Close()
	fi, err := fh.Stat()
	if err != nil {
		return err
	}
	if fi.Size() != lf.size || !fi.ModTime().Equal(lf.mtime) {
		return nil // changed since the scan: next run
	}
	if ifm != "" {
		if err := keep(f, rel, ifm, false); err != nil {
			return err
		}
	}
	// "*": a copy made on the NAS meanwhile is replaced (it was not this
	// computer's; the one this computer had sent is in the history).
	e, err := r.Remote.Upload(ctx, dest, engine.UploadReq{Rel: path.Join(f.Name, rel), Size: lf.size, MTime: lf.mtime.UnixMilli(), IfMatch: "*", Body: fh})
	if inUse(err) {
		return ErrInUse // locked part of the file (LockFileEx)
	}
	if err != nil {
		return err
	}
	// Written while it was sent: the copy may mix both contents, so it is
	// not recorded and goes again at the next run (the NAS copy then moves
	// into the history like any replaced one).
	if after, err := os.Stat(local); err != nil || after.Size() != lf.size || !after.ModTime().Equal(lf.mtime) {
		return nil
	}
	return saveState(db, f.ID, rel, &fileState{lf.size, lf.mtime.UnixNano(), e.Version})
}

// expire deletes the copies of the history older than before, those past
// the keep newest of each file (0: no limit), and the folders of the
// history left empty.
func expire(ctx context.Context, rm engine.Remote, dest string, l Listing, before time.Time, keep int) {
	left := map[string]int{} // history folders: copies kept
	var gone []string
	type copyAt struct {
		p string
		t time.Time
	}
	byFile := map[string][]copyAt{}
	for p := range l.Files {
		if !strings.HasPrefix(p, HistoryDir+"/") {
			continue
		}
		t, _, ok := parseHistoryName(path.Base(p))
		if !ok {
			continue
		}
		byFile[path.Dir(p)] = append(byFile[path.Dir(p)], copyAt{p, t})
	}
	for dir, cs := range byFile {
		sort.Slice(cs, func(i, j int) bool { return cs[i].t.After(cs[j].t) || cs[i].t.Equal(cs[j].t) && cs[i].p > cs[j].p })
		left[dir] += 0
		for i, c := range cs {
			if c.t.Before(before) || keep > 0 && i >= keep {
				gone = append(gone, c.p)
			} else {
				left[dir]++
			}
		}
	}
	sort.Strings(gone)
	for _, p := range gone {
		if ctx.Err() != nil {
			return
		}
		_ = rm.Delete(ctx, dest, p, "*")
	}
	var dirs []string
	for d, n := range left {
		if n == 0 {
			dirs = append(dirs, d)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return len(dirs[i]) > len(dirs[j]) })
	for _, d := range dirs {
		// Empty folders only (the NAS refuses others); then their parents.
		for p := d; p != HistoryDir && p != "." && strings.HasPrefix(p, HistoryDir+"/"); p = path.Dir(p) {
			if rm.Delete(ctx, dest, p, "*") != nil {
				break
			}
		}
	}
}

// ---- state ----

func loadStates(db *bolt.DB, id string) (map[string]fileState, error) {
	out := map[string]fileState{}
	err := db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket([]byte("f/" + id))
		if b == nil {
			return nil
		}
		return b.ForEach(func(k, v []byte) error {
			var s fileState
			if json.Unmarshal(v, &s) == nil {
				out[string(k)] = s
			}
			return nil
		})
	})
	return out, err
}

func saveState(db *bolt.DB, id, rel string, s *fileState) error {
	return db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucketIfNotExists([]byte("f/" + id))
		if err != nil {
			return err
		}
		if s == nil {
			return b.Delete([]byte(rel))
		}
		v, _ := json.Marshal(s)
		return b.Put([]byte(rel), v)
	})
}

// Forget drops what was sent of a folder (removed from the backup).
func Forget(dbFile, id string) error {
	db, err := bolt.Open(dbFile, 0o600, &bolt.Options{Timeout: 5 * time.Second})
	if err != nil {
		return err
	}
	defer db.Close()
	return db.Update(func(tx *bolt.Tx) error {
		if tx.Bucket([]byte("f/"+id)) == nil {
			return nil
		}
		return tx.DeleteBucket([]byte("f/" + id))
	})
}
