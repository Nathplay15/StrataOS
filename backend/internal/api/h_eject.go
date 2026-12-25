package api

// Eject of an external disk (0.24): Storage › External storage, the
// external drives menu of the top bar and the phone. GET tells what uses
// the disk and what the eject will stop (shares, apps) or why it cannot be
// ejected now (a backup running on it, a RAID or ZFS member…); POST, once
// the administrator agreed, stops them, unmounts every file system of the
// disk, flushes it and turns its USB port off: then it can be unplugged.
// The shares and the fstab entries stay: the disk comes back as it was
// when it is plugged in again (recovery.go mounts it, its shares return).

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/docker"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// ejectUse is something that uses the disk and that the eject stops.
type ejectUse struct {
	Kind string `json:"kind"` // share | app
	Name string `json:"name"`
}

// ejectPlan is what ejecting a disk involves.
type ejectPlan struct {
	Device  string   `json:"device"`
	Name    string   `json:"name"`
	Mounts  []string `json:"mounts"`
	Volumes []string `json:"volumes"`
	// Uses: what the eject stops (asked first).
	Uses []ejectUse `json:"uses"`
	// Waiting: scheduled backups to this disk, which wait until it is back.
	Waiting []string `json:"waiting"`
	// Blocked: why the disk cannot be ejected now ("" when it can).
	Blocked string `json:"blocked,omitempty"`
	// Files: the folder to open in Files (the first volume on it).
	Files string `json:"files,omitempty"`

	volumeIDs []string
	uuids     []string
	shares    []string
	apps      []docker.MountUser
}

// ejecting: mount points of disks being ejected (their shares are not
// published) and UUIDs of file systems ejected (not mounted again by the
// recovery pass while the disk is still plugged in).
var ejecting = struct {
	sync.Mutex
	mounts map[string]bool
	uuids  map[string]time.Time
}{mounts: map[string]bool{}, uuids: map[string]time.Time{}}

func ejectingMount(mp string) bool {
	ejecting.Lock()
	defer ejecting.Unlock()
	return ejecting.mounts[mp]
}

// ejectedRecently: a file system ejected less than 10 minutes ago whose
// disk is still there (its light on, not unplugged yet) stays unmounted.
// present false (the disk is gone) forgets it: plugged back, it is mounted.
func ejectedRecently(uuid string, present bool) bool {
	ejecting.Lock()
	defer ejecting.Unlock()
	t, ok := ejecting.uuids[uuid]
	if !ok {
		return false
	}
	if !present || time.Since(t) > 10*time.Minute {
		delete(ejecting.uuids, uuid)
		return false
	}
	return true
}

