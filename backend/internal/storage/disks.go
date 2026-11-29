// Package storage manages disks, RAID (mdadm, btrfs, ZFS), LVM and filesystems.
package storage

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/sys"
)

// Lock serialises all destructive storage operations.
var Lock sync.Mutex

// flex decodes lsblk values that may be strings, numbers, booleans or null.
type flex string

func (f *flex) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if string(b) == "null" {
		*f = ""
		return nil
	}
	if len(b) > 0 && b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*f = flex(s)
		return nil
	}
	*f = flex(string(b))
	return nil
}

func (f flex) Int() int64 {
	n, _ := strconv.ParseInt(string(f), 10, 64)
	return n
}

func (f flex) Bool() bool {
	return f == "true" || f == "1"
}

type lsblkDev struct {
	Name        string     `json:"name"`
	Path        string     `json:"path"`
	Type        string     `json:"type"`
	Size        flex       `json:"size"`
	Model       flex       `json:"model"`
	Serial      flex       `json:"serial"`
	Vendor      flex       `json:"vendor"`
	Rota        flex       `json:"rota"`
	Tran        flex       `json:"tran"`
	FSType      flex       `json:"fstype"`
	Label       flex       `json:"label"`
	UUID        flex       `json:"uuid"`
	Mountpoints []*string  `json:"mountpoints"`
	PKName      flex       `json:"pkname"`
	RM          flex       `json:"rm"`
	WWN         flex       `json:"wwn"`
	PartLabel   flex       `json:"partlabel"`
	Children    []lsblkDev `json:"children"`
}

// BlockDevice is the API view of a block device.
type BlockDevice struct {
	Name        string        `json:"name"`
	Path        string        `json:"path"`
	Type        string        `json:"type"`
	Size        int64         `json:"size"`
	Model       string        `json:"model"`
	Serial      string        `json:"serial"`
	Vendor      string        `json:"vendor"`
	Rotational  bool          `json:"rotational"`
	Transport   string        `json:"transport"`
	FSType      string        `json:"fsType"`
	Label       string        `json:"label"`
	UUID        string        `json:"uuid"`
	Mountpoints []string      `json:"mountpoints"`
	Removable   bool          `json:"removable"`
	PartLabel   string        `json:"partLabel,omitempty"`
	Children    []BlockDevice `json:"children,omitempty"`
	// DataOf: a data partition of a disk that also holds the system (the
	// system on the data disks, see DataPartLabel): the name of that disk.
	DataOf string `json:"dataOf,omitempty"`
	// Computed fields (disks only).
	Kind   string `json:"kind,omitempty"`   // hdd | ssd | nvme | usb | virtual
	System bool   `json:"system,omitempty"` // hosts the running OS
	Usage  string `json:"usage,omitempty"`  // free | raid | lvm | zfs | btrfs | filesystem | partitioned | system | ceph
	UsedBy string `json:"usedBy,omitempty"` // name of the array/pool/volume group using it
	// ActiveUse tells why the disk cannot be wiped or tested right now
	// (mounted | swap | raid | lvm | zfs | holder), ActiveBy names the user.
	// Unlike Usage, a leftover signature of an old array does not count.
	ActiveUse string `json:"activeUse,omitempty"`
	ActiveBy  string `json:"activeBy,omitempty"`
}

func convert(d lsblkDev) BlockDevice {
	b := BlockDevice{
		Name: d.Name, Path: d.Path, Type: d.Type, Size: d.Size.Int(),
		Model: strings.TrimSpace(string(d.Model)), Serial: string(d.Serial), Vendor: strings.TrimSpace(string(d.Vendor)),
		Rotational: d.Rota.Bool(), Transport: string(d.Tran), FSType: string(d.FSType), Label: string(d.Label),
		UUID: string(d.UUID), Removable: d.RM.Bool(), Mountpoints: []string{}, PartLabel: string(d.PartLabel),
	}
	for _, m := range d.Mountpoints {
		if m != nil && *m != "" {
			b.Mountpoints = append(b.Mountpoints, *m)
		}
	}
	for _, c := range d.Children {
		b.Children = append(b.Children, convert(c))
	}
	return b
}

