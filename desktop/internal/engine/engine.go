package engine

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fsnotify/fsnotify"
)

// Options configure the engine.
type Options struct {
	StateFile string                  // the state database
	Device    string                  // this computer's name, in conflict copies
	Ignore    []string                // name patterns never synchronized (DefaultIgnore when nil)
	Trash     func(path string) error // local deletions (the OS trash)
	OnEvent   func(Event)             // conflicts, errors, the deletion brake
	// The deletion brake: a round deleting at least BrakeMin files and more
	// than BrakeRatio of the files synchronized waits for the user.
	BrakeMin   int
	BrakeRatio float64
	// Interval between full rounds when nothing is reported (5 minutes,
	// 1 minute on macOS where file contents are not watched).
	Interval time.Duration
	Now      func() time.Time
	// ErrText words an error of a round for the user (nil: err.Error()).
	ErrText func(error) string
	Logf    func(format string, args ...any)
}

// Engine synchronizes the pairs.
type Engine struct {
	opt    Options
	remote Remote
	st     *store

	mu    sync.Mutex
	pairs map[string]*pairRun
	// paused and signedOut are atomic: a round reads them while stop
	// waits for that round, and start may hold mu while waiting for
	// stop — a mutex here could deadlock the three.
	paused    atomic.Bool
	signedOut atomic.Bool
	runCtx    context.Context
}

// Brake describes deletions waiting for the user's decision.
type Brake struct {
	LocalDeletes  int       `json:"localDeletes"`  // files the NAS deleted, to delete here
	RemoteDeletes int       `json:"remoteDeletes"` // files deleted here, to delete on the NAS
	Files         int       `json:"files"`         // files synchronized
	Since         time.Time `json:"since"`
}

// Skipped is a path that is not synchronized, and why.
type Skipped struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// PairStatus is the state of a pair, for the interface.
type PairStatus struct {
	ID        string    `json:"id"`
	Local     string    `json:"local"`
	Remote    string    `json:"remote"`
	State     string    `json:"state"` // idle, syncing, paused, error, brake
	Error     string    `json:"error,omitempty"`
	Pending   int       `json:"pending"`
	Done      int       `json:"done"`
	Current   string    `json:"current,omitempty"`
	Progress  float64   `json:"progress,omitempty"` // of the current file, 0…1
	LastSync  time.Time `json:"lastSync,omitzero"`
	Files     int       `json:"files"`
	Conflicts int       `json:"conflicts"`
	Skipped   []Skipped `json:"skipped,omitempty"`
	Links     int       `json:"links,omitempty"`
	Brake     *Brake    `json:"brake,omitempty"`
}

// Status is the state of the engine.
type Status struct {
	Paused    bool         `json:"paused"`
	SignedOut bool         `json:"signedOut"`
	Pairs     []PairStatus `json:"pairs"`
}

type pairRun struct {
	e *Engine
	p Pair
	n namer
	m matcher

	mu      sync.Mutex // one round at a time
	data    pairData
	pending []change

	smu       sync.Mutex
	status    PairStatus
	conflicts int
	brake     *Brake
	deleted   []time.Time // deletions done recently (the brake counts them)
	// allowedRound: this round's deletions were allowed by the user.
	allowedRound bool
	allowDel     bool
	restore      bool

	trees map[string][]op // this round: local folders trashed whole, with their content's ops

	locks lockState // files made read-only because someone else locked them on the NAS (locks.go)

	kick chan struct{}
	// lmu serializes start and stop; wg counts the goroutines of the
	// current start (watch, poll, loop) so stop returns only once none
	// of them can still touch the local folder or the state database.
	// Without it a round could start after stop returned: invisible on
	// Linux, but on Windows its open files make the folder undeletable
	// (the TestResolve cleanup failure).
	lmu     sync.Mutex
	wg      sync.WaitGroup
	cancel  context.CancelFunc
	wmu     sync.Mutex // guards watcher and watched
	watcher fsWatcher
	watched map[string]bool
}

// fsWatcher is what the engine uses of an fsnotify watcher (a seam for the
// tests: fsnotify's Windows reader serves Add, Remove and Close only between
// two events it has delivered).
type fsWatcher interface {
	Add(name string) error
	Remove(name string) error
	Close() error
	events() <-chan fsnotify.Event
	errs() <-chan error
}

