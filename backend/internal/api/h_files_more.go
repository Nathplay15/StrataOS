package api

// File manager additions for the mobile app (and any API client): search,
// copy and move between folders and shares (as a job), and deleting through
// the recycle bin of the share. Every file operation goes through os.Root,
// like the rest of the file manager.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strataos/internal/i18n"
	"strings"
	"syscall"

	"strataos/internal/jobs"
	"strataos/internal/storage"
)

const (
	maxSearchResults = 500
	maxSearchVisited = 200000
)

// searchRoots returns where a search from t may look: t itself, or for a
// folder above shares (regular users), the readable shares below it.
func (s *Server) searchRoots(r *http.Request, t target) []target {
	if !t.acc.ancestor {
		return []target{t}
	}
	var out []target
	for _, root := range s.readableRoots(r) {
		if root == t.abs || strings.HasPrefix(root, strings.TrimSuffix(t.abs, "/")+"/") {
			if c, err := s.locate(r, root); err == nil && c.acc.read && !c.acc.ancestor {
				out = append(out, c)
			}
		}
	}
	return out
}

// searchTarget walks t for names containing q (lower case), skipping hidden
// entries and recycle bins. visited counts entries across roots.
func searchTarget(ctx context.Context, t target, q string, out *[]fileEntry, visited *int) error {
	return searchTargetN(ctx, t, q, out, visited, maxSearchResults, nil)
}

// searchTargetN is searchTarget stopping at max results.
// allow, when set, is the caller's ACL predicate: folders it closes are
// pruned from the walk, so their names never surface in search results.
func searchTargetN(ctx context.Context, t target, q string, out *[]fileEntry, visited *int, max int, allow func(string) bool) error {
	rt, err := t.open()
	if err != nil {
		return err
	}
	defer rt.Close()
	return fs.WalkDir(rt.FS(), t.rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable folder: skip it
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		*visited++
		if *visited > maxSearchVisited || len(*out) >= max {
			return fs.SkipAll
		}
		if p == t.rel {
			return nil
		}
		if allow != nil && !allow(filepath.Join(t.root, filepath.FromSlash(p))) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		if strings.HasPrefix(name, ".") || name == "#recycle" || name == "@eaDir" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.Contains(strings.ToLower(name), q) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		abs := filepath.Join(t.root, filepath.FromSlash(p))
		*out = append(*out, fileEntry{Name: name, Path: abs, Dir: d.IsDir(), Size: info.Size(), Mode: info.Mode().String(), ModTime: info.ModTime(), Link: info.Mode()&fs.ModeSymlink != 0})
		return nil
	})
}

// copyTree copies rel from src into dstRel of dst (files, folders, no
// symlinks), keeping modification times; owner gives new files to a user.
// allow is the reader's ACL predicate on the source absolute paths
// (srcAbs is rel's): what it closes — a nested "none" share, another
// account's recycle bin — is skipped and counted, never copied through
// the parent folder. The writes count against budget (nil: no quota), so a
// copy stops at the destination's quota instead of filling past it.
func copyTree(ctx context.Context, src, dst *os.Root, rel, dstRel, srcAbs string, allow func(string) bool, owner func(rel string), budget *quotaBudget) (skipped int, err error) {
	err = fs.WalkDir(src.FS(), rel, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p != rel && allow != nil && !allow(filepath.Join(srcAbs, filepath.FromSlash(relTo(rel, p)))) {
			skipped++
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		to := dstRel
		if p != rel {
			to = path.Join(dstRel, relTo(rel, p))
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := dst.Mkdir(to, 0o775); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
		case d.Type().IsRegular():
			in, err := src.Open(p)
			if err != nil {
				return err
			}
			out, err := dst.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o664)
			if err != nil {
				in.Close()
				return err
			}
			_, err = io.Copy(budget.writer(out), ctxReader{ctx, in})
			in.Close()
			if cerr := out.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				_ = dst.Remove(to)
				return err
			}
		default:
			return nil // symlinks, devices, sockets: not copied
		}
		_ = dst.Chtimes(to, info.ModTime(), info.ModTime())
		owner(to)
		return nil
	})
	return skipped, err
}

