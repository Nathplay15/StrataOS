package engine

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"
)

// File locks of the NAS (0.21, feature "locks"): a file someone else
// locked on the NAS is made read-only on this computer, and writable again
// once they unlock it (or the lock expires). Only the write bits the
// engine took away are given back, recorded in the state database, so a
// file the user made read-only stays so. A change made anyway (or before
// the lock arrived) is refused by the NAS with 423: the file is listed as
// not synchronized and sent again at a later round.

// RemoteLock is a lock of the NAS inside a followed folder (Path relative
// to it, "" for the folder itself).
type RemoteLock struct {
	Path  string
	Owner string
	Name  string // display name of the owner
	Deep  bool   // a folder with everything in it
	Mine  bool   // held by this account
}

// Locker is a Remote that reports the locks of a folder.
type Locker interface {
	Locks(ctx context.Context, folder string) ([]RemoteLock, error)
}

// LockedError: the NAS refused a change because someone else locked the file.
type LockedError struct{ Msg string }

func (e *LockedError) Error() string { return e.Msg }

var kReadOnly = []byte("readonly")

// lockState is the per-pair memory of the files made read-only.
type lockState struct {
	mu     sync.Mutex
	loaded bool
	ro     map[string]uint32    // local absolute path → its mode before
	self   map[string]time.Time // paths chmodded here (their watch events are ours)
}

func (s *store) readOnly(id string) map[string]uint32 {
	out := map[string]uint32{}
	_ = s.db.View(func(tx *bolt.Tx) error {
		if b := pairBucket(tx, id, false); b != nil {
			if v := b.Bucket(bMeta).Get(kReadOnly); v != nil {
				_ = json.Unmarshal(v, &out)
			}
		}
		return nil
	})
	return out
}

func (s *store) setReadOnly(id string, m map[string]uint32) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := pairBucket(tx, id, true)
		if b == nil {
			return bolt.ErrBucketNotFound
		}
		if len(m) == 0 {
			return b.Bucket(bMeta).Delete(kReadOnly)
		}
		v, err := json.Marshal(m)
		if err != nil {
			return err
		}
		return b.Bucket(bMeta).Put(kReadOnly, v)
	})
}

func (pr *pairRun) lockLoad() {
	if !pr.locks.loaded {
		pr.locks.ro = pr.e.st.readOnly(pr.p.ID)
		pr.locks.self = map[string]time.Time{}
		pr.locks.loaded = true
	}
}

// chmodSelf changes a mode and remembers it was the engine.
func (pr *pairRun) chmodSelf(p string, mode os.FileMode) error {
	pr.locks.self[p] = pr.e.opt.Now()
	return os.Chmod(p, mode)
}

// ownEvent tells whether a watch event is the engine's own chmod.
func (pr *pairRun) ownEvent(p string) bool {
	pr.locks.mu.Lock()
	defer pr.locks.mu.Unlock()
	t, ok := pr.locks.self[p]
	if ok && pr.e.opt.Now().Sub(t) > 5*time.Second {
		delete(pr.locks.self, p)
		return false
	}
	return ok
}

// writableAgain gives the write bits back to the files made read-only at
// or under the local path p (before the engine itself replaces, moves or
// deletes them: Windows refuses that on a read-only file).
func (pr *pairRun) writableAgain(p string) {
	pr.locks.mu.Lock()
	defer pr.locks.mu.Unlock()
	pr.lockLoad()
	changed := false
	for f, mode := range pr.locks.ro {
		if f != p && !strings.HasPrefix(f, p+string(filepath.Separator)) {
			continue
		}
		if fi, err := os.Lstat(f); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o222 == 0 {
			_ = pr.chmodSelf(f, fi.Mode().Perm()|os.FileMode(mode)&0o222)
		}
		delete(pr.locks.ro, f)
		changed = true
	}
	if changed {
		_ = pr.e.st.setReadOnly(pr.p.ID, pr.locks.ro)
	}
}

// applyLocks follows the locks of the NAS on the synchronized files.
func (pr *pairRun) applyLocks(ctx context.Context) {
	lk, ok := pr.e.remote.(Locker)
	if !ok || pr.p.Encrypted {
		return
	}
	locks, err := lk.Locks(ctx, pr.p.Remote)
	if err != nil {
		return // an older NAS, or offline: nothing changes
	}
	exact := map[string]RemoteLock{}
	var deep []RemoteLock
	for _, l := range locks {
		if l.Mine {
			continue
		}
		if l.Deep {
			deep = append(deep, l)
		}
		exact[l.Path] = l
	}
	want := map[string]bool{}
	for _, b := range pr.data.base {
		if b.Dir {
			continue
		}
		_, ok := exact[b.Path]
		for _, d := range deep {
			if ok {
				break
			}
			ok = d.Path == "" || strings.HasPrefix(b.Path, d.Path+"/")
		}
		if ok {
			want[pr.abs(b.local())] = true
		}
	}
	pr.locks.mu.Lock()
	defer pr.locks.mu.Unlock()
	pr.lockLoad()
	changed := false
	for p := range want {
		fi, err := os.Lstat(p)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		perm := fi.Mode().Perm()
		if perm&0o222 == 0 {
			continue // read-only already (by us, or by the user)
		}
		if err := pr.chmodSelf(p, perm&^0o222); err == nil {
			if _, had := pr.locks.ro[p]; !had || pr.locks.ro[p]&0o222 == 0 {
				pr.locks.ro[p] = uint32(perm)
			}
			changed = true
		}
	}
	for p, mode := range pr.locks.ro {
		if want[p] {
			continue
		}
		if fi, err := os.Lstat(p); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o222 == 0 {
			_ = pr.chmodSelf(p, fi.Mode().Perm()|os.FileMode(mode)&0o222)
		}
		delete(pr.locks.ro, p)
		changed = true
	}
	if changed {
		_ = pr.e.st.setReadOnly(pr.p.ID, pr.locks.ro)
	}
}

func isLocked(err error) bool {
	var le *LockedError
	return errors.As(err, &le)
}

// lockedSkip words a change the NAS refused because of a lock.
func lockedSkip(err error) (string, bool) {
	var le *LockedError
	if errors.As(err, &le) {
		return le.Msg, true
	}
	return "", false
}
