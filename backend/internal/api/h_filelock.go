package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/net/webdav"

	"strataos/internal/crypt"
	"strataos/internal/filelock"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// File locking and shared labels (roadmap 0.21, internal/filelock).
//
// Locks: locateFor turns the write access off on a path another account
// locked (lockTarget), so every write of the file manager, the editors,
// share links, phones and the Sync API refuses it; the main ones answer
// 423 with the owner's name (lockedErr). WebDAV goes through davLocks (a
// LockSystem over the same table: a DAV LOCK is a lock here, a lock here
// refuses DAV writes). SMB keeps Samba's own share modes and oplocks; who
// has a file open over SMB comes from smbstatus (smbOpen). The desktop app
// reads /api/sync/locks and makes the files locked by others read-only.
//
// Labels: per shared folder, shared by everyone who can read it; an item's
// labels belong to the shared folder holding its parent folder (labelHome),
// so a nested share's root carries the labels of the outer share.

var fileLockStores sync.Map // data dir → *fileLockHolder

type fileLockHolder struct {
	once   sync.Once
	locks  *filelock.Manager
	labels *filelock.LabelStore
	dav    webdav.LockSystem
	// davTok maps the tokens given to WebDAV clients (saved with the locks)
	// to the tokens of dav, which are memory only: at start the saved
	// WebDAV locks are taken again in dav under new inner tokens.
	davMu  sync.Mutex
	davTok map[string]string
	// pruned: Unix time of the last clean-up of missing paths.
	pruned atomic.Int64
	// smb: cached smbstatus answer.
	smbMu   sync.Mutex
	smbAt   time.Time
	smbList []filelock.OpenFile
}

func (s *Server) fileLockH() *fileLockHolder {
	v, _ := fileLockStores.LoadOrStore(s.dataDir, &fileLockHolder{})
	h := v.(*fileLockHolder)
	h.once.Do(func() {
		lf, bf := "", ""
		if s.dataDir != "" {
			lf = filepath.Join(s.dataDir, "filelock", "locks.json")
			bf = filepath.Join(s.dataDir, "filelock", "labels.json")
		}
		var err error
		if h.locks, err = filelock.Open(lf); err != nil {
			s.store.Log("warning", "files", "", "File locks could not be read: "+err.Error())
		}
		if h.labels, err = filelock.OpenLabels(bf); err != nil {
			s.store.Log("warning", "files", "", "File labels could not be read: "+err.Error())
		}
		h.dav = webdav.NewMemLS()
		h.davTok = map[string]string{}
		h.restoreDAV()
	})
	return h
}

// restoreDAV takes again, after a restart or an upgrade, the WebDAV locks
// saved with the locks (with the time they had left), so a program that
// had a file open goes on saving it with its token.
func (h *fileLockHolder) restoreDAV() {
	if h.locks == nil {
		return
	}
	now := time.Now()
	for _, l := range h.locks.WebDAVLocks() {
		left := l.Expires.Sub(now)
		if left <= 0 {
			continue
		}
		inner, err := h.dav.Create(now, webdav.LockDetails{Root: l.DAV.Root, Duration: left, OwnerXML: l.DAV.OwnerXML, ZeroDepth: l.DAV.ZeroDepth})
		if err != nil {
			h.locks.ReleaseToken(l.Token) // overlaps another one: cannot be held
			continue
		}
		h.davTok[l.Token] = inner
	}
}

// davInner returns the memory token of a client's WebDAV token.
func (h *fileLockHolder) davInner(token string) (string, bool) {
	h.davMu.Lock()
	defer h.davMu.Unlock()
	t, ok := h.davTok[token]
	return t, ok
}

// davUnlock frees the WebDAV side of a lock (unlocked or broken elsewhere).
func (h *fileLockHolder) davUnlock(token string) {
	if token == "" {
		return
	}
	h.davMu.Lock()
	inner, ok := h.davTok[token]
	delete(h.davTok, token)
	h.davMu.Unlock()
	if ok {
		_ = h.dav.Unlock(time.Now(), inner)
	}
}

