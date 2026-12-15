package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

type ZPool struct {
	Name   string `json:"name"`
	Size   int64  `json:"size"`
	Alloc  int64  `json:"alloc"`
	Free   int64  `json:"free"`
	Frag   string `json:"fragmentation"`
	Cap    string `json:"capacity"`
	Dedup  string `json:"dedup"`
	Health string `json:"health"`
	Status string `json:"status,omitempty"` // raw `zpool status` text
	// Problems lists leaf devices that are not ONLINE (to offer a replacement).
	Problems []ZProblem `json:"problems,omitempty"`
	// Scan is the scrub or resilver running now (nil when none).
	Scan     *ZScanInfo `json:"scan,omitempty"`
	Datasets []ZDataset `json:"datasets,omitempty"`
}

// ZScanInfo is a running scrub or resilver ("Rebuilding x %" for a resilver).
type ZScanInfo struct {
	Kind     string  `json:"kind"` // scrub | resilver
	Progress float64 `json:"progress"`
	ETA      int64   `json:"eta,omitempty"` // seconds left, 0 when unknown
}

type ZProblem struct {
	Device string `json:"device"` // name or GUID as zpool reports it
	State  string `json:"state"`
	Was    string `json:"was,omitempty"`
}

// parseProblems extracts non-ONLINE leaf vdevs from `zpool status -P` output.
func parseProblems(status string) []ZProblem {
	var out []ZProblem
	inConfig := false
	for _, l := range strings.Split(status, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "NAME") && strings.Contains(t, "STATE") {
			inConfig = true
			continue
		}
		if !inConfig || t == "" {
			if strings.HasPrefix(t, "errors:") {
				inConfig = false
			}
			continue
		}
		f := strings.Fields(t)
		if len(f) < 2 {
			continue
		}
		name, state := f[0], f[1]
		leaf := strings.HasPrefix(name, "/dev/") || isDigits(name)
		if !leaf || state == "ONLINE" || state == "AVAIL" || state == "INUSE" {
			continue
		}
		p := ZProblem{Device: name, State: state}
		if i := strings.Index(t, "was "); i >= 0 {
			p.Was = strings.TrimSpace(t[i+4:])
		}
		out = append(out, p)
	}
	return out
}

func isDigits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

type ZDataset struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Used        int64  `json:"used"`
	Avail       int64  `json:"avail"`
	Refer       int64  `json:"refer"`
	Mountpoint  string `json:"mountpoint"`
	Compression string `json:"compression"`
	Quota       int64  `json:"quota"`
	Creation    int64  `json:"creation,omitempty"`
	LockedUntil int64  `json:"lockedUntil,omitempty"` // snapshots: not deletable before (Unix)
}

// ZFSBroken reports ZFS tools installed without a loadable kernel module, which
// typically happens after a kernel upgrade without matching headers.
func ZFSBroken() bool {
	return sys.Has("zpool") && !ZFSAvailable()
}

// ZFSAvailable reports whether the ZFS tools and kernel module are usable.
func ZFSAvailable() bool {
	if !sys.Has("zpool") {
		return false
	}
	if _, err := os.Stat("/sys/module/zfs"); err != nil {
		_, _ = sys.Run("modprobe", "zfs")
		_, err = os.Stat("/sys/module/zfs")
		return err == nil
	}
	return true
}

func tabRows(out string) [][]string {
	var rows [][]string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		if l == "" {
			continue
		}
		rows = append(rows, strings.Split(l, "\t"))
	}
	return rows
}

func ListZPools(withDetail bool) ([]ZPool, error) {
	if !ZFSAvailable() {
		return []ZPool{}, nil
	}
	out, err := sys.Run("zpool", "list", "-Hp", "-o", "name,size,alloc,free,frag,cap,dedup,health")
	if err != nil {
		return nil, err
	}
	pools := []ZPool{}
	for _, f := range tabRows(out) {
		if len(f) < 8 {
			continue
		}
		p := ZPool{Name: f[0], Size: num(f[1]), Alloc: num(f[2]), Free: num(f[3]), Frag: f[4], Cap: f[5], Dedup: f[6], Health: f[7]}
		if withDetail {
			p.Status, _ = sys.Run("zpool", "status", "-P", p.Name)
			p.Problems = parseProblems(p.Status)
			if z := ParseZScan(p.Status); z.Running {
				pct, eta := ParseZScanProgress(p.Status)
				p.Scan = &ZScanInfo{Kind: z.Kind, Progress: pct, ETA: eta}
			}
			p.Datasets, _ = ListZDatasets(p.Name, "filesystem,volume")
		}
		pools = append(pools, p)
	}
	return pools, nil
}

