package storage

// Guard rails for every destructive storage operation.
//
// A device named by a caller is never trusted as a string: it is resolved
// to its canonical /dev path, identified by its kernel device number
// (major:minor), and looked up in a fresh lsblk inventory. Unknown paths,
// aliases of an already selected device, overlapping devices (a disk and
// its data partition, an array and one of its members…), system devices
// and devices in use are refused. Callers that erase must hold Lock from
// this validation until the destructive command has run, and must use the
// canonical paths returned here, so the device that was checked is the
// device that is erased.

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type deviceMode int

const (
	// deviceKnown: a known block device that is not part of the system
	// (mounting an existing filesystem, exporting a LUN…).
	deviceKnown deviceMode = iota
	// deviceFree: a free whole disk, data partition, md array, logical
	// volume or RBD image (creating a filesystem or a volume group).
	deviceFree
	// deviceFreeDisk: a free whole disk or data partition only (RAID,
	// ZFS, btrfs members, SSD cache): never an array, a volume or a
	// plain partition.
	deviceFreeDisk
	// deviceWipeable: a whole disk or data partition that may carry
	// inactive signatures (the explicit wipe operation) but nothing
	// active: no mount, swap, holder, assembled array, active LVM
	// volume or imported ZFS pool.
	deviceWipeable
)

// validatedDevice is a device that passed validation: canonical path and
// kernel identity, to re-check right before a destructive command.
type validatedDevice struct {
	Path     string // canonical /dev path
	ID       uint64 // kernel device number (major:minor)
	Dev      BlockDevice
	DataPart bool
	// ancestors are the canonical paths of the devices holding this one
	// (its disk, its array…), for overlap checks.
	ancestors []string
}

// deviceEnv abstracts the system lookups validation needs, so the rules
// can be unit tested on a hand-built inventory.
type deviceEnv struct {
	resolve     func(string) (string, error)
	identity    func(string) (uint64, error)
	busy        func(string) string
	holders     func(string) []string
	zfsImported func(string) bool
	swaps       map[string]bool // canonical paths
	probe       func(string) string
	inUse       func(string) string
}

func prodDeviceEnv() deviceEnv {
	swaps := map[string]bool{}
	for p := range swapDevices() {
		swaps[resolve(p)] = true
	}
	return deviceEnv{
		resolve:     filepath.EvalSymlinks,
		identity:    blockDeviceID,
		busy:        BusyReason,
		holders:     sysHolders,
		zfsImported: zpoolImported,
		swaps:       swaps,
		probe:       func(p string) string { fs, _, _ := Probe(p); return fs },
		inUse:       BlockInUse,
	}
}