const lsblkCols = "NAME,PATH,TYPE,SIZE,MODEL,SERIAL,VENDOR,ROTA,TRAN,FSTYPE,LABEL,UUID,MOUNTPOINTS,PKNAME,RM,WWN,PARTLABEL"

// ListBlock returns the full lsblk tree.
func ListBlock() ([]BlockDevice, error) {
	out, err := sys.Run("lsblk", "-J", "-b", "-o", lsblkCols)
	if err != nil {
		return nil, err
	}
	var res struct {
		Blockdevices []lsblkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return nil, fmt.Errorf("parse lsblk: %w", err)
	}
	devs := make([]BlockDevice, 0, len(res.Blockdevices))
	for _, d := range res.Blockdevices {
		devs = append(devs, convert(d))
	}
	return devs, nil
}

func walk(b BlockDevice, fn func(BlockDevice)) {
	fn(b)
	for _, c := range b.Children {
		walk(c, fn)
	}
}

var systemMounts = map[string]bool{"/": true, "/boot": true, "/boot/efi": true, "/usr": true, "/var": true, "[SWAP]": true}

// ListDisks returns physical disks with usage classification.
func ListDisks() ([]BlockDevice, error) {
	all, err := ListBlock()
	if err != nil {
		return nil, err
	}
	var disks []BlockDevice
	for _, d := range all {
		// Ceph RBD and NBD devices are network block devices, not disks of the NAS.
		if d.Type != "disk" || strings.HasPrefix(d.Name, "zram") || strings.HasPrefix(d.Name, "loop") || strings.HasPrefix(d.Name, "rbd") || strings.HasPrefix(d.Name, "nbd") || d.Size == 0 {
			continue
		}
		classify(&d)
		d.ActiveUse, d.ActiveBy = activeUse(d, sysHolders, zpoolImported, swapDevices())
		disks = append(disks, d)
	}
	return disks, nil
}

// systemDevice tells whether dev is a system disk d or something on it,
// except its data partitions (DataPartLabel) and what they hold, which are
// for data.
func systemDevice(d BlockDevice, dev string) bool {
	if d.Path == dev {
		return true
	}
	bad := false
	for _, c := range d.Children {
		if c.Type == "part" && c.PartLabel == DataPartLabel && !hasSystemMount(c) {
			continue
		}
		walk(c, func(b BlockDevice) {
			if b.Path == dev {
				bad = true
			}
		})
	}
	return bad
}

// DataPartLabel is the GPT name of the data partition StrataOS leaves on
// each disk when the system lives on the data disks (sysdisk "datadisks",
// ISO entry "System on the data disks"): the disk holds the system, but
// that partition is for data, like a whole free disk.
const DataPartLabel = "StrataOS data"

// hasSystemMount tells whether b or what it holds carries the system.
func hasSystemMount(b BlockDevice) bool {
	sys := false
	walk(b, func(c BlockDevice) {
		for _, m := range c.Mountpoints {
			if systemMounts[m] {
				sys = true
			}
		}
	})
	return sys
}

// dataPartitions returns the data partitions of the system disks among the
// disks of an lsblk tree, classified like disks.
func dataPartitions(all []BlockDevice, holders func(string) []string, zfsImported func(string) bool, swaps map[string]bool) []BlockDevice {
	var out []BlockDevice
	for _, d := range all {
		if d.Type != "disk" || !hasSystemMount(d) {
			continue
		}
		for _, c := range d.Children {
			if c.Type != "part" || c.PartLabel != DataPartLabel || hasSystemMount(c) {
				continue
			}
			p := c
			p.Model, p.Vendor, p.Rotational, p.Transport, p.Removable = d.Model, d.Vendor, d.Rotational, d.Transport, d.Removable
			p.DataOf = d.Name
			classify(&p)
			// classify names the kind from the partition name (sda4): take the disk's.
			dk := d
			classify(&dk)
			p.Kind = dk.Kind
			p.ActiveUse, p.ActiveBy = activeUse(p, holders, zfsImported, swaps)
			out = append(out, p)
		}
	}
	return out
}

