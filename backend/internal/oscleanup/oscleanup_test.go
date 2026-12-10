package oscleanup

import (
	"reflect"
	"strings"
	"testing"
)

const sim = `NOTE: This is only a simulation!
      apt-get needs root privileges for real execution.
Reading package lists...
Building dependency tree...
Reading state information...
The following packages will be REMOVED:
  libfoo1* linux-image-6.1.0-17-amd64*
0 upgraded, 0 newly installed, 2 to remove and 0 not upgraded.
Purg libfoo1:amd64 [1.2-3]
Purg linux-image-6.1.0-17-amd64 [6.1.69-1]
Remv linux-headers-6.1.0-17-amd64 [6.1.69-1]
Purg libfoo1:amd64 [1.2-3]
Inst something [1]
`

func TestParseSimulation(t *testing.T) {
	got := ParseSimulation(sim)
	want := []Removal{{"libfoo1", "1.2-3"}, {"linux-image-6.1.0-17-amd64", "6.1.69-1"}, {"linux-headers-6.1.0-17-amd64", "6.1.69-1"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if r := ParseSimulation("Reading package lists...\n0 upgraded, 0 newly installed, 0 to remove\n"); len(r) != 0 {
		t.Fatalf("nothing to remove: %+v", r)
	}
	if r := ParseSimulation("Remv bare\n"); len(r) != 1 || r[0].Package != "bare" || r[0].Version != "" {
		t.Fatalf("no version: %+v", r)
	}
}

func TestKernelImage(t *testing.T) {
	for pkg, want := range map[string][2]string{
		"linux-image-6.12.38+deb13-amd64":          {"6.12.38+deb13-amd64", "amd64"},
		"linux-image-6.12.38+deb13-cloud-amd64":    {"6.12.38+deb13-cloud-amd64", "cloud-amd64"},
		"linux-image-6.1.0-18-amd64":               {"6.1.0-18-amd64", "amd64"},
		"linux-image-6.12.38+deb13-amd64-unsigned": {"6.12.38+deb13-amd64", "amd64"},
		"linux-image-6.12.25+rpt-rpi-v8":           {"6.12.25+rpt-rpi-v8", "rpi-v8"},
		"linux-image-6.12.25+rpt-rpi-2712":         {"6.12.25+rpt-rpi-2712", "rpi-2712"},
		"linux-image-6.12.38+deb13-arm64":          {"6.12.38+deb13-arm64", "arm64"},
	} {
		rel, fl, ok := KernelImage(pkg)
		if !ok || rel != want[0] || fl != want[1] {
			t.Errorf("%s: %q %q %v", pkg, rel, fl, ok)
		}
	}
	for _, pkg := range []string{"linux-image-amd64", "linux-image-rpi-v8", "linux-image-6.1.0-18-amd64-dbg", "linux-headers-6.1.0-18-amd64", "libfoo", "linux-image-"} {
		if _, _, ok := KernelImage(pkg); ok {
			t.Errorf("%s is not a kernel image", pkg)
		}
	}
	for pkg, v := range map[string]string{
		"linux-headers-6.1.0-18-amd64":         "6.1.0-18",
		"linux-headers-6.12.38+deb13-common":   "6.12.38+deb13",
		"linux-kbuild-6.12.38+deb13":           "6.12.38+deb13",
		"linux-image-6.12.38+deb13-amd64":      "6.12.38+deb13",
		"linux-modules-6.12.25+rpt-rpi-v8":     "6.12.25+rpt",
		"linux-headers-amd64":                  "",
		"libc6":                                "",
		"linux-headers-6.12.25+rpt-common-rpi": "6.12.25+rpt",
	} {
		if got := KernelVersion(pkg); got != v {
			t.Errorf("KernelVersion(%s) = %q, want %q", pkg, got, v)
		}
	}
}

func facts() Facts {
	p := map[string]string{"zfs-dkms": "ZFS"}
	for k, v := range BaseProtected {
		p[k] = v
	}
	return Facts{
		Running: "6.12.38+deb13-amd64",
		Images: []string{
			"linux-image-6.12.38+deb13-amd64", "linux-image-6.12.30+deb13-amd64", "linux-image-6.12.20+deb13-amd64",
			"linux-image-6.12.25+rpt-rpi-v8",
		},
		Manual:    []string{"htop", "linux-image-6.12.10+deb13-amd64"},
		Protected: p,
	}
}

func rm(pkgs ...string) []Removal {
	var out []Removal
	for _, p := range pkgs {
		out = append(out, Removal{Package: p})
	}
	return out
}

func names(rs []Removal) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Package)
	}
	return strings.Join(out, " ")
}

