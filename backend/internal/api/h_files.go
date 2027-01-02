package api

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strataos/internal/i18n"
	"strings"
	"syscall"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/filelock"
	"strataos/internal/rootio"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/tiering"
)

type fileEntry struct {
	Name    string    `json:"name"`
	Path    string    `json:"path"`
	Dir     bool      `json:"dir"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"modTime"`
	Link    bool      `json:"link"`
	// Encrypted: an end-to-end encrypted sync folder (sync_e2e.go).
	Encrypted bool `json:"encrypted,omitempty"`
	// Lock, OpenBy, Labels: file locking and shared labels (h_filelock.go).
	Lock   *lockView `json:"lock,omitempty"`
	OpenBy []string  `json:"openBy,omitempty"` // people with it open over SMB
	Labels []string  `json:"labels,omitempty"` // label IDs
	// Offline: a file kept in the cloud by cloud tiering (a placeholder,
	// brought back when opened).
	Offline bool `json:"offline,omitempty"`
}

// access describes what the current user may do with a path.
type access struct {
	read, write, ancestor bool
	// e2e: the end-to-end encrypted folder holding the path (sync_e2e.go),
	// where write is off; e2eWrite is the user's own right there.
	e2e      string
	e2eWrite bool
	// lock: someone else's lock on the path (write is off; h_filelock.go).
	lock *filelock.Lock
}

// sharePerm returns "rw", "ro", "none" or "" for a user on a share. An
// explicit "none" — for the account or for one of its groups — always wins,
// over another group's grant and over guest access: it is the "invalid
// users" list of the SMB share, and the file manager must not be wider.
func sharePerm(sh *store.Share, me string, groups []string) string {
	if p := sh.Permissions[me]; p != "" {
		return p
	}
	perm := ""
	for _, g := range groups {
		switch sh.Permissions["@"+g] {
		case "none":
			return "none"
		case "rw":
			perm = "rw"
		case "ro":
			if perm == "" {
				perm = "ro"
			}
		}
	}
	if perm == "" && sh.Guest {
		perm = "rw"
	}
	if perm == "rw" && sh.ReadOnly() {
		perm = "ro" // over its quota: read-only until space is freed
	}
	return perm
}

// shareGrant is one share with the permission of one account on it.
type shareGrant struct {
	path string
	perm string // "rw", "ro", "none" or "" (no grant)
}

// shareGrants lists every share with me's permission, most specific (longest
// path) first. Authorization picks the first grant containing a path and
// applies its permission alone: a nested share with "none" or no grant for
// me refuses the path, however wide the parent share is. On a tie (two
// shares on the same folder) the most restrictive permission wins.
func (s *Server) shareGrants(me string) []shareGrant {
	groups := accounts.UserGroups(me)
	// "All StrataOS users" (@strata) counts like any group the account is
	// really in, as it does for SMB (UserGroups leaves it out).
	if inBaseGroup(me) {
		groups = append(groups, accounts.BaseGroup)
	}
	var grants []shareGrant
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			grants = append(grants, shareGrant{path: sh.Path, perm: sharePerm(sh, me, groups)})
		}
	})
	rank := func(p string) int {
		switch p {
		case "rw":
			return 3
		case "ro":
			return 2
		case "":
			return 1
		}
		return 0 // "none" (and anything unknown) is the most restrictive
	}
	sort.Slice(grants, func(i, j int) bool {
		if len(grants[i].path) != len(grants[j].path) {
			return len(grants[i].path) > len(grants[j].path)
		}
		return rank(grants[i].perm) < rank(grants[j].perm)
	})
	return grants
}

// grantFor returns the most specific grant containing clean, if any.
func grantFor(grants []shareGrant, clean string) (shareGrant, bool) {
	for _, g := range grants {
		if clean == g.path || strings.HasPrefix(clean, g.path+"/") {
			return g, true
		}
	}
	return shareGrant{}, false
}

func readablePerm(perm string) bool { return perm == "rw" || perm == "ro" }

// target is a file-manager path confined to a root directory. Every operation goes
// through os.Root on that directory, so ".." or symlinks (which users can create
// over SMB/NFS/SSH) can never make the root daemon read or write outside it.
type target struct {
	root string // share path for regular users, MountRoot for administrators
	rel  string // slash path relative to root ("." for the root itself)
	abs  string // clean absolute path, for display
	acc  access
}

