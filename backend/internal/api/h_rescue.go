package api

// Rescue of the NAS itself (Backup → Rescue of the NAS): a system backup
// made on a schedule to a data volume (and copied off-site with a backup
// task), and the rescue USB stick — the StrataOS installer, whose "Restore
// a StrataOS system backup" entry rebuilds the system disk offline from
// that backup. The stick is written from here to a plugged USB disk, or
// the image is downloaded to write it with balenaEtcher.

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/rescue"
	"strataos/internal/scheduler"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sysdisk"
)

// rescueDisk is a USB disk offered for the stick.
type rescueDisk struct {
	Device string `json:"device"`
	Model  string `json:"model"`
	Size   int64  `json:"size"`
	Serial string `json:"serial,omitempty"`
	// Why it cannot be used ("" when it can): in use by the NAS, too small.
	Why string `json:"why,omitempty"`
}

// minStick: the installer image is about 1 GB (more with the system
// backup on it: checked against its size).
const minStick = 2 << 30

// blockInUse tells whether a disk or one of its partitions is mounted or
// part of the storage of the NAS.
func blockInUse(b storage.BlockDevice) bool {
	if len(b.Mountpoints) > 0 && slices.ContainsFunc(b.Mountpoints, func(m string) bool { return m != "" }) {
		return true
	}
	switch b.FSType {
	case "linux_raid_member", "LVM2_member", "zfs_member", "crypto_LUKS", "swap":
		return true
	}
	for _, c := range b.Children {
		if blockInUse(c) {
			return true
		}
	}
	return false
}

// rescueDisks lists the whole USB disks, with why each cannot be used.
func (s *Server) rescueDisks() []rescueDisk {
	out := []rescueDisk{}
	block, err := storage.ListBlock()
	if err != nil {
		return out
	}
	var vols []*store.Volume
	s.store.Read(func(st *store.State) { vols = append(vols, st.Volumes...) })
	for _, d := range block {
		if d.Transport != "usb" || d.Type != "disk" {
			continue
		}
		model := strings.TrimSpace(strings.TrimSpace(d.Vendor) + " " + strings.TrimSpace(d.Model))
		r := rescueDisk{Device: d.Path, Model: model, Size: d.Size, Serial: d.Serial}
		inVolume := false
		var visit func(b storage.BlockDevice)
		visit = func(b storage.BlockDevice) {
			for _, v := range vols {
				if b.UUID != "" && v.UUID == b.UUID || slices.Contains(v.Devices, b.Path) {
					inVolume = true
				}
			}
			for _, c := range b.Children {
				visit(c)
			}
		}
		visit(d)
		switch {
		case d.System || d.Usage == "system":
			r.Why = "it holds the system"
		case inVolume:
			r.Why = "it holds a volume of the NAS: remove the volume first (Storage → Volumes)"
		case blockInUse(d):
			r.Why = "it is in use"
		case d.Size < minStick:
			r.Why = "too small: 2 GB at least"
		}
		out = append(out, r)
	}
	return out
}

func rescueArch() (string, bool) {
	_, f, err := sysdisk.Detect()
	arch := runtime.GOARCH
	if err == nil && f.Arch != "" {
		arch = f.Arch
	}
	return arch, err == nil && f.RPi
}

// sysBackupDir is where the system backups of a folder are.
func sysBackupDir(folder string) string { return filepath.Join(folder, sysdisk.BackupDir) }

// setOffsiteSource adds the system backups to the sources of a backup task
// (add) or takes them out of it.
func setOffsiteSource(st *store.State, taskID, dir string, add bool) {
	b := st.Backup(taskID)
	if b == nil {
		return
	}
	b.Sources = slices.DeleteFunc(b.Sources, func(p string) bool { return p == dir })
	if add {
		b.Sources = append(b.Sources, dir)
	}
}

// offsiteTasks are the backup tasks that can carry the system backups
// away: versioned (restic) backups to another NAS, a server or the cloud.
func offsiteTasks(st *store.State) []map[string]string {
	out := []map[string]string{}
	for _, b := range st.Backups {
		if b.Kind == "restic" && b.SourceType == "" && (b.DestType != "local" || b.Offsite) && b.DestType != "datastore" {
			out = append(out, map[string]string{"id": b.ID, "name": b.Name})
		}
	}
	return out
}

