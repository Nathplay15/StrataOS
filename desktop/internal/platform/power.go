package platform

import (
	"os"
	"path/filepath"
	"strings"
)

// sysfsOnBattery reads /sys/class/power_supply (Linux): on battery when the
// computer has a battery and no mains supply online. A desktop computer
// (no battery) or an unknown state is not on battery.
func sysfsOnBattery(root string) bool {
	ents, err := os.ReadDir(root)
	if err != nil {
		return false
	}
	battery, mains, online := false, false, false
	read := func(dir, name string) string {
		b, _ := os.ReadFile(filepath.Join(root, dir, name))
		return strings.TrimSpace(string(b))
	}
	for _, e := range ents {
		switch read(e.Name(), "type") {
		case "Battery":
			if read(e.Name(), "scope") != "Device" { // a mouse's battery does not count
				battery = true
			}
		case "Mains", "USB", "USB_C", "USB_PD":
			mains = true
			if read(e.Name(), "online") == "1" {
				online = true
			}
		}
	}
	return battery && mains && !online
}

// pmsetOnBattery reads the output of "pmset -g batt" (macOS).
func pmsetOnBattery(out string) bool {
	return strings.Contains(out, "'Battery Power'")
}