func relTo(root, abs string) string {
	rel, err := filepath.Rel(root, abs)
	if err != nil {
		return "."
	}
	return filepath.ToSlash(rel)
}

// locate validates p and returns where and how the caller may operate on it.
func (s *Server) locate(r *http.Request, p string) (target, error) {
	return s.locateFor(userOf(r), isAdmin(r), p)
}

// locateRights is locate for a given account (share links act as their
// owner), before the locks (locateFor, h_filelock.go).
func (s *Server) locateRights(me string, admin bool, p string) (target, error) {
	if p == "" {
		p = storage.MountRoot
	}
	clean := filepath.Clean("/" + p)
	if clean != storage.MountRoot && !strings.HasPrefix(clean, storage.MountRoot+"/") {
		return target{}, &Error{Status: http.StatusForbidden, Msg: "outside of the NAS storage"}
	}
	if admin {
		return e2eTarget(target{root: storage.MountRoot, rel: relTo(storage.MountRoot, clean), abs: clean, acc: access{read: true, write: true}}), nil
	}
	grants := s.shareGrants(me)
	// The most specific share containing the path decides alone: "none" or
	// no grant there refuses, with no fallback to a wider parent share.
	if best, ok := grantFor(grants, clean); ok {
		if !readablePerm(best.perm) {
			return target{}, &Error{Status: http.StatusForbidden, Msg: "access denied"}
		}
		// A share root replaced by a symlink would let os.OpenRoot follow it: refuse.
		if real, err := filepath.EvalSymlinks(best.path); err != nil || real != best.path {
			return target{}, &Error{Status: http.StatusForbidden, Msg: "share folder is unavailable"}
		}
		rel := relTo(best.path, clean)
		if otherBin(rel, me) {
			return target{}, &Error{Status: http.StatusForbidden, Msg: "access denied"}
		}
		write := best.perm == "rw"
		if err := physicalGrant(me, grants, clean, &write); err != nil {
			return target{}, err
		}
		// The rights set on the folders inside the share (POSIX ACLs) apply
		// here as they do over SMB and SFTP.
		if err := narrowByACL(me, best.path, rel, &write); err != nil {
			return target{}, err
		}
		return e2eTarget(target{root: best.path, rel: rel, abs: clean, acc: access{read: true, write: write}}), nil
	}
	ancestor := false
	for _, g := range grants {
		if readablePerm(g.perm) && strings.HasPrefix(g.path, clean+"/") {
			ancestor = true
			break
		}
	}
	if clean == storage.MountRoot || ancestor {
		// Folders above a share: listing only, filtered to the way down to shares.
		return target{root: storage.MountRoot, rel: relTo(storage.MountRoot, clean), abs: clean, acc: access{read: true, ancestor: true}}, nil
	}
	return target{}, &Error{Status: http.StatusForbidden, Msg: "access denied"}
}

// otherBin reports whether rel (relative to a share) lies in the recycle bin
// of another account: .recycle/<user>/… is only for <user> (and admins).
func otherBin(rel, me string) bool {
	bin, ok := strings.CutPrefix(rel, ".recycle/")
	if !ok {
		return false
	}
	owner, _, _ := strings.Cut(bin, "/")
	return owner != me
}

// physicalGrant re-authorizes clean where it physically leads: a symlink
// inside a readable share must not reach a nested share closed to me (or
// another account's recycle bin) that the lexical path hides. The parent
// chain is resolved (a symlinked folder on the way), and so is the final
// component when it is a symlink (reading or writing through it follows
// it). A final symlink pointing outside the storage stays locatable —
// os.Root refuses to follow it, and the link itself may be renamed or
// deleted — but traversing a symlinked folder to outside is refused.
// Write access is narrowed to the physical destination's. This is a check
// at authorization time: swapping a symlink afterwards is still confined
// by os.Root to the share, but could cross a nested share boundary.
func physicalGrant(me string, grants []shareGrant, clean string, write *bool) error {
	deny := &Error{Status: http.StatusForbidden, Msg: "access denied"}
	candidates := []string{filepath.Join(resolveAncestor(filepath.Dir(clean)), filepath.Base(clean))}
	if fi, err := os.Lstat(clean); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
		if full := resolveAncestor(clean); full != candidates[0] &&
			(full == storage.MountRoot || strings.HasPrefix(full, storage.MountRoot+"/")) {
			candidates = append(candidates, full)
		}
	}
	for _, phys := range candidates {
		if phys == clean {
			continue
		}
		g, ok := grantFor(grants, phys)
		if !ok || !readablePerm(g.perm) || otherBin(relTo(g.path, phys), me) {
			return deny
		}
		if g.perm != "rw" {
			*write = false
		}
	}
	return nil
}