// ListDataPartitions lists the data partitions of the disks that also hold
// the system (DataPartLabel). They take the place of whole disks in arrays,
// pools and volumes; ListDisks shows their disk as a system disk.
func ListDataPartitions() ([]BlockDevice, error) {
	all, err := ListBlock()
	if err != nil {
		return nil, err
	}
	return dataPartitions(all, sysHolders, zpoolImported, swapDevices()), nil
}

func sysHolders(name string) []string {
	h, _ := os.ReadDir("/sys/class/block/" + name + "/holders")
	out := make([]string, 0, len(h))
	for _, e := range h {
		out = append(out, e.Name())
	}
	return out
}

// zpoolImported: the ZFS module lists each imported pool under /proc.
func zpoolImported(pool string) bool {
	if pool == "" || strings.Contains(pool, "/") {
		return false
	}
	_, err := os.Stat("/proc/spl/kstat/zfs/" + pool)
	return err == nil
}

func swapDevices() map[string]bool {
	m := map[string]bool{}
	data, _ := os.ReadFile("/proc/swaps")
	for _, l := range strings.Split(string(data), "\n")[1:] {
		if f := strings.Fields(l); len(f) > 0 {
			m[f[0]] = true
		}
	}
	return m
}

// activeUse finds what currently uses a disk or one of its partitions:
// a mount, swap, an assembled md array, an active LVM volume (dm-cache
// included), an imported ZFS pool or another device-mapper holder.
func activeUse(d BlockDevice, holders func(string) []string, zfsImported func(string) bool, swaps map[string]bool) (string, string) {
	devs := append([]BlockDevice{d}, d.Children...)
	for _, b := range devs {
		if swaps[b.Path] {
			return "swap", b.Name
		}
		for _, m := range b.Mountpoints {
			if m == "[SWAP]" {
				return "swap", b.Name
			}
			return "mounted", m
		}
	}
	var kind, by string
	walk(d, func(b BlockDevice) {
		if kind != "" || b.Path == d.Path {
			return
		}
		switch {
		case strings.HasPrefix(b.Type, "raid"):
			kind, by = "raid", b.Name
		case b.Type == "lvm":
			kind, by = "lvm", b.Name
		case len(b.Mountpoints) > 0:
			kind, by = "mounted", b.Mountpoints[0]
		}
	})
	if kind == "lvm" && d.Usage == "lvm" && d.UsedBy != "" {
		by = d.UsedBy // the volume group says more than one of its LVs
	}
	if kind != "" {
		return kind, by
	}
	for _, b := range devs {
		if b.FSType == "zfs_member" && zfsImported(b.Label) {
			return "zfs", b.Label
		}
	}
	for _, b := range devs {
		if h := holders(b.Name); len(h) > 0 {
			return "holder", h[0]
		}
	}
	return "", ""
}

func classify(d *BlockDevice) {
	switch {
	case d.Transport == "nvme" || strings.HasPrefix(d.Name, "nvme"):
		d.Kind = "nvme"
	case d.Transport == "usb":
		d.Kind = "usb"
	case strings.HasPrefix(d.Name, "vd") || strings.Contains(strings.ToLower(d.Model), "qemu"):
		if d.Rotational {
			d.Kind = "virtual"
		} else {
			d.Kind = "ssd"
		}
	case d.Rotational:
		d.Kind = "hdd"
	default:
		d.Kind = "ssd"
	}
	walk(*d, func(b BlockDevice) {
		for _, m := range b.Mountpoints {
			if systemMounts[m] {
				d.System = true
			}
		}
	})
	if d.System {
		d.Usage = "system"
		return
	}
	// Look at the disk itself first, then its partitions.
	usage := func(b BlockDevice) (string, string) {
		switch b.FSType {
		case "linux_raid_member":
			return "raid", b.Label
		case "LVM2_member":
			return "lvm", ""
		case "zfs_member":
			return "zfs", b.Label
		case "btrfs":
			return "btrfs", b.Label
		case "":
			return "", ""
		default:
			return "filesystem", b.Label
		}
	}
	if u, by := usage(*d); u != "" {
		d.Usage, d.UsedBy = u, by
	} else if len(d.Children) > 0 {
		d.Usage = "partitioned"
		for _, c := range d.Children {
			if u, by := usage(c); u != "" && u != "filesystem" {
				d.Usage, d.UsedBy = u, by
				break
			}
		}
	} else {
		d.Usage = "free"
	}
	// md arrays and LVM appear as children: name the consumer.
	for _, c := range d.Children {
		if strings.HasPrefix(c.Type, "raid") {
			d.UsedBy = c.Name
		}
	}
	if d.Usage == "lvm" {
		if vg := pvVG(d.Path); vg != "" {
			d.UsedBy = vg
			// ceph-volume names the LVM group of each OSD ceph-<uuid>.
			if strings.HasPrefix(vg, "ceph-") {
				d.Usage = "ceph"
			}
		}
	}
}

