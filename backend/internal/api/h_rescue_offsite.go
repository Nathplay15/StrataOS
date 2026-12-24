package api

// Bare-metal restore when the data disks are gone too (0.21): the system
// backups copied off-site by a versioned backup (Rescue of the NAS → "Also
// keep it away from home") are found in its newest version and one is
// brought back into a folder of a data volume, checked (signed manifest,
// archive checksum). From there the rescue stick's restore entry finds it,
// or it goes on the stick itself (Make the stick → with the system backup).
// On a NAS installed again, the backup task comes back with the
// configuration backup (with its secrets), or is created again with the
// same repository and password.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"strataos/internal/backup"
	"strataos/internal/jobs"
	"strataos/internal/protect"
	"strataos/internal/rescue"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/sysdisk"
)

// offsiteSysBackup is a system backup found in a versioned backup.
type offsiteSysBackup struct {
	Task     string    `json:"task"`
	TaskName string    `json:"taskName"`
	Point    string    `json:"point"`
	PointAt  time.Time `json:"pointAt"`
	Path     string    `json:"path"` // original path of its folder
	Name     string    `json:"name"`
	Hostname string    `json:"hostname"`
	Created  time.Time `json:"created"`
	Version  string    `json:"version"`
	Size     int64     `json:"size"`
	// KeyFingerprint: the key that signed it (the manifest is verified).
	KeyFingerprint string `json:"keyFingerprint"`
	SHA256         string `json:"sha256"`
	// Here: the same backup is already in a folder of this NAS.
	Here bool `json:"here,omitempty"`
}

// The folder of a system backup: <host>-<date> (sysdisk.Backup), or the
// name a fetched one keeps.
var (
	sysBackupName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	sysArchiveName = regexp.MustCompile(`^system\.tar\.(zst|gz)$`)
)

// Variables for tests.
var (
	offsiteSnapshots = backup.Snapshots
	offsiteList      = backup.ResticList
	offsiteDump      = backup.ResticDump
)

// resticTasks are the versioned backups a system backup may be found in.
func resticTasks(st *store.State) []store.BackupTask {
	var out []store.BackupTask
	for _, b := range st.Backups {
		if b.Kind == "restic" && b.SourceType == "" {
			out = append(out, resolveTask(st, b))
		}
	}
	return out
}

