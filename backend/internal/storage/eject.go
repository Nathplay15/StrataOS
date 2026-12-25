package storage

// Eject of an external disk (0.24): its file systems are unmounted (the
// fstab entries stay, so the disk is mounted again when it is plugged back
// in), its write cache flushed and the device detached from the kernel,
// then its USB port turned off, like "udisksctl power-off" does, through
// sysfs. What uses the disk (shares, apps, backups) is the API's business.

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"strataos/internal/sys"
)

// StableDiskPath is the /dev/disk/by-id path of a disk (dev itself when it
// has none): the name that survives a reboot or a new disk order.
func StableDiskPath(dev string) string { return byID(dev) }

// sysfsRoot and procRoot: /sys and /proc (tests point them to fake trees).
var (
	sysfsRoot = "/sys"
	procRoot  = "/proc"
)

// usbDeviceDir is the sysfs folder of the USB device that holds the block
// disk name (sdb): the nearest parent of /sys/block/<name> with an
// idVendor file and a "remove" control. "" for a disk not on USB.
func usbDeviceDir(name string) string {
	real, err := filepath.EvalSymlinks(filepath.Join(sysfsRoot, "block", name))
	if err != nil {
		return ""
	}
	for d := filepath.Dir(real); strings.HasPrefix(d, sysfsRoot+"/devices/") && len(d) > len(sysfsRoot+"/devices/"); d = filepath.Dir(d) {
		if exists(filepath.Join(d, "idVendor")) && exists(filepath.Join(d, "remove")) {
			return d
		}
	}
	return ""
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// UnmountForEject unmounts a file system of a disk being ejected, keeping
// its fstab entry. Bounded: stacked mounts are unmounted one by one.
func UnmountForEject(mountpoint string) error {
	if mountpoint == "" || mountpoint == "/" || slices.Contains(ejectNever, mountpoint) || systemMounts[mountpoint] {
		return fmt.Errorf("refusing to unmount %s", mountpoint)
	}
	for i := 0; IsMountpoint(mountpoint); i++ {
		if i >= 10 {
			return fmt.Errorf("%s is still mounted after repeated unmounts", mountpoint)
		}
		if _, err := sys.Run("umount", mountpoint); err != nil {
			return err
		}
	}
	return nil
}

var ejectNever = []string{"/boot", "/boot/efi", "/usr", "/var", "/home", "/srv", MountRoot}

// PowerOff detaches an external disk whose file systems are unmounted:
// the kernel flushes its write cache and forgets it, then the USB device is
// removed (its port is turned off). After it the disk can be unplugged.
func PowerOff(dev string) error {
	if err := validateBlockDevice(dev); err != nil {
		return err
	}
	name := filepath.Base(resolve(dev))
	if strings.ContainsAny(name, "/.") || name == "" {
		return fmt.Errorf("invalid device %s", dev)
	}
	_, _ = sys.Run("sync")
	_, _ = sys.RunOpts(nilCtx(), sys.Opts{Timeout: time.Minute}, "blockdev", "--flushbufs", dev)
	usb := usbDeviceDir(name) // before the disk is gone from /sys/block
	del := filepath.Join(sysfsRoot, "block", name, "device", "delete")
	if exists(del) {
		if err := os.WriteFile(del, []byte("1"), 0o200); err != nil {
			return fmt.Errorf("the disk could not be detached: %w", err)
		}
	}
	if usb != "" {
		if err := os.WriteFile(filepath.Join(usb, "remove"), []byte("1"), 0o200); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("the USB port could not be turned off: %w", err)
		}
	}
	return nil
}

// Holder is a process with a file or folder open under a mount point.
type Holder struct {
	PID  int    `json:"pid"`
	Name string `json:"name"`
}

// Holders lists the processes that keep something open under one of
// roots: their working or root folder, their program, an open file or a
// mapped file (a light lsof read from /proc).
func Holders(roots []string) []Holder {
	under := func(p string) bool {
		for _, r := range roots {
			if r != "" && r != "/" && (p == r || strings.HasPrefix(p, strings.TrimSuffix(r, "/")+"/")) {
				return true
			}
		}
		return false
	}
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return nil
	}
	self := os.Getpid()
	var out []Holder
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(procRoot, e.Name())
		if !holds(dir, under) {
			continue
		}
		comm, _ := os.ReadFile(filepath.Join(dir, "comm"))
		out = append(out, Holder{PID: pid, Name: strings.TrimSpace(string(comm))})
	}
	return out
}

func holds(dir string, under func(string) bool) bool {
	for _, l := range []string{"cwd", "root", "exe"} {
		if t, err := os.Readlink(filepath.Join(dir, l)); err == nil && under(t) {
			return true
		}
	}
	if fds, err := os.ReadDir(filepath.Join(dir, "fd")); err == nil {
		for _, fd := range fds {
			if t, err := os.Readlink(filepath.Join(dir, "fd", fd.Name())); err == nil && under(strings.TrimSuffix(t, " (deleted)")) {
				return true
			}
		}
	}
	f, err := os.Open(filepath.Join(dir, "maps"))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 6 && under(fields[5]) {
			return true
		}
	}
	return false
}

// HolderNames is the distinct names of holders, for a message.
func HolderNames(h []Holder) []string {
	var out []string
	for _, x := range h {
		n := x.Name
		if n == "" {
			n = "process " + strconv.Itoa(x.PID)
		}
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}
