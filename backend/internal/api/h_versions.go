package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/restore"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// versionTarget is the file p as kept in a snapshot (read-only, confined to
// the caller's share folder in it).
func (s *Server) versionTarget(r *http.Request, p, snap string) (target, target, error) {
	t, err := s.locate(r, p)
	if err != nil || !t.acc.read || t.acc.ancestor {
		return target{}, target{}, firstErr(err, errForbidden)
	}
	tree, ok := snapshotNamed(t.abs, snap)
	if !ok {
		return target{}, target{}, notFound("version not found")
	}
	// Confined to the share folder inside the snapshot (h_snapshots.go): a
	// link kept in the snapshot cannot lead to another share.
	sc, err := scopeIn(tree, t)
	if err != nil {
		return target{}, target{}, err
	}
	return t, target{root: sc.root, rel: sc.rel, abs: t.abs, acc: access{read: true}}, nil
}

// snapshotNamed finds snapshot snap of p as the folder restore does
// (snapTrees): from the nearest existing folder, so the version of a file,
// or of a link, that is gone from the live tree is still found (and then
// checked by scopeIn) instead of "version not found".
func snapshotNamed(p, snap string) (storage.SnapshotTree, bool) {
	for _, tr := range snapTrees(p) {
		if tr.Name == snap {
			return tr, true
		}
	}
	return storage.SnapshotTree{}, false
}

func (s *Server) versionRoutes() {
	s.user("GET /api/files/versions", func(r *http.Request) (any, error) {
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil || !t.acc.read || t.acc.ancestor {
			return nil, firstErr(err, errForbidden)
		}
		// Only the versions read inside the share folder, not through a link.
		trees := map[string]storage.SnapshotTree{}
		for _, tree := range storage.SnapshotTrees(t.abs) {
			trees[tree.Name] = tree
		}
		v := []fileVersion{}
		if src, serr := fileVersionSource(t.abs); serr == nil {
			if pts, perr := src.Points(r.Context()); perr == nil {
				kept := make([]restore.Point, 0, len(pts))
				for _, p := range pts {
					if _, err := scopeIn(trees[p.ID], t); err != nil {
						continue
					}
					kept = append(kept, p)
				}
				v = versionsOf(r.Context(), src, kept, t.abs)
			}
		}
		return map[string]any{"versions": v, "writable": t.acc.write}, nil
	})

	s.userRaw("GET /api/files/versions/download", func(w http.ResponseWriter, r *http.Request) {
		_, v, err := s.versionTarget(r, r.URL.Query().Get("path"), r.URL.Query().Get("snapshot"))
		if err != nil {
			writeErr(w, err)
			return
		}
		s.serveTarget(w, r, v, s.aclAllow(r), nil)
	})

	// Puts a version back, as a copy next to the file or in its place.
	s.user("POST /api/files/versions/restore", func(r *http.Request) (any, error) {
		var req struct {
			Path     string `json:"path"`
			Snapshot string `json:"snapshot"`
			Replace  bool   `json:"replace"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, v, err := s.versionTarget(r, req.Path, req.Snapshot)
		if err != nil {
			return nil, err
		}
		if !t.acc.write {
			return nil, &Error{Status: http.StatusForbidden, Msg: "you cannot write to this folder"}
		}
		src, err := os.OpenRoot(v.root)
		if err != nil {
			return nil, err
		}
		defer src.Close()
		in, err := src.Open(v.rel)
		if err != nil {
			return nil, notFound("version not found")
		}
		defer in.Close()
		fi, err := in.Stat()
		if err != nil || !fi.Mode().IsRegular() {
			return nil, badRequest("only files can be restored")
		}
		if why := s.readOnlyReason(t); why != "" {
			return nil, &Error{Status: http.StatusForbidden, Msg: why}
		}
		if room := snapRestoreRoom(s, userOf(r), isAdmin(r), filepath.Dir(t.abs)); room >= 0 && fi.Size() > room {
			return nil, errSnapNoRoom
		}
		dst, err := t.open()
		if err != nil {
			return nil, err
		}
		defer dst.Close()
		dir := path.Dir(t.rel)
		name := path.Base(t.rel)
		ext := filepath.Ext(name)
		tree, _ := storage.FindSnapshot(t.abs, req.Snapshot)
		out := t.rel
		if !req.Replace {
			// A second restore of the same version gets "… (2)", never
			// replacing the first copy.
			n, err := freeName(dst, dir, fmt.Sprintf("%s (version of %s)%s", strings.TrimSuffix(name, ext), tree.Time.Format("2006-01-02 15h04"), ext))
			if err != nil {
				return nil, err
			}
			out = path.Join(dir, n)
		}
		tmp := path.Join(dir, fmt.Sprintf(".%s.strata-restore-%d", name, time.Now().UnixNano()))
		f, err := dst.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o664)
		if err != nil {
			return nil, err
		}
		_, err = io.Copy(f, in)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err == nil {
			err = dst.Rename(tmp, out)
		}
		if err != nil {
			_ = dst.Remove(tmp)
			return nil, err
		}
		if fi, err := src.Stat(v.rel); err == nil {
			_ = dst.Chtimes(out, fi.ModTime(), fi.ModTime())
		}
		s.chownForUser(r, dst, out)
		s.audit(r, "files", fmt.Sprintf("Restored %s from snapshot %s", t.abs, req.Snapshot))
		return map[string]string{"path": filepath.Join(filepath.Dir(t.abs), path.Base(out))}, nil
	})
}

// versionLinksLoop keeps the Windows "Previous Versions" links in step with
// the snapshots (created and deleted by schedules or by hand).
func (s *Server) versionLinksLoop() {
	own := map[string]bool{} // shares showing the snapshots of their own sub-volume
	for {
		time.Sleep(2 * time.Minute)
		seen := map[string]bool{}
		var paths []string
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				if sh.SMB {
					paths = append(paths, sh.Path)
				}
			}
		})
		changed := false
		for _, p := range paths {
			mp := storage.ShadowMount(p)
			if mp != "" && !seen[mp] {
				seen[mp] = true
				_ = storage.SyncVersionLinks(mp)
			}
			// smb.conf points such a share to its own links: rewrite it
			// when the first snapshot of the sub-volume appears or the last goes.
			has := mp != "" && storage.ShareVersionsDir(mp, p) != ""
			if has != own[p] {
				own[p] = has
				changed = true
			}
		}
		if changed {
			_ = s.applyShares()
		}
	}
}
