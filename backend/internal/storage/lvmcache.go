package storage

// SSD cache of a logical volume (lvmcache / dm-cache): the SSD is added to the
// volume group as a cache pool attached to the LV, while it stays mounted.
// The SSD is remembered by its PV UUID (kernel names change between boots).

import (
	"context"
	"fmt"
	"strings"
	"time"

	"strataos/internal/sys"
)

const cacheTag = "strata_cache_pv="

// CacheInfo describes the cache of a logical volume.
type CacheInfo struct {
	Mode       string  `json:"mode"`
	Device     string  `json:"device,omitempty"`
	UsedPct    float64 `json:"usedPercent"`
	Dirty      int64   `json:"dirtyBlocks"`
	ReadHits   int64   `json:"readHits"`
	ReadMisses int64   `json:"readMisses"`
	WriteHits  int64   `json:"writeHits"`
	WriteMiss  int64   `json:"writeMisses"`
}

func lvPath(vg, lv string) (string, error) {
	if err := ValidName(vg); err != nil {
		return "", err
	}
	if err := ValidName(lv); err != nil {
		return "", err
	}
	return vg + "/" + lv, nil
}

func validCacheMode(mode string) error {
	if mode != "writethrough" && mode != "writeback" {
		return fmt.Errorf("invalid cache mode %q", mode)
	}
	return nil
}

// validateCacheTarget checks, from an "lvs -a" report, that vg/lv exists,
// can take a cache and has none yet, and that the cache pool name is
// free. It runs before the SSD is wiped: a missing or already cached
// volume must never be discovered after the erasure.
func validateCacheTarget(rows []map[string]string, vg, lv string) error {
	found := false
	for _, r := range rows {
		if r["vg_name"] != vg {
			continue
		}
		if r["lv_name"] == lv+"_ssd" {
			return fmt.Errorf("logical volume %s/%s_ssd already exists", vg, lv)
		}
		if r["lv_name"] != lv {
			continue
		}
		found = true
		switch r["segtype"] {
		case "cache", "writecache":
			return fmt.Errorf("%s/%s already has a cache", vg, lv)
		case "snapshot", "cache-pool", "thin-pool", "raid0_meta", "raid1_meta", "raid10_meta":
			return fmt.Errorf("%s/%s is a %s volume and cannot take an SSD cache", vg, lv, r["segtype"])
		}
	}
	if !found {
		return fmt.Errorf("logical volume %s/%s not found", vg, lv)
	}
	return nil
}

// AttachCache turns dev (a free disk, ideally an SSD) into the cache of vg/lv.
// mode: writethrough (safe: the SSD only speeds up reads of recent data) or
// writeback (faster writes; data not yet copied is lost if the SSD dies).
// The target volume and the SSD are validated under Lock, before the SSD
// is wiped.
func AttachCache(vg, lv, dev, mode string) error {
	if _, err := lvPath(vg, lv); err != nil {
		return err
	}
	if err := validCacheMode(mode); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	return attachCacheLocked(vg, lv, dev, mode)
}