// mountsOf: every mount point of a disk and of its partitions.
func mountsOf(d storage.BlockDevice) []string {
	var out []string
	var walk func(b storage.BlockDevice)
	walk = func(b storage.BlockDevice) {
		for _, m := range b.Mountpoints {
			if m != "" && !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(d)
	return out
}

func uuidsOf(d storage.BlockDevice) []string {
	var out []string
	var walk func(b storage.BlockDevice)
	walk = func(b storage.BlockDevice) {
		if b.UUID != "" {
			out = append(out, b.UUID)
		}
		for _, c := range b.Children {
			walk(c)
		}
	}
	walk(d)
	return out
}

func pathUnder(p string, roots []string) bool {
	for _, r := range roots {
		r = strings.TrimSuffix(r, "/")
		if r != "" && (p == r || strings.HasPrefix(p, r+"/")) {
			return true
		}
	}
	return false
}

// ejectDisk finds the disk of a device path (the disk or one of its
// partitions), of a volume of the NAS (its id) or of a mount point.
func (s *Server) ejectDisk(device, volume, mount string) (storage.BlockDevice, error) {
	disks, err := storage.ListDisks()
	if err != nil {
		return storage.BlockDevice{}, err
	}
	if device == "" && volume == "" && mount == "" {
		return storage.BlockDevice{}, badRequest("no disk given")
	}
	var paths, uuids []string
	if device != "" {
		paths = append(paths, device)
	}
	if volume != "" {
		v, err := s.volume(volume)
		if err != nil {
			return storage.BlockDevice{}, err
		}
		paths = append(paths, v.Devices...)
		paths = append(paths, storage.DevicesByUUID(v.UUID)...)
		uuids = append(uuids, v.UUID)
	}
	var has func(b storage.BlockDevice) bool
	has = func(b storage.BlockDevice) bool {
		if slices.Contains(paths, b.Path) || (b.UUID != "" && slices.Contains(uuids, b.UUID)) || (mount != "" && slices.Contains(b.Mountpoints, mount)) {
			return true
		}
		return slices.ContainsFunc(b.Children, has)
	}
	for _, d := range disks {
		if has(d) {
			if !isExternalDisk(d) {
				return d, badRequest("Only USB disks and memory cards can be ejected")
			}
			return d, nil
		}
	}
	return storage.BlockDevice{}, notFound("This disk is no longer connected")
}

// ejectBlocked: why a disk in use by the storage itself cannot be ejected.
func ejectBlocked(d storage.BlockDevice) string {
	switch d.ActiveUse {
	case "raid":
		return fmt.Sprintf("It is part of the RAID array %s: it cannot be ejected while the array runs", d.ActiveBy)
	case "lvm":
		return fmt.Sprintf("It is part of the LVM volume group %s: it cannot be ejected", d.ActiveBy)
	case "zfs":
		return fmt.Sprintf("It is part of the ZFS pool %s: export the pool first", d.ActiveBy)
	case "swap":
		return "It is used as swap: it cannot be ejected"
	case "holder":
		return fmt.Sprintf("It is used by %s: it cannot be ejected", d.ActiveBy)
	}
	return ""
}

// planEject works out what ejecting d involves.
func (s *Server) planEject(ctx context.Context, d storage.BlockDevice) ejectPlan {
	p := ejectPlan{Device: d.Path, Name: firstNonEmpty(strings.TrimSpace(d.Vendor+" "+d.Model), d.Name), Mounts: mountsOf(d), Volumes: []string{}, Uses: []ejectUse{}, Waiting: []string{}}
	p.uuids = uuidsOf(d)
	p.Blocked = ejectBlocked(d)
	var runningBackup, runningTask string
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if (v.UUID != "" && slices.Contains(p.uuids, v.UUID)) || (v.MountPoint != "" && slices.Contains(p.Mounts, v.MountPoint)) {
				p.Volumes = append(p.Volumes, v.Name)
				p.volumeIDs = append(p.volumeIDs, v.ID)
				if p.Files == "" && slices.Contains(p.Mounts, v.MountPoint) {
					p.Files = v.MountPoint
				}
				for _, sc := range st.Schedules {
					if sc.Target == v.ID {
						if _, run := running.Load(sc.ID); run && runningTask == "" {
							runningTask = sc.Name
						}
					}
				}
			}
		}
		if p.Files == "" && len(p.Mounts) > 0 && strings.HasPrefix(p.Mounts[0], storage.MountRoot+"/") {
			p.Files = p.Mounts[0]
		}
		for _, sh := range st.Shares {
			if pathUnder(sh.Path, p.Mounts) {
				p.Uses = append(p.Uses, ejectUse{Kind: "share", Name: sh.Name})
				p.shares = append(p.shares, sh.Name)
			}
		}
		for _, b := range st.Backups {
			on := b.DestType == "local" && pathUnder(b.DestPath, p.Mounts)
			for _, src := range b.Sources {
				on = on || pathUnder(src, p.Mounts)
			}
			if !on {
				continue
			}
			if _, run := running.Load("backup-" + b.ID); run && runningBackup == "" {
				runningBackup = b.Name
			} else if b.Enabled && b.Cron != "" {
				p.Waiting = append(p.Waiting, b.Name)
			}
		}
	})
	switch {
	case p.Blocked != "":
	case runningBackup != "":
		p.Blocked = fmt.Sprintf("The backup “%s” is running on this disk: wait for it to finish or stop it in Backup, then eject the disk", runningBackup)
	case runningTask != "":
		p.Blocked = fmt.Sprintf("The task “%s” is running on this disk: wait for it to finish, then eject the disk", runningTask)
	}
	if len(p.Mounts) > 0 && s.docker != nil && dockerAnswers() {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		apps, err := s.docker.RunningUsing(c, p.Mounts)
		cancel()
		if err == nil {
			p.apps = apps
			seen := []string{}
			for _, a := range apps {
				n := firstNonEmpty(a.Stack, a.Name)
				if !slices.Contains(seen, n) {
					seen = append(seen, n)
					p.Uses = append(p.Uses, ejectUse{Kind: "app", Name: n})
				}
			}
		}
	}
	return p
}

// sharesOffline: shares not to publish now, on a USB volume that is not
// mounted (unplugged or ejected) or being ejected. Publishing them would
// serve the empty folder under the mount point, on the system disk.
func sharesOffline(st *store.State) map[string]bool {
	off := map[string]bool{}
	for _, v := range st.Volumes {
		if !v.USB || v.MountPoint == "" {
			continue
		}
		if !ejectingMount(v.MountPoint) && storage.IsMountpoint(v.MountPoint) {
			continue
		}
		for _, sh := range st.Shares {
			if pathUnder(sh.Path, []string{v.MountPoint}) {
				off[sh.Name] = true
			}
		}
	}
	return off
}