func ListZDatasets(pool, types string) ([]ZDataset, error) {
	args := []string{"list", "-Hp", "-t", types, "-o", "name,type,used,avail,refer,mountpoint,compression,quota,creation"}
	if pool != "" {
		if err := validDS(pool); err != nil {
			return nil, err
		}
		args = append(args, "-r", pool)
	}
	out, err := sys.Run("zfs", args...)
	if err != nil {
		return nil, err
	}
	ds := []ZDataset{}
	for _, f := range tabRows(out) {
		if len(f) < 9 {
			continue
		}
		ds = append(ds, ZDataset{Name: f[0], Type: f[1], Used: num(f[2]), Avail: num(f[3]), Refer: num(f[4]), Mountpoint: f[5], Compression: f[6], Quota: num(f[7]), Creation: num(f[8])})
	}
	return ds, nil
}

type VDev struct {
	Type  string   `json:"type"` // stripe | mirror | raidz1 | raidz2 | raidz3
	Disks []string `json:"disks"`
}

type CreatePoolReq struct {
	Name        string   `json:"name"`
	VDevs       []VDev   `json:"vdevs"`
	Cache       []string `json:"cache"`
	Log         []string `json:"log"`
	Spares      []string `json:"spares"`
	Compression string   `json:"compression"` // lz4 | zstd | off
	Ashift      int      `json:"ashift"`
	Encryption  bool     `json:"encryption"`
	Passphrase  string   `json:"passphrase,omitempty"`
}

var vdevMin = map[string]int{"stripe": 1, "mirror": 2, "raidz1": 2, "raidz2": 3, "raidz3": 4}

var reservedPool = map[string]bool{"mirror": true, "raidz": true, "raidz1": true, "raidz2": true, "raidz3": true, "spare": true, "log": true, "cache": true, "draid": true}

// validateCreateZPoolParams checks every parameter that zpool would
// otherwise reject after the member disks have been wiped, and returns
// the effective ashift and compression.
func validateCreateZPoolParams(r CreatePoolReq) (ashift int, comp string, err error) {
	if err := ValidName(r.Name); err != nil {
		return 0, "", err
	}
	if reservedPool[r.Name] || strings.HasPrefix(r.Name, "c") && len(r.Name) > 1 && r.Name[1] >= '0' && r.Name[1] <= '9' {
		return 0, "", fmt.Errorf("%s is a reserved ZFS pool name", r.Name)
	}
	if len(r.VDevs) == 0 {
		return 0, "", fmt.Errorf("at least one vdev is required")
	}
	ashift = r.Ashift
	if ashift == 0 {
		ashift = 12
	}
	if ashift < 9 || ashift > 16 {
		return 0, "", fmt.Errorf("invalid ashift %d (between 9 and 16)", r.Ashift)
	}
	comp = r.Compression
	if comp == "" {
		comp = "lz4"
	}
	if comp != "lz4" && comp != "zstd" && comp != "off" && comp != "gzip" {
		return 0, "", fmt.Errorf("unsupported compression %q", comp)
	}
	if r.Encryption && len(r.Passphrase) < 8 {
		return 0, "", fmt.Errorf("the encryption passphrase must be at least 8 characters")
	}
	for _, v := range r.VDevs {
		min, ok := vdevMin[v.Type]
		if !ok {
			return 0, "", fmt.Errorf("unknown vdev type %q", v.Type)
		}
		if len(v.Disks) < min {
			return 0, "", fmt.Errorf("%s vdev needs at least %d disks", v.Type, min)
		}
	}
	return ashift, comp, nil
}

