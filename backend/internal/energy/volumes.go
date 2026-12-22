package energy

import (
	"fmt"
	"slices"
	"strings"
)

// VolumeSpindown is the spin-down policy of one volume or ZFS pool: the
// delay given to its disks.
type VolumeSpindown struct {
	Key   string   // vol:<id> or zfs:<pool>
	Disks []string // its rotating disks (/dev/sdX)
	Min   int      // minutes, 0 = never
}

// ValidVolumeKey tells whether k names a volume (vol:<id>) or a ZFS pool
// (zfs:<pool>).
func ValidVolumeKey(k string) bool {
	kind, name, ok := strings.Cut(k, ":")
	return ok && (kind == "vol" || kind == "zfs") && name != "" && len(k) <= 120 && !strings.ContainsAny(name, " \n\r/")
}

// ValidateVolumes checks the per-volume delays (minutes, 0 = never).
func ValidateVolumes(m map[string]int) error {
	if len(m) > 100 {
		return fmt.Errorf("too many volumes")
	}
	for k, v := range m {
		if !ValidVolumeKey(k) {
			return fmt.Errorf("invalid volume")
		}
		if v < 0 || v > 330 {
			return fmt.Errorf("invalid spin-down delay")
		}
	}
	return nil
}

// DiskDelays gives each disk its spin-down delay: the one of the volumes it
// holds, else def. A disk shared by volumes with different policies gets the
// most careful one: never when one of them says never, else the longest delay
// (fewer spin-ups).
func DiskDelays(disks []string, def int, vols []VolumeSpindown) map[string]int {
	out := make(map[string]int, len(disks))
	set := map[string]bool{}
	for _, v := range vols {
		for _, d := range v.Disks {
			if !slices.Contains(disks, d) {
				continue
			}
			cur, seen := out[d], set[d]
			switch {
			case !seen:
				out[d] = v.Min
			case cur == 0 || v.Min == 0:
				out[d] = 0
			case v.Min > cur:
				out[d] = v.Min
			}
			set[d] = true
		}
	}
	for _, d := range disks {
		if !set[d] {
			out[d] = def
		}
	}
	return out
}

// Volume warnings, shown next to the setting (keys of the interface texts).
const (
	WarnZFS       = "zfs"       // ZFS writes regularly: disks may seldom sleep; all wake together
	WarnArray     = "array"     // RAID or a volume on several disks: all wake together, first access slower
	WarnShortWear = "shortWear" // under 20 minutes: many spin-ups wear disks
)

// VolumeWarnings lists what the user should know about spinning down a
// volume of this kind (zfs, raid, btrfs, …) with nDisks disks, at min.
func VolumeWarnings(kind string, nDisks, min int) []string {
	out := []string{}
	if kind == "zfs" {
		out = append(out, WarnZFS)
	}
	if nDisks > 1 && kind != "zfs" {
		out = append(out, WarnArray)
	}
	if min > 0 && min < 20 {
		out = append(out, WarnShortWear)
	}
	return out
}