// davForget drops the tokens whose lock of the NAS is gone (expired,
// moved away, forgotten): the memory side expires by itself.
func (h *fileLockHolder) davForget() {
	h.davMu.Lock()
	defer h.davMu.Unlock()
	for tok := range h.davTok {
		if _, ok := h.locks.ByToken(tok); !ok {
			delete(h.davTok, tok)
		}
	}
}

// newDAVToken is a lock token for a WebDAV client (RFC 4918 section 6.5:
// a unique URI).
func newDAVToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (s *Server) fileLocks() *filelock.Manager     { return s.fileLockH().locks }
func (s *Server) fileLabels() *filelock.LabelStore { return s.fileLockH().labels }

// locateFor is locateRights followed by the locks: a path someone else
// locked is read-only for the caller (administrators included).
func (s *Server) locateFor(me string, admin bool, p string) (target, error) {
	t, err := s.locateRights(me, admin, p)
	if err == nil {
		s.lockTarget(&t, me)
	}
	return t, err
}

func (s *Server) lockTarget(t *target, me string) {
	if t.acc.ancestor {
		return
	}
	if l, ok := s.fileLocks().BlockedFor(t.abs, me); ok {
		t.acc.lock = &l
		t.acc.write, t.acc.e2eWrite = false, false
	}
}

// lockSource tells where a lock is taken: the desktop app (its device
// token), else the file manager.
func (s *Server) lockSource(r *http.Request) string {
	d := deviceFrom(r.Context())
	if d == nil {
		return filelock.SourceWeb
	}
	src := filelock.SourceWeb
	s.store.Read(func(st *store.State) {
		if u := st.User(d.user); u != nil {
			if dev := u.MobileDevice(d.id); dev != nil && dev.Kind == "desktop" {
				src = filelock.SourceDesktop
			}
		}
	})
	return src
}

// lockedMsg is the reason shown for a lock (a server text).
func lockedMsg(l filelock.Lock) string {
	return "locked by " + l.Owner + ": only they or an administrator can unlock it"
}

func lockedError(l filelock.Lock) error {
	return &Error{Status: http.StatusLocked, Msg: lockedMsg(l)}
}

// lockedErr answers 423 when t is locked by someone else.
func lockedErr(t target) error {
	if t.acc.lock != nil {
		return lockedError(*t.acc.lock)
	}
	return nil
}

// lockedUnder answers 423 when t, something inside it or a folder above it
// is locked by someone else (a delete or move takes the whole tree).
func (s *Server) lockedUnder(me string, t target) error {
	if l, ok := s.fileLocks().BlockedUnder(t.abs, me); ok {
		if l.Path != t.abs && strings.HasPrefix(l.Path, t.abs+"/") {
			return &Error{Status: http.StatusLocked, Msg: "this folder holds a file locked by " + l.Owner + ": only they or an administrator can unlock it"}
		}
		return lockedError(l)
	}
	return nil
}

// fileMetaMoved carries locks, labels and favourites after a rename or a move made here.
func (s *Server) fileMetaMoved(from, to string) {
	s.fileLocks().Move(from, to)
	s.favoritesMoved(from, to)
	fs, frel, ok1 := s.labelHome(from)
	ts, trel, ok2 := s.labelHome(to)
	if ok1 && ok2 {
		s.fileLabels().Move(fs, frel, ts, trel)
	}
}

// fileMetaGone forgets the locks, labels and favourites of a deleted item.
func (s *Server) fileMetaGone(abs string) {
	s.fileLocks().Forget(abs)
	s.favoritesGone(abs)
	if sh, rel, ok := s.labelHome(abs); ok {
		s.fileLabels().Forget(sh, rel)
	}
}

// labelHome is the shared folder whose labels an item carries (the one
// holding its parent folder) and its path there.
func (s *Server) labelHome(abs string) (string, string, bool) {
	abs = filepath.Clean(abs)
	sh := s.shareOf(filepath.Dir(abs))
	if sh == nil {
		return "", "", false
	}
	rel := relTo(sh.Path, abs)
	if rel == "." || rel == "" || strings.HasPrefix(rel, "../") {
		return "", "", false
	}
	return sh.Path, rel, true
}

