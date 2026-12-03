package api

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/plainerr"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// A Btrfs volume on several disks with one of them gone (F3 of the 0.15.6
// walkthrough): the volume says which disk is missing, can be mounted
// degraded and the disk replaced (h_replace.go, kind "btrfs"); an alert
// and a notification tell the administrator.

// volMissing describes the missing disks of a Btrfs volume.
type volMissing struct {
	Missing int `json:"missing"`
	Total   int `json:"total"`
	// Disks: what is known of the missing disks (recorded while present).
	Disks   []store.VolumeMember `json:"disks"`
	Profile string               `json:"profile,omitempty"`
	// Tolerates: devices the profile can lose (-1: unknown).
	Tolerates int `json:"tolerates"`
	// CanMount: a degraded mount can work (the profile keeps a copy).
	CanMount bool   `json:"canMount"`
	Mounted  bool   `json:"mounted"`
	Group    string `json:"group"` // replacement wizard group
}

var btrfsListCache struct {
	sync.Mutex
	at   time.Time
	list []storage.BtrfsFS
}

// btrfsList is storage.ListBtrfsFS, kept 10 seconds (the Overview asks
// often, and the command reads every disk's superblocks).
func btrfsList() []storage.BtrfsFS {
	c := &btrfsListCache
	c.Lock()
	defer c.Unlock()
	if c.list == nil || time.Since(c.at) > 10*time.Second {
		l, _ := storage.ListBtrfsFS()
		if l == nil {
			l = []storage.BtrfsFS{}
		}
		c.list, c.at = l, time.Now()
	}
	return c.list
}

func forgetBtrfsList() {
	btrfsListCache.Lock()
	btrfsListCache.list = nil
	btrfsListCache.Unlock()
}

// btrfsMissingOf returns the missing disks of a volume, nil when complete.
func btrfsMissingOf(v store.Volume, list []storage.BtrfsFS) *volMissing {
	if v.FSType != "btrfs" || v.UUID == "" {
		return nil
	}
	var fs *storage.BtrfsFS
	for i := range list {
		if strings.EqualFold(list[i].UUID, v.UUID) {
			fs = &list[i]
		}
	}
	if fs == nil || fs.Missing == 0 {
		return nil
	}
	m := &volMissing{Missing: fs.Missing, Total: fs.Total, Disks: []store.VolumeMember{}, Group: "btrfs:" + strings.ToLower(v.UUID), Tolerates: -1}
	m.Mounted = storage.IsMountpoint(v.MountPoint)
	if m.Mounted {
		data, meta := storage.BtrfsProfiles(v.MountPoint)
		m.Profile = data
		m.Tolerates = min(storage.BtrfsTolerates(data), storage.BtrfsTolerates(meta))
	} else if v.Profile != "" {
		m.Profile = v.Profile
		m.Tolerates = storage.BtrfsTolerates(v.Profile)
	}
	m.CanMount = !m.Mounted && (m.Tolerates < 0 || m.Missing <= m.Tolerates)
	present := map[int]bool{}
	for _, d := range fs.Devices {
		present[d.ID] = true
	}
	for _, x := range v.Members {
		if !present[x.Devid] {
			m.Disks = append(m.Disks, x)
		}
	}
	return m
}