// runSystemBackup makes a system backup into folder, then keeps only the
// keep newest of that folder (keep 0: all).
func (s *Server) runSystemBackup(user, folder string, keep int) (jobs.Snapshot, error) {
	l, _, err := sysdisk.Detect()
	if err != nil {
		return jobs.Snapshot{}, err
	}
	folder, err = sysdisk.CheckBackupFolder(l, folder)
	if err != nil {
		return jobs.Snapshot{}, badErr(err)
	}
	key := "sysbackup"
	if _, busy := running.LoadOrStore(key, true); busy {
		return jobs.Snapshot{}, &Error{Status: http.StatusConflict, Msg: "a system backup is already running"}
	}
	return trackJob(key, s.jobs.Start("sysbackup", "System backup", user, func(ctx context.Context, j *jobs.Job) error {
		defer running.Delete(key)
		m, dir, err := sysdisk.Backup(ctx, j.Logf, l, folder, s.version)
		if err != nil {
			s.store.Log("error", "system", user, "System backup failed: "+err.Error())
			return err
		}
		var drop []string
		_ = s.store.Update(func(st *store.State) error {
			st.SysBackups = append(st.SysBackups, &store.SysBackup{ID: shortID(), Path: dir, Size: m.Size, Created: m.Created, Hostname: m.Hostname, Version: m.Version, SHA256: m.SHA256, KeyFingerprint: m.KeyFingerprint})
			if keep > 0 {
				prefix := sysBackupDir(folder) + "/"
				var mine []int
				for i, b := range st.SysBackups {
					if strings.HasPrefix(b.Path, prefix) {
						mine = append(mine, i)
					}
				}
				for len(mine) > keep {
					drop = append(drop, st.SysBackups[mine[0]].Path)
					mine = mine[1:]
				}
				st.SysBackups = slices.DeleteFunc(st.SysBackups, func(b *store.SysBackup) bool { return slices.Contains(drop, b.Path) })
			}
			if n := len(st.SysBackups); n > 20 {
				st.SysBackups = st.SysBackups[n-20:]
			}
			return nil
		})
		for _, d := range drop {
			// Only the folders these backups wrote (strataos-system-backup/<host>-<date>).
			if filepath.Dir(d) == sysBackupDir(folder) {
				j.Logf("Older system backup removed: %s", d)
				_ = os.RemoveAll(d)
			}
		}
		s.store.Log("info", "system", user, "System backup written to "+dir)
		return nil
	})), nil
}

// systemBackupTick starts the scheduled system backup when due.
func (s *Server) systemBackupTick(tick time.Time) {
	var p store.SystemBackupPlan
	s.store.Read(func(st *store.State) { p = st.Protection.SystemBackup })
	if !p.Enabled || p.Folder == "" || p.Cron == "" {
		return
	}
	if c, err := scheduler.ParseCron(p.Cron); err != nil || !c.Match(tick) {
		return
	}
	if _, err := s.runSystemBackup("scheduler", p.Folder, keepOf(p)); err != nil {
		s.store.Log("error", "system", "scheduler", "System backup failed: "+err.Error())
	}
}

// isoEstimate: the size of the installer image before it is downloaded.
const isoEstimate = 1200 << 20

// stickBackup is the newest system backup that can go on the rescue stick:
// still in its folder, with its signed manifest.
func (s *Server) stickBackup() (store.SysBackup, bool) {
	var list []store.SysBackup
	s.store.Read(func(st *store.State) {
		for _, b := range st.SysBackups {
			list = append(list, *b)
		}
	})
	slices.SortStableFunc(list, func(a, b store.SysBackup) int { return b.Created.Compare(a.Created) })
	for _, b := range list {
		if _, _, err := rescue.BackupFiles(b.Path); err == nil {
			return b, true
		}
	}
	return store.SysBackup{}, false
}

func keepOf(p store.SystemBackupPlan) int {
	if p.Keep <= 0 {
		return 2
	}
	return p.Keep
}

