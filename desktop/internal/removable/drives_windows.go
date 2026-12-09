package removable

import (
	"syscall"
	"unsafe"
)

var (
	k32             = syscall.NewLazyDLL("kernel32.dll")
	getLogicalDrive = k32.NewProc("GetLogicalDrives")
	getDriveType    = k32.NewProc("GetDriveTypeW")
	getVolumeInfo   = k32.NewProc("GetVolumeInformationW")
)

// Drives lists the removable drives (memory cards, cameras seen as disks)
// and the fixed ones other than C: (some card readers say so).
func Drives() []string {
	mask, _, _ := getLogicalDrive.Call()
	var out []string
	for i := 3; i < 26; i++ { // D: and later
		if mask&(1<<i) == 0 {
			continue
		}
		root := string(rune('A'+i)) + `:\`
		p, _ := syscall.UTF16PtrFromString(root)
		t, _, _ := getDriveType.Call(uintptr(unsafe.Pointer(p)))
		if t == 2 || t == 3 { // DRIVE_REMOVABLE, DRIVE_FIXED
			out = append(out, root)
		}
	}
	return out
}

func driveLabel(root string) string {
	p, _ := syscall.UTF16PtrFromString(root)
	buf := make([]uint16, 261)
	r, _, _ := getVolumeInfo.Call(uintptr(unsafe.Pointer(p)), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0, 0, 0, 0, 0)
	if r == 0 || buf[0] == 0 {
		return root[:2]
	}
	return syscall.UTF16ToString(buf)
}
