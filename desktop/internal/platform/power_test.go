package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOnBatteryReading(t *testing.T) {
	mk := func(t *testing.T, supplies map[string]map[string]string) string {
		root := t.TempDir()
		for name, files := range supplies {
			os.MkdirAll(filepath.Join(root, name), 0o755)
			for f, v := range files {
				os.WriteFile(filepath.Join(root, name, f), []byte(v+"\n"), 0o644)
			}
		}
		return root
	}
	cases := []struct {
		name string
		s    map[string]map[string]string
		want bool
	}{
		{"laptop unplugged", map[string]map[string]string{"AC": {"type": "Mains", "online": "0"}, "BAT0": {"type": "Battery", "scope": "System"}}, true},
		{"laptop plugged", map[string]map[string]string{"AC": {"type": "Mains", "online": "1"}, "BAT0": {"type": "Battery"}}, false},
		{"desktop", map[string]map[string]string{}, false},
		{"desktop with a wireless mouse", map[string]map[string]string{"hidpp_battery_0": {"type": "Battery", "scope": "Device"}}, false},
		{"USB-C charger", map[string]map[string]string{"ucsi": {"type": "USB", "online": "1"}, "BAT1": {"type": "Battery"}}, false},
	}
	for _, c := range cases {
		if got := sysfsOnBattery(mk(t, c.s)); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if sysfsOnBattery("/nonexistent") {
		t.Error("unknown")
	}
	if !pmsetOnBattery("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1)\t80%; discharging") || pmsetOnBattery("Now drawing from 'AC Power'") {
		t.Error("pmset")
	}
}

func TestXDGFolders(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("XDG user dirs: Linux paths")
	}
	conf := "# written by xdg-user-dirs-update\nXDG_DESKTOP_DIR=\"$HOME/Bureau\"\nXDG_DOCUMENTS_DIR=\"$HOME/Documents\"\nXDG_PICTURES_DIR=\"$HOME/\"\nXDG_MUSIC_DIR=\"$HOME/Musique\"\n"
	got := xdgFolders(conf, "/home/a")
	if len(got) != 2 || got[0] != "/home/a/Documents" || got[1] != "/home/a/Bureau" {
		t.Fatalf("%v", got)
	}
	if got := xdgFolders("", "/home/a"); len(got) != 3 || got[2] != "/home/a/Pictures" {
		t.Fatalf("defaults: %v", got)
	}
}