var devNameRe = regexp.MustCompile(`^/dev/[A-Za-z0-9/_\-.:]+$`)

// ValidateDevice checks that path names an existing block device that is not the system disk.
func ValidateDevice(path string) error {
	if !devNameRe.MatchString(path) {
		return fmt.Errorf("invalid device path %q", path)
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Errorf("device %s not found", path)
	}
	fi, err := os.Stat(real)
	if err != nil || fi.Mode()&os.ModeDevice == 0 {
		return fmt.Errorf("%s is not a block device", path)
	}
	disks, err := ListBlock()
	if err != nil {
		return err
	}
	for _, d := range disks {
		if d.Type != "disk" {
			continue
		}
		classify(&d)
		if !d.System {
			continue
		}
		bad := systemDevice(d, real) || systemDevice(d, path)
		if bad {
			return fmt.Errorf("%s belongs to the system disk", path)
		}
	}
	return nil
}

// ValidateFreeDisk ensures each path is a whole disk that is not used by anything.
func ValidateFreeDisks(paths []string, allowInUse bool) error {
	if len(paths) == 0 {
		return fmt.Errorf("no disk selected")
	}
	disks, err := ListDisks()
	if err != nil {
		return err
	}
	parts, _ := ListDataPartitions()
	disks = append(disks, parts...)
	seen := map[string]bool{}
	for _, p := range paths {
		if seen[p] {
			return fmt.Errorf("disk %s selected twice", p)
		}
		seen[p] = true
		if err := ValidateDevice(p); err != nil {
			return err
		}
		if r := BusyReason(p); r != "" {
			return fmt.Errorf("disk %s is busy (%s)", p, r)
		}
		var found *BlockDevice
		for i := range disks {
			if disks[i].Path == p {
				found = &disks[i]
			}
		}
		if found == nil {
			// Not a whole disk (md device, LV, partition): accept, ValidateDevice already ran.
			continue
		}
		if found.Usage != "free" && !allowInUse {
			return fmt.Errorf("disk %s is in use (%s %s); wipe it first", p, found.Usage, found.UsedBy)
		}
		for _, c := range found.Children {
			if len(c.Mountpoints) > 0 {
				return fmt.Errorf("disk %s has mounted partitions", p)
			}
		}
	}
	return nil
}

// Wipe erases all signatures and partition tables from a disk.
func Wipe(path string) error {
	if err := ValidateDevice(path); err != nil {
		return err
	}
	if r := BusyReason(path); r != "" {
		return fmt.Errorf("%s is busy (%s)", path, r)
	}
	// Compare resolved paths: a /dev/disk/by-id link must not skip the checks below.
	real := resolve(path)
	disks, _ := ListDisks()
	parts, _ := ListDataPartitions()
	disks = append(disks, parts...)
	for _, d := range disks {
		if d.Path != path && d.Path != real {
			continue
		}
		var mounted bool
		walk(d, func(b BlockDevice) {
			if len(b.Mountpoints) > 0 {
				mounted = true
			}
		})
		if mounted {
			return fmt.Errorf("%s has mounted filesystems", path)
		}
		switch d.ActiveUse {
		case "":
		case "raid":
			return fmt.Errorf("%s is an active member of %s; remove it first", path, d.ActiveBy)
		case "lvm":
			return fmt.Errorf("%s is used by the LVM volume group %s; remove it first", path, d.ActiveBy)
		case "zfs":
			return fmt.Errorf("%s belongs to the imported ZFS pool %s; remove it first", path, d.ActiveBy)
		default:
			return fmt.Errorf("%s is in use (%s)", path, d.ActiveBy)
		}
		for _, c := range d.Children {
			_, _ = sys.Run("wipefs", "-a", "--", c.Path)
		}
	}
	_, _ = sys.Run("mdadm", "--zero-superblock", "--force", path)
	if _, err := sys.Run("wipefs", "-a", "-f", "--", path); err != nil {
		return err
	}
	_, _ = sys.Run("sgdisk", "--zap-all", path)
	// Clear the first and last MiB to remove leftover ZFS labels.
	_, _ = sys.Run("dd", "if=/dev/zero", "of="+path, "bs=1M", "count=4", "conv=fsync", "status=none")
	_, _ = sys.Run("partprobe", path)
	_, _ = sys.Run("udevadm", "settle")
	return nil
}

