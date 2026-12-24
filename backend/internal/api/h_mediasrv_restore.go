package api

// Restoring a media server (Jellyfin, Plex installed as a package) from a
// backup task that included it (0.21): its backups are listed (file copies
// to a folder of the NAS, and the newest version of versioned backups), or
// a mediaservers/<id> folder of the NAS is chosen; the settings and
// databases go back in place (backup.RestoreMediaServer, which puts the
// previous folders back if the server does not start).

import (
	"context"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"time"

	"strataos/internal/backup"
	"strataos/internal/jobs"
	"strataos/internal/mediasrv"
	"strataos/internal/store"
)

// mediaBackup is a backup of a media server.
type mediaBackup struct {
	Task     string    `json:"task"`
	TaskName string    `json:"taskName"`
	Kind     string    `json:"kind"` // folder | versioned
	Point    string    `json:"point,omitempty"`
	Date     time.Time `json:"date"`
	Path     string    `json:"path"`
}

var mediaSnapshots = backup.Snapshots

func (s *Server) mediaBackups(ctx context.Context, d *mediasrv.Def) []mediaBackup {
	var tasks []store.BackupTask
	s.store.Read(func(st *store.State) {
		for _, b := range st.Backups {
			if slices.Contains(b.MediaServers, d.ID) {
				tasks = append(tasks, resolveTask(st, b))
			}
		}
	})
	out := []mediaBackup{}
	for _, t := range tasks {
		switch {
		case t.Kind == "rsync" && t.DestType == "local":
			dir := backup.MediaServerBackupDir(t.DestPath, d.ID)
			if m, err := backup.ReadMediaServerBackup(dir, d); err == nil {
				out = append(out, mediaBackup{Task: t.ID, TaskName: t.Name, Kind: "folder", Date: m.Date, Path: dir})
			}
		case t.Kind == "restic":
			snaps, err := mediaSnapshots(ctx, t)
			if err != nil {
				continue
			}
			for _, sn := range snaps { // newest first
				if staged := backup.MediaServerStaged(sn.Paths, t.ID); staged != "" {
					out = append(out, mediaBackup{Task: t.ID, TaskName: t.Name, Kind: "versioned", Point: sn.ID, Date: sn.Time, Path: path.Join(staged, d.ID)})
					break
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b mediaBackup) int { return b.Date.Compare(a.Date) })
	return out
}

func (s *Server) mediaRestoreRoutes() {
	find := func(r *http.Request) (*mediasrv.Def, error) {
		d := mediasrv.Find(r.PathValue("id"))
		if d == nil {
			return nil, notFound("unknown media server")
		}
		return d, nil
	}
	s.admin("GET /api/mediaservers/{id}/backups", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		return s.mediaBackups(ctx, d), nil
	})
	s.admin("POST /api/mediaservers/{id}/restore", func(r *http.Request) (any, error) {
		d, err := find(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Task  string `json:"task"`
			Point string `json:"point"` // a version of a versioned backup; empty: Path is a folder of the NAS
			Path  string `json:"path"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if s.mediaPlaceOf(d).Mode != mediasrv.ModeNative {
			return nil, badRequest("install " + d.Name + " from the App Center first; a media server in a container is restored with its Docker stack")
		}
		var t store.BackupTask
		if req.Point != "" {
			found := false
			s.store.Read(func(st *store.State) {
				if b := st.Backup(req.Task); b != nil && b.Kind == "restic" {
					t, found = resolveTask(st, b), true
				}
			})
			if !found {
				return nil, notFound("backup not found")
			}
			p := path.Clean(req.Path)
			if p != req.Path || path.Base(p) != d.ID || path.Base(path.Dir(p)) != "mediaservers" || path.Base(path.Dir(path.Dir(p))) != t.ID {
				return nil, badRequest("this folder is not a media server backup")
			}
		} else {
			dir, err := nasFolder(req.Path)
			if err != nil {
				return nil, err
			}
			if _, err := backup.ReadMediaServerBackup(dir, d); err != nil {
				return nil, badErr(err)
			}
			req.Path = dir
		}
		key := "media-restore-" + d.ID
		if _, busy := running.LoadOrStore(key, true); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "a restore of this media server is already running"}
		}
		user := userOf(r)
		j := trackJob(key, s.jobs.Start("app", "Restore "+d.Name, user, func(ctx context.Context, j *jobs.Job) error {
			defer running.Delete(key)
			dir := req.Path
			if req.Point != "" {
				vol := backup.StackStaging()
				if vol == "" {
					return badRequest("create a volume first: the backup is extracted there before it is restored")
				}
				scratch := filepath.Join(vol, ".strata-restore-media-"+time.Now().Format("20060102-150405"))
				defer os.RemoveAll(scratch)
				j.Logf("Extracting the backup of %s from %s", d.Name, t.Name)
				if err := backup.ResticExtract(ctx, t, req.Point, []string{req.Path}, scratch, true, backup.Progress{Set: func(v float64) { j.SetProgress(v / 2) }, Log: j.Logf}); err != nil {
					return err
				}
				dir = filepath.Join(scratch, req.Path)
			}
			if err := backup.RestoreMediaServer(ctx, d, dir, j.Logf); err != nil {
				s.store.Log("error", "apps", user, "Restore of "+d.Name+" failed: "+err.Error())
				return err
			}
			s.store.Log("info", "apps", user, d.Name+" restored from a backup")
			return nil
		}))
		s.audit(r, "apps", "Media server restored from a backup: "+d.Name)
		return j, nil
	})
}
