package syncthing

import (
	"fmt"
	"slices"
	"strings"

	"strataos/internal/mediasrv"
)

// Bind is a folder Syncthing sees (the shared folders given to it, or a
// folder a moved container synced): the same type as the media servers'.
type Bind = mediasrv.Bind

// unitWord quotes a path for a unit file when it has spaces.
func unitWord(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// SandboxDropIn renders the drop-in that runs the NAS's instance and
// confines it, on top of the package's own hardening: its home and web
// interface on the loopback, the system read-only, /srv/strata replaced by
// an empty read-only folder where only the folders it is given appear
// (read-only unless RW: a read-only share is a "send only" folder), no
// access to StrataOS's state nor to the passwords.
//
// Shared folders are private (ACLs for their users): the service keeps its
// own account and gets reading any file (CAP_DAC_READ_SEARCH), plus writing
// (CAP_DAC_OVERRIDE) when a folder is writable; outside its folders
// everything is read-only or hidden, so the capability reaches no further.
// The package's CAP_CHOWN/CAP_FOWNER (ownership sync, off by default) are
// left out. UMask 0002 with ignorePerms on the folders: files it writes
// keep the group and default ACLs of the share, so the family can open them.
func SandboxDropIn(binds []Bind) (string, error) {
	if err := mediasrv.ValidateBinds(binds); err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Written by StrataOS (App Center → Syncthing): how the NAS's Syncthing runs\n# and what it can see. Do not edit; change its folders from its page in StrataOS.\n[Service]\n")
	fmt.Fprintf(&b, "Environment=STNODEFAULTFOLDER=1 STNOUPGRADE=1\nExecStart=\nExecStart=/usr/bin/syncthing serve --no-browser --no-restart --home=%s --gui-address=%s\n", Home, GUIAddr)
	caps := "CAP_DAC_READ_SEARCH"
	if slices.ContainsFunc(binds, func(x Bind) bool { return x.RW }) {
		caps += " CAP_DAC_OVERRIDE"
	}
	// Empty first: the package's own sets are replaced, not added to.
	b.WriteString("CapabilityBoundingSet=\nCapabilityBoundingSet=" + caps + "\nAmbientCapabilities=\nAmbientCapabilities=" + caps + "\n")
	b.WriteString(`UMask=0002
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
PrivateDevices=yes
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
	b.WriteString("ReadWritePaths=" + Home + "\n")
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
	return b.String(), nil
}