// treeAbs is the absolute path a walk entry p (relative to t.root) stands
// for, judged from t.abs: for a snapshot target t.abs is the live path, so
// the ACL predicates see the share path, not the snapshot one.
func treeAbs(t target, p string) string {
	return filepath.Join(t.abs, filepath.FromSlash(relTo(t.rel, p)))
}

// errClosedTree refuses a recursive delete/move/rename whose tree holds
// something the account may not write (see checkRemovableTree).
var errClosedTree = &Error{Status: http.StatusForbidden, Msg: "this folder contains a closed sub-share or another user's recycle bin: it cannot be deleted or moved as a whole"}

// checkRemovableTree refuses when t is a folder holding a descendant the
// account may not write: a nested share that is "none" or read-only for
// them, or another account's recycle bin. Deleting, trashing, renaming or
// moving the parent must not destroy or carry away what locateFor would
// refuse directly. Links are not followed (deleting a link is fine, and
// RemoveAll never follows it either). This is a check at authorization
// time, like physicalGrant: a share change racing the operation is the
// administrator's own doing.
func (s *Server) checkRemovableTree(me string, admin bool, t target) error {
	if err := s.lockedUnder(me, t); err != nil {
		return err
	}
	if admin {
		return nil
	}
	rt, err := t.open()
	if err != nil {
		return err
	}
	defer rt.Close()
	fi, err := rt.Lstat(t.rel)
	if err != nil || !fi.IsDir() {
		return nil // a file, a link, or gone: nothing recursive to protect
	}
	write := s.aclWriteFor(me, admin)
	err = fs.WalkDir(rt.FS(), t.rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err // cannot verify the tree: refuse rather than guess
		}
		if p == t.rel {
			return nil
		}
		if !write(treeAbs(t, p)) {
			return errClosedTree
		}
		return nil
	})
	if errors.Is(err, errClosedTree) {
		return errClosedTree
	}
	return err
}

// e2eTarget makes the inside of an end-to-end encrypted folder read-only.
func e2eTarget(t target) target {
	if root := e2eRootOf(t.abs); root != "" {
		t.acc.e2e, t.acc.e2eWrite, t.acc.write = root, t.acc.write, false
	}
	return t
}

func (t target) open() (*os.Root, error) {
	rt, err := os.OpenRoot(t.root)
	if err != nil {
		return nil, notFound("storage unavailable")
	}
	return rt, nil
}

// child returns the target of a direct child name (no separators allowed).
func (t target) child(name string) target {
	c := t
	c.rel = path.Join(t.rel, name)
	c.abs = filepath.Join(t.abs, name)
	return c
}

// protected reports whether t is a share root, the storage root or a volume mount point.
func (t target) protected() bool {
	return t.rel == "." || filepath.Dir(t.abs) == storage.MountRoot || storage.IsMountpoint(t.abs)
}

// uploadTarget re-authorizes the final path of one upload part: it must stay
// inside a folder the caller may write to, out of every recycle bin but their
// own, and out of end-to-end encrypted folders (their content is ciphertext;
// the web interface must not write plaintext there).
// resolveAncestor resolves symlinks in the longest existing ancestor of p
// and reattaches the rest: authorization must judge the physical destination,
// not the lexical path through a symlink inside the share.
func resolveAncestor(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			if rest == "" {
				return real
			}
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

func (s *Server) uploadFinalPath(r *http.Request, base target, rel string) error {
	abs := resolveAncestor(filepath.Join(base.root, filepath.FromSlash(rel)))
	t, err := s.locateFor(userOf(r), isAdmin(r), abs)
	if err != nil {
		return err
	}
	if err := lockedErr(t); err != nil {
		return err
	}
	if !t.acc.write || t.acc.e2e != "" {
		return errForbidden
	}
	return nil
}

// ownerFor is the owner of the files the caller creates: their account, or
// the daemon for administrators (like chownForUser).
func (s *Server) ownerFor(r *http.Request) rootio.Owner {
	if isAdmin(r) {
		return rootio.NoOwner
	}
	uid, gid, err := accounts.IDs(userOf(r))
	if err != nil {
		return rootio.NoOwner
	}
	return rootio.Owner{UID: uid, GID: gid}
}

func (s *Server) chownForUser(r *http.Request, rt *os.Root, rel string) {
	if isAdmin(r) {
		return
	}
	s.chownTo(userOf(r), rt, rel)
}

// chownTo gives a new file to an account (group of the parent folder).
func (s *Server) chownTo(user string, rt *os.Root, rel string) {
	uid, _, err := accounts.IDs(user)
	if err != nil {
		return
	}
	gid := -1
	if st, err := rt.Stat(path.Dir(rel)); err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			gid = int(sys.Gid)
		}
	}
	_ = rt.Lchown(rel, uid, gid)
}

