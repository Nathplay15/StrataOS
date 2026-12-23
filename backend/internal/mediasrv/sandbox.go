package mediasrv

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Bind is a folder the media server sees: a shared folder (Src) at the path
// it is shown at inside the server (Dst, usually the same path; the path
// the container used after a migration, so its libraries still match).
type Bind struct {
	Share string `json:"share,omitempty"` // shared folder name, "" for another folder
	Src   string `json:"src"`
	Dst   string `json:"dst"`
	RW    bool   `json:"rw,omitempty"` // may write (delete, subtitles, artwork next to the files)
}

// ValidPath checks a folder given to a media server: absolute, clean, and
// free of what a unit file or compose file could misread.
func ValidPath(p string) error {
	if p == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
		return fmt.Errorf("invalid folder %q", p)
	}
	if strings.ContainsAny(p, ":\"'\\$%`") || strings.IndexFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return fmt.Errorf("the folder %q has a character that cannot be given to a media server (: \" ' \\ $ %% `)", p)
	}
	for _, bad := range []string{"/etc", "/var", "/usr", "/root", "/proc", "/sys", "/dev", "/run", "/boot", "/home"} {
		if p == bad || strings.HasPrefix(p, bad+"/") {
			return fmt.Errorf("the folder %q is a system folder", p)
		}
	}
	return nil
}

// ValidateBinds checks the folders of a media server.
func ValidateBinds(binds []Bind) error {
	dst := map[string]bool{}
	for _, b := range binds {
		if err := ValidPath(b.Src); err != nil {
			return err
		}
		if err := ValidPath(b.Dst); err != nil {
			return err
		}
		if dst[b.Dst] {
			return fmt.Errorf("two folders are shown at %s", b.Dst)
		}
		dst[b.Dst] = true
	}
	return nil
}

// unitWord quotes a path for a unit file when it has spaces.
func unitWord(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// SandboxDropIn renders the systemd drop-in that confines the native
// service: the system read-only, its own folders writable, /srv/strata
// replaced by an empty read-only folder where only the shares it is given
// appear (read-only unless RW), no access to StrataOS's state nor to the
// passwords, and the graphics card only when it has one to use.
//
// Shared folders are usually private (ACLs for their users only): the
// service keeps its own account and gets one capability, reading any file
// (CAP_DAC_READ_SEARCH), plus writing (CAP_DAC_OVERRIDE) when a share is
// writable; everything outside its folders and shares is read-only or
// hidden, so the capability does not reach further.
func SandboxDropIn(d *Def, binds []Bind, gpu bool) (string, error) {
	if err := ValidateBinds(binds); err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by StrataOS (App Center → %s): sandbox of the media server. Do not edit;\n# change its folders from its page in StrataOS.\n[Service]\n", d.Name)
	caps := "CAP_DAC_READ_SEARCH"
	if slices.ContainsFunc(binds, func(x Bind) bool { return x.RW }) {
		caps += " CAP_DAC_OVERRIDE"
	}
	b.WriteString("AmbientCapabilities=" + caps + "\nCapabilityBoundingSet=" + caps + "\n")
	b.WriteString(`NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictSUIDSGID=yes
RestrictRealtime=yes
RestrictNamespaces=yes
LockPersonality=yes
KeyringMode=private
SystemCallArchitectures=native
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
InaccessiblePaths=-/var/lib/strata -/etc/strata -/etc/shadow -/etc/gshadow -/root
`)
	var rw []string
	for _, p := range slices.Concat(d.Data, d.Caches, d.Logs) {
		rw = append(rw, "-"+p)
	}
	b.WriteString("ReadWritePaths=" + strings.Join(rw, " ") + "\n")
	b.WriteString("TemporaryFileSystem=/srv/strata:ro\n")
	sorted := slices.Clone(binds)
	slices.SortFunc(sorted, func(x, y Bind) int { return strings.Compare(x.Dst, y.Dst) })
	for _, x := range sorted {
		key := "BindReadOnlyPaths"
		if x.RW {
			key = "BindPaths"
		}
		b.WriteString(key + "=" + unitWord(x.Src+":"+x.Dst) + "\n")
	}
	if gpu {
		b.WriteString("PrivateDevices=no\nDevicePolicy=closed\nDeviceAllow=char-drm rw\nSupplementaryGroups=render video\n")
	} else {
		b.WriteString("PrivateDevices=yes\n")
	}
	return b.String(), nil
}

// ContainerOverride renders the compose override that gives the catalog
// container the same shares at the same paths (read-only unless RW), so
// its libraries are made the same way as the package's.
func ContainerOverride(d *Def, binds []Bind) (string, error) {
	if err := ValidateBinds(binds); err != nil {
		return "", err
	}
	if len(binds) == 0 {
		return "", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Written by StrataOS: shared folders of %s (its page in the App Center). Do not edit.\nservices:\n  %s:\n    volumes:\n", d.Name, d.ContainerService)
	sorted := slices.Clone(binds)
	slices.SortFunc(sorted, func(x, y Bind) int { return strings.Compare(x.Dst, y.Dst) })
	for _, x := range sorted {
		fmt.Fprintf(&b, "      - type: bind\n        source: %q\n        target: %q\n        read_only: %v\n", x.Src, x.Dst, !x.RW)
	}
	return b.String(), nil
}
