package platform

import (
	"syscall"
	"unsafe"
)

var getSystemPowerStatus = syscall.NewLazyDLL("kernel32.dll").NewProc("GetSystemPowerStatus")

// OnBattery tells whether the computer runs on its battery now
// (GetSystemPowerStatus: AC line offline).
func OnBattery() bool {
	var s struct {
		ACLineStatus        byte
		BatteryFlag         byte
		BatteryLifePercent  byte
		SystemStatusFlag    byte
		BatteryLifeTime     uint32
		BatteryFullLifeTime uint32
	}
	if r, _, _ := getSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return false
	}
	// 0: offline; 128 in BatteryFlag: no battery.
	return s.ACLineStatus == 0 && s.BatteryFlag != 128
}
