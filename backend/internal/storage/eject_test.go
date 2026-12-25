package storage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestUSBDeviceDir(t *testing.T) {
	root := t.TempDir()
	old := sysfsRoot
	sysfsRoot = root
	defer func() { sysfsRoot = old }()
	usb := filepath.Join(root, "devices/pci0000:00/0000:00:04.0/usb2/2-1")
	disk := filepath.Join(usb, "2-1:1.0/host2/target2:0:0/2:0:0:0/block/sdb")
	sata := filepath.Join(root, "devices/pci0000:00/0000:00:1f.2/ata1/host0/target0:0:0/0:0:0:0/block/sda")
	for _, d := range []string{disk, sata, filepath.Join(root, "block")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"idVendor", "remove"} {
		_ = os.WriteFile(filepath.Join(usb, f), nil, 0o644)
	}
	// The USB root hub has an idVendor too but no "remove": not chosen.
	_ = os.WriteFile(filepath.Join(root, "devices/pci0000:00/0000:00:04.0/usb2/idVendor"), nil, 0o644)
	_ = os.Symlink(disk, filepath.Join(root, "block/sdb"))
	_ = os.Symlink(sata, filepath.Join(root, "block/sda"))
	if got := usbDeviceDir("sdb"); got != usb {
		t.Errorf("usb disk: %q, want %q", got, usb)
	}
	if got := usbDeviceDir("sda"); got != "" {
		t.Errorf("sata disk: %q", got)
	}
	if got := usbDeviceDir("sdz"); got != "" {
		t.Errorf("missing disk: %q", got)
	}
}

func TestHolders(t *testing.T) {
	root := t.TempDir()
	old := procRoot
	procRoot = root
	defer func() { procRoot = old }()
	mk := func(pid, comm, cwd, fd, maps string) {
		d := filepath.Join(root, pid)
		_ = os.MkdirAll(filepath.Join(d, "fd"), 0o755)
		_ = os.WriteFile(filepath.Join(d, "comm"), []byte(comm+"\n"), 0o644)
		_ = os.Symlink(cwd, filepath.Join(d, "cwd"))
		if fd != "" {
			_ = os.Symlink(fd, filepath.Join(d, "fd", "3"))
		}
		_ = os.WriteFile(filepath.Join(d, "maps"), []byte(maps), 0o644)
	}
	mk("100", "rsync", "/srv/strata/usb1/backup", "", "")
	mk("101", "bash", "/root", "/srv/strata/usb10/x", "") // another volume with the same prefix
	mk("102", "smbd", "/", "/srv/strata/usb1/file.txt (deleted)", "")
	mk("103", "qemu", "/", "", "7f00-7f01 r--p 00000000 08:11 12 /srv/strata/usb1/vm.img\n")
	mk("104", "sshd", "/", "/dev/null", "7f00-7f01 r-xp 00000000 08:01 1 /usr/lib/x.so\n")
	_ = os.MkdirAll(filepath.Join(root, "self"), 0o755)
	got := HolderNames(Holders([]string{"/srv/strata/usb1/"}))
	slices.Sort(got)
	if want := []string{"qemu", "rsync", "smbd"}; !slices.Equal(got, want) {
		t.Errorf("holders %v, want %v", got, want)
	}
	if h := Holders([]string{"/"}); len(h) != 0 {
		t.Errorf("the root folder is never a root to search: %v", h)
	}
}

func TestUnmountForEjectRefusesSystem(t *testing.T) {
	for _, m := range []string{"", "/", "/boot", MountRoot} {
		if UnmountForEject(m) == nil {
			t.Errorf("%q accepted", m)
		}
	}
}