type notifyWatcher struct{ *fsnotify.Watcher }

func (w notifyWatcher) events() <-chan fsnotify.Event { return w.Events }
func (w notifyWatcher) errs() <-chan error            { return w.Errors }

var newWatcher = func() (fsWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return notifyWatcher{w}, nil
}

// New opens the state database.
func New(remote Remote, opt Options) (*Engine, error) {
	if opt.Ignore == nil {
		opt.Ignore = DefaultIgnore
	}
	if opt.BrakeMin == 0 {
		opt.BrakeMin = 20
	}
	if opt.BrakeRatio == 0 {
		opt.BrakeRatio = 0.5
	}
	if opt.Interval == 0 {
		opt.Interval = 5 * time.Minute
		if runtime.GOOS == "darwin" {
			opt.Interval = time.Minute
		}
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	if opt.Logf == nil {
		opt.Logf = log.Printf
	}
	if opt.Trash == nil {
		return nil, errors.New("no trash")
	}
	if err := os.MkdirAll(filepath.Dir(opt.StateFile), 0o700); err != nil {
		return nil, err
	}
	st, err := openStore(opt.StateFile)
	if err != nil {
		return nil, fmt.Errorf("state database: %w", err)
	}
	return &Engine{opt: opt, remote: remote, st: st, pairs: map[string]*pairRun{}}, nil
}

// Close stops the pairs and closes the database.
func (e *Engine) Close() error {
	e.mu.Lock()
	prs := e.list()
	e.mu.Unlock()
	stopAll(prs)
	return e.st.close()
}

// stopAll stops pairs and waits for their rounds. Never with e.mu held: a
// round takes it (isPaused, Trigger…) and the two would wait for each other.
func stopAll(prs []*pairRun) {
	for _, pr := range prs {
		pr.stop()
	}
}

func (e *Engine) event(ev Event) {
	if e.opt.OnEvent != nil {
		e.opt.OnEvent(ev)
	}
}

// SetPairs sets the pairs to synchronize: new ones start (when running),
// removed ones stop and their state is forgotten, changed ones restart.
func (e *Engine) SetPairs(pairs []Pair) error {
	// First stop what changes or goes, outside the lock (see stopAll).
	keep := map[string]bool{}
	var stop []*pairRun
	e.mu.Lock()
	for _, p := range pairs {
		keep[p.ID] = true
		if old := e.pairs[p.ID]; old != nil && !samePair(old.p, p) {
			stop = append(stop, old)
		}
	}
	for id, pr := range e.pairs {
		if !keep[id] {
			stop = append(stop, pr)
		}
	}
	e.mu.Unlock()
	stopAll(stop)

	e.mu.Lock()
	defer e.mu.Unlock()
	for _, p := range pairs {
		if old := e.pairs[p.ID]; old != nil {
			if samePair(old.p, p) {
				continue
			}
			if old.p.Local != p.Local || old.p.Remote != p.Remote {
				_ = e.st.drop(p.ID) // another folder: start from nothing
			}
		}
		pr, err := e.newPair(p)
		if err != nil {
			return err
		}
		e.pairs[p.ID] = pr
		if e.runCtx != nil {
			pr.start(e.runCtx)
		}
	}
	for id := range e.pairs {
		if !keep[id] {
			delete(e.pairs, id)
			_ = e.st.drop(id)
		}
	}
	return nil
}

func samePair(a, b Pair) bool {
	return a.Local == b.Local && a.Remote == b.Remote && strings.Join(a.Exclude, "\x00") == strings.Join(b.Exclude, "\x00") && a.Paused == b.Paused
}

func (e *Engine) newPair(p Pair) (*pairRun, error) {
	d, err := e.st.load(p.ID)
	if err != nil {
		return nil, err
	}
	n := namer{fold: caseInsensitive(p.Local), nfc: runtime.GOOS == "darwin"}
	pr := &pairRun{e: e, p: p, n: n, m: newMatcher(n, e.opt.Ignore, p.Exclude), data: d, kick: make(chan struct{}, 1)}
	pr.status = PairStatus{ID: p.ID, Local: p.Local, Remote: p.Remote, State: "idle"}
	return pr, nil
}

// Pause stops or resumes every transfer.
func (e *Engine) Pause(on bool) {
	e.paused.Store(on)
	e.mu.Lock()
	prs := e.list()
	e.mu.Unlock()
	for _, pr := range prs {
		pr.trigger()
	}
}

func (e *Engine) list() []*pairRun {
	var l []*pairRun
	for _, pr := range e.pairs {
		l = append(l, pr)
	}
	sort.Slice(l, func(i, j int) bool { return l[i].p.ID < l[j].p.ID })
	return l
}

func (e *Engine) isPaused() bool {
	return e.paused.Load() || e.signedOut.Load()
}

// Trigger asks every pair for a round now.
func (e *Engine) Trigger() {
	e.mu.Lock()
	prs := e.list()
	e.mu.Unlock()
	for _, pr := range prs {
		pr.trigger()
	}
}

// ResolveBrake answers the deletion brake of a pair: apply the deletions,
// or restore the files (downloaded or sent again instead).
func (e *Engine) ResolveBrake(id string, apply bool) {
	e.mu.Lock()
	pr := e.pairs[id]
	e.mu.Unlock()
	if pr == nil {
		return
	}
	pr.smu.Lock()
	if apply {
		pr.allowDel = true
	} else {
		pr.restore = true
	}
	pr.smu.Unlock()
	pr.trigger()
}

// Status returns the state of every pair.
func (e *Engine) Status() Status {
	e.mu.Lock()
	s := Status{Paused: e.paused.Load(), SignedOut: e.signedOut.Load()}
	prs := e.list()
	e.mu.Unlock()
	for _, pr := range prs {
		pr.smu.Lock()
		ps := pr.status
		ps.Conflicts = pr.conflicts
		if pr.brake != nil {
			b := *pr.brake
			ps.Brake = &b
		}
		pr.smu.Unlock()
		s.Pairs = append(s.Pairs, ps)
	}
	return s
}

// Run synchronizes in the background until ctx ends.
func (e *Engine) Run(ctx context.Context) {
	e.mu.Lock()
	e.runCtx = ctx
	for _, pr := range e.list() {
		pr.start(ctx)
	}
	e.mu.Unlock()
	<-ctx.Done()
	e.mu.Lock()
	e.runCtx = nil
	prs := e.list()
	e.mu.Unlock()
	stopAll(prs)
}

// SyncOnce makes rounds on every pair until nothing is left (at most a few).
func (e *Engine) SyncOnce(ctx context.Context) error {
	e.mu.Lock()
	prs := e.list()
	e.mu.Unlock()
	var errs []error
	for _, pr := range prs {
		for range 5 {
			again, err := pr.round(ctx)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", pr.p.Local, err))
				break
			}
			if !again {
				break
			}
		}
	}
	return errors.Join(errs...)
}

