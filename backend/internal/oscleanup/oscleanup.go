// Package oscleanup decides what may be removed from the system disk after
// updates (old kernels, packages nobody needs any more) and when the disk is
// low enough to clean it up on its own. It only reads the output of apt and
// dpkg given to it: the API (api/h_space.go) runs the commands.
//
// The guard is the safety net over "apt-get autoremove": apt already keeps
// the running and the newest kernels, but the list is applied only when the
// guard agrees too, so a bad apt configuration, a package marked automatic by
// mistake or a kernel installed by hand never leaves the NAS without a
// kernel to start or without what StrataOS needs. Protected packages and
// those installed by hand are left out of the list (the rest still goes);
// a kernel that must stay refuses the whole list.
package oscleanup

import (
	"fmt"
	"path"
	"slices"
	"strings"

	"strataos/internal/system"
)

// Removal is a package an "apt-get -s" run would remove.
type Removal struct {
	Package string `json:"package"`
	Version string `json:"version,omitempty"`
}

// ParseSimulation reads the "Remv" and "Purg" lines of an "apt-get -s" run
// ("Purg linux-image-6.1.0-18-amd64 [6.1.76-1]"), in order, once each.
func ParseSimulation(out string) []Removal {
	var rs []Removal
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || (f[0] != "Remv" && f[0] != "Purg") {
			continue
		}
		name, _, _ := strings.Cut(f[1], ":")
		if slices.ContainsFunc(rs, func(r Removal) bool { return r.Package == name }) {
			continue
		}
		r := Removal{Package: name}
		if len(f) >= 3 && strings.HasPrefix(f[2], "[") {
			r.Version = strings.Trim(f[2], "[]")
		}
		rs = append(rs, r)
	}
	return rs
}

// Kernel prefixes: the bootable image, and the packages that go with a kernel
// release (headers, modules, build tools).
const imagePrefix = "linux-image-"

var relatedPrefixes = []string{"linux-headers-", "linux-modules-extra-", "linux-modules-", "linux-kbuild-", "linux-support-"}

// KernelImage tells whether pkg is a versioned kernel image
// ("linux-image-6.12.38+deb13-amd64", "linux-image-6.12.25+rpt-rpi-v8",
// "linux-image-6.12.38+deb13-amd64-unsigned") and returns its release (what
// uname -r says when it runs) and flavour ("amd64", "cloud-amd64",
// "rpi-v8"). Meta-packages (linux-image-amd64) and debug symbols are not
// images.
func KernelImage(pkg string) (release, flavour string, ok bool) {
	rel, found := strings.CutPrefix(pkg, imagePrefix)
	if !found || rel == "" || rel[0] < '0' || rel[0] > '9' || strings.HasSuffix(rel, "-dbg") || strings.HasSuffix(rel, "-dbgsym") {
		return "", "", false
	}
	rel = strings.TrimSuffix(rel, "-unsigned")
	_, flavour = splitRelease(rel)
	if flavour == "" {
		return "", "", false
	}
	return rel, flavour, true
}

// splitRelease splits a kernel release into its version ("6.12.38+deb13",
// "6.1.0-18") and its flavour ("amd64", "cloud-amd64").
func splitRelease(rel string) (version, flavour string) {
	parts := strings.Split(rel, "-")
	i := 1
	for i < len(parts) && isNum(parts[i]) {
		i++
	}
	return strings.Join(parts[:i], "-"), strings.Join(parts[i:], "-")
}

func isNum(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// KernelVersion returns the kernel version a kernel package belongs to
// (image, headers, modules, kbuild: "6.12.38+deb13"), "" for other packages.
func KernelVersion(pkg string) string {
	if rel, _, ok := KernelImage(pkg); ok {
		v, _ := splitRelease(rel)
		return v
	}
	for _, p := range relatedPrefixes {
		if rest, ok := strings.CutPrefix(pkg, p); ok && rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			v, _ := splitRelease(rest)
			return v
		}
	}
	return ""
}

// IsKernelPackage tells whether pkg belongs to a kernel release (an old
// kernel in the list of what can be removed).
func IsKernelPackage(pkg string) bool { return KernelVersion(pkg) != "" }

// Facts are what the guard decides on.
type Facts struct {
	// Running is the release of the running kernel (uname -r).
	Running string
	// Images are the installed kernel image packages.
	Images []string
	// Manual are the packages marked as installed by hand (apt-mark showmanual).
	Manual []string
	// Protected are names or shell patterns ("zfs*") never to remove, with
	// the reason shown in the log.
	Protected map[string]string
}

// MinKernels is how many kernels of a flavour always stay: the running one
// and a fallback.
const MinKernels = 2

// Result is the decision of the guard on a list of removals.
type Result struct {
	// Remove: what may go.
	Remove []Removal
	// Kept: packages left out of the list, with the reason ("zfs-dkms:
	// ZFS"): protected, or installed by hand. The others still go.
	Kept []string
	// Refused: the whole list stays, with the reasons (a kernel that must
	// stay was in it: apt does not see the kernels as expected).
	Refused []string
}

