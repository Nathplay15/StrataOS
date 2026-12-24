package tiering

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

// skipDir are folders never looked into: recycle bins, snapshots, system
// folders of the NAS and of other systems.
func skipDir(name string) bool {
	switch name {
	case ".recycle", "#recycle", ".snapshots", ".zfs", "@eaDir", ".Trash", "lost+found", ".AppleDB", ".AppleDouble":
		return true
	}
	return strings.HasPrefix(name, ".strata") || strings.HasPrefix(name, ".Trash-")
}

// skipFile are files that always stay (lock and temporary files).
func skipFile(name string) bool {
	return strings.HasPrefix(name, "~$") || strings.HasPrefix(name, ".~lock") || strings.HasPrefix(name, "._") ||
		name == ".DS_Store" || strings.HasSuffix(name, ".part") || strings.HasSuffix(name, ".tmp")
}

// lastUse is when a file was last used, as the rule sees it. Since is set
// when the recording of access times was switched on for the rule: older
// access times mean nothing, so no file counts as unused before that.
func lastUse(r Rule, st *unix.Stat_t) time.Time {
	t := time.Unix(0, nsOf(st.Mtim))
	// With "changed" (a volume without access times) the access time only
	// moves when a file comes back from the cloud: it counts as a use.
	if a := time.Unix(0, nsOf(st.Atim)); a.After(t) {
		t = a
	}
	if r.Since.After(t) {
		t = r.Since
	}
	return t
}

// Eligible tells whether a file may move to the cloud now.
func (e *Engine) Eligible(r Rule, st *unix.Stat_t) bool {
	if st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Size < r.MinSize || st.Size == 0 {
		return false
	}
	return e.Now().Sub(lastUse(r, st)) >= time.Duration(r.Days)*24*time.Hour
}

// Scan is the pass of a rule: placeholders are checked (moved, changed
// while unprotected, left half done) and cold files move to the cloud. It
// stops at the first sign that the bucket cannot be reached: nothing has
// changed on the NAS for the files not yet moved.
func (e *Engine) Scan(ctx context.Context, r Rule, offload bool) Run {
	run := Run{At: e.Now()}
	fi, err := os.Stat(r.Folder)
	if err != nil || !fi.IsDir() {
		run.Err = "folder not found: " + r.Folder
		return run
	}
	seen := map[string]bool{}
	var stop error
	failures := 0
	walkErr := filepath.WalkDir(r.Folder, func(p string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != r.Folder && skipDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || skipFile(d.Name()) {
			return nil
		}
		m, _ := ReadMeta(p)
		if m != nil {
			seen[m.Key] = true
			e.adopt(ctx, r, p, m)
			return nil
		}
		if !offload || failures >= 20 {
			return nil
		}
		var st unix.Stat_t
		if unix.Lstat(p, &st) != nil || !e.Eligible(r, &st) {
			return nil
		}
		freed, err := e.Offload(ctx, r, p)
		switch {
		case err == nil:
			run.Moved++
			run.Bytes += freed
		case errors.Is(err, ErrInUse), errors.Is(err, ErrChanged):
		default:
			var u *UnreachableError
			if errors.As(err, &u) || errors.Is(err, context.Canceled) {
				stop = err
				return fs.SkipAll
			}
			failures++
			e.Idx.AddEvent("offload-failed", p, err.Error())
			slog.Warn("tiering: move to the cloud", "file", p, "err", err)
		}
		return nil
	})
	if stop == nil && walkErr != nil {
		stop = walkErr
	}
	if stop != nil {
		run.Err = stop.Error()
		return run
	}
	// Placeholders of the rule not met in the folder: moved elsewhere on
	// the volume, or deleted.
	stubs, _ := e.Idx.Stubs(r.ID)
	for _, s := range stubs {
		if seen[s.Key] {
			continue
		}
		if p := e.locate(r, s); p != "" {
			_ = e.Idx.SetPath(s.Key, p)
			_ = e.Guard.Watch(p)
			continue
		}
		if !homePresent(s) {
			continue // its filesystem is not mounted there: not deleted
		}
		// Deleted: its cloud copy goes after the grace period.
		_ = e.Idx.Remove(s.Key, e.Now().Add(time.Duration(e.Config().GraceDays)*24*time.Hour))
	}
	if failures >= 20 {
		run.Err = "several files could not move to the cloud (see the events)"
	}
	return run
}

