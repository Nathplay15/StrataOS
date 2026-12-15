package storage

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// fakeInventory builds an lsblk tree and a deviceEnv resolving aliases
// and identities from maps, so validation rules run without real disks.
func fakeInventory() (*deviceInventory, *deviceEnv) {
	const gib = 1 << 30
	disk := func(name string, size int64, children ...BlockDevice) BlockDevice {
		return BlockDevice{Name: name, Path: "/dev/" + name, Type: "disk", Size: size, Children: children}
	}
	part := func(name, fstype string, mounts ...string) BlockDevice {
		return BlockDevice{Name: name, Path: "/dev/" + name, Type: "part", Size: 10 * gib, FSType: fstype, Mountpoints: mounts}
	}
	all := []BlockDevice{
		// System disk with a data partition.
		disk("sda", 100*gib,
			part("sda1", "vfat", "/boot/efi"),
			part("sda2", "ext4", "/"),
			BlockDevice{Name: "sda4", Path: "/dev/sda4", Type: "part", Size: 50 * gib, PartLabel: DataPartLabel},
		),
		{Name: "sdb", Path: "/dev/sdb", Type: "disk", Size: 100 * gib, WWN: "wwn-b"},
		disk("sdc", 100*gib),
		// Same WWN as sdb: a second path to the same LUN.
		{Name: "sdj", Path: "/dev/sdj", Type: "disk", Size: 100 * gib, WWN: "wwn-b"},
		// Partitioned, one partition mounted.
		disk("sdd", 100*gib, part("sdd1", "ext4", "/media/usb")),
		// Active RAID member holding an LVM volume.
		{Name: "sde", Path: "/dev/sde", Type: "disk", Size: 100 * gib, FSType: "linux_raid_member", Children: []BlockDevice{
			{Name: "md127", Path: "/dev/md127", Type: "raid1", Size: 90 * gib, FSType: "LVM2_member", Children: []BlockDevice{
				{Name: "vg-data", Path: "/dev/mapper/vg-data", Type: "lvm", Size: 80 * gib, FSType: "ext4", Mountpoints: []string{"/srv/strata/data"}},
			}},
		}},
		// Stale RAID signature, array not assembled.
		{Name: "sdf", Path: "/dev/sdf", Type: "disk", Size: 100 * gib, FSType: "linux_raid_member", Label: "old:0"},
		// Member of the imported ZFS pool "tank".
		disk("sdg", 100*gib, BlockDevice{Name: "sdg1", Path: "/dev/sdg1", Type: "part", Size: 90 * gib, FSType: "zfs_member", Label: "tank"}),
		// PV holding a free logical volume.
		{Name: "sdi", Path: "/dev/sdi", Type: "disk", Size: 100 * gib, FSType: "LVM2_member", Children: []BlockDevice{
			{Name: "vg-free", Path: "/dev/mapper/vg-free", Type: "lvm", Size: 50 * gib},
		}},
		// Inactive partitioned disk (wipeable, not free).
		disk("sdk", 100*gib, part("sdk1", "ext4"), BlockDevice{Name: "sdk2", Path: "/dev/sdk2", Type: "part", Size: 10 * gib, FSType: "linux_raid_member"}),
		disk("rbd0", 50*gib),
		disk("rbd1", 50*gib, part("rbd1p1", "ext4")),
		{Name: "loop0", Path: "/dev/loop0", Type: "loop", Size: 10 * gib},
	}
	aliases := map[string]string{
		"/dev/disk/by-id/ata-B": "/dev/sdb",
		"/dev/vg/free":          "/dev/dm-5",
		"/dev/mapper/vg-free":   "/dev/dm-5",
		"/dev/mapper/vg-data":   "/dev/dm-6",
		"/dev/md/data":          "/dev/md127",
	}
	ids := map[string]uint64{}
	next := uint64(1)
	var assign func(b BlockDevice)
	assign = func(b BlockDevice) {
		canonical := b.Path
		if a, ok := aliases[canonical]; ok {
			canonical = a
		}
		if _, ok := ids[canonical]; !ok {
			ids[canonical] = next
			next++
		}
		for _, c := range b.Children {
			assign(c)
		}
	}
	for _, d := range all {
		assign(d)
	}
	ids["/dev/sdz"] = 999 // exists as a device node, unknown to lsblk
	env := &deviceEnv{
		resolve: func(p string) (string, error) {
			if a, ok := aliases[p]; ok {
				return a, nil
			}
			if _, ok := ids[p]; ok {
				return p, nil
			}
			return "", fmt.Errorf("no such device")
		},
		identity: func(p string) (uint64, error) {
			if id, ok := ids[p]; ok {
				return id, nil
			}
			return 0, fmt.Errorf("%s is not a block device", p)
		},
		holders:     func(string) []string { return nil },
		zfsImported: func(pool string) bool { return pool == "tank" },
		swaps:       map[string]bool{},
		probe:       func(string) string { return "" },
		inUse:       func(string) string { return "" },
	}
	return buildInventory(all, *env), env
}