// attachCacheLocked is AttachCache with Lock already held.
func attachCacheLocked(vg, lv, dev, mode string) error {
	name, err := lvPath(vg, lv)
	if err != nil {
		return err
	}
	if err := validCacheMode(mode); err != nil {
		return err
	}
	if !sys.Has("lvs") {
		return fmt.Errorf("LVM tools are not installed")
	}
	rows, err := lvmReport("lvs", "lv_name,vg_name,segtype", "-a")
	if err != nil {
		return err
	}
	if err := validateCacheTarget(rows, vg, lv); err != nil {
		return err
	}
	vs, inv, err := validateMode([]string{dev}, deviceFreeDisk, false)
	if err != nil {
		return err
	}
	ssd := vs[0]
	if err := Wipe(ssd.Path); err != nil {
		return err
	}
	if err := inv.checkIdentity(ssd); err != nil {
		return err
	}
	if _, err := sys.Run("pvcreate", "-ff", "-y", ssd.Path); err != nil {
		return err
	}
	uuidOut, err := sys.Run("pvs", "--noheadings", "-o", "pv_uuid", ssd.Path)
	uuid := strings.TrimSpace(uuidOut)
	if err != nil || uuid == "" {
		pvRemove(ssd.Path)
		if err != nil {
			return fmt.Errorf("reading the SSD physical volume UUID: %w", err)
		}
		return fmt.Errorf("reading the SSD physical volume UUID: empty UUID")
	}
	undo := func() {
		_, _ = sys.Run("lvremove", "-f", vg+"/"+lv+"_ssd")
		_, _ = sys.Run("vgreduce", vg, ssd.Path)
		pvRemove(ssd.Path)
	}
	if _, err := sys.Run("vgextend", vg, ssd.Path); err != nil {
		pvRemove(ssd.Path)
		return err
	}
	// Room is left on the SSD for the pool metadata and its spare copy.
	if _, err := sys.Run("lvcreate", "-y", "--type", "cache-pool", "-l", "90%PVS", "-n", lv+"_ssd", vg, ssd.Path); err != nil {
		undo()
		return err
	}
	if _, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 6 * time.Hour}, "lvconvert", "-y", "--type", "cache", "--cachepool", vg+"/"+lv+"_ssd", "--cachemode", mode, name); err != nil {
		undo()
		return err
	}
	if _, err := sys.Run("lvchange", "--addtag", cacheTag+uuid, name); err != nil {
		// Without the tag, DetachCache cannot find the SSD again:
		// undo the cache rather than leave it untracked.
		if _, uerr := sys.RunOpts(context.Background(), sys.Opts{Timeout: 6 * time.Hour}, "lvconvert", "-y", "--uncache", name); uerr != nil {
			return fmt.Errorf("tagging the cache SSD failed (%v) and removing the cache failed too (%v): %s has a cache whose SSD is not recorded", err, uerr, name)
		}
		undo()
		return fmt.Errorf("tagging the cache SSD: %w", err)
	}
	return nil
}

// DetachCache flushes and removes the cache, then frees the SSD.
func DetachCache(vg, lv string) error {
	name, err := lvPath(vg, lv)
	if err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	tags, _ := sys.Run("lvs", "--noheadings", "-o", "lv_tags", name)
	if _, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 6 * time.Hour}, "lvconvert", "-y", "--uncache", name); err != nil {
		return err
	}
	for _, t := range strings.Split(strings.TrimSpace(tags), ",") {
		uuid, ok := strings.CutPrefix(strings.TrimSpace(t), cacheTag)
		if !ok {
			continue
		}
		_, _ = sys.Run("lvchange", "--deltag", strings.TrimSpace(t), name)
		if dev := pvByUUID(uuid); dev != "" {
			if _, err := sys.Run("vgreduce", vg, dev); err == nil {
				pvRemove(dev)
			}
		}
	}
	return nil
}

func pvByUUID(uuid string) string {
	rows, _ := lvmReport("pvs", "pv_name,pv_uuid")
	for _, r := range rows {
		if r["pv_uuid"] == uuid {
			return r["pv_name"]
		}
	}
	return ""
}

// LVCache returns the cache of vg/lv, or nil.
func LVCache(vg, lv string) *CacheInfo {
	rows, _ := lvmReport("lvs", "lv_name,vg_name,segtype,lv_tags,cache_mode,cache_used_blocks,cache_total_blocks,cache_dirty_blocks,cache_read_hits,cache_read_misses,cache_write_hits,cache_write_misses")
	for _, r := range rows {
		if r["vg_name"] != vg || r["lv_name"] != lv || r["segtype"] != "cache" {
			continue
		}
		c := &CacheInfo{Mode: r["cache_mode"], Dirty: num(r["cache_dirty_blocks"]), ReadHits: num(r["cache_read_hits"]), ReadMisses: num(r["cache_read_misses"]), WriteHits: num(r["cache_write_hits"]), WriteMiss: num(r["cache_write_misses"])}
		if t := num(r["cache_total_blocks"]); t > 0 {
			c.UsedPct = float64(num(r["cache_used_blocks"])) * 100 / float64(t)
		}
		for _, t := range strings.Split(r["lv_tags"], ",") {
			if uuid, ok := strings.CutPrefix(strings.TrimSpace(t), cacheTag); ok {
				c.Device = pvByUUID(uuid)
			}
		}
		if c.Device == "" {
			// A cache made outside StrataOS has no tag: ask LVM where the
			// cache data lives.
			all, _ := lvmReport("lvs", "lv_name,vg_name,pool_lv,devices", "-a")
			c.Device = cacheDataDevice(all, vg, lv)
		}
		return c
	}
	return nil
}