// Check decides on rs: protected and manual packages are left out; a list
// that would remove the running kernel, the newest one of a flavour or leave
// fewer than MinKernels of a flavour is refused as a whole.
func Check(rs []Removal, f Facts) Result {
	var res Result
	removed := map[string]bool{}
	for _, r := range rs {
		removed[r.Package] = true
	}
	// Kernels per flavour, installed and left after the removal.
	installed := map[string][]string{}
	left := map[string][]string{}
	for _, p := range f.Images {
		rel, fl, ok := KernelImage(p)
		if !ok {
			continue
		}
		if !slices.Contains(installed[fl], rel) {
			installed[fl] = append(installed[fl], rel)
		}
		if !removed[p] && !slices.Contains(left[fl], rel) {
			left[fl] = append(left[fl], rel)
		}
	}
	runningVersion, _ := splitRelease(f.Running)
	// Versions whose headers, modules and tools must stay: the kernels left.
	keep := map[string]bool{}
	for _, rels := range left {
		for _, rel := range rels {
			v, _ := splitRelease(rel)
			keep[v] = true
		}
	}
	if f.Running != "" {
		keep[runningVersion] = true
	}
	refuse := func(pkg, why string) { res.Refused = append(res.Refused, pkg+": "+why) }
	for _, r := range rs {
		p := r.Package
		if why := protectedBy(p, f.Protected); why != "" {
			res.Kept = append(res.Kept, p+": "+why)
			continue
		}
		if slices.Contains(f.Manual, p) {
			res.Kept = append(res.Kept, p+": installed by hand")
			continue
		}
		if rel, fl, ok := KernelImage(p); ok {
			switch {
			case f.Running == "":
				refuse(p, "the running kernel is unknown")
			case rel == f.Running:
				refuse(p, "the running kernel")
			case rel == system.NewestKernel(installed[fl]):
				refuse(p, "the newest kernel")
			case len(left[fl]) < min(MinKernels, len(installed[fl])) || len(left[fl]) < 1:
				refuse(p, fmt.Sprintf("fewer than %d kernels would be left", MinKernels))
			default:
				res.Remove = append(res.Remove, r)
			}
			continue
		}
		if v := KernelVersion(p); v != "" && keep[v] {
			refuse(p, "belongs to a kernel that stays")
			continue
		}
		res.Remove = append(res.Remove, r)
	}
	if len(res.Refused) > 0 {
		res.Remove = nil
	}
	return res
}

// protectedBy returns the reason p is protected ("" when it is not).
func protectedBy(p string, protected map[string]string) string {
	if why := protected[p]; why != "" {
		return why
	}
	for pat, why := range protected {
		if strings.ContainsAny(pat, "*?[") {
			if m, _ := path.Match(pat, p); m {
				return why
			}
		}
	}
	// Kernel meta-packages (linux-image-amd64, linux-image-rpi-v8): they
	// bring the next kernels.
	if rest, ok := strings.CutPrefix(p, imagePrefix); ok && rest != "" && (rest[0] < '0' || rest[0] > '9') {
		return "brings the kernel updates"
	}
	return ""
}

// BaseProtected are the packages StrataOS never lets a cleanup remove, by
// name or pattern: itself, ZFS, Docker, the boot loaders and the boot
// firmware. The API adds the packages of the optional components, the
// dependencies of the strataos package and the Raspberry Pi kernels.
var BaseProtected = map[string]string{
	"strataos":          "StrataOS",
	"strataos-*":        "StrataOS",
	"zfs*":              "ZFS",
	"libzfs*":           "ZFS",
	"libzpool*":         "ZFS",
	"libnvpair*":        "ZFS",
	"libuutil*":         "ZFS",
	"docker*":           "Docker",
	"containerd*":       "Docker",
	"runc":              "Docker",
	"grub*":             "boot loader",
	"shim*":             "boot loader",
	"systemd-boot*":     "boot loader",
	"efibootmgr":        "boot loader",
	"initramfs-tools*":  "boot",
	"dracut*":           "boot",
	"raspi-firmware":    "Raspberry Pi boot firmware",
	"firmware-brcm*":    "Raspberry Pi firmware",
	"linux-image-rpi-*": "Raspberry Pi kernel",
}

// Low-space thresholds: the cleanup runs on its own below them (checked
// daily and before an update).
const (
	LowRootPct  = 15        // % of the root file system left free
	LowBootFree = 100 << 20 // bytes left free on a separate /boot
)

// Low tells whether the system disk needs a cleanup: the root file system
// (size, free in bytes) under LowRootPct % free, or a separate boot
// partition (bootFree < 0: none) under LowBootFree.
func Low(rootSize, rootFree, bootFree int64) bool {
	if rootSize > 0 && rootFree >= 0 && rootFree*100 < rootSize*LowRootPct {
		return true
	}
	return bootFree >= 0 && bootFree < LowBootFree
}

// JournalCap is the most space the system journal may take on a root file
// system of that size: 200 MB, 100 MB under 32 GB (an SD card, a USB stick).
func JournalCap(rootSize int64) int64 {
	if rootSize > 0 && rootSize < 32<<30 {
		return 100 << 20
	}
	return 200 << 20
}