// inlineTypes are the only file types served inline (previews); anything else,
// notably HTML/SVG/XML that could run script on the UI origin, is an attachment.
var inlineTypes = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".bmp": "image/bmp", ".avif": "image/avif", ".ico": "image/x-icon",
	// SVG only ever as a picture: <img> runs no script, and the sandbox CSP below
	// blocks it when the URL is opened directly.
	".svg": "image/svg+xml",
	".mp4": "video/mp4", ".m4v": "video/mp4", ".webm": "video/webm", ".ogv": "video/ogg",
	".mp3": "audio/mpeg", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg", ".wav": "audio/wav", ".m4a": "audio/mp4", ".flac": "audio/flac", ".aac": "audio/aac",
	".pdf": "application/pdf",
	".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8", ".log": "text/plain; charset=utf-8",
	".json": "text/plain; charset=utf-8", ".yml": "text/plain; charset=utf-8", ".yaml": "text/plain; charset=utf-8",
	".csv": "text/plain; charset=utf-8", ".conf": "text/plain; charset=utf-8", ".ini": "text/plain; charset=utf-8",
	".sh": "text/plain; charset=utf-8", ".xml": "text/plain; charset=utf-8",
}

func (s *Server) fileRoutes() {
	s.aclRoutes()
	s.user("GET /api/files", func(r *http.Request) (any, error) {
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		rt, err := t.open()
		if err != nil {
			return nil, err
		}
		defer rt.Close()
		showHidden := r.URL.Query().Get("hidden") == "1"
		out, err := readListing(rt, t.rel, t.abs, listOpts{
			hidden: showHidden, tiered: s.tieringCovers(t.abs), markE2E: t.acc.e2e == "",
			keep: func(name string) bool {
				// The bins of the other accounts are not listed (nor reachable, see otherBin).
				if !isAdmin(r) && t.rel == ".recycle" && t.root != storage.MountRoot && name != userOf(r) {
					return false
				}
				if t.acc.ancestor {
					if _, err := s.locate(r, t.child(name).abs); err != nil {
						return false
					}
				}
				return true
			},
		})
		if err != nil {
			return nil, err
		}
		res := map[string]any{"path": t.abs, "entries": out, "writable": t.acc.write, "encrypted": t.acc.e2e != ""}
		s.listingExtras(r, t, out, res)
		return res, nil
	})

	s.user("POST /api/files/mkdir", func(r *http.Request) (any, error) {
		var req struct{ Path string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, err := s.locate(r, req.Path)
		if err != nil {
			return nil, err
		}
		if !t.acc.write || t.rel == "." {
			return nil, errForbidden
		}
		rt, err := t.open()
		if err != nil {
			return nil, err
		}
		defer rt.Close()
		if err := rt.Mkdir(t.rel, 0o775); err != nil {
			return nil, badErr(err)
		}
		s.chownForUser(r, rt, t.rel)
		return nil, nil
	})

	s.user("POST /api/files/rename", func(r *http.Request) (any, error) {
		var req struct{ From, To string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		from, err := s.locate(r, req.From)
		if err != nil {
			return nil, err
		}
		to, err := s.locate(r, req.To)
		if err != nil {
			return nil, err
		}
		if err := s.lockedUnder(userOf(r), from); err != nil {
			return nil, err
		}
		if err := lockedErr(to); err != nil {
			return nil, err
		}
		if !from.removable() || !to.acc.write || from.protected() || to.rel == "." {
			return nil, errForbidden
		}
		if err := s.checkRemovableTree(userOf(r), isAdmin(r), from); err != nil {
			return nil, err
		}
		if from.root != to.root {
			return nil, badRequest("moving files between shares is not supported")
		}
		rt, err := from.open()
		if err != nil {
			return nil, err
		}
		defer rt.Close()
		if _, err := rt.Lstat(to.rel); err == nil {
			return nil, badRequest("destination already exists")
		}
		// Renaming into a quota share the file is not already in must fit:
		// no bytes flow, but the share gains the whole tree at once.
		size := treeSize(rt, from.rel)
		dstQ, srcQ, err := s.renameQuota(userOf(r), isAdmin(r), from.abs, to.abs, size)
		if err != nil {
			return nil, err
		}
		if err := rt.Rename(from.rel, to.rel); err != nil {
			return nil, badErr(err)
		}
		s.shareUsedDelta(dstQ, size)
		s.shareUsedDelta(srcQ, -size)
		s.fileMetaMoved(from.abs, to.abs)
		return nil, nil
	})

	s.user("POST /api/files/delete", func(r *http.Request) (any, error) {
		var req struct{ Paths []string }
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		for _, raw := range req.Paths {
			t, err := s.locate(r, raw)
			if err != nil {
				return nil, err
			}
			if err := s.lockedUnder(userOf(r), t); err != nil {
				return nil, err
			}
			if !t.removable() || t.protected() {
				return nil, &Error{Status: http.StatusForbidden, Msg: "cannot delete " + raw}
			}
			if err := s.checkRemovableTree(userOf(r), isAdmin(r), t); err != nil {
				return nil, err
			}
			rt, err := t.open()
			if err != nil {
				return nil, err
			}
			err = rt.RemoveAll(t.rel)
			rt.Close()
			if err != nil {
				return nil, err
			}
			s.fileMetaGone(t.abs)
		}
		s.audit(r, "files", fmt.Sprintf(i18n.Plural(len(req.Paths), "Deleted %d item", "Deleted %d items"), len(req.Paths)))
		return nil, nil
	})

	s.userRaw("POST /api/files/upload", func(w http.ResponseWriter, r *http.Request) {
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil {
			writeErr(w, err)
			return
		}
		if err := lockedErr(t); err != nil {
			writeErr(w, err)
			return
		}
		if !t.acc.write {
			writeErr(w, errForbidden)
			return
		}
		rt, err := t.open()
		if err != nil {
			writeErr(w, err)
			return
		}
		defer rt.Close()
		mr, err := r.MultipartReader()
		if err != nil {
			writeErr(w, badRequest("multipart body expected"))
			return
		}
		keep := r.URL.Query().Get("keep") == "1"
		n, skipped := 0, 0
		var done []string // absolute paths, for the video library and Photos
		defer func() { s.afterUpload(done) }()
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				writeErr(w, badErr(err))
				return
			}
			// part.FileName() drops directories; folder uploads need the relative path,
			// so read the raw parameter (cleaned below, and confined by os.Root anyway).
			_, params, _ := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			name := params["filename"]
			if name == "" {
				continue
			}
			// Keep relative folders from directory uploads; os.Root keeps them inside.
			rel := path.Join(t.rel, path.Clean("/" + filepath.ToSlash(name))[1:])
			if rel == t.rel {
				continue
			}
			// The upload folder is authorized, but the file name may push the
			// final path into a nested read-only share, another user's recycle
			// bin (.recycle/<other>) or an end-to-end encrypted folder: the
			// final path is re-authorized before anything is written.
			if err := s.uploadFinalPath(r, t, rel); err != nil {
				writeErr(w, err)
				return
			}
			if err := rt.MkdirAll(path.Dir(rel), 0o775); err != nil {
				writeErr(w, badErr(err))
				return
			}
			// The quotas holding the final path count while the file flows:
			// a nested share may carry its own, under its parent's.
			finalAbs := filepath.Join(t.root, filepath.FromSlash(rel))
			if keep {
				// Automatic uploads (phone photos): never overwrite; the same
				// file again is skipped, another one with that name is renamed.
				budget := s.newQuotaBudget(userOf(r), isAdmin(r), finalAbs, 0)
				final, stored, err := uploadKeep(rt, rel, part, budget)
				if err != nil {
					budget.finish(0)
					writeErr(w, err)
					return
				}
				if !stored {
					budget.finish(0)
					skipped++
					continue
				}
				budget.finish(budget.written)
				s.chownForUser(r, rt, final)
				done = append(done, filepath.Join(t.root, filepath.FromSlash(final)))
				n++
				continue
			}
			// Replacing a file: only the growth over it must fit.
			var credit int64
			if fi, err := rt.Lstat(rel); err == nil && fi.Mode().IsRegular() {
				credit = fi.Size()
			}
			budget := s.newQuotaBudget(userOf(r), isAdmin(r), finalAbs, credit)
			f, err := rt.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o664)
			if err != nil {
				budget.finish(0)
				writeErr(w, badErr(err))
				return
			}
			_, err = io.Copy(budget.writer(f), part)
			f.Close()
			if err != nil {
				_ = rt.Remove(rel)
				budget.finish(-credit) // the replaced file is gone too
				writeErr(w, err)
				return
			}
			budget.finish(budget.written - credit)
			s.chownForUser(r, rt, rel)
			done = append(done, filepath.Join(t.root, filepath.FromSlash(rel)))
			n++
		}
		writeJSON(w, http.StatusOK, map[string]int{"uploaded": n, "skipped": skipped})
	})

	s.userRaw("GET /api/files/download", func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Query().Get("path")
		t, err := s.locate(r, p)
		if err != nil || !t.acc.read || t.acc.ancestor {
			// A photo of an album shared with me is sent on its own, as its
			// owner can read it now: no folder list, nothing else.
			st, ok := s.sharedTarget(r, filepath.Clean("/"+p))
			if ok {
				// Rooted at the photo's folder (see confineTarget).
				var cerr error
				st, cerr = confineTarget(st, filepath.Dir(st.abs))
				ok = cerr == nil
			}
			if !ok {
				writeErr(w, firstErr(err, errForbidden))
				return
			}
			t = st
		}
		s.serveTarget(w, r, t, s.aclAllow(r), nil)
	})
}