func TestValidateFreeDiskAliasesAndDuplicates(t *testing.T) {
	inv, _ := fakeInventory()
	vs, err := inv.validateDevices([]string{"/dev/disk/by-id/ata-B", "/dev/sdc"}, deviceFreeDisk, false)
	if err != nil {
		t.Fatalf("free disks rejected: %v", err)
	}
	if vs[0].Path != "/dev/sdb" || vs[1].Path != "/dev/sdc" {
		t.Errorf("canonical paths: %v", canonicalPaths(vs))
	}
	// The same disk through two names is a duplicate, not two disks.
	if _, err := inv.validateDevices([]string{"/dev/sdb", "/dev/disk/by-id/ata-B"}, deviceFreeDisk, false); err == nil {
		t.Error("alias duplicate accepted")
	}
	if _, err := inv.validateDevices([]string{"/dev/sdb", "/dev/sdb"}, deviceFreeDisk, false); err == nil {
		t.Error("exact duplicate accepted")
	}
	// Two paths to the same LUN (same WWN) are a duplicate too.
	if _, err := inv.validateDevices([]string{"/dev/sdb", "/dev/sdj"}, deviceFreeDisk, false); err == nil {
		t.Error("same-WWN duplicate accepted")
	}
}

func TestValidateRefusesUnknownAndUnsupported(t *testing.T) {
	inv, _ := fakeInventory()
	for _, p := range []string{"/dev/sdz", "/dev/loop0", "/dev/sdd1", "/dev/md127", "/dev/md/data", "/dev/vg/free", "/dev/rbd0", "sdb", "/dev/../dev/sdb", "-f"} {
		if _, err := inv.validateDevices([]string{p}, deviceFreeDisk, false); err == nil {
			t.Errorf("%s accepted as a free disk", p)
		}
	}
	// An unknown path is refused in every mode, allowInUse included.
	for _, mode := range []deviceMode{deviceKnown, deviceFree, deviceFreeDisk, deviceWipeable} {
		if _, err := inv.validateDevices([]string{"/dev/sdz"}, mode, true); err == nil {
			t.Errorf("unknown device accepted in mode %d", mode)
		}
	}
}

func TestValidateSystemAndDataPartition(t *testing.T) {
	inv, _ := fakeInventory()
	for _, p := range []string{"/dev/sda", "/dev/sda1", "/dev/sda2"} {
		if _, err := inv.validateDevices([]string{p}, deviceWipeable, false); err == nil {
			t.Errorf("system device %s accepted for wipe", p)
		}
		if _, err := inv.validateDevices([]string{p}, deviceKnown, false); err == nil {
			t.Errorf("system device %s accepted as known", p)
		}
	}
	// The data partition of the system disk is usable like a free disk.
	if _, err := inv.validateDevices([]string{"/dev/sda4"}, deviceFreeDisk, false); err != nil {
		t.Errorf("data partition rejected: %v", err)
	}
}