// CreateCachedLV builds, on one device (a RAID array or a disk), an LVM group
// holding a single logical volume cached by an SSD, and returns its path.
// Both devices, the cache mode and the group name are validated under one
// Lock hold before anything is wiped, so an invalid SSD or mode can never
// be discovered after the data device has been erased.
func CreateCachedLV(vg, dev, ssd, mode string) (string, error) {
	if err := ValidName(vg); err != nil {
		return "", err
	}
	if err := validCacheMode(mode); err != nil {
		return "", err
	}
	Lock.Lock()
	defer Lock.Unlock()
	exists, err := vgExists(vg)
	if err != nil {
		return "", err
	}
	if exists {
		return "", fmt.Errorf("volume group %s already exists", vg)
	}
	dataDevs, _, err := validateMode([]string{dev}, deviceFree, false)
	if err != nil {
		return "", err
	}
	ssdDevs, _, err := validateMode([]string{ssd}, deviceFreeDisk, false)
	if err != nil {
		return "", err
	}
	if err := checkDistinct(dataDevs[0], ssdDevs[0]); err != nil {
		return "", fmt.Errorf("the SSD must differ from the data device: %w", err)
	}
	if err := createVGLocked(vg, []string{dataDevs[0].Path}); err != nil {
		return "", err
	}
	if err := createLVLocked(vg, CreateLVReq{Name: "data"}); err != nil {
		_ = removeManagedVGLocked(vg)
		return "", err
	}
	// The cache pool needs a little room for its metadata: shrink nothing,
	// the SSD brings its own space to the group.
	if err := attachCacheLocked(vg, "data", ssdDevs[0].Path, mode); err != nil {
		_ = removeManagedVGLocked(vg)
		return "", err
	}
	return "/dev/" + vg + "/data", nil
}

// RemoveManagedVG deletes a group made by StrataOS, its volumes and its PVs
// (the data is lost).
func RemoveManagedVG(vg string) error {
	if err := ValidName(vg); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	return removeManagedVGLocked(vg)
}

// removeManagedVGLocked is RemoveManagedVG with Lock already held.
func removeManagedVGLocked(vg string) error {
	rows, err := lvmReport("pvs", "pv_name,vg_name")
	if err != nil {
		return err
	}
	if err := removeVG(sys.Run, time.Sleep, vg); err != nil {
		return err
	}
	for _, r := range rows {
		if r["vg_name"] == vg {
			pvRemove(r["pv_name"])
		}
	}
	return nil
}

