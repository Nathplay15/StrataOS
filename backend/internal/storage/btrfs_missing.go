package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

// A Btrfs volume on several disks keeps working when one of them is gone,
// if its profile has a second copy (RAID 1, RAID 10, RAID 1C3…). It then
// refuses to mount unless asked to ("-o degraded"), and the disk is
// replaced with "btrfs replace" onto a new one. This file finds the
// filesystems with a missing device, mounts them degraded, and carries out
// the replacement for the disk replacement wizard (ReplaceOp kind "btrfs").

// BtrfsFS is a Btrfs filesystem as "btrfs filesystem show" sees it, mounted
// or not.
type BtrfsFS struct {
	Label string `json:"label,omitempty"`
	UUID  string `json:"uuid"`
	// Total is the number of devices the filesystem is made of.
	Total   int           `json:"total"`
	Devices []BtrfsDevice `json:"devices"` // present
	// Missing is the number of devices that are not there; MissingIDs
	// their devid when known (a mounted filesystem names them).
	Missing    int   `json:"missing"`
	MissingIDs []int `json:"missingIds,omitempty"`
}

var (
	btrfsShowLabelRe = regexp.MustCompile(`^Label:\s+(?:'(.*)'|none)\s+uuid:\s+([0-9a-fA-F-]+)`)
	btrfsShowTotalRe = regexp.MustCompile(`^Total devices\s+(\d+)`)
	btrfsShowDevRe   = regexp.MustCompile(`^devid\s+(\d+)\s+size\s+(\d+)\s+used\s+(\d+)\s+path\s+(.+)$`)
)

// ParseBtrfsShow reads the output of "btrfs filesystem show --raw".
func ParseBtrfsShow(out string) []BtrfsFS {
	var list []BtrfsFS
	var cur *BtrfsFS
	flush := func() {
		if cur != nil {
			if n := cur.Total - len(cur.Devices); n > cur.Missing {
				cur.Missing = n
			}
			list = append(list, *cur)
			cur = nil
		}
	}
	for _, l := range strings.Split(out, "\n") {
		l = strings.TrimSpace(l)
		if m := btrfsShowLabelRe.FindStringSubmatch(l); m != nil {
			flush()
			cur = &BtrfsFS{Label: m[1], UUID: strings.ToLower(m[2]), Devices: []BtrfsDevice{}}
			continue
		}
		if cur == nil {
			continue
		}
		if m := btrfsShowTotalRe.FindStringSubmatch(l); m != nil {
			cur.Total, _ = strconv.Atoi(m[1])
			continue
		}
		if m := btrfsShowDevRe.FindStringSubmatch(l); m != nil {
			id, _ := strconv.Atoi(m[1])
			path := strings.TrimSpace(m[4])
			// "path  MISSING" (btrfs-progs 6.14), "path <missing disk #2> MISSING"
			// or "path /dev/sdc MISSING".
			if path == "MISSING" || strings.HasSuffix(path, " MISSING") || strings.HasPrefix(path, "<missing") {
				cur.MissingIDs = append(cur.MissingIDs, id)
				continue
			}
			cur.Devices = append(cur.Devices, BtrfsDevice{ID: id, Size: num(m[2]), Used: num(m[3]), Path: path})
		}
	}
	flush()
	for i := range list {
		if len(list[i].MissingIDs) > list[i].Missing {
			list[i].Missing = len(list[i].MissingIDs)
		}
	}
	return list
}

// ListBtrfsFS lists the Btrfs filesystems of the machine, mounted or not.
func ListBtrfsFS() ([]BtrfsFS, error) {
	if !sys.Has("btrfs") {
		return nil, nil
	}
	out, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 30 * time.Second, AllowCodes: []int{1}}, "btrfs", "filesystem", "show", "--raw")
	if err != nil {
		return nil, err
	}
	list := ParseBtrfsShow(out)
	// A mounted filesystem names its missing devices in sysfs even when
	// "show" does not.
	for i := range list {
		if list[i].Missing > 0 && len(list[i].MissingIDs) == 0 {
			list[i].MissingIDs = sysfsMissing(list[i].UUID)
		}
	}
	return list, nil
}

