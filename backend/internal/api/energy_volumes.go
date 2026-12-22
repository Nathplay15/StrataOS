package api

// Spin-down per volume (0.19.1): the disks of a volume or a ZFS pool get the
// delay chosen for it; the other disks follow the global setting (and the
// night plan).

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/energy"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// spinVolume is a volume or a ZFS pool holding rotating data disks.
type spinVolume struct {
	Key   string   `json:"key"` // vol:<id> | zfs:<pool>
	Name  string   `json:"name"`
	Kind  string   `json:"kind"` // raid | zfs | btrfs | ext4 | xfs …
	Disks []string `json:"disks"`
	// Min: its own delay (minutes, 0 = never); nil: the global setting.
	Min      *int     `json:"min,omitempty"`
	Warnings []string `json:"warnings"`
}

// baseDisks lists the disks under a device (partition, RAID array, LVM
// volume…), as lsblk sees them (reads sysfs: no disk is woken up).
func baseDisks(dev string) []string {
	if !strings.HasPrefix(dev, "/dev/") {
		return nil
	}
	out, err := sys.Run("lsblk", "-n", "-s", "-p", "-r", "-o", "NAME,TYPE", dev)
	if err != nil {
		return nil
	}
	var disks []string
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Fields(l); len(f) == 2 && f[1] == "disk" && !slices.Contains(disks, f[0]) {
			disks = append(disks, f[0])
		}
	}
	return disks
}

var spinVolCache struct {
	sync.Mutex
	at   time.Time
	vols []spinVolume
}

// spinVolumes lists the volumes and pools with rotating data disks (kept a
// few minutes: the energy loop asks every 30 s).
func (s *Server) spinVolumes(fresh bool) []spinVolume {
	spinVolCache.Lock()
	defer spinVolCache.Unlock()
	if !fresh && time.Since(spinVolCache.at) < 5*time.Minute && spinVolCache.vols != nil {
		return spinVolCache.vols
	}
	rot := diskPaths(rotatingDisks())
	keep := func(disks []string) []string {
		out := []string{}
		for _, d := range disks {
			if slices.Contains(rot, d) && !slices.Contains(out, d) {
				out = append(out, d)
			}
		}
		slices.Sort(out)
		return out
	}
	out := []spinVolume{}
	var vols []store.Volume
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if !v.USB {
				vols = append(vols, *v)
			}
		}
	})
	for _, v := range vols {
		var disks []string
		kind := v.FSType
		for _, d := range v.Devices {
			if strings.HasPrefix(filepath.Base(d), "md") {
				kind = "raid"
			}
			disks = append(disks, baseDisks(d)...)
		}
		if d := keep(disks); len(d) > 0 {
			out = append(out, spinVolume{Key: "vol:" + v.ID, Name: v.Name, Kind: kind, Disks: d})
		}
	}
	if pools, err := storage.ListZPools(false); err == nil {
		for _, p := range pools {
			st, err := sys.Run("zpool", "status", "-P", p.Name)
			if err != nil {
				continue
			}
			var disks []string
			for _, v := range storage.ParseZTopology(st) {
				for _, l := range v.Leaves {
					if strings.HasPrefix(l.Name, "/dev/") {
						if r, err := filepath.EvalSymlinks(l.Name); err == nil {
							disks = append(disks, baseDisks(r)...)
						}
					}
				}
			}
			if d := keep(disks); len(d) > 0 {
				out = append(out, spinVolume{Key: "zfs:" + p.Name, Name: p.Name, Kind: "zfs", Disks: d})
			}
		}
	}
	spinVolCache.vols, spinVolCache.at = out, time.Now()
	return out
}

// spinPolicies are the per-volume delays of the settings, for the volumes
// present.
func (s *Server) spinPolicies(c store.Energy, fresh bool) []energy.VolumeSpindown {
	var out []energy.VolumeSpindown
	for _, v := range s.spinVolumes(fresh) {
		if m, ok := c.Volumes[v.Key]; ok {
			out = append(out, energy.VolumeSpindown{Key: v.Key, Disks: v.Disks, Min: m})
		}
	}
	return out
}

// spinVolumesView adds the policy and the warnings to the volumes shown.
func (s *Server) spinVolumesView(c store.Energy) []spinVolume {
	vols := slices.Clone(s.spinVolumes(true))
	for i, v := range vols {
		min := c.SpindownMin
		if m, ok := c.Volumes[v.Key]; ok {
			vols[i].Min = &m
			min = m
		}
		vols[i].Warnings = energy.VolumeWarnings(v.Kind, len(v.Disks), min)
	}
	return vols
}