// ---- views ----

type lockView struct {
	Path    string    `json:"path"`
	Owner   string    `json:"owner"`
	Name    string    `json:"name"` // display name of the owner
	Since   time.Time `json:"since"`
	Expires time.Time `json:"expires"`
	Source  string    `json:"source"`
	Deep    bool      `json:"deep,omitempty"`
	Note    string    `json:"note,omitempty"`
	Mine    bool      `json:"mine"`
}

type openView struct {
	Path    string    `json:"path"`
	User    string    `json:"user"`
	Name    string    `json:"name"`
	Machine string    `json:"machine,omitempty"`
	Since   time.Time `json:"since,omitzero"`
	Write   bool      `json:"write"`
}

// displayNames maps accounts to their full names (the account when none).
func (s *Server) displayNames() func(string) string {
	names := map[string]string{}
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.FullName != "" {
				names[u.Username] = u.FullName
			}
		}
	})
	return func(u string) string {
		if n := names[u]; n != "" {
			return n
		}
		return u
	}
}

func viewLock(l filelock.Lock, me string, name func(string) string) *lockView {
	return &lockView{Path: l.Path, Owner: l.Owner, Name: name(l.Owner), Since: l.Since, Expires: l.Expires, Source: l.Source, Deep: l.Deep, Note: l.Note, Mine: l.Owner == me}
}

// smbOpen returns the files open over SMB, asked at most every 10 seconds
// (a variable for tests).
var smbStatusJSON = func() ([]byte, error) {
	if !sys.Has("smbstatus") {
		return nil, errors.New("no smbstatus")
	}
	out, err := sys.Run("smbstatus", "--locks", "--json")
	return []byte(out), err
}

func (s *Server) smbOpen() []filelock.OpenFile {
	h := s.fileLockH()
	h.smbMu.Lock()
	defer h.smbMu.Unlock()
	if time.Since(h.smbAt) < 10*time.Second {
		return h.smbList
	}
	h.smbAt = time.Now()
	h.smbList = nil
	if b, err := smbStatusJSON(); err == nil {
		h.smbList = filelock.ParseSMBStatus(b, func(uid int) string {
			if u, err := user.LookupId(strconv.Itoa(uid)); err == nil {
				return u.Username
			}
			return ""
		})
	}
	return h.smbList
}

// smbOpenIn returns the SMB opens of the direct children of dir, by name.
func (s *Server) smbOpenIn(dir string) map[string][]filelock.OpenFile {
	out := map[string][]filelock.OpenFile{}
	for _, o := range s.smbOpen() {
		if filepath.Dir(o.Path) == dir {
			out[filepath.Base(o.Path)] = append(out[filepath.Base(o.Path)], o)
		}
	}
	return out
}

func (s *Server) smbOpenOf(p string, name func(string) string) []openView {
	out := []openView{}
	for _, o := range s.smbOpen() {
		if o.Path == p {
			out = append(out, openView{Path: o.Path, User: o.User, Name: name(o.User), Machine: o.Machine, Since: o.Since, Write: o.Write})
		}
	}
	return out
}