func TestValidateInUseAndActive(t *testing.T) {
	inv, _ := fakeInventory()
	cases := []struct {
		path string
		mode deviceMode
	}{
		{"/dev/sdd", deviceFreeDisk}, // mounted partition
		{"/dev/sdd", deviceWipeable}, // mounted partition
		{"/dev/sde", deviceFreeDisk}, // active RAID member
		{"/dev/sde", deviceWipeable}, // active RAID member
		{"/dev/sdf", deviceFreeDisk}, // stale signature: not free
		{"/dev/sdg", deviceFreeDisk}, // imported ZFS pool
		{"/dev/sdg", deviceWipeable}, // imported ZFS pool
		{"/dev/sdk", deviceFreeDisk}, // partitioned
		{"/dev/rbd1", deviceFree},    // partitioned RBD
		{"/dev/md127", deviceFree},   // LVM signature on the array
		{"/dev/sdi", deviceFreeDisk}, // PV with a volume
	}
	for _, c := range cases {
		if _, err := inv.validateDevices([]string{c.path}, c.mode, false); err == nil {
			t.Errorf("%s accepted in mode %d", c.path, c.mode)
		}
	}
	// Inactive signatures may be wiped explicitly, and only then.
	for _, p := range []string{"/dev/sdf", "/dev/sdk"} {
		if _, err := inv.validateDevices([]string{p}, deviceWipeable, false); err != nil {
			t.Errorf("%s rejected for wipe: %v", p, err)
		}
	}
	// allowInUse waives the stale signature, never an active use.
	if _, err := inv.validateDevices([]string{"/dev/sdf"}, deviceFreeDisk, true); err != nil {
		t.Errorf("allowInUse rejected stale signature: %v", err)
	}
	if _, err := inv.validateDevices([]string{"/dev/sde"}, deviceFreeDisk, true); err == nil {
		t.Error("allowInUse accepted an active RAID member")
	}
}

func TestValidateGenericFreeDevices(t *testing.T) {
	inv, _ := fakeInventory()
	// A blank LV and a blank RBD image are free devices for a filesystem
	// or a volume group, but never RAID/ZFS/btrfs members.
	for _, p := range []string{"/dev/vg/free", "/dev/rbd0", "/dev/sdb", "/dev/sda4"} {
		if _, err := inv.validateDevices([]string{p}, deviceFree, false); err != nil {
			t.Errorf("%s rejected as free device: %v", p, err)
		}
	}
	// Overlap: a PV disk and the volume it holds, an array and a member.
	if _, err := inv.validateDevices([]string{"/dev/sdi", "/dev/vg/free"}, deviceKnown, false); err == nil {
		t.Error("overlapping PV and LV accepted")
	}
	if _, err := inv.validateDevices([]string{"/dev/sde", "/dev/md127"}, deviceKnown, false); err == nil {
		t.Error("overlapping member and array accepted")
	}
}

func TestValidateBusyHolderSwapProbe(t *testing.T) {
	inv, env := fakeInventory()
	env.busy = func(p string) string {
		if p == "/dev/sdb" {
			return "burn-in test"
		}
		return ""
	}
	inv.env = *env
	if _, err := inv.validateDevices([]string{"/dev/sdb"}, deviceFreeDisk, false); err == nil {
		t.Error("busy disk accepted")
	}
	inv, env = fakeInventory()
	env.holders = func(name string) []string {
		if name == "sdb" {
			return []string{"dm-9"}
		}
		return nil
	}
	inv.env = *env
	if _, err := inv.validateDevices([]string{"/dev/sdb"}, deviceWipeable, false); err == nil {
		t.Error("disk with a holder accepted for wipe")
	}
	inv, env = fakeInventory()
	env.swaps = map[string]bool{"/dev/sdc": true}
	inv.env = *env
	if _, err := inv.validateDevices([]string{"/dev/sdc"}, deviceFreeDisk, false); err == nil {
		t.Error("swap disk accepted")
	}
	// A signature blkid sees but lsblk does not still counts as in use.
	inv, env = fakeInventory()
	env.probe = func(p string) string {
		if p == "/dev/sdc" {
			return "ext4"
		}
		return ""
	}
	inv.env = *env
	if _, err := inv.validateDevices([]string{"/dev/sdc"}, deviceFreeDisk, false); err == nil {
		t.Error("disk with a probed signature accepted as free")
	}
}

