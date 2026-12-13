package vms

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
)

// VNCSockDir holds the unix sockets of the VM consoles. It is a variable so
// tests can point it at a temporary directory; production code never changes
// it. The directory is root:libvirt-qemu 2770 (see EnsureVNCSockDir): QEMU
// (running as libvirt-qemu) creates the socket inside it, the root daemon
// relays it to the browser, and no other local account (shell user,
// container with host network…) can reach a VM console. The setgid bit makes
// the sockets QEMU creates inherit the libvirt-qemu group.
var VNCSockDir = "/run/strataos-vms"

// Test seams for EnsureVNCSockDir (group lookup and chown need root).
var (
	lookupVNCGroup = user.LookupGroup
	chownVNC       = os.Chown
)

// VNCSockPath is the only socket path a VM console may use.
func VNCSockPath(name string) string {
	return filepath.Join(VNCSockDir, name+".vnc")
}

// EnsureVNCSockDir creates VNCSockDir with root:libvirt-qemu 2770. It runs
// before every VM creation (install) and every start (autostart included,
// StartAll goes through Action "start"), because /run is a tmpfs cleared at
// boot; packaging/tmpfiles/strataos-vms.conf creates it at boot too.
//
// Fail-closed: when the libvirt-qemu group does not exist (libvirt not
// installed), the directory is left root-only 0700 and an error is returned,
// so creation/start stops with a clear message instead of defining a VM
// whose console QEMU could never open. A pre-existing symlink or non-
// directory at VNCSockDir is likewise refused, never followed.
func EnsureVNCSockDir() error {
	if fi, err := os.Lstat(VNCSockDir); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			return fmt.Errorf("VNC socket directory %s exists and is not a directory: refusing to use it", VNCSockDir)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.MkdirAll(VNCSockDir, 0o700); err != nil {
		return err
	}
	if fi, err := os.Lstat(VNCSockDir); err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("VNC socket directory %s is not a directory: refusing to use it", VNCSockDir)
	}
	g, err := lookupVNCGroup(qemuUser)
	if err != nil {
		_ = os.Chmod(VNCSockDir, 0o700)
		return fmt.Errorf("VNC socket directory %s: group %s not found (is libvirt installed?): refusing to create or start a VM whose console QEMU could not open", VNCSockDir, qemuUser)
	}
	gid, err := strconv.Atoi(g.Gid)
	if err != nil {
		return fmt.Errorf("VNC socket directory %s: invalid gid of group %s", VNCSockDir, qemuUser)
	}
	if err := chownVNC(VNCSockDir, 0, gid); err != nil {
		return fmt.Errorf("VNC socket directory %s: chown root:%s: %w", VNCSockDir, qemuUser, err)
	}
	if err := os.Chmod(VNCSockDir, os.ModeSetgid|0o770); err != nil {
		return fmt.Errorf("VNC socket directory %s: chmod 2770: %w", VNCSockDir, err)
	}
	return nil
}

// sanitizeVNCGraphics replaces every <graphics> element of devs with the one
// safe console: VNC on VNCSockPath(name), no port, no listen element, no
// password, no other protocol (SPICE…). A domain without graphics stays
// headless (nothing is added) and false is returned.
func sanitizeVNCGraphics(devs *node, name string) bool {
	if len(devs.children("graphics")) == 0 {
		return false
	}
	devs.remove(func(c *node) bool { return c.name == "graphics" })
	g := &node{name: "graphics"}
	g.setAttr("type", "vnc")
	g.setAttr("socket", VNCSockPath(name))
	devs.kids = append(devs.kids, g)
	return true
}

// migrateVNCGraphics rewrites the graphics of a domain definition to the
// safe VNC socket of name (see sanitizeVNCGraphics). It is pure: callers
// define the result with virsh. The name in the document must match name, so
// a definition can never be pointed at another VM's socket.
func migrateVNCGraphics(doc, name string) (string, error) {
	if err := ValidName(name); err != nil {
		return "", err
	}
	root, err := parseXML(doc)
	if err != nil {
		return "", err
	}
	if root.name != "domain" {
		return "", fmt.Errorf("not a libvirt domain")
	}
	if n := root.child("name"); n == nil || n.text() != name {
		return "", fmt.Errorf("domain name does not match %s", name)
	}
	devs := root.child("devices")
	if devs == nil {
		return "", fmt.Errorf("domain without devices")
	}
	sanitizeVNCGraphics(devs, name)
	return root.String(), nil
}

// graphicsXML is one <graphics> element of a domain definition.
type graphicsXML struct {
	Type   string `xml:"type,attr"`
	Port   int    `xml:"port,attr"`
	Socket string `xml:"socket,attr"`
	Passwd string `xml:"passwd,attr"`
	Listen []struct {
		Type    string `xml:"type,attr"`
		Socket  string `xml:"socket,attr"`
		Address string `xml:"address,attr"`
	} `xml:"listen"`
}

// applyVNC fills the console fields of vm from its graphics elements. Only
// the exact VNCSockPath(name) is accepted as VNCSock: a socket anywhere else
// in the XML is ignored (never dialed) and marks the VM for migration at its
// next start. A TCP port is the legacy console of VMs created before the
// unix socket; only the autoport range libvirt allocated (5900+) is kept, so
// a crafted definition cannot make the relay dial an arbitrary loopback
// service. Anything else (SPICE, listen address, password, duplicate
// graphics…) also marks the VM for migration.
func applyVNC(vm *VM, name string, gs []graphicsXML) {
	exact := VNCSockPath(name)
	for _, g := range gs {
		if g.Type != "vnc" {
			vm.VNCNeedsMigration = true
			continue
		}
		listenSafe := true
		for _, l := range g.Listen {
			if l.Type != "socket" || l.Socket != exact {
				listenSafe = false
			}
		}
		if g.Socket == exact && g.Port <= 0 && g.Passwd == "" && listenSafe {
			if vm.VNCSock != "" {
				vm.VNCNeedsMigration = true // duplicate console
			}
			vm.VNCSock = exact
			continue
		}
		vm.VNCNeedsMigration = true
		if g.Port >= 5900 && g.Port <= 65535 && vm.VNC == 0 {
			vm.VNC = g.Port
			vm.VNCLegacy = true
		}
	}
}
