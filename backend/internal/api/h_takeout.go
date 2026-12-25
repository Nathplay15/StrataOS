package api

// Import from Google Photos through a Google Takeout archive (0.16, the
// migration assistant): the parts of the archive (.zip or .tgz, picked on a
// share where they were uploaded) are extracted with the confined archive
// extraction into a hidden staging folder of the destination, then
// takeout.Organize puts the photos and videos in <dest>/<year>/<month>,
// dated from Google's JSON sidecars, without duplicates and without ever
// replacing a file.
//
// 0.21: the staging folder (<dest>/.strata-takeout) is kept when the import
// stops, with the parts already extracted and the albums found
// (takeout.State): running the import again goes on where it stopped. The
// Google Photos albums and the favourites become albums of Photos (merged
// by name with the caller's own), and the folder is indexed by Photos when
// it is one of its folders. One import at a time per folder.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"strataos/internal/archive"
	"strataos/internal/i18n"
	"strataos/internal/jobs"
	"strataos/internal/photos"
	"strataos/internal/store"
	"strataos/internal/takeout"
)

// takeoutFormats: what Google Takeout produces.
var takeoutFormats = map[string]bool{"zip": true, "tar.gz": true}

func (s *Server) takeoutRoutes() {
	// A stopped import of a folder: what it already did, to go on or start over.
	s.user("GET /api/migrations/takeout", func(r *http.Request) (any, error) {
		dst, err := s.locate(r, r.URL.Query().Get("dest"))
		if err != nil {
			return nil, err
		}
		out := map[string]any{"stopped": false, "running": false, "parts": []string{}, "imported": 0}
		if _, busy := takeoutBusy.Load(dst.abs); busy {
			out["running"] = true
		}
		rt, err := dst.open()
		if err != nil {
			return out, nil
		}
		defer rt.Close()
		staging := path.Join(dst.rel, takeoutStaging)
		if fi, err := rt.Lstat(staging); err != nil || !fi.IsDir() {
			return out, nil
		}
		st := takeout.LoadState(rt, staging)
		names := []string{}
		for k := range st.Parts {
			if i := strings.LastIndexByte(k, '|'); i > 0 {
				names = append(names, k[:i])
			}
		}
		sort.Strings(names)
		out["stopped"], out["parts"], out["imported"] = true, names, st.Report.Imported
		return out, nil
	})
	// Start over: forget a stopped import (the photos already sorted stay).
	s.user("DELETE /api/migrations/takeout", func(r *http.Request) (any, error) {
		dst, err := s.locate(r, r.URL.Query().Get("dest"))
		if err != nil {
			return nil, err
		}
		if reason := s.readOnlyReason(dst); reason != "" {
			return nil, &Error{Status: http.StatusForbidden, Msg: reason}
		}
		if _, busy := takeoutBusy.Load(dst.abs); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "an import into this folder is already running"}
		}
		rt, err := dst.open()
		if err != nil {
			return nil, err
		}
		defer rt.Close()
		if err := rt.RemoveAll(path.Join(dst.rel, takeoutStaging)); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	})
	s.dropboxRoutes()
	s.user("POST /api/migrations/takeout", func(r *http.Request) (any, error) {
		var req struct {
			Archives []string `json:"archives"`
			Dest     string   `json:"dest"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Archives) == 0 || len(req.Archives) > 100 {
			return nil, badRequest("choose the Takeout archive (one or more parts)")
		}
		dst, err := s.locate(r, req.Dest)
		if err != nil {
			return nil, err
		}
		if reason := s.readOnlyReason(dst); reason != "" {
			return nil, &Error{Status: http.StatusForbidden, Msg: reason}
		}
		if fi, err := os.Stat(dst.abs); err != nil || !fi.IsDir() {
			return nil, badRequest("choose an existing folder for the photos")
		}
		type part struct {
			name string
			f    *os.File
			size int64
		}
		var parts []part
		closeAll := func() {
			for _, p := range parts {
				p.f.Close()
			}
		}
		seen := map[string]bool{}
		for _, a := range req.Archives {
			src, f, fi, err := s.openRead(r, a)
			if err != nil {
				closeAll()
				return nil, err
			}
			name := filepath.Base(src.abs)
			if !takeoutFormats[archive.Format(name)] {
				f.Close()
				closeAll()
				return nil, badRequest("a Google Takeout archive is a .zip or .tgz file: " + name)
			}
			if seen[src.abs] {
				f.Close()
				continue
			}
			seen[src.abs] = true
			parts = append(parts, part{name, f, fi.Size()})
		}
		me, admin, lang := userOf(r), isAdmin(r), s.reqLang(r)
		if _, busy := takeoutBusy.LoadOrStore(dst.abs, true); busy {
			closeAll()
			return nil, &Error{Status: http.StatusConflict, Msg: "an import into this folder is already running"}
		}
		// The parts extracted by an earlier run that stopped are not
		// needed again: neither their space nor their time.
		staging := path.Join(dst.rel, takeoutStaging)
		var st *takeout.State
		if rt, err := dst.open(); err == nil {
			if fi, err := rt.Lstat(staging); err == nil && fi.IsDir() {
				st = takeout.LoadState(rt, staging)
			}
			rt.Close()
		}
		var need int64
		for _, p := range parts {
			if st == nil || !st.Parts[takeoutPartKey(p.name, p.size)] {
				need += p.size
			}
		}
		// Photos are stored as they are in the archive: about its size is
		// needed (the files are then moved, not copied).
		var sfs syscall.Statfs_t
		if syscall.Statfs(dst.abs, &sfs) == nil {
			if free := int64(sfs.Bavail) * int64(sfs.Bsize); free < need+need/20+512<<20 {
				takeoutBusy.Delete(dst.abs)
				closeAll()
				return nil, &Error{Status: http.StatusInsufficientStorage, Msg: fmt.Sprintf("not enough free space: the import needs about %d GB, %d GB are free", (need+need/20)>>30+1, free>>30)}
			}
		}
		s.audit(r, "migration", "Google Photos import into "+dst.abs)
		return s.jobs.Start("migration", "Google Photos import", me, func(ctx context.Context, j *jobs.Job) (err error) {
			defer takeoutBusy.Delete(dst.abs)
			defer closeAll()
			rt, err := dst.open()
			if err != nil {
				return err
			}
			defer rt.Close()
			if err := rt.Mkdir(staging, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
				return err
			}
			if fi, err := rt.Lstat(staging); err != nil || !fi.IsDir() {
				return fmt.Errorf("not a folder: %s", takeoutStaging)
			}
			st := takeout.LoadState(rt, staging)
			save := func() {
				if err := takeout.SaveState(rt, staging, st); err != nil {
					j.Logf("Could not save where the import is: %v", err)
				}
			}
			defer func() {
				if err != nil {
					j.Logf("The import stopped. Start it again with the same files: it goes on where it stopped.")
				}
			}()
			owner := func(rel string, dir bool) {
				if !admin {
					s.chownTo(me, rt, rel)
				}
			}
			var done, total int64
			for _, p := range parts {
				total += p.size
			}
			skipped := 0
			for i, p := range parts {
				key := takeoutPartKey(p.name, p.size)
				if st.Parts[key] {
					j.Logf("Part %d of %d already extracted: %s", i+1, len(parts), p.name)
					done += p.size
					continue
				}
				j.Logf("Extracting %s (part %d of %d)", p.name, i+1, len(parts))
				// A part cut short by a stop is extracted again from the start.
				sub := path.Join(staging, takeoutPartDir(key))
				if err := rt.RemoveAll(sub); err != nil {
					return err
				}
				if err := rt.Mkdir(sub, 0o700); err != nil {
					return err
				}
				lim := archive.Limits{MaxFiles: 2_000_000, MaxBytes: p.size*2 + 1<<30, ArchiveSize: p.size}
				if room := s.quotaRoom(me, admin, dst.abs); room >= 0 && room < lim.MaxBytes {
					lim.MaxBytes = room
				}
				x, err := archive.Extract(ctx, p.f, p.name, rt, sub, nil, lim, nil)
				if err != nil {
					return err
				}
				skipped += x.Skipped
				st.Parts[key] = true
				save()
				done += p.size
				if total > 0 {
					j.SetProgress(60 * float64(done) / float64(total))
				}
			}
			// The folders of parts cut short and not given again are left
			// out: they may hold half-written files.
			keep := map[string]bool{}
			for k, ok := range st.Parts {
				if ok {
					keep[takeoutPartDir(k)] = true
				}
			}
			if entries, err := fs.ReadDir(rt.FS(), staging); err == nil {
				for _, e := range entries {
					if e.IsDir() && strings.HasPrefix(e.Name(), "part-") && !keep[e.Name()] {
						if err := rt.RemoveAll(path.Join(staging, e.Name())); err != nil {
							return err
						}
					}
				}
			}
			if skipped > 0 {
				j.Logf("%d entries of the archive were refused (links or unsafe names)", skipped)
			}
			j.Logf("Sorting the photos and videos by year and month")
			if _, err := takeout.Organize(ctx, rt, staging, dst.rel, st, takeout.Options{
				Created: owner,
				Parts:   true,
				Save:    save,
				Progress: func(n, of int) {
					if of > 0 {
						j.SetProgress(60 + 35*float64(n)/float64(of))
					}
				},
			}); err != nil {
				return err
			}
			rep := st.Report
			if rep.Imported == 0 && rep.Duplicates == 0 {
				return fmt.Errorf("no photo or video was found in this archive: is it a Google Photos Takeout?")
			}
			made, err := s.takeoutAlbums(me, lang, dst.root, st)
			if err != nil {
				return err
			}
			j.Logf("Imported: %d photos and videos (%d MB)", rep.Imported, rep.Bytes>>20)
			j.Logf("Dated from Google's information: %d; without a date: %d (their file date is kept)", rep.Dated, rep.Undated)
			j.Logf("Duplicates skipped: %d", rep.Duplicates)
			if rep.Renamed > 0 {
				j.Logf("Renamed because another file had the same name: %d (nothing was replaced)", rep.Renamed)
			}
			if rep.Described > 0 {
				j.Logf("Descriptions, places and people kept: %d photos (in an .xmp file next to each)", rep.Described)
			}
			if rep.Trashed > 0 {
				j.Logf("Left out because they were in Google Photos' bin: %d", rep.Trashed)
			}
			if made > 0 {
				j.Logf("Albums in Photos: %d", made)
			}
			if rep.Other > 0 {
				j.Logf("Other files left out (Google's descriptions, web pages): %d", rep.Other)
			}
			if err := rt.RemoveAll(staging); err != nil {
				return err
			}
			j.SetProgress(97)
			if s.inPhotoFolders(dst.abs) {
				if photos.Default.Running() {
					j.Logf("Photos will show them after its indexing in progress")
				} else if _, err := photos.Default.Scan(ctx, s.photoFolders(), func(string, ...any) {}); err != nil {
					j.Logf("Photos will show them at its next indexing")
				}
			} else if made > 0 {
				j.Logf("The albums fill in once this folder is one of the Photos folders (Photos, settings)")
			}
			return nil
		}), nil
	})
}

// takeoutStaging is the hidden folder of an import in its destination.
const takeoutStaging = ".strata-takeout"

// takeoutBusy: the destinations with an import running.
var takeoutBusy sync.Map

// takeoutPartKey names an archive part (its name and size) in the State.
func takeoutPartKey(name string, size int64) string { return fmt.Sprintf("%s|%d", name, size) }

// takeoutPartDir is the sub-folder of the staging folder of a part.
func takeoutPartDir(key string) string {
	sum := sha256.Sum256([]byte(key))
	return "part-" + hex.EncodeToString(sum[:6])
}

// inPhotoFolders reports whether a folder is indexed by Photos.
func (s *Server) inPhotoFolders(abs string) bool {
	for _, f := range s.photoFolders() {
		if abs == f || strings.HasPrefix(abs, strings.TrimSuffix(f, "/")+"/") || strings.HasPrefix(f, abs+"/") {
			return true
		}
	}
	return false
}

// takeoutAlbums makes the Google Photos albums and favourites of an import
// albums of Photos owned by the account (the favourites are also marked as
// the account's favourites): an album of the same name of hers
// gets the missing photos (a second import adds nothing twice). It returns
// the number of albums made or completed.
func (s *Server) takeoutAlbums(owner, lang, root string, st *takeout.State) (int, error) {
	type want struct {
		name  string
		items []string
	}
	var all []want
	keys := make([]string, 0, len(st.Albums))
	for k := range st.Albums {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	abs := func(rels []string) []string {
		out := make([]string, 0, len(rels))
		for _, r := range rels {
			out = append(out, filepath.Join(root, filepath.FromSlash(r)))
		}
		return out
	}
	for _, k := range keys {
		if a := st.Albums[k]; len(a.Items) > 0 {
			if name, err := validAlbumName(a.Title); err == nil {
				all = append(all, want{name, abs(a.Items)})
			}
		}
	}
	if len(st.Favorites) > 0 {
		all = append(all, want{i18n.T(lang, "Google Photos favorites"), abs(st.Favorites)})
	}
	if len(all) == 0 {
		return 0, nil
	}
	made := 0
	err := s.store.Update(func(state *store.State) error {
		for _, w := range all {
			var a *store.Album
			for _, x := range state.Photos.Albums {
				if x.Owner == owner && x.Name == w.name {
					a = x
					break
				}
			}
			if a == nil {
				if len(state.Photos.Albums) >= 10000 {
					return badRequest("too many albums")
				}
				a = &store.Album{ID: newLinkID()[:12], Name: w.name, Owner: owner, Items: []string{}, Created: time.Now()}
				state.Photos.Albums = append(state.Photos.Albums, a)
			}
			n := len(a.Items)
			for _, p := range w.items {
				if len(a.Items) >= 50000 {
					break
				}
				if !slices.Contains(a.Items, p) {
					a.Items = append(a.Items, p)
				}
			}
			if len(a.Items) > n || n == 0 {
				made++
			}
		}
		// The Google Photos favourites are also the account's favourites
		// (the heart of Photos), on top of their album.
		if u := state.User(owner); u != nil && len(st.Favorites) > 0 {
			u.PhotoFavorites, _ = store.AddFavorites(u.PhotoFavorites, abs(st.Favorites))
		}
		return nil
	})
	return made, err
}