// DevicesByUUID returns every block device currently carrying a filesystem UUID
// (several for a multi-device btrfs). Kernel names like /dev/sdX change between
// boots, so stored device paths must never be trusted for destructive operations.
//
// It reads what udev knows (lsblk, which probes nothing once udev has seen a
// device), shared for a few seconds between callers: blkid opens and reads
// every unopened disk (~650 KiB each), and the console, the dashboard and the
// health watcher ask several times a minute, which kept spare disks from ever
// idling. blkid remains the fallback for a UUID udev does not know, at most
// once per disk change (ForgetDevices) or every half hour.
func DevicesByUUID(uuid string) []string {
	if uuid == "" || strings.ContainsAny(uuid, " \n=") {
		return nil
	}
	uuidCache.Lock()
	defer uuidCache.Unlock()
	now := time.Now()
	if uuidCache.udev == nil || now.Sub(uuidCache.at) > 5*time.Second {
		if out, err := sys.Run("lsblk", "-rn", "-o", "PATH,UUID"); err == nil {
			uuidCache.udev = parseUUIDList(out)
		} else {
			uuidCache.udev = map[string][]string{}
		}
		uuidCache.at = now
	}
	if devs := uuidCache.udev[uuid]; len(devs) > 0 {
		return append([]string(nil), devs...)
	}
	if t, ok := uuidCache.probed[uuid]; ok && now.Sub(t.at) < 30*time.Minute {
		return append([]string(nil), t.devs...)
	}
	devs := DevicesByUUIDProbe(uuid)
	if uuidCache.probed == nil {
		uuidCache.probed = map[string]probedUUID{}
	}
	uuidCache.probed[uuid] = probedUUID{devs: devs, at: now}
	return devs
}

type probedUUID struct {
	devs []string
	at   time.Time
}

var uuidCache struct {
	sync.Mutex
	udev   map[string][]string
	at     time.Time
	probed map[string]probedUUID
}

// ForgetDevices drops the cached UUID to device lookups (a disk was added,
// removed or replaced, or a filesystem created or destroyed).
func ForgetDevices() {
	uuidCache.Lock()
	uuidCache.udev, uuidCache.probed = nil, nil
	uuidCache.Unlock()
}

// parseUUIDList reads "lsblk -rn -o PATH,UUID" into UUID -> device paths.
func parseUUIDList(out string) map[string][]string {
	m := map[string][]string{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		path := strings.ReplaceAll(f[0], `\x20`, " ")
		m[f[1]] = append(m[f[1]], path)
	}
	return m
}

// DevicesByUUIDProbe asks blkid, which reads every disk: for destructive
// operations right after a change, when udev may lag behind.
func DevicesByUUIDProbe(uuid string) []string {
	if uuid == "" || strings.ContainsAny(uuid, " \n=") {
		return nil
	}
	out, err := sys.Run("blkid", "-c", "/dev/null", "-t", "UUID="+uuid, "-o", "device")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// FindByUUID returns the device path holding a filesystem UUID.
func FindByUUID(uuid string) string {
	out, err := sys.Run("blkid", "-U", uuid)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// Probe returns fstype, uuid and label of a device.
func Probe(dev string) (fstype, uuid, label string) {
	out, _ := sys.Run("blkid", "-o", "export", "-p", dev)
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			continue
		}
		switch k {
		case "TYPE":
			fstype = v
		case "UUID":
			uuid = v
		case "LABEL":
			label = v
		}
	}
	return
}