func TestCheckIdentityDetectsSwap(t *testing.T) {
	inv, env := fakeInventory()
	vs, err := inv.validateDevices([]string{"/dev/sdb"}, deviceFreeDisk, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.checkIdentity(vs[0]); err != nil {
		t.Fatalf("identity check failed on unchanged device: %v", err)
	}
	orig := env.identity
	inv.env.identity = func(p string) (uint64, error) {
		id, err := orig(p)
		return id + 1000, err
	}
	if err := inv.checkIdentity(vs[0]); err == nil {
		t.Error("swapped device identity accepted")
	}
}

func TestWipePlanAndErrorPropagation(t *testing.T) {
	inv, _ := fakeInventory()
	plan, err := planWipe(inv, "/dev/sdk")
	if err != nil {
		t.Fatalf("planWipe: %v", err)
	}
	if len(plan.children) != 2 || len(plan.raidSuper) != 1 || plan.raidSuper[0] != "/dev/sdk2" {
		t.Fatalf("plan: %+v", plan)
	}
	var calls []string
	run := func(name string, args ...string) (string, error) {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return "", nil
	}
	if err := runWipe(inv, plan, run); err != nil {
		t.Fatalf("runWipe: %v", err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"wipefs -a -- /dev/sdk2", "wipefs -a -- /dev/sdk1",
		"mdadm --zero-superblock --force /dev/sdk2",
		"wipefs -a -f -- /dev/sdk", "sgdisk --zap-all /dev/sdk",
		"dd if=/dev/zero of=/dev/sdk bs=1M count=4 conv=fsync status=none",
		"seek=102396", "partprobe /dev/sdk", "udevadm settle",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing step %q in:\n%s", want, joined)
		}
	}
	// A failing dd stops the wipe and its error surfaces: no partprobe,
	// no success reported to the caller.
	calls = nil
	failDD := func(name string, args ...string) (string, error) {
		calls = append(calls, name)
		if name == "dd" {
			return "", errors.New("input/output error")
		}
		return "", nil
	}
	if err := runWipe(inv, plan, failDD); err == nil || !strings.Contains(err.Error(), "dd") {
		t.Fatalf("dd failure not propagated: %v", err)
	}
	for _, c := range calls {
		if c == "partprobe" || c == "udevadm" {
			t.Errorf("wipe continued after dd failure: %v", calls)
		}
	}
	// A data partition is wiped without sgdisk ever touching the disk
	// that also holds the system.
	plan, err = planWipe(inv, "/dev/sda4")
	if err != nil {
		t.Fatalf("planWipe data partition: %v", err)
	}
	calls = nil
	if err := runWipe(inv, plan, run); err != nil {
		t.Fatalf("runWipe data partition: %v", err)
	}
	if strings.Contains(strings.Join(calls, "\n"), "sgdisk") {
		t.Errorf("sgdisk ran on a data partition: %v", calls)
	}
	if strings.Contains(strings.Join(calls, "\n"), "partprobe") {
		t.Errorf("partprobe ran on a data partition: %v", calls)
	}
	// Unknown, array and volume targets are refused before any command.
	for _, p := range []string{"/dev/sdz", "/dev/md127", "/dev/vg/free", "/dev/sdd1"} {
		if _, err := planWipe(inv, p); err == nil {
			t.Errorf("wipe of %s accepted", p)
		}
	}
}

func TestValidateCreateParams(t *testing.T) {
	raid := []struct {
		req CreateRaidReq
		ok  bool
	}{
		{CreateRaidReq{Name: "data", Level: "5", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}}, true},
		{CreateRaidReq{Name: "data", Level: "5", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
		{CreateRaidReq{Name: "data", Level: "7", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
		{CreateRaidReq{Name: "data", Level: "0", Devices: []string{"/dev/sdb", "/dev/sdc"}, Spares: []string{"/dev/sdd"}}, false},
		{CreateRaidReq{Name: "data", Level: "5", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}, Chunk: 100}, false},
		{CreateRaidReq{Name: "data", Level: "5", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}, Chunk: -64}, false},
		{CreateRaidReq{Name: "data", Level: "5", Devices: []string{"/dev/sdb", "/dev/sdc", "/dev/sdd"}, Chunk: 512}, true},
		{CreateRaidReq{Name: "bad name", Level: "1", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
	}
	for i, c := range raid {
		if err := validateCreateRaidParams(c.req); (err == nil) != c.ok {
			t.Errorf("raid case %d: err=%v, want ok=%v", i, err, c.ok)
		}
	}
	zfs := []struct {
		req CreatePoolReq
		ok  bool
	}{
		{CreatePoolReq{Name: "tank", VDevs: []VDev{{Type: "mirror", Disks: []string{"/dev/sdb", "/dev/sdc"}}}}, true},
		{CreatePoolReq{Name: "tank", Ashift: 99, VDevs: []VDev{{Type: "stripe", Disks: []string{"/dev/sdb"}}}}, false},
		{CreatePoolReq{Name: "tank", Ashift: 8, VDevs: []VDev{{Type: "stripe", Disks: []string{"/dev/sdb"}}}}, false},
		{CreatePoolReq{Name: "tank", Compression: "zip", VDevs: []VDev{{Type: "stripe", Disks: []string{"/dev/sdb"}}}}, false},
		{CreatePoolReq{Name: "tank", Encryption: true, Passphrase: "short", VDevs: []VDev{{Type: "stripe", Disks: []string{"/dev/sdb"}}}}, false},
		{CreatePoolReq{Name: "mirror", VDevs: []VDev{{Type: "stripe", Disks: []string{"/dev/sdb"}}}}, false},
		{CreatePoolReq{Name: "tank", VDevs: []VDev{{Type: "raidz2", Disks: []string{"/dev/sdb", "/dev/sdc"}}}}, false},
		{CreatePoolReq{Name: "tank", VDevs: []VDev{{Type: "bogus", Disks: []string{"/dev/sdb"}}}}, false},
	}
	for i, c := range zfs {
		if _, _, err := validateCreateZPoolParams(c.req); (err == nil) != c.ok {
			t.Errorf("zfs case %d: err=%v, want ok=%v", i, err, c.ok)
		}
	}
	fs := []struct {
		req CreateFSReq
		ok  bool
	}{
		{CreateFSReq{Name: "data", FSType: "ext4", Devices: []string{"/dev/sdb"}}, true},
		{CreateFSReq{Name: "data", FSType: "ntfs", Devices: []string{"/dev/sdb"}}, false},
		{CreateFSReq{Name: "data", FSType: "ext4", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
		{CreateFSReq{Name: "data", FSType: "btrfs", DataProfile: "raid9", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
		{CreateFSReq{Name: "data", FSType: "btrfs", DataProfile: "raid1c3", Devices: []string{"/dev/sdb", "/dev/sdc"}}, false},
		{CreateFSReq{Name: "data", FSType: "btrfs", Devices: []string{"/dev/sdb", "/dev/sdc"}}, true},
		{CreateFSReq{Name: "data", FSType: "xfs", Devices: []string{"/dev/sdb"}, MountOpts: "a b"}, false},
		{CreateFSReq{Name: "data", FSType: "xfs"}, false},
	}
	for i, c := range fs {
		if err := ValidateFilesystemRequest(c.req); (err == nil) != c.ok {
			t.Errorf("fs case %d: err=%v, want ok=%v", i, err, c.ok)
		}
	}
}

func TestValidateCacheTarget(t *testing.T) {
	rows := []map[string]string{
		{"vg_name": "vg0", "lv_name": "data", "segtype": "linear"},
		{"vg_name": "vg0", "lv_name": "cached", "segtype": "cache"},
		{"vg_name": "vg0", "lv_name": "snap", "segtype": "snapshot"},
		{"vg_name": "vg0", "lv_name": "data_ssd", "segtype": "cache-pool"},
		{"vg_name": "vg1", "lv_name": "data", "segtype": "linear"},
	}
	if err := validateCacheTarget(rows, "vg1", "data"); err != nil {
		t.Errorf("valid target rejected: %v", err)
	}
	for _, lv := range []string{"missing", "cached", "snap", "data"} {
		// vg0/data is refused too: its cache pool name data_ssd is taken.
		if err := validateCacheTarget(rows, "vg0", lv); err == nil {
			t.Errorf("target vg0/%s accepted", lv)
		}
	}
	if err := validateCacheTarget(rows, "novg", "data"); err == nil {
		t.Error("missing VG accepted")
	}
	if err := validCacheMode("writearound"); err == nil {
		t.Error("invalid cache mode accepted")
	}
}