// listingExtras adds the locks, SMB opens and labels to a folder listing.
func (s *Server) listingExtras(r *http.Request, t target, out []fileEntry, res map[string]any) {
	if t.acc.ancestor {
		return
	}
	me := userOf(r)
	name := s.displayNames()
	locks := s.fileLocks().In(t.abs)
	opens := s.smbOpenIn(t.abs)
	var labels map[string][]string
	sh := s.shareOf(t.abs)
	if sh != nil {
		labels = s.fileLabels().In(sh.Path, relTo(sh.Path, t.abs))
		res["labels"] = s.fileLabels().Of(sh.Path)
		res["labelShare"] = sh.Path
		res["canLabel"] = s.canLabel(r, sh)
	}
	for i := range out {
		e := &out[i]
		if l, ok := locks[e.Name]; ok {
			e.Lock = viewLock(l, me, name)
		} else if l, ok := s.fileLocks().Holder(e.Path); ok { // a deep lock above
			e.Lock = viewLock(l, me, name)
		}
		for _, o := range opens[e.Name] {
			who := name(o.User)
			if who == "" {
				who = o.Machine
			}
			if who != "" && !slices.Contains(e.OpenBy, who) {
				e.OpenBy = append(e.OpenBy, who)
			}
		}
		if ids := labels[e.Name]; len(ids) > 0 {
			e.Labels = ids
		}
	}
	if l := t.acc.lock; l != nil {
		res["lock"] = viewLock(*l, me, name)
	} else if l, ok := s.fileLocks().Holder(t.abs); ok {
		res["lock"] = viewLock(l, me, name)
	}
	s.pruneFileMeta()
}

// canLabel: the caller may change the labels of a shared folder (write
// access to it, whatever its locks).
func (s *Server) canLabel(r *http.Request, sh *store.Share) bool {
	t, err := s.locateRights(userOf(r), isAdmin(r), sh.Path)
	return err == nil && !t.acc.ancestor && t.acc.write
}

// shareGone: a shared folder whose folder cannot be checked now (volume
// missing, encrypted share locked): nothing of it is forgotten.
func shareUnavailable(sh *store.Share) bool {
	if sh.Encrypted && !crypt.Mounted(sh.Path) {
		return true
	}
	fi, err := os.Lstat(sh.Path)
	return err != nil || !fi.IsDir()
}

// pruneFileMeta forgets, at most once an hour and in the background, the
// locks and labels of paths that are gone (changed over SMB, NFS…) and the
// labels of removed shared folders. Shared folders that cannot be checked
// now keep everything.
func (s *Server) pruneFileMeta() {
	h := s.fileLockH()
	now := time.Now().Unix()
	last := h.pruned.Load()
	if now-last < 3600 || !h.pruned.CompareAndSwap(last, now) {
		return
	}
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		shares := map[string]store.Share{}
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				shares[sh.Path] = *sh
			}
		})
		exists := func(abs string) bool {
			sh := s.shareOf(abs)
			if sh == nil || shareUnavailable(sh) {
				return true
			}
			_, err := os.Lstat(abs)
			return err == nil || !errors.Is(err, os.ErrNotExist)
		}
		h.locks.Prune(exists)
		h.davForget()
		h.labels.Prune(func(p string) bool { _, ok := shares[p]; return ok }, func(p, rel string) bool {
			sh := shares[p]
			if shareUnavailable(&sh) {
				return true
			}
			_, err := os.Lstat(filepath.Join(p, filepath.FromSlash(rel)))
			return err == nil || !errors.Is(err, os.ErrNotExist)
		})
	}()
}

// ---- routes ----