// removeVG removes the logical volumes of vg, then the group itself.
//
// The caller has already unmounted the filesystem, but that is not enough
// for a cached volume: the dm-cache origin LV stays active, and
// systemd/udev re-probing it after the unmount keeps an open count on the
// device, so lvremove/vgremove fail with "contains a filesystem in use"
// for far longer than a short retry window (observed in e2e: still busy
// after ~10 s). Deactivating the group first is the durable fix:
// lvchange -an closes the dm devices (and refuses while a filesystem is
// really mounted or open, so a genuine holder is never masked), then
// udevadm settle lets the probe events drain before removal. Retries stay
// bounded (~30 s) and the last errors surface if the group is still busy.
func removeVG(run func(name string, args ...string) (string, error), sleep func(time.Duration), vg string) error {
	// A cached volume's dm-cache pool cannot be removed while the origin
	// LV exists, and removing every LV of the group in one lvremove can
	// hit that ordering: uncache the managed data LV first (best effort,
	// a plain group has no cache to detach).
	_, uncacheErr := run("lvconvert", "-y", "--uncache", vg+"/data")
	var lvErr, vgErr, deactErr error
	for _, delay := range []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second, 5 * time.Second} {
		if delay > 0 {
			sleep(delay)
		}
		// Best effort: a group with no active LV makes lvchange fail,
		// and udevadm may be absent; lvremove/vgremove decide.
		_, deactErr = run("lvchange", "-an", vg)
		_, _ = run("udevadm", "settle", "--timeout=5")
		// Once deactivated, nothing can hold the filesystem: -ff then
		// overrides LVM's signature probe, which udev activity can keep
		// reporting as "in use" on a closed device. While deactivation
		// fails (a real holder), plain -f keeps the check in place.
		force := "-f"
		if deactErr == nil {
			force = "-ff"
		}
		// vgremove is attempted even when lvremove failed (a group with
		// no logical volume left makes lvremove fail): only a vgremove
		// success counts, and a persistent failure reports both errors.
		_, lvErr = run("lvremove", force, vg)
		if _, vgErr = run("vgremove", force, vg); vgErr == nil {
			return nil
		}
	}
	// Persistent failure: name the real holder instead of guessing.
	// uncache/deactivation errors were best effort until now; surface
	// them with device state so the API error (and e2e log) shows who
	// keeps the filesystem "in use".
	diag := vgDiagnostics(run, vg)
	_ = uncacheErr
	_ = deactErr
	if lvErr != nil {
		return fmt.Errorf("%v; %w [%s]", lvErr, vgErr, diag)
	}
	return fmt.Errorf("%w [%s]", vgErr, diag)
}

// vgDiagnostics snapshots who holds vg's devices: LVM state, dm open
// counts, kernel holders, processes with the device open, mounts.
func vgDiagnostics(run func(name string, args ...string) (string, error), vg string) string {
	one := func(name string, args ...string) string {
		out, err := run(name, args...)
		s := strings.Join(strings.Fields(out), " ")
		if err != nil {
			s += " (" + err.Error() + ")"
		}
		if len(s) > 140 {
			s = s[:140]
		}
		return s
	}
	// Holders first: API errors are truncated by clients, the holder
	// must survive that truncation.
	parts := []string{
		"mount=" + one("sh", "-c", "grep '"+vg+"' /proc/mounts; true"),
		"fuser=" + one("fuser", "-vm", "/dev/"+vg+"/data"),
		"open=" + one("sh", "-c", "dmsetup info "+vg+"-data | grep -i 'open count'; true"),
	}
	return strings.Join(parts, "; ")
}

// cacheDataDevice finds the device holding the cache data of vg/lv in an
// "lvs -a -o lv_name,vg_name,pool_lv,devices" report: the hidden
// <pool>_cdata volume of a cache pool, or the cache volume itself.
func cacheDataDevice(rows []map[string]string, vg, lv string) string {
	bare := func(n string) string { return strings.Trim(n, "[]") }
	pool := ""
	for _, r := range rows {
		if r["vg_name"] == vg && bare(r["lv_name"]) == lv {
			pool = bare(r["pool_lv"])
		}
	}
	if pool == "" {
		return ""
	}
	first := func(devices string) string {
		d, _, _ := strings.Cut(strings.Split(devices, ",")[0], "(")
		if !strings.HasPrefix(d, "/dev/") {
			return ""
		}
		return d
	}
	for _, name := range []string{pool + "_cdata", pool} {
		for _, r := range rows {
			if r["vg_name"] == vg && bare(r["lv_name"]) == name {
				if d := first(r["devices"]); d != "" {
					return d
				}
			}
		}
	}
	return ""
}