// zpoolExists reports whether an imported pool exists.
func zpoolExists(name string) (bool, error) {
	pools, err := ListZPools(false)
	if err != nil {
		return false, err
	}
	for _, p := range pools {
		if p.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// CreateZPool creates a pool, erasing its disks. Parameters, the pool
// name and every disk are validated under Lock before the first disk is
// wiped, and zpool gets canonical (by-id when available) paths.
func CreateZPool(ctx context.Context, r CreatePoolReq, logf func(string, ...any)) error {
	if !ZFSAvailable() {
		return fmt.Errorf("ZFS is not installed")
	}
	ashift, comp, err := validateCreateZPoolParams(r)
	if err != nil {
		return err
	}
	var all []string
	for _, v := range r.VDevs {
		all = append(all, v.Disks...)
	}
	all = append(all, r.Cache...)
	all = append(all, r.Log...)
	all = append(all, r.Spares...)
	Lock.Lock()
	defer Lock.Unlock()
	exists, err := zpoolExists(r.Name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("pool %s already exists", r.Name)
	}
	if IsMountpoint(filepath.Join(MountRoot, r.Name)) {
		return fmt.Errorf("a volume is already mounted at %s", filepath.Join(MountRoot, r.Name))
	}
	vs, inv, err := validateMode(all, deviceFreeDisk, false)
	if err != nil {
		return err
	}
	// Canonical paths in the same order as all: vdevs, cache, log, spares.
	canonical := canonicalPaths(vs)
	next := 0
	take := func(n int) []string {
		out := canonical[next : next+n]
		next += n
		return out
	}
	args := []string{"create", "-f", "-m", filepath.Join(MountRoot, r.Name),
		"-o", fmt.Sprintf("ashift=%d", ashift), "-O", "acltype=posixacl", "-O", "xattr=sa", "-O", "atime=off",
		"-O", "compression=" + comp}
	if r.Encryption {
		args = append(args, "-O", "encryption=aes-256-gcm", "-O", "keyformat=passphrase", "-O", "keylocation=prompt")
	}
	args = append(args, r.Name)
	for _, v := range r.VDevs {
		disks := take(len(v.Disks))
		if v.Type != "stripe" {
			args = append(args, v.Type)
		}
		args = append(args, disks...)
	}
	for _, sec := range []struct {
		kw    string
		disks []string
	}{{"cache", r.Cache}, {"log", r.Log}, {"spare", r.Spares}} {
		if len(sec.disks) > 0 {
			args = append(args, sec.kw)
			args = append(args, take(len(sec.disks))...)
		}
	}
	for _, d := range vs {
		logf("Wiping %s", d.Path)
		if err := Wipe(d.Path); err != nil {
			return err
		}
	}
	for _, d := range vs {
		if err := inv.checkIdentity(d); err != nil {
			return err
		}
	}
	// Use stable by-id paths when they exist so the pool survives device renaming.
	for i, a := range args {
		if strings.HasPrefix(a, "/dev/") {
			args[i] = byID(a)
		}
	}
	logf("zpool %s", strings.Join(args, " "))
	stdin := ""
	if r.Encryption {
		stdin = r.Passphrase + "\n" + r.Passphrase + "\n"
	}
	_, err = sys.RunOpts(ctx, sys.Opts{Stdin: stdin, Timeout: 10 * time.Minute}, "zpool", args...)
	return err
}

func byID(dev string) string {
	entries, err := os.ReadDir("/dev/disk/by-id")
	if err != nil {
		return dev
	}
	real := resolve(dev)
	best := ""
	for _, e := range entries {
		n := e.Name()
		if strings.Contains(n, "-part") {
			continue
		}
		if resolve(filepath.Join("/dev/disk/by-id", n)) == real {
			// Prefer ata-/nvme-/scsi- names over wwn- names.
			if best == "" || strings.HasPrefix(best, "wwn-") {
				best = n
			}
		}
	}
	if best == "" {
		return dev
	}
	return filepath.Join("/dev/disk/by-id", best)
}

var vdevNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:\-]{0,254}$`)

// validVdev accepts the ways zpool names an existing leaf vdev: a device path, a
// GUID, or a short name such as "sdb" or an /dev/disk/by-id entry. A leading "-"
// would be parsed by zpool as an option.
func validVdev(d string) error {
	if devNameRe.MatchString(d) || vdevNameRe.MatchString(d) {
		return nil
	}
	return fmt.Errorf("invalid device %q", d)
}

var dsNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_\-.:/]{0,200}$`)

// ValidDS validates a ZFS dataset or snapshot name.
func ValidDS(n string) error { return validDS(n) }