func (s *Server) fileLockRoutes() {
	// The lock of one file or folder, and who has it open over SMB.
	s.user("GET /api/files/lock", func(r *http.Request) (any, error) {
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		if t.acc.ancestor {
			return nil, errForbidden
		}
		me := userOf(r)
		name := s.displayNames()
		out := map[string]any{"lock": nil, "open": s.smbOpenOf(t.abs, name)}
		if l, ok := s.fileLocks().Holder(t.abs); ok {
			out["lock"] = viewLock(l, me, name)
			out["canUnlock"] = l.Owner == me
			out["canBreak"] = isAdmin(r) && l.Owner != me
		} else {
			out["canLock"] = t.acc.write && !t.protected()
		}
		return out, nil
	})

	s.user("POST /api/files/lock", func(r *http.Request) (any, error) {
		var req struct {
			Path  string  `json:"path"`
			Hours float64 `json:"hours"`
			Note  string  `json:"note"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, err := s.locate(r, req.Path)
		if err != nil {
			return nil, err
		}
		if err := lockedErr(t); err != nil {
			return nil, err
		}
		if t.acc.ancestor || t.protected() {
			return nil, &Error{Status: http.StatusForbidden, Msg: "a shared folder itself cannot be locked"}
		}
		if why := s.readOnlyReason(t); why != "" {
			return nil, &Error{Status: http.StatusForbidden, Msg: why}
		}
		fi, err := os.Lstat(t.abs)
		if err != nil {
			return nil, notFound("file not found")
		}
		if req.Hours < 0 || req.Hours > filelock.MaxDuration.Hours() {
			return nil, badRequest("a lock lasts at most 7 days")
		}
		me := userOf(r)
		deep := fi.IsDir()
		if deep {
			if err := s.lockedUnder(me, t); err != nil {
				return nil, err
			}
		}
		l, err := s.fileLocks().Acquire(filelock.Request{Path: t.abs, Owner: me, Source: s.lockSource(r),
			Duration: time.Duration(req.Hours * float64(time.Hour)), Deep: deep, Note: strings.TrimSpace(req.Note)})
		if err != nil {
			var le *filelock.LockedError
			if errors.As(err, &le) {
				return nil, lockedError(le.Lock)
			}
			if errors.Is(err, filelock.ErrTooMany) {
				return nil, &Error{Status: http.StatusConflict, Msg: "too many locked files: unlock some first"}
			}
			return nil, err
		}
		s.audit(r, "files", "Locked "+t.abs)
		name := s.displayNames()
		// Someone else may have it open on a computer right now.
		var others []openView
		for _, o := range s.smbOpenOf(t.abs, name) {
			if o.User != me {
				others = append(others, o)
			}
		}
		return map[string]any{"lock": viewLock(l, me, name), "open": others}, nil
	})

	// Unlock one's own lock; an administrator breaks anyone's with force.
	s.user("POST /api/files/unlock", func(r *http.Request) (any, error) {
		var req struct {
			Path  string `json:"path"`
			Force bool   `json:"force"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, err := s.locateRights(userOf(r), isAdmin(r), req.Path)
		if err != nil {
			return nil, err
		}
		if t.acc.ancestor {
			return nil, errForbidden
		}
		me := userOf(r)
		cur, ok := s.fileLocks().Holder(t.abs)
		if !ok {
			return nil, notFound("this file is not locked")
		}
		force := req.Force && isAdmin(r)
		if cur.Owner != me && !force {
			return nil, &Error{Status: http.StatusForbidden, Msg: "only the person who locked the file, or an administrator, can unlock it"}
		}
		l, err := s.fileLocks().Release(cur.Path, me, force)
		if err != nil {
			return nil, &Error{Status: http.StatusConflict, Msg: err.Error()}
		}
		s.fileLockH().davUnlock(l.Token)
		if l.Owner != me {
			s.audit(r, "files", fmt.Sprintf("Broke the lock of %s on %s", l.Owner, l.Path))
		} else {
			s.audit(r, "files", "Unlocked "+l.Path)
		}
		return nil, nil
	})

	// The locks one holds; administrators: every lock and the SMB opens.
	s.user("GET /api/files/locks", func(r *http.Request) (any, error) {
		me, admin := userOf(r), isAdmin(r)
		name := s.displayNames()
		views := []*lockView{}
		for _, l := range s.fileLocks().List(func(l filelock.Lock) bool { return admin || l.Owner == me }) {
			views = append(views, viewLock(l, me, name))
		}
		out := map[string]any{"locks": views}
		if admin {
			open := []openView{}
			for _, o := range s.smbOpen() {
				open = append(open, openView{Path: o.Path, User: o.User, Name: name(o.User), Machine: o.Machine, Since: o.Since, Write: o.Write})
			}
			out["open"] = open
		}
		return out, nil
	})

	// ---- labels ----

	// Files and folders found by the name of their label (global search):
	// only what the caller may open.
	s.user("GET /api/files/labeled", func(r *http.Request) (any, error) {
		words := searchWords(r.URL.Query().Get("q"))
		if len(strings.Join(words, "")) < 2 || len(r.URL.Query().Get("q")) > 200 {
			return nil, badRequest("search for at least 2 characters")
		}
		limit := qInt(r, "limit", 8)
		if limit < 1 || limit > 50 {
			limit = 8
		}
		return map[string]any{"hits": s.labelledFor(r, words, limit)}, nil
	})

	// The labels of the shared folder holding path.
	s.user("GET /api/files/labels", func(r *http.Request) (any, error) {
		sh, err := s.labelShare(r, r.URL.Query().Get("path"), false)
		if err != nil {
			return nil, err
		}
		return map[string]any{"share": sh.Path, "labels": s.fileLabels().Of(sh.Path), "canEdit": s.canLabel(r, sh), "colors": filelock.Colors}, nil
	})

	s.user("POST /api/files/labels", func(r *http.Request) (any, error) {
		var req struct{ Path, Name, Color string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		sh, err := s.labelShare(r, req.Path, true)
		if err != nil {
			return nil, err
		}
		l, err := s.fileLabels().Create(sh.Path, req.Name, req.Color)
		if err != nil {
			return nil, labelErr(err)
		}
		s.audit(r, "files", fmt.Sprintf("Created the label %s in %s", l.Name, sh.Name))
		return l, nil
	})

	s.user("PUT /api/files/labels/{id}", func(r *http.Request) (any, error) {
		var req struct{ Path, Name, Color string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		sh, err := s.labelShare(r, req.Path, true)
		if err != nil {
			return nil, err
		}
		l, err := s.fileLabels().Update(sh.Path, r.PathValue("id"), req.Name, req.Color)
		if err != nil {
			return nil, labelErr(err)
		}
		return l, nil
	})

	s.user("DELETE /api/files/labels/{id}", func(r *http.Request) (any, error) {
		sh, err := s.labelShare(r, r.URL.Query().Get("path"), true)
		if err != nil {
			return nil, err
		}
		if err := s.fileLabels().Delete(sh.Path, r.PathValue("id")); err != nil {
			return nil, labelErr(err)
		}
		s.audit(r, "files", "Deleted a label in "+sh.Name)
		return nil, nil
	})

	// Put a label on items (or take it off): every item must be readable
	// and its labels in the label's shared folder.
	s.user("POST /api/files/labels/set", func(r *http.Request) (any, error) {
		var req struct {
			Paths []string `json:"paths"`
			Label string   `json:"label"`
			On    bool     `json:"on"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Paths) == 0 || len(req.Paths) > 1000 {
			return nil, badRequest("choose between 1 and 1000 items")
		}
		var home string
		var rels []string
		for _, p := range req.Paths {
			t, err := s.locate(r, p)
			if err != nil {
				return nil, err
			}
			sh, rel, ok := s.labelHome(t.abs)
			if !ok || t.acc.ancestor {
				return nil, badRequest("labels are put on the files and folders inside a shared folder")
			}
			if home == "" {
				home = sh
			}
			if sh != home {
				return nil, badRequest("choose items of one shared folder")
			}
			rels = append(rels, rel)
		}
		sh, err := s.labelShare(r, home, true)
		if err != nil {
			return nil, err
		}
		if err := s.fileLabels().Set(sh.Path, req.Label, rels, req.On); err != nil {
			return nil, labelErr(err)
		}
		return nil, nil
	})

	// The items carrying a label in a folder and below (search by label).
	s.user("GET /api/files/labels/find", func(r *http.Request) (any, error) {
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		sh := s.shareOf(t.abs)
		if sh == nil || t.acc.ancestor {
			return nil, badRequest("open a shared folder first")
		}
		id := r.URL.Query().Get("label")
		me := userOf(r)
		name := s.displayNames()
		out := []fileEntry{}
		truncated := false
		for _, rel := range s.fileLabels().Find(sh.Path, id, relTo(sh.Path, t.abs)) {
			if len(out) >= 500 {
				truncated = true
				break
			}
			abs := filepath.Join(sh.Path, filepath.FromSlash(rel))
			it, err := s.locate(r, abs)
			if err != nil || it.acc.ancestor {
				continue
			}
			fi, err := os.Lstat(abs)
			if err != nil {
				continue
			}
			e := fileEntry{Name: fi.Name(), Path: abs, Dir: fi.IsDir(), Size: fi.Size(), Mode: fi.Mode().String(), ModTime: fi.ModTime(), Link: fi.Mode()&os.ModeSymlink != 0}
			e.Labels = s.fileLabels().For(sh.Path, rel)
			if l, ok := s.fileLocks().Holder(abs); ok {
				e.Lock = viewLock(l, me, name)
			}
			out = append(out, e)
		}
		return map[string]any{"entries": out, "labels": s.fileLabels().Of(sh.Path), "truncated": truncated}, nil
	})
}

// labelShare returns the shared folder of path for its labels; edit asks
// for write access to it.
type labelledHit struct {
	Path    string         `json:"path"`
	Name    string         `json:"name"`
	Dir     bool           `json:"dir"`
	Size    int64          `json:"size"`
	ModTime time.Time      `json:"modTime"`
	Label   filelock.Label `json:"label"`
}

// labelledFor lists the items whose label name holds every word, among
// those the caller may read (the shares open to them, minus what the ACLs
// or a nested share close), at most limit.
func (s *Server) labelledFor(r *http.Request, words []string, limit int) []labelledHit {
	match := func(l filelock.Label) bool {
		name, _ := fold(l.Name)
		for _, w := range words {
			if !strings.Contains(name, w) {
				return false
			}
		}
		return true
	}
	// Candidates first (the store's lock is not held while the disk and
	// the ACLs are read), then what the caller may see.
	cands := s.fileLabels().Labelled(match, 2000)
	roots := s.readableRoots(r)
	allow := s.aclAllow(r)
	out := []labelledHit{}
	for _, c := range cands {
		if len(out) >= limit || r.Context().Err() != nil {
			break
		}
		abs := filepath.Join(c.Share, filepath.FromSlash(c.Rel))
		if !under(roots, abs) || !allow(abs) {
			continue
		}
		hidden := false
		for _, part := range strings.Split(c.Rel, "/") {
			if strings.HasPrefix(part, ".") || part == "#recycle" || part == "@eaDir" {
				hidden = true
			}
		}
		if hidden {
			continue
		}
		fi, err := os.Lstat(abs)
		if err != nil {
			continue // gone, or its volume is not there now
		}
		h := labelledHit{Path: abs, Name: fi.Name(), Dir: fi.IsDir(), ModTime: fi.ModTime(), Label: c.Label}
		if !h.Dir {
			h.Size = fi.Size()
		}
		out = append(out, h)
	}
	return out
}

func (s *Server) labelShare(r *http.Request, p string, edit bool) (*store.Share, error) {
	t, err := s.locate(r, p)
	if err != nil {
		return nil, err
	}
	sh := s.shareOf(t.abs)
	if sh == nil || t.acc.ancestor {
		return nil, badRequest("open a shared folder first")
	}
	if edit && !s.canLabel(r, sh) {
		return nil, &Error{Status: http.StatusForbidden, Msg: "read-only access: only people who can change this shared folder can change its labels"}
	}
	return sh, nil
}

func labelErr(err error) error {
	switch {
	case errors.Is(err, filelock.ErrLabelUnknown):
		return notFound(err.Error())
	case errors.Is(err, filelock.ErrLabelExists), errors.Is(err, filelock.ErrTooManyLabel), errors.Is(err, filelock.ErrTooManyItems):
		return &Error{Status: http.StatusConflict, Msg: err.Error()}
	case errors.Is(err, filelock.ErrLabelName), errors.Is(err, filelock.ErrLabelColor):
		return badRequest(err.Error())
	}
	return err
}

// ---- WebDAV ----

// davLocks is the LockSystem of one WebDAV request: the WebDAV locks
// (If headers, overlaps) stay in a MemLS, and every lock is also a lock of
// the NAS, so the file manager, the Sync API and other WebDAV clients see
// it, and a lock taken elsewhere refuses this client's writes and LOCKs.
// A client's token is the NAS lock's own (saved), mapped to the MemLS one
// (fileLockHolder.davTok), so the lock outlives a restart of the NAS.
type davLocks struct {
	mem    webdav.LockSystem
	s      *Server
	fs     *davFS
	method string
}

func (d *davLocks) abs(name string) string {
	p, err := d.fs.resolve(name)
	if err != nil || p.share == nil {
		return ""
	}
	if p.rel == "." {
		return p.share.Path
	}
	return filepath.Join(p.share.Path, filepath.FromSlash(p.rel))
}

func (d *davLocks) blocked(names ...string) bool {
	for _, n := range names {
		if n == "" {
			continue
		}
		if a := d.abs(n); a != "" {
			if _, ok := d.s.fileLocks().BlockedFor(a, d.fs.user); ok {
				return true
			}
		}
	}
	return false
}

func (d *davLocks) Confirm(now time.Time, name0, name1 string, conditions ...webdav.Condition) (func(), error) {
	if d.blocked(name0, name1) {
		return nil, webdav.ErrLocked
	}
	h := d.s.fileLockH()
	inner := make([]webdav.Condition, len(conditions))
	for i, c := range conditions {
		if t, ok := h.davInner(c.Token); ok {
			c.Token = t
		}
		inner[i] = c
	}
	return d.mem.Confirm(now, name0, name1, inner...)
}

// Create: the handler also makes short-lived locks of its own around a
// write without an If header (any method but LOCK); those stay in the
// MemLS only. Only LOCK makes a lock of the NAS.
func (d *davLocks) Create(now time.Time, details webdav.LockDetails) (string, error) {
	if d.blocked(details.Root) {
		return "", webdav.ErrLocked
	}
	if d.method != "LOCK" {
		return d.mem.Create(now, details)
	}
	abs := d.abs(details.Root)
	if abs == "" {
		return "", webdav.ErrForbidden
	}
	if !details.ZeroDepth {
		if _, ok := d.s.fileLocks().BlockedUnder(abs, d.fs.user); ok {
			return "", webdav.ErrLocked
		}
	}
	if details.Duration <= 0 || details.Duration > filelock.MaxDAVDuration {
		details.Duration = filelock.MaxDAVDuration
	}
	inner, err := d.mem.Create(now, details)
	if err != nil {
		return "", err
	}
	token := newDAVToken()
	if _, err := d.s.fileLocks().Acquire(filelock.Request{Path: abs, Owner: d.fs.user, Source: filelock.SourceWebDAV,
		Duration: details.Duration, Deep: !details.ZeroDepth, Token: token,
		DAV: &filelock.DAVLock{Root: details.Root, OwnerXML: details.OwnerXML, ZeroDepth: details.ZeroDepth}}); err != nil {
		_ = d.mem.Unlock(now, inner)
		return "", webdav.ErrLocked
	}
	h := d.s.fileLockH()
	h.davMu.Lock()
	h.davTok[token] = inner
	h.davMu.Unlock()
	return token, nil
}

func (d *davLocks) Refresh(now time.Time, token string, duration time.Duration) (webdav.LockDetails, error) {
	if duration <= 0 || duration > filelock.MaxDAVDuration {
		duration = filelock.MaxDAVDuration
	}
	inner, ok := d.s.fileLockH().davInner(token)
	if !ok {
		return webdav.LockDetails{}, webdav.ErrNoSuchLock
	}
	ld, err := d.mem.Refresh(now, inner, duration)
	if err == nil {
		d.s.fileLocks().RefreshToken(token, duration)
	}
	return ld, err
}

func (d *davLocks) Unlock(now time.Time, token string) error {
	h := d.s.fileLockH()
	if _, ok := h.davInner(token); !ok {
		// One of the handler's own short-lived locks.
		return d.mem.Unlock(now, token)
	}
	h.davUnlock(token)
	d.s.fileLocks().ReleaseToken(token)
	return nil
}