func dumpSmall(ctx context.Context, t store.BackupTask, point, p string) ([]byte, error) {
	var buf bytes.Buffer
	lw := &limitWriter{w: &buf, n: 1 << 20}
	if err := offsiteDump(ctx, t, point, p, false, lw); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type limitWriter struct {
	w io.Writer
	n int64
}

func (l *limitWriter) Write(p []byte) (int, error) {
	if int64(len(p)) > l.n {
		return 0, errors.New("file too large")
	}
	l.n -= int64(len(p))
	return l.w.Write(p)
}

// findOffsiteSysBackups looks in the newest version of a task for the
// system backup folders, newest first (3 at most).
func findOffsiteSysBackups(ctx context.Context, t store.BackupTask) ([]offsiteSysBackup, error) {
	snaps, err := offsiteSnapshots(ctx, t)
	if err != nil {
		return nil, err
	}
	if len(snaps) == 0 {
		return nil, nil
	}
	newest := snaps[0]
	for _, sn := range snaps {
		if sn.Time.After(newest.Time) {
			newest = sn
		}
	}
	out := []offsiteSysBackup{}
	for _, root := range newest.Paths {
		if path.Base(root) != sysdisk.BackupDir {
			continue
		}
		entries, _, err := offsiteList(ctx, t, newest.ID, root, false)
		if err != nil {
			return nil, err
		}
		slices.SortFunc(entries, func(a, b protect.Entry) int { return strings.Compare(b.Name, a.Name) })
		for _, e := range entries {
			if !e.Dir || !sysBackupName.MatchString(e.Name) || len(out) >= 3 {
				continue
			}
			dir := path.Join(root, e.Name)
			mb, err := dumpSmall(ctx, t, newest.ID, dir+"/manifest.json")
			if err != nil {
				continue
			}
			sig, err := dumpSmall(ctx, t, newest.ID, dir+"/manifest.sig")
			if err != nil {
				continue
			}
			m, err := sysdisk.VerifyManifest(mb, sig)
			if err != nil {
				continue
			}
			out = append(out, offsiteSysBackup{Task: t.ID, TaskName: t.Name, Point: newest.ID, PointAt: newest.Time, Path: dir, Name: e.Name,
				Hostname: m.Hostname, Created: m.Created, Version: m.Version, Size: m.Size, KeyFingerprint: m.KeyFingerprint, SHA256: m.SHA256})
		}
	}
	return out, nil
}

// fetchSysBackup brings a system backup folder back from a versioned
// backup into dest (a new folder), checking it on the way.
func fetchSysBackup(ctx context.Context, t store.BackupTask, point, src, dest string, logf func(string, ...any), progress func(float64)) (sysdisk.Manifest, error) {
	var m sysdisk.Manifest
	part := filepath.Join(filepath.Dir(dest), "."+filepath.Base(dest)+".part")
	_ = os.RemoveAll(part)
	if err := os.Mkdir(part, 0o700); err != nil {
		return m, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(part)
		}
	}()
	mb, err := dumpSmall(ctx, t, point, src+"/manifest.json")
	if err != nil {
		return m, fmt.Errorf("manifest of the system backup: %v", err)
	}
	sig, err := dumpSmall(ctx, t, point, src+"/manifest.sig")
	if err != nil {
		return m, errors.New("the system backup is not signed")
	}
	if m, err = sysdisk.VerifyManifest(mb, sig); err != nil {
		return m, err
	}
	if !sysArchiveName.MatchString(m.Archive) {
		return m, errors.New("invalid archive name in the manifest")
	}
	if err := os.WriteFile(filepath.Join(part, "manifest.json"), mb, 0o600); err != nil {
		return m, err
	}
	if err := os.WriteFile(filepath.Join(part, "manifest.sig"), sig, 0o600); err != nil {
		return m, err
	}
	logf("Bringing back %s (%s, %s) from %s", m.Archive, m.Hostname, rescue.HumanSize(m.Size), t.Name)
	f, err := os.OpenFile(filepath.Join(part, m.Archive), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return m, err
	}
	h := sha256.New()
	cw := &countWriter{w: io.MultiWriter(f, h), total: m.Size, progress: progress}
	err = offsiteDump(ctx, t, point, src+"/"+m.Archive, false, cw)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return m, err
	}
	if hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return m, errors.New("the system backup brought back does not match its checksum")
	}
	if err := os.Rename(part, dest); err != nil {
		return m, err
	}
	ok = true
	logf("System backup checked (signature and checksum) and written to %s", dest)
	return m, nil
}

type countWriter struct {
	w        io.Writer
	n, total int64
	progress func(float64)
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	if c.progress != nil && c.total > 0 {
		c.progress(min(float64(c.n)/float64(c.total)*100, 99))
	}
	return n, err
}

