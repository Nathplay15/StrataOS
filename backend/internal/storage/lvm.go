package storage

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"strataos/internal/sys"
)

type PV struct {
	Name string `json:"name"`
	VG   string `json:"vg"`
	Size int64  `json:"size"`
	Free int64  `json:"free"`
}

type VG struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Free    int64  `json:"free"`
	PVCount int    `json:"pvCount"`
	LVCount int    `json:"lvCount"`
	PVs     []PV   `json:"pvs"`
	LVs     []LV   `json:"lvs"`
}

type LV struct {
	Name     string     `json:"name"`
	VG       string     `json:"vg"`
	Path     string     `json:"path"`
	Size     int64      `json:"size"`
	Attr     string     `json:"attr"`
	Type     string     `json:"type"`
	Origin   string     `json:"origin,omitempty"`
	DataPct  string     `json:"dataPercent,omitempty"`
	FSType   string     `json:"fsType,omitempty"`
	Snapshot bool       `json:"snapshot"`
	Cache    *CacheInfo `json:"cache,omitempty"`
}

func lvmReport(cmd string, fields string, extra ...string) ([]map[string]string, error) {
	if !sys.Has(cmd) {
		return nil, nil
	}
	out, err := sys.Run(cmd, append([]string{"--reportformat", "json", "--units", "b", "--nosuffix", "-o", fields}, extra...)...)
	if err != nil {
		return nil, err
	}
	var res struct {
		Report []map[string][]map[string]string `json:"report"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return nil, err
	}
	var rows []map[string]string
	for _, r := range res.Report {
		for _, v := range r {
			rows = append(rows, v...)
		}
	}
	return rows, nil
}

func num(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// ListLVM returns volume groups with their physical and logical volumes.
func ListLVM() ([]VG, error) {
	vgRows, err := lvmReport("vgs", "vg_name,vg_size,vg_free,pv_count,lv_count")
	if err != nil {
		return nil, err
	}
	pvRows, _ := lvmReport("pvs", "pv_name,vg_name,pv_size,pv_free")
	lvRows, _ := lvmReport("lvs", "lv_name,vg_name,lv_path,lv_size,lv_attr,segtype,origin,data_percent")
	vgs := []VG{}
	for _, r := range vgRows {
		vg := VG{Name: r["vg_name"], Size: num(r["vg_size"]), Free: num(r["vg_free"]), PVCount: int(num(r["pv_count"])), LVCount: int(num(r["lv_count"])), PVs: []PV{}, LVs: []LV{}}
		for _, p := range pvRows {
			if p["vg_name"] == vg.Name {
				vg.PVs = append(vg.PVs, PV{Name: p["pv_name"], VG: vg.Name, Size: num(p["pv_size"]), Free: num(p["pv_free"])})
			}
		}
		for _, l := range lvRows {
			if l["vg_name"] != vg.Name {
				continue
			}
			lv := LV{Name: l["lv_name"], VG: vg.Name, Path: l["lv_path"], Size: num(l["lv_size"]), Attr: l["lv_attr"], Type: l["segtype"], Origin: l["origin"], DataPct: l["data_percent"]}
			lv.Snapshot = strings.HasPrefix(lv.Attr, "s")
			if lv.Path != "" {
				lv.FSType, _, _ = Probe(lv.Path)
			}
			if lv.Type == "cache" {
				lv.Cache = LVCache(vg.Name, lv.Name)
			}
			vg.LVs = append(vg.LVs, lv)
		}
		vgs = append(vgs, vg)
	}
	return vgs, nil
}

// pvVG returns the VG name a PV belongs to.
func pvVG(dev string) string {
	if !sys.Has("pvs") {
		return ""
	}
	out, err := sys.Run("pvs", "--noheadings", "-o", "vg_name", dev)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// vgExists reports whether a volume group exists. A missing LVM tool is
// an error, not an empty list: destructive callers must not wipe a disk
// for a group they could not even look up.
func vgExists(name string) (bool, error) {
	if !sys.Has("vgs") {
		return false, fmt.Errorf("LVM tools are not installed")
	}
	rows, err := lvmReport("vgs", "vg_name")
	if err != nil {
		return false, err
	}
	for _, r := range rows {
		if r["vg_name"] == name {
			return true, nil
		}
	}
	return false, nil
}

// pvCreateAll wipes and pvcreates every validated device. All devices
// were validated together under Lock before the first wipe; each one is
// re-validated by Wipe itself and its identity re-checked right before
// pvcreate, so nothing is erased on the strength of a stale check.
func pvCreateAll(inv *deviceInventory, devices []validatedDevice) error {
	for _, d := range devices {
		// A whole disk or data partition is fully wiped; an array, a
		// volume or an RBD image only loses its signatures before
		// pvcreate (Wipe rightly refuses those targets).
		wipe := WipeSignatures
		if d.DataPart || isPhysicalDisk(d.Dev) {
			wipe = Wipe
		}
		if err := wipe(d.Path); err != nil {
			return err
		}
		if err := inv.checkIdentity(d); err != nil {
			return err
		}
		if _, err := sys.Run("pvcreate", "-ff", "-y", d.Path); err != nil {
			return err
		}
	}
	return nil
}

// CreateVG creates a volume group on free devices (disks, data
// partitions, md arrays…), erasing them. Validation and erasure happen
// under Lock, and the group name is checked before anything is wiped.
func CreateVG(name string, devices []string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	return createVGLocked(name, devices)
}

// createVGLocked is CreateVG with Lock already held.
func createVGLocked(name string, devices []string) error {
	exists, err := vgExists(name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("volume group %s already exists", name)
	}
	vs, inv, err := validateMode(devices, deviceFree, false)
	if err != nil {
		return err
	}
	if err := pvCreateAll(inv, vs); err != nil {
		return err
	}
	if _, err := sys.Run("vgcreate", append([]string{name}, canonicalPaths(vs)...)...); err != nil {
		// Leave no orphan PV labels behind, unless the group was
		// created after all.
		if exists, _ := vgExists(name); !exists {
			for _, d := range vs {
				pvRemove(d.Path)
			}
		}
		return err
	}
	return nil
}

// ExtendVG adds free devices to an existing volume group, erasing them.
// The group is checked to exist, under Lock, before anything is wiped.
func ExtendVG(name string, devices []string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	exists, err := vgExists(name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("volume group %s not found", name)
	}
	vs, inv, err := validateMode(devices, deviceFree, false)
	if err != nil {
		return err
	}
	if err := pvCreateAll(inv, vs); err != nil {
		return err
	}
	if _, err := sys.Run("vgextend", append([]string{name}, canonicalPaths(vs)...)...); err != nil {
		for _, d := range vs {
			pvRemove(d.Path)
		}
		return err
	}
	return nil
}

func RemoveVG(name string) error {
	if err := ValidName(name); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	vgs, err := ListLVM()
	if err != nil {
		return err
	}
	for _, vg := range vgs {
		if vg.Name != name {
			continue
		}
		if len(vg.LVs) > 0 {
			return fmt.Errorf("volume group %s still has logical volumes", name)
		}
		if _, err := sys.Run("vgremove", "-f", name); err != nil {
			return err
		}
		for _, pv := range vg.PVs {
			pvRemove(pv.Name)
		}
		return nil
	}
	return fmt.Errorf("volume group %s not found", name)
}

type CreateLVReq struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"` // bytes; 0 = all free space
	Type    string `json:"type"` // linear | striped | raid1 | raid5 | raid6 | raid10
	Stripes int    `json:"stripes"`
}

func CreateLV(vg string, r CreateLVReq) error {
	Lock.Lock()
	defer Lock.Unlock()
	return createLVLocked(vg, r)
}

// createLVLocked is CreateLV with Lock already held.
func createLVLocked(vg string, r CreateLVReq) error {
	if err := ValidName(vg); err != nil {
		return err
	}
	if err := ValidName(r.Name); err != nil {
		return err
	}
	if r.Size < 0 || r.Stripes < 0 {
		return fmt.Errorf("invalid LV size or stripe count")
	}
	args := []string{"-y", "-W", "y", "-n", r.Name}
	if r.Size > 0 {
		args = append(args, "-L", fmt.Sprintf("%db", r.Size))
	} else {
		args = append(args, "-l", "100%FREE")
	}
	switch r.Type {
	case "", "linear":
	case "striped":
		if r.Stripes < 2 {
			return fmt.Errorf("striped volumes need at least 2 stripes")
		}
		args = append(args, "-i", strconv.Itoa(r.Stripes))
	case "raid1", "raid5", "raid6", "raid10":
		args = append(args, "--type", r.Type)
		if r.Type == "raid1" {
			args = append(args, "-m", "1")
		} else if r.Stripes > 0 {
			args = append(args, "-i", strconv.Itoa(r.Stripes))
		}
	default:
		return fmt.Errorf("unsupported LV type %q", r.Type)
	}
	exists, err := vgExists(vg)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("volume group %s not found", vg)
	}
	rows, err := lvmReport("lvs", "lv_name,vg_name", "-a")
	if err != nil {
		return err
	}
	for _, row := range rows {
		if row["vg_name"] == vg && row["lv_name"] == r.Name {
			return fmt.Errorf("logical volume %s/%s already exists", vg, r.Name)
		}
	}
	_, err = sys.Run("lvcreate", append(args, vg)...)
	return err
}