// BtrfsByUUID returns the filesystem uuid, if btrfs knows it.
func BtrfsByUUID(uuid string) (BtrfsFS, bool) {
	list, _ := ListBtrfsFS()
	for _, f := range list {
		if strings.EqualFold(f.UUID, uuid) {
			return f, true
		}
	}
	return BtrfsFS{}, false
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// sysfsMissing reads /sys/fs/btrfs/<uuid>/devinfo/<devid>/missing.
func sysfsMissing(uuid string) []int {
	if !uuidRe.MatchString(uuid) {
		return nil
	}
	var ids []int
	dirs, _ := filepath.Glob(filepath.Join("/sys/fs/btrfs", strings.ToLower(uuid), "devinfo", "*"))
	for _, d := range dirs {
		b, err := os.ReadFile(filepath.Join(d, "missing"))
		if err != nil || strings.TrimSpace(string(b)) != "1" {
			continue
		}
		if id, err := strconv.Atoi(filepath.Base(d)); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

// BtrfsMountpoint returns where the filesystem uuid is mounted ("" if not).
// Every Btrfs mount is listed with its filesystem UUID: "findmnt -S
// UUID=…" resolves the UUID to one device, which during a "btrfs replace"
// (two devices with that UUID) may not be the one the mount names.
func BtrfsMountpoint(uuid string) string {
	if !uuidRe.MatchString(uuid) {
		return ""
	}
	out, err := sys.Run("findmnt", "-n", "-r", "-t", "btrfs", "-o", "TARGET,UUID")
	if err != nil {
		return ""
	}
	return btrfsMountOf(out, uuid)
}

func btrfsMountOf(findmnt, uuid string) string {
	for _, l := range strings.Split(findmnt, "\n") {
		f := strings.Fields(l)
		if len(f) == 2 && strings.EqualFold(f[1], uuid) && (f[0] == MountRoot || strings.HasPrefix(f[0], MountRoot+"/")) {
			return f[0]
		}
	}
	return ""
}

// MountedDegraded says whether a mount point was mounted with -o degraded.
func MountedDegraded(mp string) bool {
	out, err := sys.Run("findmnt", "-n", "-o", "OPTIONS", "--mountpoint", mp)
	if err != nil {
		return false
	}
	for _, o := range strings.Split(strings.TrimSpace(out), ",") {
		if o == "degraded" {
			return true
		}
	}
	return false
}

// BtrfsProfiles returns the data and metadata profiles of a mounted
// filesystem (lower case: single, dup, raid1, raid10, raid1c3…).
func BtrfsProfiles(mp string) (data, meta string) {
	out, err := sys.Run("btrfs", "filesystem", "df", "--raw", mp)
	if err != nil {
		return "", ""
	}
	return parseBtrfsProfiles(out)
}

func parseBtrfsProfiles(out string) (data, meta string) {
	// With chunks of two profiles (written while degraded: "single" next to
	// "RAID1"), the one with redundancy is the one the volume was made with.
	pick := func(cur, p string) string {
		if cur == "" || BtrfsTolerates(p) > BtrfsTolerates(cur) {
			return p
		}
		return cur
	}
	for _, l := range strings.Split(out, "\n") {
		if m := btrfsProfileRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			p := strings.ToLower(m[2])
			if m[1] == "Data" {
				data = pick(data, p)
			} else {
				meta = pick(meta, p)
			}
		}
	}
	return data, meta
}

// BtrfsTolerates is the number of devices a Btrfs profile can lose.
func BtrfsTolerates(profile string) int {
	switch strings.ToLower(profile) {
	case "raid1", "raid10", "raid5":
		return 1
	case "raid1c3", "raid6":
		return 2
	case "raid1c4":
		return 3
	}
	return 0 // single, raid0, dup
}

// BtrfsMountDegraded mounts the filesystem of a volume with one of its
// devices missing. It is not written to fstab: the next boot tries the
// normal mount first.
func BtrfsMountDegraded(uuid, mountpoint string) error {
	if !strings.HasPrefix(mountpoint, MountRoot+"/") {
		return fmt.Errorf("refusing to mount on %s", mountpoint)
	}
	devs := DevicesByUUIDProbe(uuid)
	if len(devs) == 0 {
		return fmt.Errorf("no disk of this volume is detected")
	}
	if err := ValidateDevice(devs[0]); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	if IsMountpoint(mountpoint) {
		return nil
	}
	if err := os.MkdirAll(mountpoint, 0o755); err != nil {
		return err
	}
	// Forget devices that are gone, so the kernel does not wait for them.
	_, _ = sys.Run("btrfs", "device", "scan")
	_, err := sys.Run("mount", "-t", "btrfs", "-o", "degraded,noatime", "--", devs[0], mountpoint)
	return err
}

// btrfsGroups describes the Btrfs filesystems on several devices for the
// replacement wizard: a group per filesystem, its present devices and its
// missing ones. A filesystem that is not mounted cannot be repaired: it
// must be mounted degraded first.
func btrfsGroups(disks []BlockDevice) []ReplaceGroup {
	list, err := ListBtrfsFS()
	if err != nil {
		return nil
	}
	var out []ReplaceGroup
	for _, f := range list {
		if f.Total < 2 {
			continue
		}
		mp := BtrfsMountpoint(f.UUID)
		g := ReplaceGroup{ID: "btrfs:" + f.UUID, Kind: "btrfs", Name: firstOf(f.Label, f.UUID), Device: mp}
		if mp != "" {
			data, meta := BtrfsProfiles(mp)
			g.Level = data
			g.Tolerates = min(BtrfsTolerates(data), BtrfsTolerates(meta))
			if s, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{1}}, "btrfs", "replace", "status", "-1", mp); strings.Contains(s, "% done") {
				g.Rebuilding = true
				g.Progress = parseReplaceProgress(s)
			}
		} else {
			g.Unsupported = "The volume is not mounted: mount it in degraded mode first (Storage Manager → Volumes), then replace the missing disk."
		}
		for _, d := range f.Devices {
			m := memberOf(d.Path, disks)
			m.Size, m.State = d.Size, "active"
			m.Detail = "devid " + strconv.Itoa(d.ID)
			gone := false
			for _, id := range f.MissingIDs {
				gone = gone || id == d.ID
			}
			if gone {
				m.State = "missing"
			}
			g.Members = append(g.Members, m)
		}
		for i := 0; i < f.Missing; i++ {
			m := ReplaceMember{State: "missing"}
			if i < len(f.MissingIDs) {
				m.Name = strconv.Itoa(f.MissingIDs[i]) // the devid "btrfs replace" takes
				m.Detail = "devid " + m.Name
			}
			g.Members = append(g.Members, m)
		}
		out = append(out, g)
	}
	return out
}