func (s *Server) rescueOffsiteRoutes() {
	// The system backups found in the versioned backups (newest version).
	s.admin("GET /api/system/rescue/offsite", func(r *http.Request) (any, error) {
		var tasks []store.BackupTask
		here := map[string]bool{}
		s.store.Read(func(st *store.State) {
			tasks = resticTasks(st)
			for _, b := range st.SysBackups {
				here[b.SHA256] = true
			}
		})
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
		defer cancel()
		out := []offsiteSysBackup{}
		failed := []map[string]string{}
		for _, t := range tasks {
			found, err := findOffsiteSysBackups(ctx, t)
			if err != nil {
				failed = append(failed, map[string]string{"task": t.ID, "taskName": t.Name, "error": err.Error()})
				continue
			}
			for _, f := range found {
				f.Here = here[f.SHA256]
				out = append(out, f)
			}
		}
		slices.SortStableFunc(out, func(a, b offsiteSysBackup) int { return b.Created.Compare(a.Created) })
		return map[string]any{"backups": out, "failed": failed, "tasks": len(tasks)}, nil
	})

	// Bring one back into a folder of a data volume.
	s.admin("POST /api/system/rescue/offsite/fetch", func(r *http.Request) (any, error) {
		var req struct {
			Task   string `json:"task"`
			Point  string `json:"point"`
			Path   string `json:"path"`
			Folder string `json:"folder"` // default: the folder of the system backups
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		name := path.Base(req.Path)
		if !strings.HasPrefix(req.Path, "/") || path.Base(path.Dir(req.Path)) != sysdisk.BackupDir || !sysBackupName.MatchString(name) {
			return nil, badRequest("not a system backup")
		}
		var t store.BackupTask
		found := false
		s.store.Read(func(st *store.State) {
			if req.Folder == "" {
				req.Folder = st.Protection.SystemBackup.Folder
			}
			for _, b := range resticTasks(st) {
				if b.ID == req.Task {
					t, found = b, true
				}
			}
		})
		if !found {
			return nil, notFound("backup not found")
		}
		if req.Folder == "" {
			return nil, badRequest("choose a folder on a data volume")
		}
		l, _, err := sysdisk.Detect()
		if err != nil {
			return nil, err
		}
		folder, err := sysdisk.CheckBackupFolder(l, req.Folder)
		if err != nil {
			return nil, badErr(err)
		}
		root := sysBackupDir(folder)
		dest := filepath.Join(root, name)
		if _, err := os.Stat(dest); err == nil {
			return nil, badRequest("this system backup is already in that folder")
		}
		key := "sysbackup-fetch"
		if _, busy := running.LoadOrStore(key, true); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "a system backup is already being brought back"}
		}
		user := userOf(r)
		j := trackJob(key, s.jobs.Start("sysbackup-fetch", "Bring back the system backup", user, func(ctx context.Context, j *jobs.Job) error {
			defer running.Delete(key)
			if err := os.MkdirAll(root, 0o700); err != nil {
				return err
			}
			// Root only, like the system backups made here (every secret of the NAS).
			_ = os.Chmod(root, 0o700)
			if sys.Has("setfacl") {
				if _, err := sys.Run("setfacl", "-b", "--", root); err != nil {
					return fmt.Errorf("could not restrict the access to %s: %v", root, err)
				}
			}
			m, err := fetchSysBackup(ctx, t, req.Point, req.Path, dest, j.Logf, j.SetProgress)
			if err != nil {
				s.store.Log("error", "system", user, "Bringing back the system backup failed: "+err.Error())
				return err
			}
			_ = s.store.Update(func(st *store.State) error {
				st.SysBackups = slices.DeleteFunc(st.SysBackups, func(b *store.SysBackup) bool { return b.Path == dest })
				st.SysBackups = append(st.SysBackups, &store.SysBackup{ID: shortID(), Path: dest, Size: m.Size, Created: m.Created, Hostname: m.Hostname, Version: m.Version, SHA256: m.SHA256, KeyFingerprint: m.KeyFingerprint})
				slices.SortStableFunc(st.SysBackups, func(a, b *store.SysBackup) int { return a.Created.Compare(b.Created) })
				if n := len(st.SysBackups); n > 20 {
					st.SysBackups = st.SysBackups[n-20:]
				}
				return nil
			})
			s.store.Log("info", "system", user, "System backup brought back from "+t.Name+" to "+dest)
			return nil
		}))
		s.audit(r, "system", "System backup brought back from "+t.Name+" to "+dest)
		return j, nil
	})
}