func ResizeLV(vg, lv string, size int64) error {
	if err := ValidName(vg); err != nil {
		return err
	}
	if err := ValidName(lv); err != nil {
		return err
	}
	Lock.Lock()
	defer Lock.Unlock()
	path := "/dev/" + vg + "/" + lv
	args := []string{"-r", "-y"}
	if size > 0 {
		args = append(args, "-L", fmt.Sprintf("%db", size))
	} else {
		args = append(args, "-l", "+100%FREE")
	}
	_, err := sys.Run("lvextend", append(args, path)...)
	return err
}

func RemoveLV(vg, lv string) error {
	if err := ValidName(vg); err != nil {
		return err
	}
	if err := ValidName(lv); err != nil {
		return err
	}
	path := "/dev/" + vg + "/" + lv
	Lock.Lock()
	defer Lock.Unlock()
	if mounted(resolve(path)) {
		return fmt.Errorf("%s is mounted; delete the volume first", path)
	}
	_, err := sys.Run("lvremove", "-f", path)
	return err
}

func SnapshotLV(vg, lv, name string, size int64) error {
	for _, n := range []string{vg, lv} {
		if err := ValidName(n); err != nil {
			return err
		}
	}
	if err := ValidName(name); err != nil {
		return err
	}
	if size <= 0 {
		size = 1 << 30
	}
	Lock.Lock()
	defer Lock.Unlock()
	_, err := sys.Run("lvcreate", "-y", "-s", "-n", name, "-L", fmt.Sprintf("%db", size), "/dev/"+vg+"/"+lv)
	return err
}

// pvRemove erases the LVM label of a device and refreshes its udev entry:
// on Debian 14 (systemd 262) no change event follows pvremove, and udev (so
// lsblk) would keep reporting LVM2_member, the disk "in use", until a reboot.
func pvRemove(dev string) {
	_, _ = sys.Run("pvremove", "-ff", "-y", dev)
	_, _ = sys.Run("udevadm", "trigger", "--action=change", "--settle", dev)
}