// blockDeviceID returns the kernel device number of a block device.
func blockDeviceID(path string) (uint64, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	if fi.Mode()&os.ModeDevice == 0 || fi.Mode()&os.ModeCharDevice != 0 {
		return 0, fmt.Errorf("%s is not a block device", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Rdev == 0 {
		return 0, fmt.Errorf("cannot identify block device %s", path)
	}
	return st.Rdev, nil
}

type deviceCandidate struct {
	dev       BlockDevice
	canonical string
	ancestors []string
	dataPart  bool
	system    bool
}

type deviceInventory struct {
	env         deviceEnv
	byCanonical map[string][]deviceCandidate
}

func loadDeviceInventory() (*deviceInventory, error) {
	all, err := ListBlock()
	if err != nil {
		return nil, err
	}
	return buildInventory(all, prodDeviceEnv()), nil
}

// buildInventory indexes every device of an lsblk tree by canonical path.
// A device stacked on several disks (an md array, a logical volume)
// appears once per disk holding it; all occurrences are kept, so a system
// or overlap verdict from any of them counts.
func buildInventory(all []BlockDevice, env deviceEnv) *deviceInventory {
	inv := &deviceInventory{env: env, byCanonical: map[string][]deviceCandidate{}}
	for _, top := range all {
		if top.Type == "disk" && top.Usage == "" {
			classify(&top)
		}
		if top.Type == "disk" && top.ActiveUse == "" {
			top.ActiveUse, top.ActiveBy = activeUse(top, env.holders, env.zfsImported, env.swaps)
		}
		var walkOcc func(b BlockDevice, ancestors []string, system bool, dataPart bool)
		walkOcc = func(b BlockDevice, ancestors []string, system bool, dataPart bool) {
			canonical := b.Path
			if env.resolve != nil && b.Path != "" {
				if r, err := env.resolve(b.Path); err == nil {
					canonical = r
				}
			}
			if canonical != "" {
				inv.byCanonical[canonical] = append(inv.byCanonical[canonical], deviceCandidate{
					dev: b, canonical: canonical, ancestors: ancestors, dataPart: dataPart, system: system,
				})
			}
			childAncestors := ancestors
			if canonical != "" {
				childAncestors = append(append([]string{}, ancestors...), canonical)
			}
			for _, c := range b.Children {
				childSystem, childData := system, false
				// The data partition of a system disk (and what it
				// holds) is for data, not for the system.
				if len(ancestors) == 0 && top.Type == "disk" && top.System &&
					c.Type == "part" && c.PartLabel == DataPartLabel && !hasSystemMount(c) {
					childSystem, childData = false, true
					if c.Usage == "" {
						classify(&c)
					}
					if c.ActiveUse == "" {
						c.ActiveUse, c.ActiveBy = activeUse(c, env.holders, env.zfsImported, env.swaps)
					}
				}
				if hasSystemMount(c) {
					childSystem = true
				}
				walkOcc(c, childAncestors, childSystem, childData)
			}
		}
		walkOcc(top, nil, top.System || hasSystemMount(top), false)
	}
	return inv
}

// candidate merges the occurrences of a canonical path: the most complete
// node wins, system and ancestors are the union of all occurrences.
func (inv *deviceInventory) candidate(canonical string) (deviceCandidate, bool) {
	occs, ok := inv.byCanonical[canonical]
	if !ok || len(occs) == 0 {
		return deviceCandidate{}, false
	}
	best := occs[0]
	seen := map[string]bool{}
	for _, o := range occs {
		if len(o.dev.Children) > len(best.dev.Children) ||
			(best.dev.Usage == "" && o.dev.Usage != "") ||
			(best.dev.ActiveUse == "" && o.dev.ActiveUse != "") {
			best.dev = o.dev
		}
		best.dataPart = best.dataPart || o.dataPart
		best.system = best.system || o.system
		for _, a := range o.ancestors {
			if !seen[a] {
				seen[a] = true
				best.ancestors = append(best.ancestors, a)
			}
		}
	}
	return best, true
}

func isRBD(d BlockDevice) bool {
	return d.Type == "disk" && strings.HasPrefix(d.Name, "rbd")
}

func isPhysicalDisk(d BlockDevice) bool {
	return d.Type == "disk" && !isRBD(d) &&
		!strings.HasPrefix(d.Name, "loop") && !strings.HasPrefix(d.Name, "zram") &&
		!strings.HasPrefix(d.Name, "nbd") && !strings.HasPrefix(d.Name, "ram")
}

// descendants returns the canonical paths and nodes below b.
func (inv *deviceInventory) descendants(b BlockDevice) []deviceCandidate {
	var out []deviceCandidate
	var rec func(BlockDevice)
	rec = func(d BlockDevice) {
		for _, c := range d.Children {
			canonical := c.Path
			if inv.env.resolve != nil && c.Path != "" {
				if r, err := inv.env.resolve(c.Path); err == nil {
					canonical = r
				}
			}
			out = append(out, deviceCandidate{dev: c, canonical: canonical})
			rec(c)
		}
	}
	rec(b)
	return out
}

// activeReason tells why a candidate must not be touched at all right now
// (mounted, swap, holder, assembled array, active LVM, imported pool),
// or "" when nothing active uses it. Inactive signatures do not count.
func (inv *deviceInventory) activeReason(c deviceCandidate) string {
	nodes := append([]deviceCandidate{c}, inv.descendants(c.dev)...)
	for _, n := range nodes {
		if inv.env.swaps[n.canonical] {
			return n.dev.Name + " is used as swap"
		}
		for _, m := range n.dev.Mountpoints {
			if m == "[SWAP]" {
				return n.dev.Name + " is used as swap"
			}
			return n.dev.Name + " is mounted on " + m
		}
	}
	if c.dev.ActiveUse != "" {
		return strings.TrimSpace(c.dev.ActiveUse + " " + c.dev.ActiveBy)
	}
	// A holder (md, device-mapper…) on the device or anything it holds
	// means a stacked device is assembled on it, even when lsblk does
	// not show that stacked device as a child.
	if inv.env.holders != nil {
		for _, n := range nodes {
			if h := inv.env.holders(n.dev.Name); len(h) > 0 {
				return n.dev.Name + " is used by " + h[0]
			}
		}
	}
	return ""
}

// freeReason tells why a candidate is not free, or "" when it is.
func (inv *deviceInventory) freeReason(c deviceCandidate) string {
	d := c.dev
	switch {
	case isPhysicalDisk(d) || c.dataPart:
		if d.Usage != "free" {
			return strings.TrimSpace(d.Usage + " " + d.UsedBy)
		}
	case strings.HasPrefix(d.Type, "raid") || d.Type == "lvm" || isRBD(d):
		if d.FSType != "" {
			return d.FSType
		}
		if len(d.Children) > 0 {
			return "partitioned or stacked device"
		}
	default:
		return "unsupported device type " + d.Type
	}
	// lsblk reports what udev last saw; blkid reads the device itself,
	// so a signature udev has not caught up with still counts.
	if inv.env.probe != nil {
		if fs := inv.env.probe(c.canonical); fs != "" {
			return fs
		}
	}
	if inv.env.inUse != nil {
		if why := inv.env.inUse(c.canonical); why != "" {
			return why
		}
	}
	return ""
}

func typeAllowed(c deviceCandidate, mode deviceMode) bool {
	d := c.dev
	switch mode {
	case deviceKnown:
		return isPhysicalDisk(d) || isRBD(d) || d.Type == "part" ||
			strings.HasPrefix(d.Type, "raid") || d.Type == "lvm" ||
			d.Type == "crypt" || d.Type == "mpath"
	case deviceFree:
		return isPhysicalDisk(d) || c.dataPart || isRBD(d) ||
			strings.HasPrefix(d.Type, "raid") || d.Type == "lvm"
	case deviceFreeDisk, deviceWipeable:
		return isPhysicalDisk(d) || c.dataPart
	}
	return false
}

// validateDevices resolves and checks every path against the inventory.
// allowInUse only waives an inactive signature in the free modes; it never
// waives an unknown, system, busy, active, duplicate or overlapping
// device. The returned devices are canonical and in input order.
func (inv *deviceInventory) validateDevices(paths []string, mode deviceMode, allowInUse bool) ([]validatedDevice, error) {
	if len(paths) == 0 {
		return nil, fmt.Errorf("no disk selected")
	}
	out := make([]validatedDevice, 0, len(paths))
	for _, p := range paths {
		if !devNameRe.MatchString(p) {
			return nil, fmt.Errorf("invalid device path %q", p)
		}
		canonical, err := inv.env.resolve(p)
		if err != nil || !strings.HasPrefix(canonical, "/dev/") {
			return nil, fmt.Errorf("device %s not found", p)
		}
		id, err := inv.env.identity(canonical)
		if err != nil {
			return nil, err
		}
		c, ok := inv.candidate(canonical)
		if !ok {
			return nil, fmt.Errorf("device %s (%s) is not a known disk or volume; refusing to use it", p, canonical)
		}
		// The inventory node must be the very device the path resolves
		// to, not another device that took its name since lsblk ran.
		if invID, err := inv.env.identity(c.canonical); err != nil || invID != id {
			return nil, fmt.Errorf("device %s changed while it was being checked; try again", p)
		}
		if c.system {
			return nil, fmt.Errorf("%s belongs to the system disk", p)
		}
		if !typeAllowed(c, mode) {
			return nil, fmt.Errorf("%s is a %s device, not a usable disk", p, c.dev.Type)
		}
		if c.dev.Size <= 0 {
			return nil, fmt.Errorf("%s has no usable size", p)
		}
		if inv.env.busy != nil {
			if r := inv.env.busy(canonical); r != "" {
				return nil, fmt.Errorf("disk %s is busy (%s)", p, r)
			}
		}
		if mode != deviceKnown {
			if why := inv.activeReason(c); why != "" {
				return nil, fmt.Errorf("disk %s is in use (%s)", p, why)
			}
		}
		if (mode == deviceFree || mode == deviceFreeDisk) && !allowInUse {
			if why := inv.freeReason(c); why != "" {
				return nil, fmt.Errorf("disk %s is in use (%s); wipe it first", p, why)
			}
		}
		v := validatedDevice{Path: canonical, ID: id, Dev: c.dev, DataPart: c.dataPart, ancestors: c.ancestors}
		for _, prev := range out {
			if err := checkDistinct(prev, v); err != nil {
				return nil, err
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// checkDistinct refuses two validated devices that are the same device
// (canonical path, kernel identity or WWN) or overlap (one holds the
// other: a disk and its data partition, an array and a member…).
func checkDistinct(a, b validatedDevice) error {
	switch {
	case a.Path == b.Path || a.ID == b.ID:
		return fmt.Errorf("disk %s selected twice", b.Path)
	case a.Dev.WWN != "" && a.Dev.WWN == b.Dev.WWN:
		return fmt.Errorf("disks %s and %s are the same device (WWN %s)", a.Path, b.Path, b.Dev.WWN)
	case containsString(a.ancestors, b.Path) || containsString(b.ancestors, a.Path):
		return fmt.Errorf("disks %s and %s overlap (one holds the other)", a.Path, b.Path)
	}
	return nil
}

func containsString(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// checkIdentity re-verifies that a validated path still names the same
// kernel device, right before a destructive command runs on it.
func (inv *deviceInventory) checkIdentity(v validatedDevice) error {
	id, err := inv.env.identity(v.Path)
	if err != nil {
		return err
	}
	if id != v.ID {
		return fmt.Errorf("device %s changed while it was being prepared; refusing to erase a different device", v.Path)
	}
	return nil
}

func canonicalPaths(vs []validatedDevice) []string {
	out := make([]string, len(vs))
	for i, v := range vs {
		out[i] = v.Path
	}
	return out
}

// validateMode loads a fresh inventory and validates paths in one mode.
// Destructive callers must hold Lock across this call and the erasure.
func validateMode(paths []string, mode deviceMode, allowInUse bool) ([]validatedDevice, *deviceInventory, error) {
	inv, err := loadDeviceInventory()
	if err != nil {
		return nil, nil, err
	}
	vs, err := inv.validateDevices(paths, mode, allowInUse)
	return vs, inv, err
}

// ValidateDevice checks that path resolves to a known block device that
// is not part of the system disk (its data partition is allowed).
func ValidateDevice(path string) error {
	_, _, err := validateMode([]string{path}, deviceKnown, false)
	return err
}

// ValidateFreeDisks ensures each path is a known free device: a whole
// disk, a data partition, an md array, a logical volume or an RBD image,
// with no signature, mount, holder or other use, and no duplicates or
// overlaps between the selected devices. This is a pre-check for the API;
// operations that erase re-validate under Lock before destroying anything.
func ValidateFreeDisks(paths []string, allowInUse bool) error {
	_, _, err := validateMode(paths, deviceFree, allowInUse)
	return err
}

// ValidateFreeWholeDisks is ValidateFreeDisks restricted to whole disks
// and data partitions (RAID/ZFS/btrfs members, SSD cache, burn-in).
func ValidateFreeWholeDisks(paths []string) error {
	_, _, err := validateMode(paths, deviceFreeDisk, false)
	return err
}