var replacePctRe = regexp.MustCompile(`([0-9.]+)% done`)

func parseReplaceProgress(s string) float64 {
	if m := replacePctRe.FindStringSubmatch(s); m != nil {
		f, _ := strconv.ParseFloat(m[1], 64)
		return f
	}
	return 0
}

// btrfsDevidRe: a devid, as "btrfs replace" takes for a missing device.
var btrfsDevidRe = regexp.MustCompile(`^[0-9]{1,6}$`)

func (o ReplaceOp) btrfsMount() (string, error) {
	if !uuidRe.MatchString(o.Group) {
		return "", fmt.Errorf("invalid Btrfs filesystem %q", o.Group)
	}
	mp := BtrfsMountpoint(o.Group)
	if mp == "" {
		return "", fmt.Errorf("the volume is not mounted: mount it in degraded mode first")
	}
	return mp, nil
}

func (o ReplaceOp) btrfsStart(ctx context.Context, logf func(string, ...any), newDev validatedDevice, wipeNew func() error) error {
	mp, err := o.btrfsMount()
	if err != nil {
		return err
	}
	src := o.Old
	if !btrfsDevidRe.MatchString(src) {
		if err := ValidateDevice(src); err != nil {
			return err
		}
		if resolve(src) == newDev.Path {
			return fmt.Errorf("the new disk must differ from the device it replaces")
		}
	}
	// The replaced device must belong to this filesystem, and the new
	// disk must be at least as large, before anything is erased.
	if info, err := BtrfsDetail(mp); err == nil {
		found := false
		for _, d := range info.Devices {
			if btrfsDevidRe.MatchString(src) && strconv.Itoa(d.ID) == src ||
				!btrfsDevidRe.MatchString(src) && resolve(d.Path) == resolve(src) {
				found = true
				if d.Size > 0 && newDev.Dev.Size < d.Size {
					return fmt.Errorf("the new disk %s is too small to replace %s", newDev.Path, src)
				}
			}
			if resolve(d.Path) == newDev.Path {
				return fmt.Errorf("the new disk %s is already a device of this volume", newDev.Path)
			}
		}
		if !found && !btrfsDevidRe.MatchString(src) {
			return fmt.Errorf("%s is not a device of this volume", src)
		}
	}
	if err := wipeNew(); err != nil {
		return err
	}
	// -r: read from the other copies when the old disk is still there but
	// failing; -f: the new disk was just erased. Runs in the background.
	logf("btrfs replace start %s %s %s", src, o.New, mp)
	_, err = sys.RunOpts(ctx, sys.Opts{Timeout: 5 * time.Minute}, "btrfs", "replace", "start", "-r", "-f", src, o.New, mp)
	return err
}