func TestCheck(t *testing.T) {
	cases := []struct {
		name    string
		rs      []Removal
		f       func(*Facts)
		remove  string // what goes
		kept    string // left out (substring)
		refused string // the whole list refused (substring)
	}{
		{name: "nothing"},
		{name: "old kernel and its headers", rs: rm("linux-image-6.12.20+deb13-amd64", "linux-headers-6.12.20+deb13-amd64", "linux-headers-6.12.20+deb13-common", "libfoo1"),
			remove: "linux-image-6.12.20+deb13-amd64 linux-headers-6.12.20+deb13-amd64 linux-headers-6.12.20+deb13-common libfoo1"},
		{name: "running kernel", rs: rm("linux-image-6.12.38+deb13-amd64", "libfoo1"), refused: "the running kernel"},
		{name: "newest kernel (not running)", rs: rm("linux-image-6.12.40+deb13-amd64"), f: func(f *Facts) {
			f.Images = append(f.Images, "linux-image-6.12.40+deb13-amd64")
		}, refused: "the newest kernel"},
		{name: "two kernels stay", rs: rm("linux-image-6.12.30+deb13-amd64", "linux-image-6.12.20+deb13-amd64"), refused: "fewer than 2 kernels"},
		{name: "only two installed", rs: rm("linux-image-6.12.30+deb13-amd64"), f: func(f *Facts) {
			f.Images = []string{"linux-image-6.12.38+deb13-amd64", "linux-image-6.12.30+deb13-amd64"}
		}, refused: "fewer than 2 kernels"},
		{name: "newest of another flavour", rs: rm("linux-image-6.12.25+rpt-rpi-v8"), refused: "the newest kernel"},
		{name: "unknown running kernel", rs: rm("linux-image-6.12.20+deb13-amd64"), f: func(f *Facts) { f.Running = "" }, refused: "running kernel is unknown"},
		{name: "headers of the running kernel", rs: rm("linux-headers-6.12.38+deb13-amd64"), refused: "kernel that stays"},
		{name: "common headers of a kept kernel", rs: rm("linux-headers-6.12.30+deb13-common"), refused: "kernel that stays"},
		{name: "protected by name", rs: rm("zfs-dkms", "libfoo1"), remove: "libfoo1", kept: "zfs-dkms: ZFS"},
		{name: "protected by pattern", rs: rm("docker-ce"), kept: "Docker"},
		{name: "strataos", rs: rm("strataos"), kept: "StrataOS"},
		{name: "meta-package", rs: rm("linux-image-amd64"), kept: "kernel updates"},
		{name: "pi meta-package", rs: rm("linux-image-rpi-2712"), kept: "Raspberry Pi kernel"},
		{name: "boot loader", rs: rm("grub-efi-amd64-signed"), kept: "boot loader"},
		{name: "manual package", rs: rm("htop", "libfoo1"), remove: "libfoo1", kept: "installed by hand"},
		{name: "manual kernel", rs: rm("linux-image-6.12.10+deb13-amd64"), f: func(f *Facts) {
			f.Images = append(f.Images, "linux-image-6.12.10+deb13-amd64")
		}, kept: "installed by hand"},
		{name: "a refusal keeps everything", rs: rm("libfoo1", "zfs-zed", "linux-image-6.12.38+deb13-amd64"), kept: "zfs-zed: ZFS", refused: "running kernel"},
	}
	for _, c := range cases {
		f := facts()
		if c.f != nil {
			c.f(&f)
		}
		res := Check(c.rs, f)
		kept, refused := strings.Join(res.Kept, "; "), strings.Join(res.Refused, "; ")
		if names(res.Remove) != c.remove || (c.kept == "") != (kept == "") || !strings.Contains(kept, c.kept) ||
			(c.refused == "") != (refused == "") || !strings.Contains(refused, c.refused) {
			t.Errorf("%s: remove=%q kept=%q refused=%q", c.name, names(res.Remove), kept, refused)
		}
	}
}

func TestLow(t *testing.T) {
	const G = int64(1) << 30
	cases := []struct {
		size, free, boot int64
		low              bool
	}{
		{100 * G, 50 * G, -1, false},
		{100 * G, 15 * G, -1, false},
		{100 * G, 14 * G, -1, true},
		{16 * G, 2 * G, -1, true},
		{100 * G, 50 * G, 99 << 20, true},
		{100 * G, 50 * G, 100 << 20, false},
		{0, -1, -1, false}, // unknown
	}
	for _, c := range cases {
		if got := Low(c.size, c.free, c.boot); got != c.low {
			t.Errorf("Low(%d, %d, %d) = %v", c.size, c.free, c.boot, got)
		}
	}
	if JournalCap(16*G) != 100<<20 || JournalCap(31*G) != 100<<20 || JournalCap(32*G) != 200<<20 || JournalCap(0) != 200<<20 {
		t.Fatal("journal cap")
	}
}
