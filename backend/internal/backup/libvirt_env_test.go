package backup

import "os"

// Tests run as a plain user never reach the host's libvirt (its socket asks
// polkit for every call): libvirt's built-in test driver by default. Calls
// with an explicit qemu:///system are refused by the guard of internal/sys.
func init() {
	if os.Geteuid() != 0 && os.Getenv("LIBVIRT_DEFAULT_URI") == "" {
		os.Setenv("LIBVIRT_DEFAULT_URI", "test:///default")
	}
}