func (s *Server) rescueRoutes() {
	s.admin("GET /api/system/rescue", func(r *http.Request) (any, error) {
		arch, pi := rescueArch()
		var plan store.SystemBackupPlan
		var backups []store.SysBackup
		var tasks []map[string]string
		s.store.Read(func(st *store.State) {
			plan = st.Protection.SystemBackup
			for i := len(st.SysBackups) - 1; i >= 0 && len(backups) < 5; i-- {
				backups = append(backups, *st.SysBackups[i])
			}
			tasks = offsiteTasks(st)
		})
		if backups == nil {
			backups = []store.SysBackup{}
		}
		out := map[string]any{
			"supported": rescue.Supported(arch, pi), "raspberryPi": pi, "arch": arch, "version": s.version,
			"isoName": rescue.ISOName(s.version, arch), "isoUrl": rescue.ISOURL(s.version, arch),
			"disks": s.rescueDisks(), "plan": plan, "keep": keepOf(plan), "backups": backups, "offsiteTasks": tasks,
		}
		isoSize := int64(isoEstimate)
		if _, size, ok := rescue.Cached(s.version, arch); ok {
			out["cached"] = size
			isoSize = size
		}
		out["minPassphrase"] = rescue.MinPassphrase
		if b, ok := s.stickBackup(); ok {
			out["stickBackup"] = b
			out["stickNeed"] = rescue.PayloadOffset(isoSize) + rescue.PayloadSize(b.Size+64<<10)
		}
		return out, nil
	})

	s.admin("PUT /api/system/rescue/plan", func(r *http.Request) (any, error) {
		var req store.SystemBackupPlan
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Cron == "" {
			req.Cron = "30 4 * * 0" // Sundays, after the night's backups
		}
		if _, err := scheduler.ParseCron(req.Cron); err != nil {
			return nil, badErr(err)
		}
		if req.Keep < 0 || req.Keep > 30 {
			return nil, badRequest("keep between 1 and 30 system backups")
		}
		if req.Enabled || req.Folder != "" {
			l, _, err := sysdisk.Detect()
			if err != nil {
				return nil, err
			}
			folder, err := sysdisk.CheckBackupFolder(l, req.Folder)
			if err != nil {
				return nil, badErr(err)
			}
			req.Folder = folder
		}
		if req.Offsite != "" {
			if req.Folder == "" {
				return nil, badRequest("choose the folder of the system backups first")
			}
			ok := false
			s.store.Read(func(st *store.State) {
				ok = slices.ContainsFunc(offsiteTasks(st), func(m map[string]string) bool { return m["id"] == req.Offsite })
			})
			if !ok {
				return nil, badRequest("choose a versioned backup that goes off-site")
			}
			// The folder exists before the first system backup: the
			// off-site task would fail on a missing source otherwise.
			if err := os.MkdirAll(sysBackupDir(req.Folder), 0o700); err != nil {
				return nil, err
			}
		}
		err := s.store.Update(func(st *store.State) error {
			old := st.Protection.SystemBackup
			if old.Offsite != "" {
				setOffsiteSource(st, old.Offsite, sysBackupDir(old.Folder), false)
			}
			if req.Offsite != "" {
				setOffsiteSource(st, req.Offsite, sysBackupDir(req.Folder), true)
			}
			st.Protection.SystemBackup = req
			return nil
		})
		if err == nil {
			s.audit(r, "system", fmt.Sprintf("Scheduled system backup: on=%v, folder %s, off-site task %q", req.Enabled, req.Folder, req.Offsite))
		}
		return nil, err
	})

	s.admin("POST /api/system/rescue/backup", func(r *http.Request) (any, error) {
		var p store.SystemBackupPlan
		s.store.Read(func(st *store.State) { p = st.Protection.SystemBackup })
		if p.Folder == "" {
			return nil, badRequest("choose the folder of the system backups first")
		}
		j, err := s.runSystemBackup(userOf(r), p.Folder, keepOf(p))
		if err == nil {
			s.audit(r, "system", "System backup to "+p.Folder)
		}
		return j, err
	})

	// Write the rescue stick to a USB disk (erases it).
	s.admin("POST /api/system/rescue/usb", func(r *http.Request) (any, error) {
		var req struct {
			Device string `json:"device"`
			// WithBackup: the newest system backup goes on the stick too,
			// encrypted with Passphrase (0.21).
			WithBackup bool   `json:"withBackup"`
			Passphrase string `json:"passphrase"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var withBackup *store.SysBackup
		if req.WithBackup {
			if len(req.Passphrase) < rescue.MinPassphrase {
				return nil, badRequest(fmt.Sprintf("the passphrase must be at least %d characters", rescue.MinPassphrase))
			}
			b, ok := s.stickBackup()
			if !ok {
				return nil, badRequest("there is no system backup to put on the stick: back up the system first")
			}
			withBackup = &b
		}
		arch, pi := rescueArch()
		if !rescue.Supported(arch, pi) {
			return nil, badRequest("there is no rescue stick for this machine")
		}
		var disk *rescueDisk
		for _, d := range s.rescueDisks() {
			if d.Device == req.Device {
				dd := d
				disk = &dd
			}
		}
		if disk == nil {
			return nil, notFound("USB disk not found: plug it in and search again")
		}
		if disk.Why != "" {
			return nil, badRequest("this USB disk cannot be used: " + disk.Why)
		}
		key := "rescue-usb"
		if _, busy := running.LoadOrStore(key, true); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "a rescue stick is already being written"}
		}
		user, version := userOf(r), s.version
		j := trackJob(key, s.jobs.Start("rescue", "Rescue USB stick", user, func(ctx context.Context, j *jobs.Job) error {
			defer running.Delete(key)
			// Progress: download 0-40 (0-25 with a backup), image 40-100 (25-50).
			fetchEnd, writeEnd := 40.0, 100.0
			if withBackup != nil {
				fetchEnd, writeEnd = 25, 50
			}
			iso, err := rescue.Fetch(ctx, version, arch, j.Logf, func(d, total int64) {
				if total > 0 {
					j.SetProgress(float64(d) / float64(total) * fetchEnd)
				}
			})
			if err != nil {
				return err
			}
			fi, err := os.Stat(iso)
			if err != nil {
				return err
			}
			if fi.Size() > disk.Size {
				return fmt.Errorf("the image (%d MB) does not fit on this USB disk", fi.Size()>>20)
			}
			if withBackup != nil {
				if need := rescue.PayloadOffset(fi.Size()) + rescue.PayloadSize(withBackup.Size+64<<10); need > disk.Size {
					return fmt.Errorf("the image and the system backup (%s) do not fit on this USB disk: use a stick of %d GB or more", rescue.HumanSize(need), (need+(1<<30)-1)>>30)
				}
			}
			err = rescue.Write(ctx, iso, disk.Device, j.Logf, func(d, total int64) {
				if total > 0 {
					j.SetProgress(fetchEnd + float64(d)/float64(total)*(writeEnd-fetchEnd))
				}
			})
			if err == nil && withBackup != nil {
				err = rescue.WriteBackup(ctx, disk.Device, fi.Size(), withBackup.Path, req.Passphrase, j.Logf, func(d, total int64) {
					if total > 0 {
						j.SetProgress(writeEnd + float64(d)/float64(total)*(100-writeEnd))
					}
				})
			}
			if err != nil {
				s.store.Log("error", "system", user, "Rescue USB stick failed: "+err.Error())
				return err
			}
			if withBackup != nil {
				s.store.Log("info", "system", user, fmt.Sprintf("Rescue USB stick written to %s, with the system backup of %s", disk.Model, withBackup.Created.Local().Format("2006-01-02 15:04")))
				return nil
			}
			s.store.Log("info", "system", user, "Rescue USB stick written to "+disk.Model)
			return nil
		}))
		what := "Rescue USB stick written to " + disk.Device + " (" + disk.Model + ")"
		if withBackup != nil {
			what += ", with the encrypted system backup " + withBackup.Path
		}
		s.audit(r, "system", what)
		return j, nil
	})

	s.rescueOffsiteRoutes()

	// The checked installer image, once the NAS has it (offline download).
	s.adminRaw("GET /api/system/rescue/iso", func(w http.ResponseWriter, r *http.Request) {
		arch, _ := rescueArch()
		p, _, ok := rescue.Cached(s.version, arch)
		if !ok {
			writeErr(w, notFound("the image is not on the NAS yet: download it from the release"))
			return
		}
		f, err := os.Open(p)
		if err != nil {
			writeErr(w, err)
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			writeErr(w, err)
			return
		}
		name := filepath.Base(p)
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeContent(w, r, name, fi.ModTime(), f)
	})
}
