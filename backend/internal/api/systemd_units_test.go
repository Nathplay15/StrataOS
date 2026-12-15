package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The packaged units all point at the real repository (strata.service used
// to name a different GitHub account), and the sandboxed helpers keep the
// common hardening block. The units that must stay unsandboxed (daemon,
// OTA rollback, HDMI) are checked for the opposite: a well-meant
// ProtectSystem= there would break system management, the apt rollback
// or the TV apps.
func TestPackagedSystemdUnits(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "packaging", "systemd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]string{}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		units[e.Name()] = string(b)
		if !strings.Contains(units[e.Name()], "Documentation=https://github.com/Nathplay15/StrataOS\n") {
			t.Errorf("%s: Documentation does not name the StrataOS repository", e.Name())
		}
		if strings.Contains(units[e.Name()], "github.com/strataos/") {
			t.Errorf("%s: stale Documentation account", e.Name())
		}
	}
	common := []string{"ProtectProc=invisible", "RestrictNamespaces=yes",
		"MemoryDenyWriteExecute=yes", "RestrictRealtime=yes", "KeyringMode=private"}
	for _, name := range []string{"strata-console.service", "strata-dl.service",
		"strata-hostapd@.service", "strata-portal@.service"} {
		for _, want := range common {
			if !strings.Contains(units[name], want+"\n") {
				t.Errorf("%s lacks %s", name, want)
			}
		}
	}
	// No filesystem sandbox where it would break the function: the daemon
	// manages the system, the rollback runs apt, the HDMI runner starts
	// Xorg/a browser/Waydroid. MemoryDenyWriteExecute would also break
	// the browser JIT.
	for _, name := range []string{"strata.service", "strata-update-check.service", "strataos-hdmi.service"} {
		for _, banned := range []string{"ProtectSystem=", "PrivateDevices=", "NoNewPrivileges="} {
			if strings.Contains(units[name], banned) {
				t.Errorf("%s has %s, which its function cannot take", name, banned)
			}
		}
	}
	if strings.Contains(units["strataos-hdmi.service"], "MemoryDenyWriteExecute=") {
		t.Error("strataos-hdmi.service: MemoryDenyWriteExecute breaks the browser JIT")
	}
	if !strings.Contains(units["strata.service"], "ProtectClock=yes\n") {
		t.Error("strata.service lacks ProtectClock")
	}
	// No mount-namespace directive on the daemon: its volume/share mounts
	// must propagate to the host (ProtectKernelLogs alone hid them from
	// SMB/FTP/Photos and emptied whole e2e families).
	for _, banned := range []string{"ProtectKernelLogs=", "PrivateTmp=", "ProtectHome=", "ProtectProc=", "InaccessiblePaths=", "RootDirectory="} {
		if strings.Contains(units["strata.service"], banned) {
			t.Errorf("strata.service has %s, which creates a mount namespace and hides daemon mounts from the host", banned)
		}
	}
	if strings.Contains(units["strata.service"], "ProtectHostname=yes") {
		t.Error("strata.service: ProtectHostname would freeze the name the daemon sees")
	}
}
