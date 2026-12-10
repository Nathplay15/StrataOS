package waydroid

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fake(arch string, memKB int64, binder bool, cmds ...string) Env {
	return Env{
		Arch:   arch,
		MemKB:  func() int64 { return memKB },
		Binder: func() bool { return binder },
		Has: func(c string) bool {
			for _, x := range cmds {
				if x == c {
					return true
				}
			}
			return false
		},
		RenderDR: func() bool { return false },
		Inited:   func() bool { return false },
	}
}

func byID(cs []Check) map[string]Check {
	m := map[string]Check{}
	for _, c := range cs {
		m[c.ID] = c
	}
	return m
}

func TestChecks(t *testing.T) {
	// A NAS with 8 GB and binder, nothing installed yet: it can, once installed.
	cs := Checks(fake("amd64", 8_000_000, true))
	if !HardwareOK(cs) || Ready(cs) || Refusal(cs) != "" {
		t.Errorf("capable NAS: %+v", cs)
	}
	m := byID(cs)
	if m["waydroid"].OK || m["compositor"].OK || m["image"].OK || m["memory"].Detail != "8.0" {
		t.Errorf("%+v", m)
	}
	// Installed: ready even without a GPU (advice only).
	e := fake("arm64", 3_900_000, true, "waydroid", "cage", "seatd")
	e.Inited = func() bool { return true }
	if cs := Checks(e); !Ready(cs) || byID(cs)["gpu"].OK {
		t.Errorf("installed: %+v", cs)
	}
	// A Raspberry Pi 3: 1 GB.
	if r := Refusal(Checks(fake("arm64", 950_000, true))); !strings.Contains(r, "3 GB") {
		t.Errorf("Pi 3: %q", r)
	}
	// 32-bit, no binder.
	if r := Refusal(Checks(fake("arm", 4_000_000, true))); !strings.Contains(r, "64-bit") {
		t.Errorf("armhf: %q", r)
	}
	if r := Refusal(Checks(fake("amd64", 4_000_000, false))); !strings.Contains(r, "binder") {
		t.Errorf("no binder: %q", r)
	}
	// cage alone is not enough: seatd gives it the screen.
	if byID(Checks(fake("amd64", 4_000_000, true, "cage")))["compositor"].OK {
		t.Error("compositor without seatd")
	}
}

func TestBinderAvailable(t *testing.T) {
	dir := t.TempDir()
	fs := filepath.Join(dir, "filesystems")
	os.WriteFile(fs, []byte("nodev\tsysfs\nnodev\ttmpfs\n\text4\n"), 0o644)
	mods := filepath.Join(dir, "modules")
	os.MkdirAll(filepath.Join(mods, "kernel/drivers/android"), 0o755)
	if binderAvailable(fs, mods) {
		t.Error("no binder found")
	}
	os.WriteFile(filepath.Join(mods, "kernel/drivers/android/binder_linux.ko.xz"), nil, 0o644)
	if !binderAvailable(fs, mods) {
		t.Error("module not seen")
	}
	os.WriteFile(fs, []byte("nodev\tsysfs\nnodev\tbinder\n"), 0o644)
	if !binderAvailable(fs, filepath.Join(dir, "none")) {
		t.Error("binderfs not seen")
	}
}

func TestParseApps(t *testing.T) {
	out := `Name: F-Droid
packageName: org.fdroid.fdroid
categories:
	android.intent.category.LAUNCHER
Name: Settings
packageName: com.android.settings
Name: VLC
packageName: org.videolan.vlc
Name: Bad
packageName: x; reboot
`
	apps := ParseApps(out)
	if len(apps) != 2 || apps[0].Package != "org.fdroid.fdroid" || apps[1].Name != "VLC" {
		t.Errorf("%+v", apps)
	}
	if ParseApps("") != nil {
		t.Error("empty list")
	}
}

func TestSteps(t *testing.T) {
	st := StartSteps()
	if st[0].Kiosk || st[0].Args[1] != "start" || !st[2].Kiosk || st[2].Args[0] != "cage" || st[2].Args[len(st[2].Args)-1] != "show-full-ui" {
		t.Errorf("start %+v", st)
	}
	sp := StopSteps()
	if !sp[0].Kiosk || strings.Join(sp[1].Args, " ") != "systemctl stop waydroid-container.service" {
		t.Errorf("stop %+v", sp)
	}
	if strings.Join(KeyArgs("4"), " ") != "waydroid shell input keyevent 4" || strings.Join(LaunchArgs("org.videolan.vlc"), " ") != "waydroid app launch org.videolan.vlc" {
		t.Error("args")
	}
}
