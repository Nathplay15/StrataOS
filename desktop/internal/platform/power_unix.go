//go:build !windows

package platform

import "runtime"

// OnBattery tells whether the computer runs on its battery now.
func OnBattery() bool {
	if runtime.GOOS == "darwin" {
		out, err := output("pmset", "-g", "batt")
		return err == nil && pmsetOnBattery(out)
	}
	return sysfsOnBattery("/sys/class/power_supply")
}