// validDS accepts a dataset name, or a snapshot name "dataset@snap".
func validDS(n string) error {
	ds, snap, isSnap := strings.Cut(n, "@")
	if !dsNameRe.MatchString(ds) || strings.Contains(ds, "..") || strings.HasSuffix(ds, "/") ||
		(isSnap && !snapRe.MatchString(snap)) {
		return fmt.Errorf("invalid dataset name %q", n)
	}
	return nil
}

var snapRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_\-.:]{0,200}$`)

func DestroyZPool(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	if ZFSPoolHasLocks(name) {
		return fmt.Errorf("pool %s holds locked snapshots: it cannot be destroyed before they expire", name)
	}
	_, err := sys.Run("zpool", "destroy", "-f", name)
	return err
}

// leafMatches reports whether leaf l is the device named device, as
// zpool status lists it: a device path (aliases resolve), a short name,
// or the GUID of a missing device.
func leafMatches(l ZLeaf, device string) bool {
	return l.Name == device || l.Was == device ||
		(strings.HasPrefix(l.Name, "/dev/") && resolve(l.Name) == resolve(device)) ||
		(!strings.Contains(device, "/") && filepath.Base(l.Name) == device)
}

// zpoolLeafExists reports whether device names a leaf vdev of pool.
func zpoolLeafExists(pool, device string) (bool, error) {
	status, err := sys.Run("zpool", "status", "-P", pool)
	if err != nil {
		return false, err
	}
	for _, v := range ParseZTopology(status) {
		for _, l := range v.Leaves {
			if leafMatches(l, device) {
				return true, nil
			}
		}
	}
	return false, nil
}

// zfsReplaceNeedSize is the smallest size a disk replacing device may
// have: the size of the device itself when it is present, else of the
// smallest present leaf of its vdev (the vdev cannot grow past it, and
// zpool replace refuses anything smaller). 0 when neither is known (a
// missing single-disk vdev): zpool then decides, as before.
func zfsReplaceNeedSize(topology []ZVdev, device string, disks []BlockDevice) int64 {
	for _, v := range topology {
		found := false
		var need int64
		for _, l := range v.Leaves {
			size := memberOf(l.Name, disks).Size
			if leafMatches(l, device) {
				found = true
				if size > 0 {
					return size
				}
			}
			if size > 0 && (need == 0 || size < need) {
				need = size
			}
		}
		if found {
			return need
		}
	}
	return 0
}

// checkZFSReplaceSize refuses, before the new disk is erased, a disk too
// small to replace device in pool: zpool replace would only say so
// after the wipe.
func checkZFSReplaceSize(pool, device, newPath string, newSize int64) error {
	status, err := sys.Run("zpool", "status", "-P", pool)
	if err != nil {
		return err
	}
	disks, err := ListDisks()
	if err != nil {
		return fmt.Errorf("cannot check the size needed to replace %s in %s, refusing to erase %s: %w", device, pool, newPath, err)
	}
	if need := zfsReplaceNeedSize(ParseZTopology(status), device, disks); need > 0 && newSize < need {
		return fmt.Errorf("the new disk %s is too small to replace %s in %s (it must be at least as large)", newPath, device, pool)
	}
	return nil
}

// ZPoolAction runs scrub, scrub-stop, export, clear, or attaches/replaces devices.
// For the actions that erase a new disk, the pool, the replaced vdev and
// the new disk are all validated under Lock before the erasure.
func ZPoolAction(name, action, device, newDevice string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	var err error
	switch action {
	case "scrub":
		_, err = sys.Run("zpool", "scrub", name)
	case "scrub-stop":
		_, err = sys.Run("zpool", "scrub", "-s", name)
	case "clear":
		_, err = sys.Run("zpool", "clear", name)
	case "export":
		_, err = sys.Run("zpool", "export", name)
	case "trim":
		_, err = sys.Run("zpool", "trim", name)
	case "add-spare", "add-cache", "add-log":
		exists, err := zpoolExists(name)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("pool %s not found", name)
		}
		vs, inv, err := validateMode([]string{device}, deviceFreeDisk, false)
		if err != nil {
			return err
		}
		if err := Wipe(vs[0].Path); err != nil {
			return err
		}
		if err := inv.checkIdentity(vs[0]); err != nil {
			return err
		}
		kw := strings.TrimPrefix(action, "add-")
		_, err = sys.Run("zpool", "add", "-f", name, kw, byID(vs[0].Path))
	case "replace":
		if err := validVdev(device); err != nil {
			return err
		}
		exists, err := zpoolExists(name)
		if err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("pool %s not found", name)
		}
		leaf, err := zpoolLeafExists(name, device)
		if err != nil {
			return err
		}
		if !leaf {
			return fmt.Errorf("%s is not a device of pool %s", device, name)
		}
		vs, inv, err := validateMode([]string{newDevice}, deviceFreeDisk, false)
		if err != nil {
			return err
		}
		if strings.HasPrefix(device, "/dev/") && resolve(device) == vs[0].Path {
			return fmt.Errorf("the new disk must differ from the device it replaces")
		}
		if err := checkZFSReplaceSize(name, device, vs[0].Path, vs[0].Dev.Size); err != nil {
			return err
		}
		if err := Wipe(vs[0].Path); err != nil {
			return err
		}
		if err := inv.checkIdentity(vs[0]); err != nil {
			return err
		}
		_, err = sys.Run("zpool", "replace", "-f", name, device, byID(vs[0].Path))
	case "offline", "online":
		if err := validVdev(device); err != nil {
			return err
		}
		_, err = sys.Run("zpool", action, name, device)
	default:
		return fmt.Errorf("unknown action %q", action)
	}
	return err
}

type ImportablePool struct {
	Name  string `json:"name"`
	ID    string `json:"id"`
	State string `json:"state"`
}

func ListImportable() ([]ImportablePool, error) {
	if !ZFSAvailable() {
		return []ImportablePool{}, nil
	}
	out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{1}}, "zpool", "import")
	pools := []ImportablePool{}
	var cur *ImportablePool
	for _, l := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(l), ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch k {
		case "pool":
			if cur != nil {
				pools = append(pools, *cur)
			}
			cur = &ImportablePool{Name: v}
		case "id":
			if cur != nil {
				cur.ID = v
			}
		case "state":
			if cur != nil {
				cur.State = v
			}
		}
	}
	if cur != nil {
		pools = append(pools, *cur)
	}
	return pools, nil
}

func ImportZPool(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	_, err := sys.Run("zpool", "import", "-f", name)
	return err
}

type CreateDatasetReq struct {
	Name        string `json:"name"` // full name, e.g. tank/media
	Compression string `json:"compression"`
	Quota       int64  `json:"quota"`
	RecordSize  string `json:"recordSize"`
	Volume      bool   `json:"volume"` // create a zvol
	VolSize     int64  `json:"volSize"`
	Sparse      bool   `json:"sparse,omitempty"` // zvol without reservation (thin)
}

func CreateDataset(r CreateDatasetReq) error {
	if err := validDS(r.Name); err != nil {
		return err
	}
	args := []string{"create", "-p"}
	if r.Compression != "" {
		args = append(args, "-o", "compression="+r.Compression)
	}
	if r.Volume {
		if r.VolSize <= 0 {
			return fmt.Errorf("a zvol needs a size")
		}
		if r.Sparse {
			args = append(args, "-s")
		}
		args = append(args, "-V", fmt.Sprintf("%d", r.VolSize))
	} else {
		if r.Quota > 0 {
			args = append(args, "-o", fmt.Sprintf("quota=%d", r.Quota))
		}
		if r.RecordSize != "" {
			args = append(args, "-o", "recordsize="+r.RecordSize)
		}
	}
	_, err := sys.Run("zfs", append(args, r.Name)...)
	return err
}

func SetDatasetProps(name string, props map[string]string) error {
	if err := validDS(name); err != nil {
		return err
	}
	allowed := map[string]bool{"compression": true, "quota": true, "refquota": true, "reservation": true, "recordsize": true, "atime": true, "sync": true, "dedup": true, "readonly": true}
	for k, v := range props {
		if !allowed[k] || strings.ContainsAny(v, " \t\n") {
			return fmt.Errorf("property %s cannot be set", k)
		}
		if _, err := sys.Run("zfs", "set", k+"="+v, name); err != nil {
			return err
		}
	}
	return nil
}

func DestroyDataset(name string, recursive bool) error {
	if err := validDS(name); err != nil {
		return err
	}
	if !strings.Contains(name, "/") && !strings.Contains(name, "@") {
		return fmt.Errorf("use pool deletion to destroy a pool's root dataset")
	}
	if strings.Contains(name, "@") {
		if err := unlockZFSIfExpired(name, recursive); err != nil {
			return err
		}
	} else if ZFSPoolHasLocks(name) {
		return fmt.Errorf("%s holds locked snapshots: it cannot be destroyed before they expire", name)
	}
	args := []string{"destroy"}
	if recursive {
		args = append(args, "-r")
	}
	_, err := sys.Run("zfs", append(args, name)...)
	return err
}

func Snapshot(dataset, name string, recursive bool) error {
	if err := validDS(dataset); err != nil {
		return err
	}
	if name == "" {
		name = "strata-" + time.Now().Format("2006-01-02_15-04-05")
	}
	if err := validDS(name); err != nil || strings.Contains(name, "/") {
		return fmt.Errorf("invalid snapshot name")
	}
	args := []string{"snapshot"}
	if recursive {
		args = append(args, "-r")
	}
	_, err := sys.Run("zfs", append(args, dataset+"@"+name)...)
	return err
}

type ZSnapshot struct {
	Name     string
	Creation time.Time
}

// SnapshotsOf lists the direct snapshots of a dataset.
func SnapshotsOf(dataset string) ([]ZSnapshot, error) {
	if err := validDS(dataset); err != nil {
		return nil, err
	}
	out, err := sys.Run("zfs", "list", "-Hp", "-t", "snapshot", "-d", "1", "-o", "name,creation", dataset)
	if err != nil {
		return nil, err
	}
	var snaps []ZSnapshot
	for _, f := range tabRows(out) {
		if len(f) < 2 {
			continue
		}
		snaps = append(snaps, ZSnapshot{Name: f[0], Creation: time.Unix(num(f[1]), 0)})
	}
	return snaps, nil
}

func Rollback(snapshot string) error {
	if err := validDS(snapshot); err != nil || !strings.Contains(snapshot, "@") {
		return fmt.Errorf("invalid snapshot")
	}
	_, err := sys.Run("zfs", "rollback", "-r", snapshot)
	return err
}

// MarkLocks fills LockedUntil of the snapshots in list (one zfs call).
func MarkLocks(list []ZDataset) []ZDataset {
	out, err := sys.Run("zfs", "get", "-Hp", "-t", "snapshot", "-o", "name,value", "strata:lockuntil")
	if err != nil {
		return list
	}
	m := map[string]int64{}
	for _, f := range tabRows(out) {
		if len(f) >= 2 {
			if n, err := strconv.ParseInt(f[1], 10, 64); err == nil && time.Now().Before(time.Unix(n, 0)) {
				m[f[0]] = n
			}
		}
	}
	for i := range list {
		list[i].LockedUntil = m[list[i].Name]
	}
	return list
}

// ZScan is the scrub or resilver state of a pool (the "scan:" line of zpool status).
type ZScan struct {
	Kind     string // scrub | resilver | "" (never scanned)
	Running  bool   // in progress (or paused)
	Canceled bool
	Errors   int // errors found by the last completed scan
}

var zscanDoneRe = regexp.MustCompile(`^(scrub repaired|resilvered) .* with (\d+) errors`)

// ParseZScan reads the scan state from `zpool status` output.
func ParseZScan(status string) ZScan {
	for _, l := range strings.Split(status, "\n") {
		l = strings.TrimSpace(l)
		if !strings.HasPrefix(l, "scan:") {
			continue
		}
		l = strings.TrimSpace(strings.TrimPrefix(l, "scan:"))
		var z ZScan
		switch {
		case strings.HasPrefix(l, "scrub"):
			z.Kind = "scrub"
		case strings.HasPrefix(l, "resilver"):
			z.Kind = "resilver"
		default:
			return ZScan{}
		}
		switch {
		case strings.Contains(l, "in progress since"), strings.Contains(l, "paused since"):
			z.Running = true
		case strings.Contains(l, "canceled"), strings.Contains(l, "cancelled"):
			z.Canceled = true
		default:
			if m := zscanDoneRe.FindStringSubmatch(l); m != nil {
				z.Errors, _ = strconv.Atoi(m[2])
			}
		}
		return z
	}
	return ZScan{}
}

// ZPoolScan returns the scrub or resilver state of a pool.
func ZPoolScan(pool string) (ZScan, error) {
	if err := validDS(pool); err != nil {
		return ZScan{}, err
	}
	out, err := sys.Run("zpool", "status", pool)
	if err != nil {
		return ZScan{}, err
	}
	return ParseZScan(out), nil
}