// missingNames names the missing disks for a message: "S/N X (model)".
func missingNames(m *volMissing) string {
	var parts []string
	for _, d := range m.Disks {
		s := "S/N " + firstNonEmpty(d.Serial, "?")
		if d.Model != "" {
			s += " (" + d.Model + ")"
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 || len(parts) < m.Missing {
		parts = append(parts, fmt.Sprintf("%d/%d", m.Missing, m.Total))
	}
	return strings.Join(parts, ", ")
}

// btrfsMissingErr is the answer to a mount that cannot work as it is.
func btrfsMissingErr(v store.Volume, m *volMissing) error {
	var pe *plainerr.Error
	if m.CanMount {
		pe = plainerr.New("btrfs-missing", fmt.Sprintf("A disk of the volume %s is missing (%s). Your data is intact on the other disks: mount the volume in degraded mode, then replace the disk.", v.Name, missingNames(m)), "")
	} else {
		pe = plainerr.New("btrfs-missing", fmt.Sprintf("A disk of the volume %s is missing (%s) and the volume keeps no second copy of its data: reconnect that disk. Without it, the data can only come back from a backup.", v.Name, missingNames(m)), "")
	}
	return &Error{Status: 409, Msg: pe.Msg, Err: pe}
}

// rememberBtrfsMembers records the devices of complete multi-disk Btrfs
// volumes (devid, serial, model), to name the one that goes missing later.
func (s *Server) rememberBtrfsMembers(list []storage.BtrfsFS) {
	disks, err := storage.ListDisks()
	if err != nil {
		return
	}
	byUUID := map[string][]store.VolumeMember{}
	for _, f := range list {
		if f.Total < 2 || f.Missing > 0 {
			continue
		}
		var ms []store.VolumeMember
		for _, d := range f.Devices {
			m := store.VolumeMember{Devid: d.ID, Size: d.Size}
			if b := storage.DiskOf(disks, d.Path); b != nil {
				m.Serial, m.Model = b.Serial, b.Model
			}
			ms = append(ms, m)
		}
		byUUID[strings.ToLower(f.UUID)] = ms
	}
	var changed bool
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if ms, ok := byUUID[strings.ToLower(v.UUID)]; ok && !slices.Equal(ms, v.Members) {
				changed = true
			}
		}
	})
	if !changed {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, v := range st.Volumes {
			if ms, ok := byUUID[strings.ToLower(v.UUID)]; ok {
				v.Members = ms
			}
		}
		return nil
	})
}

// btrfsAlerts: a volume with a missing disk, for the Overview and the
// notifications (one per volume and number of missing disks).
func (s *Server) btrfsAlerts() []alert {
	var vols []store.Volume
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if v.FSType == "btrfs" {
				vols = append(vols, *v)
			}
		}
	})
	if len(vols) == 0 {
		return nil
	}
	list := btrfsList()
	var out []alert
	for _, v := range vols {
		m := btrfsMissingOf(v, list)
		if m == nil {
			continue
		}
		a := alert{Level: "error", Subject: "Disk missing", Key: "btrfs-missing:" + v.UUID + ":" + strconv.Itoa(m.Missing),
			Replace: &storage.ReplaceSel{Group: m.Group}}
		switch {
		case m.Mounted:
			a.Message = fmt.Sprintf("A disk of the volume %s is missing (%s): the volume works in degraded mode, without a second copy of new data. Replace the disk.", v.Name, missingNames(m))
		case m.CanMount:
			a.Message = fmt.Sprintf("A disk of the volume %s is missing (%s): the volume is not mounted. Your data is intact: mount it in degraded mode, then replace the disk.", v.Name, missingNames(m))
		default:
			a.Message = fmt.Sprintf("A disk of the volume %s is missing (%s) and the volume keeps no second copy of its data: reconnect that disk.", v.Name, missingNames(m))
			a.Replace = nil
		}
		out = append(out, a)
	}
	return out
}

// autoDegradedProfiles are the profiles mounted degraded at boot without
// asking: they keep a full copy of every block on another disk (RAID 5/6
// of Btrfs are left to the administrator).
var autoDegradedProfiles = map[string]bool{"raid1": true, "raid10": true, "raid1c3": true, "raid1c4": true}

// bootUptime: the recovery pass after a boot (not a restart of the daemon
// long after) may mount a volume degraded by itself.
const bootUptime = 15 * time.Minute

func systemJustBooted() bool {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return false
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return false
	}
	sec, _ := strconv.ParseFloat(f[0], 64)
	return time.Duration(sec*float64(time.Second)) < bootUptime
}

// mountDegradedAtBoot mounts a Btrfs volume whose normal mount failed
// because a disk is missing, when its profile keeps a copy of everything
// elsewhere, and says so loudly. It returns whether it mounted.
func (s *Server) mountDegradedAtBoot(v store.Volume) bool {
	forgetBtrfsList()
	m := btrfsMissingOf(v, btrfsList())
	if m == nil || !autoDegradedProfiles[m.Profile] || m.Missing > m.Tolerates {
		return false
	}
	if err := storage.BtrfsMountDegraded(v.UUID, v.MountPoint); err != nil {
		return false
	}
	forgetBtrfsList()
	s.setDegradedSince(v.ID, time.Now())
	msg := fmt.Sprintf("Volume %s was mounted in degraded mode at startup: a disk is missing (%s). Your data is intact, but new data has no second copy until the disk is replaced.", v.Name, missingNames(m))
	s.store.Log("error", "health", "", msg)
	s.notify("error", "Disk missing", msg)
	return true
}
