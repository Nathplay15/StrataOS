package api

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/acl"
	"strataos/internal/events"
	"strataos/internal/jobs"
	"strataos/internal/photos"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// readableRoots returns the folders a user may read (administrators: all).
func (s *Server) readableRoots(r *http.Request) []string {
	return s.readableRootsFor(userOf(r), isAdmin(r))
}

// readableRootsFor is readableRoots for an account (background work). A
// root may contain a nested share closed to the account: the roots only
// say where to look, aclAllowFor (like locateFor) decides per path from
// the most specific share, so walkers must filter with it.
func (s *Server) readableRootsFor(me string, admin bool) []string {
	if admin {
		return []string{storage.MountRoot}
	}
	var roots []string
	for _, g := range s.shareGrants(me) {
		if readablePerm(g.perm) && !slices.Contains(roots, g.path) {
			roots = append(roots, g.path)
		}
	}
	return roots
}

func under(roots []string, p string) bool {
	for _, r := range roots {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// aclAllow returns an allow(p) predicate for the caller: readable share (as
// readableRoots) plus the POSIX ACLs of every folder from the share root down
// to the file — the daemon reads the shares as root, so the ACLs that a SMB
// client would get must be checked here explicitly. The getfacl calls are
// cached for the request. Used for everything listed from an index (photos,
// albums, cinema, full-text search), so that a subfolder closed by ACL stays
// hidden, snippets included.
func (s *Server) aclAllow(r *http.Request) func(string) bool {
	return s.aclAllowFor(userOf(r), isAdmin(r))
}

// aclAllowFor is aclAllow for an account: background work and received
// albums, where the predicate that matters is the owner's, not the
// caller's. Create it once per request (or per owner) and reuse it: the
// getfacl cache lives in the closure.
func (s *Server) aclAllowFor(me string, admin bool) func(string) bool {
	if admin {
		return func(p string) bool { return under([]string{storage.MountRoot}, p) }
	}
	// Same rule as locateFor: the most specific share containing the path
	// decides alone ("none"/absent refuses, no parent fallback), and
	// another account's recycle bin is never readable.
	grants := s.shareGrants(me)
	shareOK := func(p string) (shareGrant, string, bool) {
		g, ok := grantFor(grants, p)
		if !ok || !readablePerm(g.perm) {
			return shareGrant{}, "", false
		}
		rel := relTo(g.path, p)
		if otherBin(rel, me) {
			return shareGrant{}, "", false
		}
		return g, rel, true
	}
	if !acl.CanRead() {
		return func(p string) bool { _, _, ok := shareOK(p); return ok }
	}
	uid, gid, err := accounts.LookupIDs(me)
	if err != nil {
		return func(string) bool { return false }
	}
	gnames := accounts.AllGroupNames(me)
	cache := map[string][]acl.Entry{}
	return func(p string) bool {
		g, rel, ok := shareOK(p)
		if !ok {
			return false
		}
		return acl.ReadAllowedCache(g.path, rel, uid, gid, me, gnames, cache)
	}
}

// aclAllowSnapFor judges paths (relative to root, a share folder inside a
// read-only snapshot) by the ACLs kept in the snapshot, for items that no
// longer exist live (snapRestore.allowed). Without ACL support there is
// nothing more to check than the live share permission.
func aclAllowSnapFor(me string, admin bool, root string) func(string) bool {
	if admin || !acl.CanRead() {
		return func(string) bool { return true }
	}
	uid, gid, err := accounts.LookupIDs(me)
	if err != nil {
		return func(string) bool { return false }
	}
	gnames := accounts.AllGroupNames(me)
	cache := map[string][]acl.Entry{}
	return func(rel string) bool {
		return acl.ReadAllowedCache(root, rel, uid, gid, me, gnames, cache)
	}
}

// aclWriteFor is the write counterpart of aclAllowFor at share level: the
// most specific share containing the path must grant "rw", and another
// account's recycle bin is never writable. It decides whether a recursive
// delete, move or rename of a parent folder may take a descendant with it:
// a nested share closed ("none") or read-only for the account, or the bin
// of another account, must refuse the whole operation instead of being
// destroyed through the parent. POSIX ACLs are not re-checked here (the
// share grant is what locateFor enforces for writing, too).
func (s *Server) aclWriteFor(me string, admin bool) func(string) bool {
	if admin {
		return func(p string) bool { return under([]string{storage.MountRoot}, p) }
	}
	grants := s.shareGrants(me)
	return func(p string) bool {
		g, ok := grantFor(grants, p)
		return ok && g.perm == "rw" && !otherBin(relTo(g.path, p), me)
	}
}

func (s *Server) photoFolders() []string {
	var f []string
	s.store.Read(func(st *store.State) { f = append(f, st.Photos.Folders...) })
	return f
}

// photoPreparing: an indexing job is installing the picture tools.
var photoPreparing atomic.Bool

func (s *Server) runPhotoIndex(user string) (jobs.Snapshot, error) {
	if photos.Default.Running() || photoPreparing.Load() {
		return jobs.Snapshot{}, &Error{Status: http.StatusConflict, Msg: "indexing already running"}
	}
	return s.jobs.Start("photos", "Photo indexing", user, func(ctx context.Context, j *jobs.Job) error {
		if err := installPhotoTools(ctx, j); err != nil {
			return err
		}
		_, err := photos.Default.Scan(ctx, s.photoFolders(), j.Logf)
		return err
	}), nil
}

// installPhotoTools installs the picture tools (libvips, ffmpeg) when they
// are missing: Photos cannot make a thumbnail without them, so it does not
// ask (they are not in the package: about 500 MB with their libraries).
func installPhotoTools(ctx context.Context, j *jobs.Job) error {
	if photos.Installed() || !photoToolsInstallable() {
		return nil
	}
	photoPreparing.Store(true)
	defer photoPreparing.Store(false)
	j.Logf("Installing the picture tools (libvips, ffmpeg), once")
	componentMu.Lock()
	defer componentMu.Unlock()
	_, err := sys.RunOpts(ctx, sys.Opts{Output: j, Timeout: time.Hour, Env: []string{"DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none"}}, "/bin/bash", scriptsDir+"/install-photos.sh")
	events.Publish(events.Components, "photos")
	return err
}

// photoToolsInstallable: the install script is there (not in unit tests or
// a development tree).
var photoToolsInstallable = func() bool {
	_, err := os.Stat(scriptsDir + "/install-photos.sh")
	return err == nil
}

// photoImportFolders are the photo folders an account may add photos to,
// with the name to show: the share's name, "Share / sub-folder" for a
// folder inside it.
func (s *Server) photoImportFolders(me string, admin bool) []map[string]string {
	groups := []string(nil)
	if !admin {
		groups = accounts.UserGroups(me)
	}
	out := []map[string]string{}
	s.store.Read(func(st *store.State) {
		for _, f := range st.Photos.Folders {
			name := ""
			for _, sh := range st.Shares {
				if f != sh.Path && !strings.HasPrefix(f, sh.Path+"/") {
					continue
				}
				if !admin && sharePerm(sh, me, groups) != "rw" {
					continue
				}
				name = sh.Name
				if rest := strings.TrimPrefix(f, sh.Path); rest != "" {
					name += " / " + strings.ReplaceAll(strings.TrimPrefix(rest, "/"), "/", " / ")
				}
				break
			}
			if name == "" && admin {
				name = filepath.Base(f)
			}
			if name != "" {
				out = append(out, map[string]string{"path": f, "name": name})
			}
		}
	})
	return out
}

// photoLoop loads the index and refreshes it every 30 minutes.
func (s *Server) photoLoop() {
	photos.Default.Load()
	time.Sleep(2 * time.Minute)
	for {
		if f := s.photoFolders(); len(f) > 0 && !photos.Default.Running() && s.backgroundIndexing() {
			if _, err := photos.Default.Scan(context.Background(), f, func(string, ...any) {}); err != nil {
				slog.Warn("photo indexing", "err", err)
			}
		}
		time.Sleep(30 * time.Minute)
	}
}

func (s *Server) photoRoutes() {
	s.user("GET /api/photos", func(r *http.Request) (any, error) {
		allow := s.aclAllow(r)
		if id := r.URL.Query().Get("album"); id != "" {
			a, err := s.album(r, id)
			if err != nil {
				return nil, err
			}
			in := make(map[string]bool, len(a.Items))
			for _, p := range a.Items {
				in[p] = true
			}
			if a.Owner == userOf(r) {
				prev := allow
				allow = func(p string) bool { return in[p] && prev(p) }
			} else {
				// Received album: the owner shared exactly these photos, they
				// are listed even when this account does not have the folders
				// — but only while the owner can still read them (share and
				// ACLs), so closing a folder closes the album photo too.
				ownerAllow := s.ownerAllow(a.Owner)
				allow = func(p string) bool { return in[p] && ownerAllow(p) }
			}
		}
		// People, things and places of the smart features.
		if f, err := s.photoFilter(r); err != nil {
			return nil, err
		} else if f != nil {
			prev := allow
			allow = func(p string) bool { return prev(p) && f(p) }
		}
		if q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q"))); q != "" {
			prev := allow
			allow = func(p string) bool {
				// Folder or file names, relative to the share (not /srv/strata/…).
				return prev(p) && strings.Contains(strings.ToLower(strings.TrimPrefix(p, storage.MountRoot)), q)
			}
		}
		list := photos.Default.List(allow)
		off, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		lim, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if lim <= 0 || lim > 1000 {
			lim = 300
		}
		total := len(list)
		if off > total {
			off = total
		}
		end := min(off+lim, total)
		out := map[string]any{"installed": photos.Installed(), "total": total, "items": list[off:end], "running": photos.Default.Running(), "updated": photos.Default.Updated,
			"preparing": photoPreparing.Load(), "importTo": s.photoImportFolders(userOf(r), isAdmin(r))}
		if isAdmin(r) {
			f := s.photoFolders()
			if f == nil {
				f = []string{}
			}
			out["folders"] = f
		}
		return out, nil
	})

	s.user("GET /api/photos/duplicates", func(r *http.Request) (any, error) {
		allow := s.aclAllow(r)
		groups := photos.Default.Duplicates(allow)
		return map[string]any{"installed": photos.Installed(), "groups": groups}, nil
	})

	s.userRaw("GET /api/photos/thumb", func(w http.ResponseWriter, r *http.Request) {
		p := filepath.Clean(r.URL.Query().Get("path"))
		it, ok := photos.Default.Get(p)
		if !ok || (!s.aclAllow(r)(p) && !s.sharedWithMe(r, p)) {
			writeErr(w, notFound("photo not found"))
			return
		}
		size := r.URL.Query().Get("size")
		if size == "" {
			size = "s"
		}
		thumb, err := photos.Thumb(r.Context(), it, size)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()})
			return
		}
		f, err := os.Open(thumb)
		if err != nil {
			writeErr(w, notFound("thumbnail unavailable"))
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=604800")
		http.ServeContent(w, r, "thumb.jpg", time.Unix(it.Mtime, 0), f)
	})

	s.admin("PUT /api/photos/settings", func(r *http.Request) (any, error) {
		var req store.Photos
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var clean []string
		for _, f := range req.Folders {
			c := filepath.Clean(f)
			if !strings.HasPrefix(c, storage.MountRoot+"/") {
				return nil, badRequest("photo folders must be inside the NAS storage")
			}
			if fi, err := os.Stat(c); err != nil || !fi.IsDir() {
				return nil, badRequest(c + " does not exist")
			}
			clean = append(clean, c)
		}
		if err := s.store.Update(func(st *store.State) error { st.Photos.Folders = clean; return nil }); err != nil {
			return nil, err
		}
		s.audit(r, "photos", "Photo folders: "+strings.Join(clean, ", "))
		return s.runPhotoIndex(userOf(r))
	})

	s.admin("POST /api/photos/reindex", func(r *http.Request) (any, error) { return s.runPhotoIndex(userOf(r)) })
}
