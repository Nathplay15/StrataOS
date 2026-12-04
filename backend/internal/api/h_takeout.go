package api

// Import from Google Photos through a Google Takeout archive (0.16, the
// migration assistant): the parts of the archive (.zip or .tgz, picked on a
// share where they were uploaded) are extracted with the confined archive
// extraction into a hidden staging folder of the destination, then
// takeout.Organize puts the photos and videos in <dest>/<year>/<month>,
// dated from Google's JSON sidecars, without duplicates and without ever
// replacing a file. The staging folder is removed at the end.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"syscall"

	"strataos/internal/archive"
	"strataos/internal/jobs"
	"strataos/internal/takeout"
)

// takeoutFormats: what Google Takeout produces.
var takeoutFormats = map[string]bool{"zip": true, "tar.gz": true}

func (s *Server) takeoutRoutes() {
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
		var total int64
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
			total += fi.Size()
		}
		// Photos are stored as they are in the archive: about its size is
		// needed (the files are then moved, not copied).
		var sfs syscall.Statfs_t
		if syscall.Statfs(dst.abs, &sfs) == nil {
			if free := int64(sfs.Bavail) * int64(sfs.Bsize); free < total+total/20+512<<20 {
				closeAll()
				return nil, &Error{Status: http.StatusInsufficientStorage, Msg: fmt.Sprintf("not enough free space: the import needs about %d GB, %d GB are free", (total+total/20)>>30+1, free>>30)}
			}
		}
		lim := archive.Limits{MaxFiles: 2_000_000, MaxBytes: total*2 + 1<<30}
		if room := s.quotaRoom(userOf(r), isAdmin(r), dst.abs); room >= 0 && room < lim.MaxBytes {
			lim.MaxBytes = room
		}
		me, admin := userOf(r), isAdmin(r)
		s.audit(r, "migration", "Google Photos import into "+dst.abs)
		return s.jobs.Start("migration", "Google Photos import", me, func(ctx context.Context, j *jobs.Job) error {
			defer closeAll()
			rt, err := dst.open()
			if err != nil {
				return err
			}
			defer rt.Close()
			var rnd [4]byte
			_, _ = rand.Read(rnd[:])
			staging := path.Join(dst.rel, ".strata-takeout-"+hex.EncodeToString(rnd[:]))
			if err := rt.Mkdir(staging, 0o700); err != nil {
				return err
			}
			defer func() { _ = rt.RemoveAll(staging) }()
			owner := func(rel string, dir bool) {
				if !admin {
					s.chownTo(me, rt, rel)
				}
			}
			var done int64
			skipped := 0
			for i, p := range parts {
				j.Logf("Extracting %s (part %d of %d)", p.name, i+1, len(parts))
				pl := lim
				pl.ArchiveSize = p.size
				st, err := archive.Extract(ctx, p.f, p.name, rt, staging, nil, pl, nil)
				if err != nil {
					return err
				}
				skipped += st.Skipped
				done += p.size
				if total > 0 {
					j.SetProgress(60 * float64(done) / float64(total))
				}
			}
			if skipped > 0 {
				j.Logf("%d entries of the archive were refused (links or unsafe names)", skipped)
			}
			j.Logf("Sorting the photos and videos by year and month")
			rep, err := takeout.Organize(ctx, rt, staging, dst.rel, takeout.Options{
				Created: owner,
				Progress: func(n, of int) {
					if of > 0 {
						j.SetProgress(60 + 39*float64(n)/float64(of))
					}
				},
			})
			if err != nil {
				return err
			}
			j.Logf("Imported: %d photos and videos (%d MB)", rep.Imported, rep.Bytes>>20)
			j.Logf("Dated from Google's information: %d; without a date: %d (their file date is kept)", rep.Dated, rep.Undated)
			j.Logf("Duplicates skipped: %d", rep.Duplicates)
			if rep.Renamed > 0 {
				j.Logf("Renamed because another file had the same name: %d (nothing was replaced)", rep.Renamed)
			}
			if rep.Other > 0 {
				j.Logf("Other files left out (Google's descriptions, web pages): %d", rep.Other)
			}
			if rep.Imported == 0 && rep.Duplicates == 0 {
				return fmt.Errorf("no photo or video was found in this archive: is it a Google Photos Takeout?")
			}
			return nil
		}), nil
	})
}
