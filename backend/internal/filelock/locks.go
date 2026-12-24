// Package filelock keeps the file locks of the shared folders and their
// shared labels.
//
// A lock says "Alice is working on this file": until it is released or
// expires, every other account (administrators included) may read the file
// but not change, rename, move or delete it, whichever way they reach it
// (file manager, WebDAV, the desktop app, phones). The owner keeps full
// access. An administrator may break any lock. Locks are keyed by the
// absolute path on the NAS; a folder lock (Deep) covers everything in it,
// which is what a WebDAV client asks for with "Depth: infinity".
//
// Labels are coloured tags shared by everyone who can read a shared folder
// (labels.go). This file holds the pure logic; the api package gathers the
// facts (rights, smbstatus, WebDAV) around it.
package filelock

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"strataos/internal/sys"
)

// Sources of a lock.
const (
	SourceWeb     = "web"     // the file manager (or the API)
	SourceWebDAV  = "webdav"  // a WebDAV client (LOCK)
	SourceDesktop = "desktop" // the desktop app
)

// Durations a lock may have.
const (
	DefaultDuration = 8 * time.Hour
	MaxDuration     = 7 * 24 * time.Hour
	// MaxDAVDuration caps the timeout a WebDAV client asks for (they
	// refresh their locks while the file is open).
	MaxDAVDuration = 24 * time.Hour
)

// Limits keep a runaway client from filling the table.
const (
	MaxLocks        = 20000
	MaxLocksPerUser = 2000
)

// Lock is one locked file or folder.
type Lock struct {
	Path    string    `json:"path"`  // absolute path on the NAS
	Owner   string    `json:"owner"` // account holding it
	Since   time.Time `json:"since"`
	Expires time.Time `json:"expires"`
	Source  string    `json:"source"`
	// Deep: a folder locked with everything in it.
	Deep bool `json:"deep,omitempty"`
	// Note: an optional word from the owner ("editing the budget").
	Note string `json:"note,omitempty"`
	// Token: the lock token given to the WebDAV client, and DAV what the
	// WebDAV server needs to take the lock again after a restart. Saved in
	// the locks file, never shown (lockView).
	Token string   `json:"-"`
	DAV   *DAVLock `json:"-"`
}

// DAVLock is what a WebDAV lock asked for (golang.org/x/net/webdav
// LockDetails): its name in the WebDAV tree, the client's owner XML and
// its depth.
type DAVLock struct {
	Root      string `json:"root"`
	OwnerXML  string `json:"ownerXml,omitempty"`
	ZeroDepth bool   `json:"zeroDepth,omitempty"`
}

// record is a lock as saved, with its WebDAV token and details.
type record struct {
	Lock
	Token string   `json:"token,omitempty"`
	DAV   *DAVLock `json:"dav,omitempty"`
}

// Covers reports whether the lock applies to p.
func (l Lock) Covers(p string) bool {
	return p == l.Path || (l.Deep && strings.HasPrefix(p, l.Path+"/"))
}

// LockedError is returned when someone else holds the lock.
type LockedError struct{ Lock Lock }

func (e *LockedError) Error() string { return "locked by " + e.Lock.Owner }

var (
	// ErrNotLocked: nothing to release.
	ErrNotLocked = errors.New("this file is not locked")
	// ErrNotOwner: the lock belongs to someone else (an administrator may break it).
	ErrNotOwner = errors.New("only the person who locked the file, or an administrator, can unlock it")
	// ErrTooMany: the limits above.
	ErrTooMany = errors.New("too many locked files")
)

// Manager holds the locks, saved in a JSON file. WebDAV locks are saved
// with their token (0.22), so a restart or an upgrade of the NAS keeps them:
// the program holding the file open goes on saving with the same token.
type Manager struct {
	mu    sync.RWMutex
	file  string
	locks map[string]*Lock
	Now   func() time.Time
}

// Open loads the locks saved in file ("" keeps them in memory only).
func Open(file string) (*Manager, error) {
	return OpenWith(file, time.Now)
}

// OpenWith is Open with a clock (tests).
func OpenWith(file string, clock func() time.Time) (*Manager, error) {
	m := &Manager{file: file, locks: map[string]*Lock{}, Now: clock}
	if file == "" {
		return m, nil
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return m, nil
	}
	if err != nil {
		return m, err
	}
	var list []record
	if err := json.Unmarshal(b, &list); err != nil {
		return m, err
	}
	now := m.Now()
	dropped := false
	for i := range list {
		l := list[i].Lock
		l.Token, l.DAV = list[i].Token, list[i].DAV
		// Expired while the NAS was off, or a WebDAV lock saved by an
		// older version (no token: its client cannot use it again).
		if l.Path == "" || l.Owner == "" || !now.Before(l.Expires) || (l.Source == SourceWebDAV && (l.Token == "" || l.DAV == nil)) {
			dropped = true
			continue
		}
		m.locks[l.Path] = &l
	}
	if dropped {
		m.save()
	}
	return m, nil
}