// serveTarget sends a file (inline previews for safe types when inline=1) or
// a folder as a ZIP. allow is the reader's ACL predicate (aclAllowFor of
// the account the target was located for): a folder ZIP skips what it
// closes — a nested "none" share, another account's recycle bin — instead
// of handing it over through the parent. onFile, when set, is called
// before a file is sent.
func (s *Server) serveTarget(w http.ResponseWriter, r *http.Request, t target, allow func(string) bool, onFile func()) {
	rt, err := t.open()
	if err != nil {
		writeErr(w, err)
		return
	}
	defer rt.Close()
	f, err := rt.Open(t.rel)
	if err != nil {
		writeErr(w, notFound("file not found"))
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeErr(w, notFound("file not found"))
		return
	}
	name := filepath.Base(t.abs)
	// User content must never run script on the UI origin.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if !st.IsDir() {
		ext := strings.ToLower(filepath.Ext(name))
		ctype, inline := inlineTypes[ext]
		disp := "attachment"
		if inline && r.URL.Query().Get("inline") == "1" {
			disp = "inline"
			w.Header().Set("Content-Type", ctype)
			if ext != ".pdf" { // the browser PDF viewer does not work in a sandbox
				w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'")
			}
		} else {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
		if onFile != nil {
			onFile()
		}
		http.ServeContent(w, r, name, st.ModTime(), f)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	if onFile != nil {
		onFile()
	}
	zw := zip.NewWriter(w)
	defer zw.Close()
	rfs := rt.FS()
	_ = fs.WalkDir(rfs, t.rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if p != t.rel && allow != nil && !allow(treeAbs(t, p)) {
			if d.IsDir() {
				return fs.SkipDir // closed sub-share, another bin: not in the ZIP
			}
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil // symlinks and special files are skipped
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		hdr, _ := zip.FileInfoHeader(info)
		hdr.Name = path.Join(name, relTo(t.rel, p))
		hdr.Method = zip.Deflate
		fw, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		src, err := openListed(rfs, p, info)
		if err != nil {
			return nil
		}
		_, err = io.Copy(fw, src)
		src.Close()
		return err
	})
}

// openListed opens p, listed by a walk as info, refusing anything else
// found there now: an entry or a folder on its way swapped for a symlink
// between the listing and the open would otherwise be followed.
func openListed(rfs fs.FS, p string, info fs.FileInfo) (fs.File, error) {
	f, err := rfs.Open(p)
	if err != nil {
		return nil, err
	}
	if st, err := f.Stat(); err != nil || !os.SameFile(st, info) {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// uploadKeep stores an uploaded file at rel without ever replacing a file:
// written to a new temporary file, then linked under rel, or "name (2).ext"…
// when rel exists with other content. A file identical to rel is dropped
// (stored false). Returns the name used. The writes count against budget
// (nil: no quota), even for a duplicate, whose size is known only hashed.
func uploadKeep(rt *os.Root, rel string, src io.Reader, budget *quotaBudget) (string, bool, error) {
	dir, base := path.Split(rel)
	tmp := path.Join(dir, "."+base+".upload-"+newLinkID()[:8])
	f, err := rt.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o664)
	if err != nil {
		return "", false, badErr(err)
	}
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(budget.writer(f), h), src)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	defer rt.Remove(tmp)
	if err != nil {
		return "", false, err
	}
	sum := h.Sum(nil)
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	for i := 1; i <= 1000; i++ {
		name := rel
		if i > 1 {
			name = path.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		}
		if st, err := rt.Lstat(name); err == nil {
			if st.Mode().IsRegular() && st.Size() == size && sameHash(rt, name, sum) {
				return name, false, nil // already there
			}
			continue
		}
		if err := rt.Link(tmp, name); err == nil {
			return name, true, nil
		} else if !errors.Is(err, fs.ErrExist) {
			return "", false, err
		}
	}
	return "", false, badRequest("too many files with this name")
}

func sameHash(rt *os.Root, rel string, sum []byte) bool {
	f, err := rt.Open(rel)
	if err != nil {
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false
	}
	return bytes.Equal(h.Sum(nil), sum)
}

// listOpts: what readListing keeps and works out for a folder listing.
type listOpts struct {
	hidden  bool // names starting with a dot too
	tiered  bool // cloud tiering covers the folder: mark placeholders
	markE2E bool // mark the end-to-end encrypted subfolders
	keep    func(name string) bool
}

// readListing reads the folder rel of rt (abs on disk) for GET /api/files:
// folders first, then by name without case. One directory read plus at
// most two stats an entry, so a folder of thousands of entries stays quick
// (TestReadListingLargeFolder).
func readListing(rt *os.Root, rel, abs string, o listOpts) ([]fileEntry, error) {
	dir, err := rt.Open(rel)
	if err != nil {
		return nil, notFound("folder not found")
	}
	entries, err := dir.ReadDir(-1)
	dir.Close()
	if err != nil {
		return nil, notFound("not a folder")
	}
	out := make([]fileEntry, 0, len(entries))
	for _, e := range entries {
		if !o.hidden && strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if o.keep != nil && !o.keep(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		crel, cabs := path.Join(rel, e.Name()), filepath.Join(abs, e.Name())
		fe := fileEntry{Name: e.Name(), Path: cabs, Dir: e.IsDir(), Size: info.Size(), Mode: info.Mode().String(), ModTime: info.ModTime(), Link: info.Mode()&fs.ModeSymlink != 0}
		if fe.Link {
			// Resolved inside the root only: links pointing outside show as plain entries.
			if st, err := rt.Stat(crel); err == nil {
				fe.Dir = st.IsDir()
			}
		}
		if fe.Dir && !fe.Link && o.markE2E {
			if fi, err := rt.Lstat(path.Join(crel, e2eMarker)); err == nil && fi.Mode().IsRegular() {
				fe.Encrypted = true
			}
		}
		if o.tiered && !fe.Dir && info.Mode().IsRegular() {
			fe.Offline = tiering.IsPlaceholder(cabs)
		}
		out = append(out, fe)
	}
	sortListing(out)
	return out, nil
}

// sortListing puts folders first, then sorts by name without case (the
// lower-case names are worked out once, not at every comparison).
func sortListing(out []fileEntry) {
	keys := make(map[string]string, len(out))
	for _, e := range out {
		keys[e.Name] = strings.ToLower(e.Name)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Dir != out[j].Dir {
			return out[i].Dir
		}
		return keys[out[i].Name] < keys[out[j].Name]
	})
}