// doEject stops what uses the disk, unmounts it and turns it off.
func (s *Server) doEject(ctx context.Context, d storage.BlockDevice, p ejectPlan, logf func(string, ...any)) error {
	recoverMu.Lock() // no remount by the recovery pass meanwhile
	defer recoverMu.Unlock()
	ejecting.Lock()
	for _, m := range p.Mounts {
		ejecting.mounts[m] = true
	}
	ejecting.Unlock()
	defer func() {
		ejecting.Lock()
		for _, m := range p.Mounts {
			delete(ejecting.mounts, m)
		}
		ejecting.Unlock()
	}()
	var stopped []docker.MountUser
	undo := func() {
		for _, a := range stopped {
			_ = s.docker.Start(context.Background(), a.ID)
		}
		ejecting.Lock()
		for _, m := range p.Mounts {
			delete(ejecting.mounts, m)
		}
		ejecting.Unlock()
		_ = s.applyShares()
	}
	if len(p.shares) > 0 {
		logf("Shared folders closed: %s", strings.Join(p.shares, ", "))
		_ = s.applyShares()
		if sys.Has("smbcontrol") {
			for _, sh := range p.shares {
				_, _ = sys.Run("smbcontrol", "smbd", "close-share", sh)
			}
		}
	}
	for _, a := range p.apps {
		logf("Stopping the app %s", firstNonEmpty(a.Stack, a.Name))
		if err := s.docker.Stop(ctx, a.ID); err != nil {
			undo()
			return fmt.Errorf("The app %s could not be stopped: %v", firstNonEmpty(a.Stack, a.Name), err)
		}
		stopped = append(stopped, a)
	}
	_, _ = sys.Run("sync")
	// Deepest mount points first (a mount inside another).
	mounts := slices.Clone(p.Mounts)
	slices.SortFunc(mounts, func(a, b string) int { return len(b) - len(a) })
	for _, m := range mounts {
		if err := storage.UnmountForEject(m); err != nil {
			holders := storage.HolderNames(storage.Holders([]string{m}))
			undo()
			if len(holders) > 0 {
				return fmt.Errorf("The disk is still in use by %s: close it and try again", strings.Join(holders, ", "))
			}
			return fmt.Errorf("The disk could not be unmounted: %v", err)
		}
		logf("Unmounted %s", m)
	}
	ejecting.Lock()
	for _, u := range p.uuids {
		ejecting.uuids[u] = time.Now()
	}
	ejecting.Unlock()
	if err := storage.PowerOff(d.Path); err != nil {
		// Unmounted and flushed: unplugging it is safe all the same.
		logf("The disk could not be turned off (%v): it can be unplugged all the same", err)
	}
	usbCache.Lock()
	usbCache.at = time.Time{}
	usbCache.Unlock()
	s.rememberUSB(p.volumeIDs)
	return nil
}

func (s *Server) ejectRoutes() {
	type req struct {
		Device string `json:"device"`
		Volume string `json:"volume"`
		Mount  string `json:"mount"`
		// Confirm: the administrator saw what the eject stops and agreed.
		Confirm bool `json:"confirm"`
	}
	s.admin("GET /api/storage/eject", func(r *http.Request) (any, error) {
		qv := r.URL.Query()
		d, err := s.ejectDisk(qv.Get("device"), qv.Get("volume"), qv.Get("mount"))
		if err != nil {
			return nil, err
		}
		return s.planEject(r.Context(), d), nil
	})
	s.admin("POST /api/storage/eject", func(r *http.Request) (any, error) {
		var q req
		if err := decode(r, &q); err != nil {
			return nil, err
		}
		d, err := s.ejectDisk(q.Device, q.Volume, q.Mount)
		if err != nil {
			return nil, err
		}
		p := s.planEject(r.Context(), d)
		if p.Blocked != "" {
			return nil, &Error{Status: http.StatusConflict, Msg: p.Blocked}
		}
		if len(p.Uses) > 0 && !q.Confirm {
			names := make([]string, len(p.Uses))
			for i, u := range p.Uses {
				names[i] = u.Name
			}
			return nil, &Error{Status: http.StatusConflict, Msg: "Ejecting this disk stops: " + strings.Join(names, ", ") + ". Confirm to go on"}
		}
		var lines []string
		logf := func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }
		if err := s.doEject(r.Context(), d, p, logf); err != nil {
			return nil, &Error{Status: http.StatusConflict, Msg: err.Error(), Err: err}
		}
		s.audit(r, "storage", fmt.Sprintf("External disk %s ejected", p.Name))
		return map[string]any{"message": "You can unplug it", "name": p.Name, "log": lines, "stopped": p.Uses}, nil
	})
}