// adopt takes a placeholder found on the volume into account: index, mark,
// a half-done move or recall is finished, a conflict is resolved.
func (e *Engine) adopt(ctx context.Context, r Rule, p string, m *Meta) {
	if m.State != stateStub {
		// Left by a stop in the middle: the cloud copy is complete in both
		// cases, the content comes back.
		if err := e.RecallPath(ctx, p); err != nil {
			slog.Warn("tiering: finish an interrupted operation", "file", p, "err", err)
		}
		return
	}
	var st unix.Stat_t
	if unix.Lstat(p, &st) == nil && conflicted(&st, m) {
		_ = e.RecallPath(ctx, p)
		return
	}
	_ = e.Idx.Unpurge(m.Key)
	if s, ok := e.Idx.Get(m.Key); !ok || s.Path != p {
		st2 := Stub{Key: m.Key, Rule: m.Rule, Path: p, Size: m.Size, At: e.Now()}
		if ok {
			st2 = s
			st2.Path = p
		}
		st2.FSID = fsidOf(p)
		if st2.Rule == "" {
			st2.Rule = r.ID
		}
		if h, _, err := unix.NameToHandleAt(unix.AT_FDCWD, p, 0); err == nil {
			st2.Handle, st2.HType = h.Bytes(), h.Type()
		}
		_ = e.Idx.Put(st2)
	}
	if err := e.Guard.Watch(p); err != nil {
		slog.Warn("tiering: protect a placeholder", "file", p, "err", err)
	}
}

// locate finds where a placeholder is now: its path, else its file handle
// (renamed or moved on the same volume). "" when it is gone.
func (e *Engine) locate(r Rule, s Stub) string {
	if m, _ := ReadMeta(s.Path); m != nil && m.Key == s.Key {
		return s.Path
	}
	if len(s.Handle) == 0 {
		return ""
	}
	mnt, err := os.Open(r.Folder)
	if err != nil {
		return ""
	}
	defer mnt.Close()
	fd, err := unix.OpenByHandleAt(int(mnt.Fd()), unix.NewFileHandle(s.HType, s.Handle), unix.O_PATH|unix.O_CLOEXEC)
	if err != nil {
		return ""
	}
	defer unix.Close(fd)
	p, err := os.Readlink("/proc/self/fd/" + strconv.Itoa(fd))
	if err != nil || strings.HasSuffix(p, " (deleted)") {
		return ""
	}
	if m, _ := ReadMeta(p); m != nil && m.Key == s.Key {
		return p
	}
	return ""
}

// Protect marks every placeholder of the index (start of the daemon).
// It answers how many are protected.
func (e *Engine) Protect() int {
	cfg := e.Config()
	rules := map[string]Rule{}
	for _, r := range cfg.Rules {
		rules[r.ID] = r
	}
	stubs, err := e.Idx.Stubs("")
	if err != nil {
		slog.Error("tiering index", "err", err)
		return 0
	}
	n := 0
	for _, s := range stubs {
		r, ok := rules[s.Rule]
		if !ok {
			r = Rule{Folder: filepath.Dir(s.Path)}
		}
		p := e.locate(r, s)
		if p == "" {
			continue // checked at the next pass of the rule
		}
		if p != s.Path {
			_ = e.Idx.SetPath(s.Key, p)
		}
		if err := e.Guard.Watch(p); err != nil {
			slog.Warn("tiering: protect a placeholder", "file", p, "err", err)
			continue
		}
		n++
	}
	return n
}

// RecallAll brings back every file of a rule ("" = every rule). It stops
// when the bucket cannot be reached.
func (e *Engine) RecallAll(ctx context.Context, rule string) (int, error) {
	stubs, err := e.Idx.Stubs(rule)
	if err != nil {
		return 0, err
	}
	cfg := e.Config()
	rules := map[string]Rule{}
	for _, r := range cfg.Rules {
		rules[r.ID] = r
	}
	n := 0
	var firstErr error
	for _, s := range stubs {
		if ctx.Err() != nil {
			return n, ctx.Err()
		}
		r, ok := rules[s.Rule]
		if !ok {
			r = Rule{Folder: filepath.Dir(s.Path)}
		}
		p := e.locate(r, s)
		if p == "" {
			if !homePresent(s) {
				// Its volume (or dataset, or encrypted folder) is not
				// mounted: it stays in the cloud and in the index.
				if firstErr == nil {
					firstErr = fmt.Errorf("%s: its volume is not available", s.Path)
				}
				continue
			}
			_ = e.Idx.Remove(s.Key, e.Now().Add(time.Duration(cfg.GraceDays)*24*time.Hour))
			continue
		}
		if err := e.RecallPath(ctx, p); err != nil {
			var u *UnreachableError
			if errors.As(err, &u) || errors.Is(err, unix.EPERM) {
				return n, err
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		n++
	}
	return n, firstErr
}

// Purge deletes the cloud copies whose time has come.
func (e *Engine) Purge(ctx context.Context) error {
	keys, err := e.Idx.DuePurges(e.Now())
	if err != nil {
		return err
	}
	_, _, b := e.state()
	for _, k := range keys {
		if err := b.Delete(ctx, k); err != nil {
			return err
		}
		_ = e.Idx.Purged(k)
	}
	return nil
}