func (pr *pairRun) trigger() {
	select {
	case pr.kick <- struct{}{}:
	default:
	}
}

func (pr *pairRun) setStatus(f func(*PairStatus)) {
	pr.smu.Lock()
	f(&pr.status)
	pr.smu.Unlock()
}

func (pr *pairRun) setCurrent(p string, size, done int64) {
	pr.setStatus(func(s *PairStatus) {
		s.Current = p
		s.Progress = 0
		if size > 0 {
			s.Progress = float64(done) / float64(size)
		}
	})
}

func (pr *pairRun) start(ctx context.Context) {
	pr.lmu.Lock()
	defer pr.lmu.Unlock()
	if pr.cancel != nil {
		return // already running
	}
	ctx, cancel := context.WithCancel(ctx)
	pr.cancel = cancel
	if w, err := newWatcher(); err == nil {
		pr.wmu.Lock()
		pr.watcher, pr.watched = w, map[string]bool{}
		pr.wmu.Unlock()
		pr.wg.Add(1)
		go func() { defer pr.wg.Done(); pr.watch(ctx, w) }()
	}
	pr.wg.Add(2)
	go func() { defer pr.wg.Done(); pr.poll(ctx) }()
	go func() { defer pr.wg.Done(); pr.loop(ctx) }()
}