func (m *Manager) save() {
	if m.file == "" {
		return
	}
	list := make([]record, 0, len(m.locks))
	for _, l := range m.locks {
		list = append(list, record{Lock: *l, Token: l.Token, DAV: l.DAV})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	b, err := json.Marshal(list)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(m.file), 0o700)
	_ = sys.WriteFileAtomic(m.file, b, 0o600)
}

func clean(p string) string { return filepath.Clean("/" + p) }

// live returns the lock at exactly p when it has not expired (lock held).
func (m *Manager) live(p string, now time.Time) *Lock {
	if l := m.locks[p]; l != nil && now.Before(l.Expires) {
		return l
	}
	return nil
}

// Holder returns the lock covering p: on p itself, or a deep lock on a
// folder above it.
func (m *Manager) Holder(p string) (Lock, bool) {
	p = clean(p)
	now := m.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.locks) == 0 {
		return Lock{}, false
	}
	for q := p; ; q = filepath.Dir(q) {
		if l := m.live(q, now); l != nil && l.Covers(p) {
			return *l, true
		}
		if q == "/" {
			return Lock{}, false
		}
	}
}

// BlockedFor returns the lock that keeps user from changing p, if any.
func (m *Manager) BlockedFor(p, user string) (Lock, bool) {
	l, ok := m.Holder(p)
	if !ok || l.Owner == user {
		return Lock{}, false
	}
	return l, true
}

