package vms

import (
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureVNCSockDir(t *testing.T) {
	oldDir, oldLookup, oldChown := VNCSockDir, lookupVNCGroup, chownVNC
	defer func() { VNCSockDir, lookupVNCGroup, chownVNC = oldDir, oldLookup, oldChown }()

	VNCSockDir = filepath.Join(t.TempDir(), "strataos-vms")
	lookupVNCGroup = func(name string) (*user.Group, error) {
		if name != qemuUser {
			t.Errorf("lookup %q", name)
		}
		return &user.Group{Name: name, Gid: "4242"}, nil
	}
	var chowned [3]any
	chownVNC = func(path string, uid, gid int) error {
		chowned = [3]any{path, uid, gid}
		return nil
	}
	if err := EnsureVNCSockDir(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(VNCSockDir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o770 || fi.Mode()&os.ModeSetgid == 0 {
		t.Errorf("mode %v, want 2770", fi.Mode())
	}
	if chowned != [3]any{VNCSockDir, 0, 4242} {
		t.Errorf("chown %v, want root:4242", chowned)
	}
	// Idempotent, and repairs loose permissions left behind.
	_ = os.Chmod(VNCSockDir, 0o755)
	if err := EnsureVNCSockDir(); err != nil {
		t.Fatal(err)
	}
	fi, _ = os.Stat(VNCSockDir)
	if fi.Mode().Perm() != 0o770 {
		t.Errorf("mode after repair %v", fi.Mode())
	}

	// Group absent: fail-closed, directory left root-only.
	lookupVNCGroup = func(string) (*user.Group, error) { return nil, user.UnknownGroupError(qemuUser) }
	if err := EnsureVNCSockDir(); err == nil || !strings.Contains(err.Error(), qemuUser) {
		t.Errorf("missing group: %v", err)
	}
	fi, _ = os.Stat(VNCSockDir)
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("mode without group %v, want 0700", fi.Mode())
	}

	// A symlink is refused, never followed.
	target := t.TempDir()
	VNCSockDir = filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, VNCSockDir); err != nil {
		t.Fatal(err)
	}
	lookupVNCGroup = func(name string) (*user.Group, error) { return &user.Group{Name: name, Gid: "1"}, nil }
	if err := EnsureVNCSockDir(); err == nil {
		t.Error("symlink accepted")
	}
}

func TestMigrateVNCGraphics(t *testing.T) {
	doc := `<domain type='kvm'><name>web</name><devices>` +
		`<graphics type='vnc' port='5901' autoport='yes' listen='0.0.0.0' passwd='x'><listen type='address' address='0.0.0.0'/></graphics>` +
		`<graphics type='spice' socket='/tmp/spice.sock'/>` +
		`<graphics type='vnc' socket='/etc/passwd'/>` +
		`</devices></domain>`
	out, err := migrateVNCGraphics(doc, "web")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "<graphics"); n != 1 {
		t.Errorf("%d graphics in %s", n, out)
	}
	if !strings.Contains(out, `<graphics type="vnc" socket="/run/strataos-vms/web.vnc"/>`) {
		t.Errorf("safe socket missing in %s", out)
	}
	for _, bad := range []string{"5901", "spice", "passwd", "<listen", "/etc/passwd", "0.0.0.0"} {
		if strings.Contains(out, bad) {
			t.Errorf("unexpected %s in %s", bad, out)
		}
	}
	// Already safe (libvirt's normalized form, with a listen element
	// pointing at the same socket): stays the one safe socket.
	safe := `<domain><name>web</name><devices><graphics type='vnc' socket='/run/strataos-vms/web.vnc'><listen type='socket' socket='/run/strataos-vms/web.vnc'/></graphics></devices></domain>`
	out, err = migrateVNCGraphics(safe, "web")
	if err != nil || !strings.Contains(out, `socket="/run/strataos-vms/web.vnc"`) || strings.Contains(out, "<listen") {
		t.Errorf("safe doc: %s %v", out, err)
	}
	// Headless stays headless.
	headless := `<domain><name>web</name><devices><disk/></devices></domain>`
	if out, err = migrateVNCGraphics(headless, "web"); err != nil || strings.Contains(out, "graphics") {
		t.Errorf("headless: %s %v", out, err)
	}
	// Another VM's definition is never pointed at this socket.
	if _, err := migrateVNCGraphics(doc, "db"); err == nil {
		t.Error("name mismatch accepted")
	}
	if _, err := migrateVNCGraphics(`<domain><name>web</name></domain>`, "web"); err == nil {
		t.Error("domain without devices accepted")
	}
}

func TestApplyVNC(t *testing.T) {
	exact := VNCSockPath("web")
	listen := func(typ, sock string) []struct {
		Type    string `xml:"type,attr"`
		Socket  string `xml:"socket,attr"`
		Address string `xml:"address,attr"`
	} {
		return []struct {
			Type    string `xml:"type,attr"`
			Socket  string `xml:"socket,attr"`
			Address string `xml:"address,attr"`
		}{{Type: typ, Socket: sock}}
	}
	for _, c := range []struct {
		name     string
		gs       []graphicsXML
		sock     string
		port     int
		legacy   bool
		migrates bool
	}{
		{"safe socket", []graphicsXML{{Type: "vnc", Socket: exact}}, exact, 0, false, false},
		{"safe socket with listen", []graphicsXML{{Type: "vnc", Socket: exact, Listen: listen("socket", exact)}}, exact, 0, false, false},
		{"legacy TCP", []graphicsXML{{Type: "vnc", Port: 5901}}, "", 5901, true, true},
		{"foreign socket ignored", []graphicsXML{{Type: "vnc", Socket: "/tmp/evil.sock"}}, "", 0, false, true},
		{"other VM socket ignored", []graphicsXML{{Type: "vnc", Socket: VNCSockPath("db")}}, "", 0, false, true},
		{"crafted low port ignored", []graphicsXML{{Type: "vnc", Port: 22}}, "", 0, false, true},
		{"spice", []graphicsXML{{Type: "spice", Port: 5930}}, "", 0, false, true},
		{"safe plus legacy", []graphicsXML{{Type: "vnc", Socket: exact}, {Type: "vnc", Port: 5902}}, exact, 5902, true, true},
		{"socket with password", []graphicsXML{{Type: "vnc", Socket: exact, Passwd: "x"}}, "", 0, false, true},
		{"none", nil, "", 0, false, false},
	} {
		vm := &VM{Name: "web"}
		applyVNC(vm, "web", c.gs)
		if vm.VNCSock != c.sock || vm.VNC != c.port || vm.VNCLegacy != c.legacy || vm.VNCNeedsMigration != c.migrates {
			t.Errorf("%s: %+v", c.name, vm)
		}
	}
}