func (s *Server) fileMoreRoutes() {
	s.user("GET /api/files/search", func(r *http.Request) (any, error) {
		q := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))
		if len(q) < 2 || len(q) > 200 {
			return nil, badRequest("search for at least 2 characters")
		}
		t, err := s.locate(r, r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		// limit: the global search of the interface only shows a few results.
		limit := qInt(r, "limit", maxSearchResults)
		if limit < 1 || limit > maxSearchResults {
			limit = maxSearchResults
		}
		out := []fileEntry{}
		visited := 0
		for _, root := range s.searchRoots(r, t) {
			if err := searchTargetN(r.Context(), root, q, &out, &visited, limit, s.aclAllow(r)); err != nil && !errors.Is(err, fs.SkipAll) {
				return nil, err
			}
			if len(out) >= limit {
				break
			}
		}
		return map[string]any{"path": t.abs, "entries": out, "truncated": len(out) >= limit || visited > maxSearchVisited}, nil
	})

	// Copy or move items into a folder, possibly on another share or volume.
	// Names already taken get a " (2)" suffix by default; conflict "skip"
	// leaves them, "replace" puts the pasted item in their place (the old
	// one to the recycle bin when the shared folder has one; h_files_paste.go).
	s.user("POST /api/files/copy", func(r *http.Request) (any, error) {
		var req struct {
			Paths    []string `json:"paths"`
			To       string   `json:"to"`
			Move     bool     `json:"move"`
			Conflict string   `json:"conflict"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Paths) == 0 || len(req.Paths) > 1000 {
			return nil, badRequest("nothing to copy")
		}
		if !validPasteMode(req.Conflict) {
			return nil, badRequest("unknown conflict choice")
		}
		dst, err := s.locate(r, req.To)
		if err != nil {
			return nil, err
		}
		if why := s.readOnlyReason(dst); why != "" || dst.abs == storage.MountRoot {
			return nil, &Error{Status: http.StatusForbidden, Msg: firstNonEmpty(why, "access denied")}
		}
		var srcs []target
		for _, p := range req.Paths {
			t, err := s.locate(r, p)
			if err != nil {
				return nil, err
			}
			if req.Move {
				if err := s.lockedUnder(userOf(r), t); err != nil {
					return nil, err
				}
			}
			if !t.acc.read || t.acc.ancestor || (req.Move && (!t.removable() || t.protected())) {
				return nil, &Error{Status: http.StatusForbidden, Msg: "cannot move " + p}
			}
			// A move takes (or deletes) the whole tree: a closed descendant
			// refuses it whole, where a copy simply skips that descendant.
			if req.Move {
				if err := s.checkRemovableTree(userOf(r), isAdmin(r), t); err != nil {
					return nil, err
				}
			}
			if dst.abs == t.abs || strings.HasPrefix(dst.abs, t.abs+"/") {
				return nil, badRequest("a folder cannot be copied into itself")
			}
			// Replace: the item it would replace must be one the caller may
			// delete (rights, locks, closed sub-shares), checked now.
			if old := filepath.Join(dst.abs, path.Base(t.rel)); req.Conflict == pasteReplace && old != t.abs {
				if _, err := os.Lstat(old); err == nil {
					if strings.HasPrefix(t.abs, old+"/") {
						return nil, badRequest("a folder cannot be replaced by what it holds")
					}
					ot, err := s.locate(r, old)
					if err != nil {
						return nil, err
					}
					if !ot.removable() || ot.protected() {
						return nil, &Error{Status: http.StatusForbidden, Msg: "cannot replace " + old}
					}
					if err := s.checkRemovableTree(userOf(r), isAdmin(r), ot); err != nil {
						return nil, err
					}
				}
			}
			srcs = append(srcs, t)
		}
		user, admin := userOf(r), isAdmin(r)
		title := fmt.Sprintf(i18n.Plural(len(srcs), "Copy %d item", "Copy %d items"), len(srcs))
		if req.Move {
			title = fmt.Sprintf(i18n.Plural(len(srcs), "Move %d item", "Move %d items"), len(srcs))
		}
		s.audit(r, "files", fmt.Sprintf("%s to %s", title, dst.abs))
		return s.jobs.Start("files", title, user, func(ctx context.Context, j *jobs.Job) error {
			drt, err := dst.open()
			if err != nil {
				return err
			}
			defer drt.Close()
			owner := func(rel string) {
				if !admin {
					s.chownTo(user, drt, rel)
				}
			}
			for i, t := range srcs {
				srt, err := t.open()
				if err != nil {
					return err
				}
				base := path.Base(t.rel)
				if req.Conflict == pasteSkip || req.Conflict == pasteReplace {
					if filepath.Join(dst.abs, base) == t.abs { // pasted where it already is
						srt.Close()
						continue
					}
				}
				name, skip, replace, err := pastePlan(drt, dst.rel, base, req.Conflict)
				if err != nil {
					srt.Close()
					return err
				}
				if skip {
					j.Logf("%s: already in the destination, left as it is", base)
					srt.Close()
					continue
				}
				to := path.Join(dst.rel, name)
				moved := false
				if req.Move && t.root == dst.root {
					// Same root: a rename, unless it crosses file systems.
					// Entering a quota share must still fit (renameQuota).
					size := treeSize(srt, t.rel)
					dstQ, srcQ, qerr := s.renameQuota(user, admin, t.abs, filepath.Join(dst.abs, name), size)
					if qerr != nil {
						srt.Close()
						return qerr
					}
					err = srt.Rename(t.rel, to)
					if err == nil {
						moved = true
						s.fileMetaMoved(t.abs, filepath.Join(dst.abs, name))
						s.shareUsedDelta(dstQ, size)
						s.shareUsedDelta(srcQ, -size)
					} else if !errors.Is(err, syscall.EXDEV) {
						srt.Close()
						return fmt.Errorf("%s: %w", path.Base(t.rel), err)
					}
				}
				if !moved {
					j.Logf("%s → %s", t.abs, filepath.Join(dst.abs, name))
					// The destination quotas count while the copy flows. A
					// move whose source already sits under every destination
					// quota only relocates bytes: they are credited back.
					budget := s.newQuotaBudget(user, admin, dst.abs, 0)
					if req.Move && len(budget.cons) > 0 {
						inside := true
						for _, c := range budget.cons {
							if t.abs != c.path && !strings.HasPrefix(t.abs, c.path+"/") {
								inside = false
							}
						}
						if inside {
							budget.credit = treeSize(srt, t.rel)
						}
					}
					skipped, err := copyTree(ctx, srt, drt, t.rel, to, t.abs, s.aclAllowFor(user, admin), owner, budget)
					if err != nil {
						budget.finish(0) // the partial copy is removed below
						srt.Close()
						_ = drt.RemoveAll(to)
						return fmt.Errorf("%s: %w", path.Base(t.rel), err)
					}
					budget.finish(budget.written)
					if skipped > 0 {
						j.Logf("%d item(s) skipped: a closed sub-share or another user's recycle bin is not copied", skipped)
					}
					if req.Move {
						if err := srt.RemoveAll(t.rel); err != nil {
							srt.Close()
							return err
						}
						s.fileMetaMoved(t.abs, filepath.Join(dst.abs, name))
						// The source shares lose what the destination gained
						// (skipped or linked entries are left to the scan).
						s.shareUsedDeltaAt(t.abs, -budget.written)
					}
				}
				srt.Close()
				if replace {
					if _, err := s.pasteReplaceExisting(user, drt, dst.abs, dst.rel, name, base); err != nil {
						return fmt.Errorf("%s: %w", base, err)
					}
					j.Logf("%s: the item already there was replaced", base)
				}
				j.SetProgress(float64(i+1) / float64(len(srcs)) * 100)
			}
			return nil
		}), nil
	})

	// Delete through the recycle bin of the share when it has one (where SMB
	// and WebDAV put deleted files); items already in a bin are deleted.
	s.user("POST /api/files/trash", func(r *http.Request) (any, error) {
		var req struct {
			Paths []string `json:"paths"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var targets []target
		for _, p := range req.Paths {
			t, err := s.locate(r, p)
			if err != nil {
				return nil, err
			}
			if err := s.lockedUnder(userOf(r), t); err != nil {
				return nil, err
			}
			if !t.removable() || t.protected() {
				return nil, &Error{Status: http.StatusForbidden, Msg: "cannot delete " + p}
			}
			if err := s.checkRemovableTree(userOf(r), isAdmin(r), t); err != nil {
				return nil, err
			}
			targets = append(targets, t)
		}
		recycled, deleted := 0, 0
		for _, t := range targets {
			if sp := s.recycleShare(t.abs); sp != "" && !inRecycleBin(sp, t.abs) {
				if _, err := s.trashFile(userOf(r), t.abs); err != nil {
					return nil, err
				}
				s.fileMetaGone(t.abs)
				recycled++
				continue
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
			deleted++
		}
		s.audit(r, "files", fmt.Sprintf(i18n.Plural(deleted+recycled, "Deleted %d item, %d to the recycle bin", "Deleted %d items, %d to the recycle bin"), deleted+recycled, recycled))
		return map[string]int{"recycled": recycled, "deleted": deleted}, nil
	})
}

// inRecycleBin reports whether p lies in the recycle bin of share sp.
func inRecycleBin(sp, p string) bool {
	return p == sp+"/.recycle" || strings.HasPrefix(p, sp+"/.recycle/")
}