// Under lists the live locks on p or inside it (a folder about to be
// moved or deleted), and the deep lock above it.
func (m *Manager) Under(p string) []Lock {
	p = clean(p)
	now := m.Now()
	var out []Lock
	if l, ok := m.Holder(p); ok {
		out = append(out, l)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for k, l := range m.locks {
		if strings.HasPrefix(k, p+"/") && now.Before(l.Expires) {
			out = append(out, *l)
		}
	}
	sortLocks(out)
	return out
}

// BlockedUnder returns a lock of another account on p, inside it or above it.
func (m *Manager) BlockedUnder(p, user string) (Lock, bool) {
	for _, l := range m.Under(p) {
		if l.Owner != user {
			return l, true
		}
	}
	return Lock{}, false
}

// Request is a lock to take.
type Request struct {
	Path     string
	Owner    string
	Source   string
	Duration time.Duration // 0: DefaultDuration
	Deep     bool
	Note     string
	Token    string
	DAV      *DAVLock // with Token: the WebDAV details to take it again after a restart
}

// Acquire locks a path. Locking again what one already holds extends it
// (its source and token stay unless the new request carries a token).
// A lock of someone else on the path, above it (deep) or, for a deep
// lock, inside it answers a *LockedError.
func (m *Manager) Acquire(r Request) (Lock, error) {
	p := clean(r.Path)
	if r.Owner == "" {
		return Lock{}, errors.New("owner required")
	}
	d := r.Duration
	if d <= 0 {
		d = DefaultDuration
	}
	if d > MaxDuration {
		d = MaxDuration
	}
	if r.Source == "" {
		r.Source = SourceWeb
	}
	if len([]rune(r.Note)) > 200 {
		r.Note = string([]rune(r.Note)[:200])
	}
	if l, ok := m.BlockedFor(p, r.Owner); ok {
		return Lock{}, &LockedError{l}
	}
	if r.Deep {
		if l, ok := m.BlockedUnder(p, r.Owner); ok {
			return Lock{}, &LockedError{l}
		}
	}
	now := m.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur := m.live(p, now); cur != nil {
		if cur.Owner != r.Owner { // taken meanwhile
			return Lock{}, &LockedError{*cur}
		}
		if exp := now.Add(d); exp.After(cur.Expires) {
			cur.Expires = exp
		}
		cur.Deep = cur.Deep || r.Deep
		if r.Note != "" {
			cur.Note = r.Note
		}
		if r.Token != "" && cur.Token == "" && cur.Source == SourceWebDAV {
			cur.Token, cur.DAV = r.Token, r.DAV
		}
		m.save()
		return *cur, nil
	}
	m.pruneLocked(now)
	mine := 0
	for _, l := range m.locks {
		if l.Owner == r.Owner {
			mine++
		}
	}
	if len(m.locks) >= MaxLocks || mine >= MaxLocksPerUser {
		return Lock{}, ErrTooMany
	}
	l := &Lock{Path: p, Owner: r.Owner, Since: now, Expires: now.Add(d), Source: r.Source, Deep: r.Deep, Note: r.Note, Token: r.Token, DAV: r.DAV}
	m.locks[p] = l
	m.save()
	return *l, nil
}

// Release unlocks p. Only the owner may, or anyone with force (an
// administrator breaking the lock). It returns the lock removed.
func (m *Manager) Release(p, user string, force bool) (Lock, error) {
	p = clean(p)
	now := m.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.live(p, now)
	if l == nil {
		return Lock{}, ErrNotLocked
	}
	if l.Owner != user && !force {
		return Lock{}, ErrNotOwner
	}
	delete(m.locks, p)
	m.save()
	return *l, nil
}

// ByToken returns the lock created by a WebDAV LOCK.
func (m *Manager) ByToken(token string) (Lock, bool) {
	if token == "" {
		return Lock{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, l := range m.locks {
		if l.Token == token {
			return *l, true
		}
	}
	return Lock{}, false
}

// RefreshToken extends the lock of a WebDAV token.
func (m *Manager) RefreshToken(token string, d time.Duration) {
	if token == "" {
		return
	}
	if d <= 0 || d > MaxDAVDuration {
		d = MaxDAVDuration
	}
	now := m.Now()
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for _, l := range m.locks {
		if l.Token == token {
			l.Expires = now.Add(d)
			changed = true
		}
	}
	if changed {
		m.save()
	}
}

// WebDAVLocks returns the live locks taken by WebDAV clients, with their
// token and details (the WebDAV server takes them again at start).
func (m *Manager) WebDAVLocks() []Lock {
	return m.List(func(l Lock) bool { return l.Token != "" && l.DAV != nil })
}

// ReleaseToken removes the lock a WebDAV token created (UNLOCK).
func (m *Manager) ReleaseToken(token string) {
	if token == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for k, l := range m.locks {
		if l.Token == token {
			delete(m.locks, k)
			changed = true
		}
	}
	if changed {
		m.save()
	}
}

// Move carries the locks of a renamed or moved file or folder.
func (m *Manager) Move(from, to string) {
	from, to = clean(from), clean(to)
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for k, l := range m.locks {
		if k == from || strings.HasPrefix(k, from+"/") {
			nk := to + strings.TrimPrefix(k, from)
			delete(m.locks, k)
			l.Path = nk
			m.locks[nk] = l
			changed = true
		}
	}
	if changed {
		m.save()
	}
}

// Forget drops the locks of a deleted file or folder (and inside it).
func (m *Manager) Forget(p string) {
	p = clean(p)
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for k := range m.locks {
		if k == p || strings.HasPrefix(k, p+"/") {
			delete(m.locks, k)
			changed = true
		}
	}
	if changed {
		m.save()
	}
}

// ForgetUser drops the locks of a deleted account.
func (m *Manager) ForgetUser(user string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	for k, l := range m.locks {
		if l.Owner == user {
			delete(m.locks, k)
			changed = true
		}
	}
	if changed {
		m.save()
	}
}

func (m *Manager) pruneLocked(now time.Time) bool {
	changed := false
	for k, l := range m.locks {
		if !now.Before(l.Expires) {
			delete(m.locks, k)
			changed = true
		}
	}
	return changed
}

// Prune drops expired locks and, when exists is given, the locks of paths
// that are gone (moved or deleted another way). It returns the expired ones.
func (m *Manager) Prune(exists func(string) bool) []Lock {
	now := m.Now()
	m.mu.Lock()
	var expired []Lock
	var gone []string
	for k, l := range m.locks {
		if !now.Before(l.Expires) {
			expired = append(expired, *l)
			delete(m.locks, k)
		} else if exists != nil {
			gone = append(gone, k)
		}
	}
	m.mu.Unlock()
	// Checking the disk is done without the lock held.
	var missing []string
	for _, p := range gone {
		if !exists(p) {
			missing = append(missing, p)
		}
	}
	m.mu.Lock()
	for _, p := range missing {
		delete(m.locks, p)
	}
	if len(expired) > 0 || len(missing) > 0 {
		m.save()
	}
	m.mu.Unlock()
	sortLocks(expired)
	return expired
}

// List returns the live locks, filtered by keep when given.
func (m *Manager) List(keep func(Lock) bool) []Lock {
	now := m.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := []Lock{}
	for _, l := range m.locks {
		if now.Before(l.Expires) && (keep == nil || keep(*l)) {
			out = append(out, *l)
		}
	}
	sortLocks(out)
	return out
}

// In returns the live locks of the direct children of dir, by name.
func (m *Manager) In(dir string) map[string]Lock {
	dir = clean(dir)
	now := m.Now()
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]Lock{}
	for k, l := range m.locks {
		if filepath.Dir(k) == dir && k != dir && now.Before(l.Expires) {
			out[filepath.Base(k)] = *l
		}
	}
	return out
}

func sortLocks(l []Lock) {
	sort.Slice(l, func(i, j int) bool { return l[i].Path < l[j].Path })
}

// NewToken returns a random identifier (labels).
func NewToken() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