// stop cancels the pair and waits until its goroutines have all exited:
// when it returns, nothing watches, scans or writes the local folder any
// more, so the folder can be removed (Windows) and the state database
// closed safely.
func (pr *pairRun) stop() {
	pr.lmu.Lock()
	defer pr.lmu.Unlock()
	if pr.cancel != nil {
		pr.cancel()
		pr.cancel = nil
	}
	pr.mu.Lock() // wait for the round in progress
	pr.wmu.Lock()
	if pr.watcher != nil {
		// Close is synchronous on Windows too: the directory handles
		// are released before it returns.
		pr.watcher.Close()
		pr.watcher = nil
	}
	pr.wmu.Unlock()
	pr.mu.Unlock() // a loop waiting for a round must be able to finish
	pr.wg.Wait()
}

// loop makes rounds when something changes (debounced), and regularly.
func (pr *pairRun) loop(ctx context.Context) {
	backoff := 5 * time.Second
	for {
		if ctx.Err() != nil {
			return // stopped while waiting: do not start another round
		}
		again, err := pr.round(ctx)
		next := pr.e.opt.Interval
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			next = backoff
			backoff = min(backoff*2, 5*time.Minute)
		case again:
			next = time.Second
			backoff = 5 * time.Second
		default:
			backoff = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-pr.kick:
			// Let a burst of changes end (a folder being copied), but not
			// forever: a file written every second still syncs.
			t := time.NewTimer(1500 * time.Millisecond)
			deadline := time.Now().Add(30 * time.Second)
		wait:
			for {
				select {
				case <-pr.kick:
					if time.Now().Before(deadline) {
						t.Reset(min(1500*time.Millisecond, time.Until(deadline)))
					}
				case <-t.C:
					break wait
				case <-ctx.Done():
					return
				}
			}
		case <-time.After(next):
		}
	}
}