func (o ReplaceOp) btrfsPoll() (ReplaceStatus, error) {
	var st ReplaceStatus
	mp, err := o.btrfsMount()
	if err != nil {
		return st, err
	}
	out, err := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{1}}, "btrfs", "replace", "status", "-1", mp)
	if err != nil {
		return st, err
	}
	s := strings.TrimSpace(out)
	switch {
	case strings.Contains(s, "% done"):
		st.Progress = parseReplaceProgress(s)
	case strings.HasPrefix(s, "Started on") && strings.Contains(s, "finished on"):
		st.Done, st.Progress = true, 100
	case strings.Contains(s, "canceled"), strings.Contains(s, "cancelled"):
		return st, fmt.Errorf("the replacement was cancelled: %s", s)
	case strings.Contains(s, "Never started"):
		st.Waiting = true
	default:
		st.Waiting = true
	}
	if strings.Contains(s, "write errs") && !strings.Contains(s, " 0 write errs") {
		st.Warning = "the copy reported write errors: run a scrub and check the disks"
	}
	return st, nil
}

// BtrfsBalanceRunning says whether a balance runs on a mounted filesystem.
func BtrfsBalanceRunning(mp string) bool {
	// "btrfs balance status" exits 1 while a balance runs, 0 when none does.
	_, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 30 * time.Second}, "btrfs", "balance", "status", mp)
	var ce *sys.CmdError
	return errors.As(err, &ce) && ce.Code == 1
}

// BtrfsSoftBalance rewrites in the given profiles the chunks that are not
// in them yet ("soft": chunks already right are left alone), such as the
// single chunks written while a disk was missing.
func BtrfsSoftBalance(ctx context.Context, mp, data, meta string, logf func(string, ...any)) error {
	if err := checkBtrfsMount(mp); err != nil {
		return err
	}
	if _, ok := btrfsProfiles[data]; !ok {
		return fmt.Errorf("unknown profile %s", data)
	}
	if _, ok := btrfsProfiles[meta]; !ok {
		return fmt.Errorf("unknown profile %s", meta)
	}
	logf("btrfs balance start -dconvert=%s,soft -mconvert=%s,soft %s", data, meta, mp)
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 24 * time.Hour}, "btrfs", "balance", "start", "-dconvert="+data+",soft", "-mconvert="+meta+",soft", mp)
	return err
}

// BtrfsScrubWait reads the whole filesystem and repairs from the good copy
// every block whose checksum does not match, waiting for the end: a disk
// that comes back after a degraded period holds stale copies of what was
// rewritten meanwhile.
func BtrfsScrubWait(ctx context.Context, mp string, logf func(string, ...any)) error {
	if err := checkBtrfsMount(mp); err != nil {
		return err
	}
	logf("btrfs scrub start -B %s", mp)
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 48 * time.Hour}, "btrfs", "scrub", "start", "-B", mp)
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.TrimSpace(l) != "" {
			logf("%s", strings.TrimSpace(l))
		}
	}
	return err
}

// btrfsFinish rewrites in the volume's profile what was written while a
// disk was missing (single chunks), and gives the volume the whole new
// disk when it is larger.
func (o ReplaceOp) btrfsFinish(logf func(string, ...any)) error {
	mp, err := o.btrfsMount()
	if err != nil {
		return err
	}
	if f, ok := BtrfsByUUID(o.Group); ok {
		for _, d := range f.Devices {
			if sameDev(d.Path, o.New) {
				logf("btrfs filesystem resize %d:max %s", d.ID, mp)
				_, _ = sys.Run("btrfs", "filesystem", "resize", strconv.Itoa(d.ID)+":max", mp)
			}
		}
	}
	data, meta := BtrfsProfiles(mp)
	if BtrfsTolerates(data) > 0 {
		logf("btrfs balance start -dconvert=%s,soft -mconvert=%s,soft %s", data, meta, mp)
		if _, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 24 * time.Hour}, "btrfs", "balance", "start", "-dconvert="+data+",soft", "-mconvert="+meta+",soft", mp); err != nil {
			logf("Warning: the balance did not finish: %v", err)
		}
	}
	return nil
}
