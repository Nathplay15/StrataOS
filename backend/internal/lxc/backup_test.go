package lxc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An imported container.json is not trusted: privileged, id passthroughs of the
// source NAS and mounts outside the volumes are dropped.
func TestSanitizeImported(t *testing.T) {
	s := &Spec{
		Name:       "web",
		Privileged: true,
		IDMap:      IDMap{Base: 100000, Count: 65536, UIDs: []int{1001}, GIDs: []int{999}},
	}
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	sanitizeImported(s, logf, false)
	if s.Privileged {
		t.Error("still privileged")
	}
	if len(s.IDMap.UIDs) != 0 || len(s.IDMap.GIDs) != 0 {
		t.Errorf("passthroughs kept: %v %v", s.IDMap.UIDs, s.IDMap.GIDs)
	}
	if len(logs) != 2 {
		t.Errorf("logs: %v", logs)
	}
	// Nothing to strip: no log.
	s2 := &Spec{Name: "ok", IDMap: IDMap{Base: 100000, Count: 65536}}
	logs = nil
	sanitizeImported(s2, logf, false)
	if s2.Privileged || len(logs) != 0 {
		t.Errorf("clean spec touched: %v %v", s2.Privileged, logs)
	}
}

func TestFitSpecMounts(t *testing.T) {
	outside := t.TempDir() // exists, but not under /srv/strata
	s := &Spec{
		Name: "web",
		Mounts: []Mount{
			{Share: "gone", Source: "/does/not/exist"},
			{Share: "etc", Source: "/etc"},  // exists, but not a volume
			{Share: "tmp", Source: outside}, // exists, outside the volumes
		},
		Network: Network{Mode: "bridge", Bridge: "br-does-not-exist"},
	}
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	fitSpec(s, nil, logf)
	if len(s.Mounts) != 0 {
		t.Errorf("mounts kept: %+v", s.Mounts)
	}
	if len(logs) < 3 {
		t.Errorf("logs: %v", logs)
	}
	if s.Network.Mode != "nat" {
		t.Errorf("bridge kept: %v", s.Network.Mode)
	}

	// A link inside a volume pointing outside is resolved then refused; a real
	// folder of a volume is kept with its canonical path.
	if err := os.MkdirAll(MountRoot+"/main/share", 0o755); err != nil {
		t.Skip("cannot create " + MountRoot + " in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(MountRoot + "/main") })
	link := filepath.Join(MountRoot, "main", "link-to-etc")
	_ = os.Symlink("/etc", link)
	s2 := &Spec{
		Name: "web",
		Mounts: []Mount{
			{Share: "share", Source: MountRoot + "/main/share"},
			{Share: "link", Source: link},
		},
	}
	fitSpec(s2, map[string]string{"share": MountRoot + "/main/share", "link": MountRoot + "/main/share"}, logf)
	if len(s2.Mounts) != 1 || s2.Mounts[0].Source != MountRoot+"/main/share" {
		t.Errorf("mounts: %+v", s2.Mounts)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "does not resolve inside") {
		t.Errorf("no log about the link: %v", logs)
	}
}

// A mount is only kept when it is a shared folder of this NAS: a whole
// volume, a hidden StrataOS folder or another folder of the volume that is
// not a share are refused even though they exist inside a volume.
func TestFitSpecMountsOnlyKnownShares(t *testing.T) {
	if err := os.MkdirAll(MountRoot+"/main/share/sub", 0o755); err != nil {
		t.Skip("cannot create " + MountRoot + " in the test environment")
	}
	t.Cleanup(func() { os.RemoveAll(MountRoot + "/main") })
	for _, d := range []string{"/main/.strata-crypt", "/main/other"} {
		if err := os.MkdirAll(MountRoot+d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := &Spec{
		Name: "web",
		Mounts: []Mount{
			{Share: "share", Source: MountRoot + "/main/share"},
			{Share: "share", Source: MountRoot + "/main/share/sub"},
			{Share: "share", Source: MountRoot + "/main"},               // whole volume
			{Share: "share", Source: MountRoot + "/main/.strata-crypt"}, // hidden folder
			{Share: "share", Source: MountRoot + "/main/other"},         // not the share
			{Share: "unknown", Source: MountRoot + "/main/share"},       // unknown share name
		},
	}
	var logs []string
	fitSpec(s, map[string]string{"share": MountRoot + "/main/share"}, func(f string, a ...any) { logs = append(logs, f) })
	if len(s.Mounts) != 2 {
		t.Errorf("mounts kept: %+v, want the share and its subfolder", s.Mounts)
	}
	if len(logs) != 4 {
		t.Errorf("logs: %v", logs)
	}
}

// Kernel features and a bridge are dropped on a plain import, kept on an
// internal transfer.
func TestSanitizeImportedFeaturesBridge(t *testing.T) {
	mk := func() *Spec {
		return &Spec{Name: "web", Features: Features{Nesting: true, TUN: true},
			Network: Network{Mode: "bridge", Bridge: "br0"}}
	}
	var logs []string
	logf := func(f string, a ...any) { logs = append(logs, f) }
	s := mk()
	sanitizeImported(s, logf, false)
	if s.Features != (Features{}) || s.Network.Mode != "nat" || s.Network.Bridge != "" {
		t.Errorf("features/bridge kept: %+v %+v", s.Features, s.Network)
	}
	s = mk()
	sanitizeImported(s, logf, true)
	if !s.Features.Nesting || s.Network.Mode != "bridge" {
		t.Errorf("internal transfer lost features/bridge: %+v %+v", s.Features, s.Network)
	}
}