// poll waits for changes on the NAS (long poll) and starts a round.
func (pr *pairRun) poll(ctx context.Context) {
	for ctx.Err() == nil {
		pr.mu.Lock()
		cur := pr.data.cursor
		pr.mu.Unlock()
		if cur == "" || pr.e.isPaused() {
			sleep(ctx, 10*time.Second)
			continue
		}
		c, err := pr.e.remote.Changes(ctx, pr.p.Remote, cur, 50*time.Second)
		if err != nil {
			sleep(ctx, 30*time.Second)
			continue
		}
		if c.Reset || len(c.Entries) > 0 || len(c.Deleted) > 0 {
			pr.trigger()
			sleep(ctx, 3*time.Second) // the round moves the cursor on
		}
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// watch follows local changes (folders only: one watch each). It reads the
// watcher until stop closes it, also once ctx is cancelled: on Windows the
// watcher's reader goroutine blocks on an event nobody reads, and Add or
// Remove (the round in progress, holding pr.mu) wait for that goroutine, so
// returning early deadlocked stop (it waits for pr.mu) and the long poll.
func (pr *pairRun) watch(ctx context.Context, w fsWatcher) {
	events, errs, done := w.events(), w.errs(), ctx.Done()
	for {
		select {
		case <-done:
			done = nil // stopping: keep draining until the watcher is closed
		case ev, ok := <-events:
			if !ok {
				return // closed by stop
			}
			if done == nil || strings.HasPrefix(filepath.Base(ev.Name), partPrefix) {
				continue
			}
			// The engine's own chmod of a locked file is no change.
			if ev.Op == fsnotify.Chmod && pr.ownEvent(ev.Name) {
				continue
			}
			pr.trigger()
		case _, ok := <-errs:
			if !ok {
				errs = nil
				continue
			}
			if done != nil {
				pr.trigger() // events lost (overflow): look at everything
			}
		}
	}
}

const maxWatches = 20000

func (pr *pairRun) updateWatches(dirs []string) {
	pr.wmu.Lock()
	defer pr.wmu.Unlock()
	if pr.watcher == nil {
		return
	}
	now := map[string]bool{}
	for _, d := range dirs {
		now[d] = true
		if !pr.watched[d] && len(pr.watched) < maxWatches {
			if pr.watcher.Add(d) == nil {
				pr.watched[d] = true
			}
		}
	}
	for d := range pr.watched {
		if !now[d] {
			_ = pr.watcher.Remove(d)
			delete(pr.watched, d)
		}
	}
}

// round is one synchronization of the pair. again: more work is waiting.
func (pr *pairRun) round(ctx context.Context) (again bool, err error) {
	pr.mu.Lock()
	defer pr.mu.Unlock()
	if pr.p.Paused || pr.e.isPaused() {
		pr.setStatus(func(s *PairStatus) { s.State, s.Current = "paused", "" })
		return false, nil
	}
	pr.setStatus(func(s *PairStatus) { s.State, s.Error = "syncing", "" })
	again, err = pr.sync(ctx)
	pr.flush()
	pr.smu.Lock()
	braked := pr.brake != nil
	pr.smu.Unlock()
	pr.setStatus(func(s *PairStatus) {
		s.Current, s.Progress = "", 0
		switch {
		case errors.Is(err, context.Canceled):
			s.State = "idle"
		case err != nil:
			s.State, s.Error = "error", err.Error()
			if pr.e.opt.ErrText != nil {
				s.Error = pr.e.opt.ErrText(err)
			}
		default:
			s.LastSync = pr.e.opt.Now()
			s.State = "idle"
			if braked {
				s.State = "brake"
			}
		}
	})
	if errors.Is(err, ErrUnauthorized) {
		if pr.e.signedOut.CompareAndSwap(false, true) {
			pr.e.event(Event{Kind: "signedout", Msg: err.Error()})
		}
	}
	if err != nil && !errors.Is(err, context.Canceled) {
		pr.e.opt.Logf("%s: %v", pr.p.Local, err)
	}
	return again, err
}

// pull follows the change feed of the NAS into the remote tree.
func (pr *pairRun) pull(ctx context.Context) error {
	cursor := pr.data.cursor
	var fresh map[string]*RemoteEntry
	var changes []change
	for {
		c, err := pr.e.remote.Changes(ctx, pr.p.Remote, cursor, 0)
		if err != nil {
			return err
		}
		if c.Reset && fresh == nil {
			fresh = map[string]*RemoteEntry{}
		}
		for i := range c.Entries {
			r := c.Entries[i]
			if fresh != nil {
				fresh[r.Path] = &r
				continue
			}
			pr.data.remote[r.Path] = &r
			changes = append(changes, change{bRemote, r.Path, &r})
		}
		for _, d := range c.Deleted {
			if fresh != nil {
				delete(fresh, d)
				continue
			}
			delete(pr.data.remote, d)
			changes = append(changes, change{bRemote, d, nil})
		}
		cursor = c.Cursor
		if !c.More {
			break
		}
	}
	if fresh != nil {
		pr.data.remote = fresh
		pr.data.cursor = cursor
		return pr.e.st.replaceRemote(pr.p.ID, fresh, cursor)
	}
	pr.data.cursor = cursor
	return pr.e.st.write(pr.p.ID, changes, &cursor)
}

// buildView keys the three trees, leaving out what is not synchronized.
func (pr *pairRun) buildView(sc scanResult) (view, []Skipped) {
	v := view{local: sc.entries, remote: map[string]*RemoteEntry{}, base: map[string]*BaseEntry{}, unreadable: sc.unreadable, localID: pr.localIDOf}
	var skipped []Skipped
	for p, why := range sc.skipped {
		skipped = append(skipped, Skipped{p, why})
	}
	paths := make([]string, 0, len(pr.data.remote))
	for p := range pr.data.remote {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if pr.m.ignored(p) {
			continue
		}
		if why := localProblem(p); why != "" {
			skipped = append(skipped, Skipped{p, why})
			continue
		}
		k := pr.n.key(p)
		if o := v.remote[k]; o != nil {
			skipped = append(skipped, Skipped{p, "another item on the NAS has the same name but for case or accents: " + o.Path})
			continue
		}
		v.remote[k] = pr.data.remote[p]
	}
	for k, b := range pr.data.base {
		if pr.m.ignored(b.Path) {
			pr.forget(k) // excluded since: neither side is touched
			continue
		}
		v.base[k] = b
	}
	sort.Slice(skipped, func(i, j int) bool { return skipped[i].Path < skipped[j].Path })
	return v, skipped
}

// ErrNoKey: an encrypted pair whose key is not loaded (it would otherwise
// sync in plaintext).
var ErrNoKey = errors.New("the key of this encrypted folder is missing")

func (pr *pairRun) sync(ctx context.Context) (bool, error) {
	if pr.p.Encrypted {
		if k, ok := pr.e.remote.(interface{ HasFolder(string) bool }); !ok || !k.HasFolder(pr.p.Remote) {
			return false, ErrNoKey
		}
	}
	if err := pr.pull(ctx); err != nil {
		return false, err
	}
	sc, err := scanLocal(pr.p.Local, pr.n, pr.m)
	if err != nil {
		return false, err
	}
	pr.updateWatches(sc.dirs)
	v, skipped := pr.buildView(sc)
	pl := makePlan(v)
	pr.fetchHashes(ctx, pl)

	files := 0
	for _, b := range pr.data.base {
		if !b.Dir {
			files++
		}
	}
	ld, rd := pl.deletions()
	// Nothing of the NAS decrypts but something is there: a wrong key, not
	// files deleted on the NAS.
	if pr.p.Encrypted && ld > 0 && len(pr.data.remote) == 0 {
		if u, ok := pr.e.remote.(interface{ Undecipherable(string) int }); ok && u.Undecipherable(pr.p.Remote) > 0 {
			return false, ErrWrongKey
		}
	}
	pr.smu.Lock()
	allow, restore := pr.allowDel, pr.restore
	pr.allowDel, pr.restore = false, false
	pr.allowedRound = allow || restore
	if pr.allowedRound {
		pr.deleted = nil
	}
	// Deletions done in the last 10 minutes count too: a folder emptied
	// a few files per round still trips the brake.
	recent := 0
	cut := pr.e.opt.Now().Add(-10 * time.Minute)
	kept := pr.deleted[:0]
	for _, t := range pr.deleted {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	pr.deleted = kept
	if ld+rd > 0 {
		recent = len(kept)
	}
	n := ld + rd + recent
	brake := !allow && !restore && n >= pr.e.opt.BrakeMin && float64(n) > pr.e.opt.BrakeRatio*float64(files+recent)
	first := brake && pr.brake == nil
	if brake {
		pr.brake = &Brake{LocalDeletes: ld, RemoteDeletes: rd, Files: files, Since: pr.e.opt.Now()}
	} else {
		pr.brake = nil
	}
	pr.smu.Unlock()
	if first {
		pr.e.event(Event{Kind: "brake", Pair: pr.p.ID, Msg: fmt.Sprintf("%d/%d", ld+rd, files)})
	}

	work := 0
	for _, o := range pl.ops {
		if o.kind != opRecord && o.kind != opForget {
			work++
		}
	}
	pr.setStatus(func(s *PairStatus) {
		s.Pending, s.Done, s.Skipped, s.Links = work, 0, skipped, sc.links
		if len(s.Skipped) > 200 {
			s.Skipped = s.Skipped[:200]
		}
	})
	again := pl.again
	pr.smu.Lock()
	conflictsBefore := pr.conflicts
	pr.smu.Unlock()
	covered := pr.wholeTrees(pl, sc)
	var firstErr error
	errCount := 0
	var lockedSkips []Skipped
	for _, o := range pl.ops {
		if ctx.Err() != nil {
			return again, ctx.Err()
		}
		if pr.e.isPaused() {
			return true, nil
		}
		del := o.kind == opDeleteLocal || o.kind == opDeleteRemote
		if del && brake {
			continue
		}
		if del && restore {
			// Restored instead: without a base, the side that still has
			// the file sends it again.
			pr.forget(o.key)
			again = true
			continue
		}
		if covered[o.key] {
			continue // trashed with its folder
		}
		var err error
		if kids, ok := pr.trees[o.key]; ok && o.kind == opDeleteLocal {
			err = pr.deleteTree(o, kids)
		} else {
			err = pr.exec(ctx, o)
		}
		switch {
		case err == nil:
		case errors.Is(err, errSkip):
			again = true
		case errors.Is(err, ErrUnauthorized), errors.Is(err, context.Canceled):
			return again, err
		case isLocked(err):
			// Someone else locked it on the NAS: kept here, sent again later.
			msg, _ := lockedSkip(err)
			lockedSkips = append(lockedSkips, Skipped{o.key, msg})
		default:
			errCount++
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", o.key, err)
			}
			pr.e.opt.Logf("%s %s: %v", o.kind, o.key, err)
		}
		if o.kind != opRecord && o.kind != opForget {
			pr.setStatus(func(s *PairStatus) { s.Done++ })
		}
	}
	pr.smu.Lock()
	moreConflicts := pr.conflicts != conflictsBefore
	pr.smu.Unlock()
	if moreConflicts {
		again = true // the conflict copies go to the NAS at the next round
	}
	if ctx.Err() == nil {
		pr.applyLocks(ctx)
	}
	pr.setStatus(func(s *PairStatus) {
		n := 0
		for _, b := range pr.data.base {
			if !b.Dir {
				n++
			}
		}
		s.Files = n
		if len(lockedSkips) > 0 && len(s.Skipped) < 200 {
			s.Skipped = append(s.Skipped, lockedSkips...)
		}
	})
	if firstErr != nil {
		if errCount > 1 {
			firstErr = fmt.Errorf("%w (and %d other errors)", firstErr, errCount-1)
		}
		pr.e.event(Event{Kind: "error", Pair: pr.p.ID, Msg: firstErr.Error()})
		return again, firstErr
	}
	return again, nil
}

// fetchHashes asks the NAS for the hashes the comparisons need.
func (pr *pairRun) fetchHashes(ctx context.Context, pl plan) {
	var need []string
	for _, o := range pl.ops {
		if o.kind == opCompare && o.r.Hash == "" {
			need = append(need, o.r.Path)
		}
	}
	for len(need) > 0 {
		n := min(len(need), 500)
		got, err := pr.e.remote.Hashes(ctx, pr.p.Remote, need[:n])
		if err != nil {
			return
		}
		for p, h := range got {
			if r := pr.data.remote[p]; r != nil {
				r.Hash = h
				pr.queue(change{bRemote, p, r})
			}
		}
		need = need[n:]
	}
}

// wholeTrees finds the local folders deleted on the NAS with everything in
// them: they go to the trash whole instead of file by file. It returns the
// ops covered by such a folder.
func (pr *pairRun) wholeTrees(pl plan, sc scanResult) map[string]bool {
	pr.trees = map[string][]op{}
	del := map[string]op{}
	for _, o := range pl.ops {
		if o.kind == opDeleteLocal && o.b != nil {
			del[o.key] = o
		}
	}
	covered := map[string]bool{}
	// Shallowest first, so that a folder inside another is covered by it.
	var dirs []string
	for k, o := range del {
		if o.b.Dir {
			dirs = append(dirs, k)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return depth(dirs[i]) < depth(dirs[j]) })
	for _, d := range dirs {
		if covered[d] {
			continue
		}
		var kids []op
		whole := true
		for k := range sc.entries {
			if !isUnder(k, d) {
				continue
			}
			o, ok := del[k]
			if !ok {
				whole = false // something here stays (new, or changed)
				break
			}
			kids = append(kids, o)
		}
		if !whole {
			continue
		}
		pr.trees[d] = kids
		for _, o := range kids {
			covered[o.key] = true
		}
	}
	return covered
}

// deleteTree trashes a local folder whose whole content was deleted on the
// NAS, after checking every file is still as synchronized.
func (pr *pairRun) deleteTree(d op, kids []op) error {
	for _, o := range kids {
		if o.b.Dir {
			continue
		}
		if cur := statLocal(pr.p.Local, o.b.local()); cur != nil && (cur.Dir || cur.Size != o.b.Size || cur.MTime != o.b.LocalMTime) {
			return errSkip // changed meanwhile: decided file by file next round
		}
	}
	if !pr.onlyJunkOrKnown(d.b.local(), kids) {
		return errSkip
	}
	pr.writableAgain(pr.abs(d.b.local()))
	if err := pr.e.opt.Trash(pr.abs(d.b.local())); err != nil {
		return fmt.Errorf("move to the trash: %w", err)
	}
	for _, o := range kids {
		pr.forget(o.key)
	}
	pr.forget(d.key)
	return nil
}
