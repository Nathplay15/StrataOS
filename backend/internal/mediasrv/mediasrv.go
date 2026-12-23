// Package mediasrv integrates the media servers Jellyfin and Plex with the
// NAS, whether they run in a Docker container (App Center catalog) or as a
// native Debian package from their makers' own signed APT repositories:
// the shares they see (read-only by default), the systemd sandbox of the
// native service, the libraries made from the Media/Music/Photos shares,
// hardware transcoding, the move from the container to the package keeping
// the data, and which way to install is advised on this hardware.
//
// The pure parts (definitions, sandbox, libraries, migration plan, advice)
// are tested on their inputs; the HTTP clients of Jellyfin and Plex are
// tested against fake servers.
package mediasrv

import (
	"os"
	"slices"
	"strings"
)

// Modes of an install.
const (
	ModeNative    = "native"    // Debian package from the upstream repository
	ModeContainer = "container" // App Center Docker stack
)

// Def describes one media server.
type Def struct {
	ID      string `json:"id"` // also its App Center catalog id and component id
	Name    string `json:"name"`
	License string `json:"license"` // SPDX id, or "proprietary"
	// Package is the main Debian package (installed when dpkg says so);
	// Packages every package it may bring (purged on uninstall).
	Package  string   `json:"package"`
	Packages []string `json:"-"`
	Service  string   `json:"-"` // systemd unit of the package
	User     string   `json:"-"` // system account of the package
	Port     int      `json:"port"`
	// Script installs it from the upstream repository (packaging/scripts).
	Script string `json:"-"`
	// Repo: the APT source and keyring written by the script.
	Repo []string `json:"-"`
	// Data: its settings and databases (backed up, migrated); Caches and
	// Logs are written too but never backed up.
	Data   []string `json:"-"`
	Caches []string `json:"-"`
	Logs   []string `json:"-"`
	// ContainerService: the compose service of the catalog app.
	ContainerService string `json:"-"`
	// Arches with packages upstream; Suites the Debian releases it
	// publishes ("" = one suite for every release).
	Arches []string `json:"-"`
	Suites []string `json:"-"`
}

// Jellyfin and Plex. Their packages, accounts and folders are those of the
// upstream packages (jellyfin: /var/lib/jellyfin, /etc/jellyfin;
// plexmediaserver: /var/lib/plexmediaserver).
var Servers = []Def{
	{ID: "jellyfin", Name: "Jellyfin", License: "GPL-2.0-only", Package: "jellyfin-server",
		Packages: []string{"jellyfin", "jellyfin-server", "jellyfin-web", "jellyfin-ffmpeg7", "jellyfin-ffmpeg6"},
		Service:  "jellyfin.service", User: "jellyfin", Port: 8096, Script: "install-jellyfin.sh",
		Repo:   []string{"/etc/apt/sources.list.d/jellyfin.sources", "/etc/apt/keyrings/jellyfin.gpg"},
		Data:   []string{"/var/lib/jellyfin", "/etc/jellyfin"},
		Caches: []string{"/var/cache/jellyfin"}, Logs: []string{"/var/log/jellyfin"},
		ContainerService: "jellyfin", Arches: []string{"amd64", "arm64"}, Suites: []string{"bookworm", "trixie"}},
	{ID: "plex", Name: "Plex", License: "proprietary", Package: "plexmediaserver",
		Packages: []string{"plexmediaserver"},
		Service:  "plexmediaserver.service", User: "plex", Port: 32400, Script: "install-plex.sh",
		Repo:             []string{"/etc/apt/sources.list.d/plex.list", "/etc/apt/keyrings/plexmediaserver.v2.gpg"},
		Data:             []string{"/var/lib/plexmediaserver"},
		ContainerService: "plex", Arches: []string{"amd64", "arm64"}},
}

// Find returns the media server with this id (nil when unknown).
func Find(id string) *Def {
	for i := range Servers {
		if Servers[i].ID == id {
			return &Servers[i]
		}
	}
	return nil
}

// DropIn is the sandbox file StrataOS adds to the package's unit.
func (d *Def) DropIn() string {
	return "/etc/systemd/system/" + d.Service + ".d/strataos.conf"
}

// Proprietary tells whether the server is closed source.
func (d *Def) Proprietary() bool { return d.License == "proprietary" }

// Supported tells whether upstream publishes packages for this
// architecture and Debian release.
func (d *Def) Supported(arch, suite string) bool {
	if !slices.Contains(d.Arches, arch) {
		return false
	}
	return len(d.Suites) == 0 || slices.Contains(d.Suites, suite)
}

// Advice is the way to install a media server advised on this NAS.
type Advice struct {
	Mode string `json:"mode"` // ModeNative, ModeContainer, or "" (cannot be installed)
	// Reason (stable code, translated by the interface):
	//   installed: it is already installed this way;
	//   native: the package is the most reliable here (no Docker engine to
	//     run, the graphics card used directly, started with the NAS and
	//     updated with the system);
	//   unsupported: upstream has no package for this processor or Debian
	//     release, the container is used;
	//   none: neither is possible (no package, no Docker).
	Reason string `json:"reason"`
}

// Facts are what the advice depends on.
type Facts struct {
	Arch, Suite string
	Native      bool // the package is installed
	Container   bool // a catalog stack runs it
	Docker      bool // Docker is installed or can be (always true on supported systems)
}

// Advise picks how to install d: the way it is installed already, else the
// native package where upstream supports the hardware (less memory without
// the Docker engine, which matters on small NAS, and the vendor's own
// ffmpeg and drivers next to the graphics card), else the container.
func Advise(d *Def, f Facts) Advice {
	switch {
	case f.Native:
		return Advice{ModeNative, "installed"}
	case f.Container:
		return Advice{ModeContainer, "installed"}
	case d.Supported(f.Arch, f.Suite):
		return Advice{ModeNative, "native"}
	case f.Docker:
		return Advice{ModeContainer, "unsupported"}
	}
	return Advice{"", "none"}
}

// Suite returns the Debian release codename of this system.
func Suite() string {
	b, err := os.ReadFile("/etc/os-release")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "VERSION_CODENAME="); ok {
			return strings.Trim(v, `"' `)
		}
	}
	return ""
}
