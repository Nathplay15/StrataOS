package gpu

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestUsageSysfs(t *testing.T) {
	root := t.TempDir()
	old := SysRoot
	SysRoot = root
	t.Cleanup(func() { SysRoot = old })
	oldSMI := runSMI
	runSMI = func(args ...string) (string, error) { return "", errors.New("no nvidia") }
	t.Cleanup(func() { runSMI = oldSMI })

	mk := func(p string) {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, v string) {
		if err := os.WriteFile(filepath.Join(root, p), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		if err := os.Symlink(target, filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}

	pci := "devices/pci0000:00/0000:00:02.0" // as in real sysfs, relative to /sys
	dev := "sys/" + pci
	mk(dev + "/drm/card0")
	mk(dev + "/drm/renderD128")
	mk("sys/class/drm/card0")
	mk("sys/class/drm/renderD128")
	link("../../../"+pci, "sys/class/drm/card0/device")
	link("../../../"+pci, "sys/class/drm/renderD128/device")
	write(dev+"/vendor", "0x8086")
	write(dev+"/device", "0x9a49")
	write(dev+"/gpu_busy_percent", "37") // read through the device symlink
	write(dev+"/mem_info_vram_used", "1073741824")
	write(dev+"/mem_info_vram_total", "4294967296")

	us := Usage()
	if len(us) != 1 {
		t.Fatalf("one render node expected: %v", us)
	}
	u := us[0]
	if u.Node != "/dev/dri/renderD128" || u.Util != 37 {
		t.Fatalf("util: %+v", u)
	}
	if u.VRAMUsed != 1073741824 || u.VRAMTotal != 4294967296 {
		t.Fatalf("vram: %+v", u)
	}
	if u.NVIDIA {
		t.Fatal("intel card must not be flagged nvidia")
	}
}

func TestUsageNVIDIA(t *testing.T) {
	root := t.TempDir()
	old := SysRoot
	SysRoot = root
	t.Cleanup(func() { SysRoot = old })
	oldSMI := runSMI
	t.Cleanup(func() { runSMI = oldSMI })
	runSMI = func(args ...string) (string, error) {
		switch args[0] {
		case "--query-gpu=utilization.gpu,memory.used,memory.total":
			return "82, 1536, 8192\n", nil
		case "--query-compute-apps=pid,used_memory":
			return "1234, 512\n5678, 256\n", nil
		}
		return "", errors.New("unknown")
	}
	mk := func(p string) {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, v string) {
		if err := os.WriteFile(filepath.Join(root, p), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(target, p string) {
		if err := os.Symlink(target, filepath.Join(root, p)); err != nil {
			t.Fatal(err)
		}
	}
	pci := "devices/pci0000:00/0000:00:1e.0"
	dev := "sys/" + pci
	mk(dev + "/drm/card1")
	mk(dev + "/drm/renderD129")
	mk("sys/class/drm/card1")
	mk("sys/class/drm/renderD129")
	link("../../../"+pci, "sys/class/drm/card1/device")
	link("../../../"+pci, "sys/class/drm/renderD129/device")
	write(dev+"/vendor", "0x10de")

	us := Usage()
	if len(us) != 1 || !us[0].NVIDIA {
		t.Fatalf("nvidia card expected: %+v", us)
	}
	if us[0].Util != 82 || us[0].VRAMUsed != 1536*1024*1024 || us[0].VRAMTotal != 8192*1024*1024 {
		t.Fatalf("nvidia usage: %+v", us[0])
	}
	procs, err := NVIDIAProcesses()
	if err != nil || len(procs) != 2 || procs[0].PID != 1234 || procs[0].MemMiB != 512 {
		t.Fatalf("procs: %v %v", procs, err)
	}
}

func TestContainerOfPID(t *testing.T) {
	root := t.TempDir()
	old := ProcRoot
	ProcRoot = root
	t.Cleanup(func() { ProcRoot = old })
	id := "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	write := func(p, v string) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, p)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, p), []byte(v), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("1234/cgroup", "0::/docker/"+id+"\n")
	if got := ContainerOfPID(1234); got != id {
		t.Fatalf("v2: got %q", got)
	}
	write("1235/cgroup", "12:devices:/system.slice/docker-"+id+".scope\n")
	if got := ContainerOfPID(1235); got != id {
		t.Fatalf("v1 scope: got %q", got)
	}
	write("1236/cgroup", "0::/user.slice\n")
	if got := ContainerOfPID(1236); got != "" {
		t.Fatalf("not in a container: got %q", got)
	}
	if got := ContainerOfPID(999999); got != "" {
		t.Fatalf("no such pid: got %q", got)
	}
}
