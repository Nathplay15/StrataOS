// Package syncthing integrates Syncthing with the NAS as a native Debian
// package from Syncthing's own signed APT repository (apt.syncthing.net,
// see packaging/scripts/install-syncthing.sh for why that repository and
// how its key is checked): one instance for the NAS, run by its own system
// account in a systemd sandbox where only the shared folders given to it
// are visible, its web interface on the loopback only (StrataOS serves it
// to administrators, internal/api/h_syncthing_gui.go), each shared folder
// given made a Syncthing folder, the move from an App Center container
// keeping its configuration and device ID, and the backup of its
// configuration.
//
// One instance rather than one per user: it is what the App Center
// container was (so the move is one to one), there is one device ID to
// pair the phones and computers with, one web interface, one set of ports
// (22000, 21027) and the administrator chooses which shared folders it
// syncs; the share permissions of the NAS still decide who sees the files.
//
// The pure parts (sandbox, folders, migration plan, config.xml rewrite) are
// tested on their inputs, the REST client against a fake server.
package syncthing

import (
	"path/filepath"
	"slices"
	"strings"
)

const (
	// Package is the Debian package (the same name in Debian and upstream;
	// the upstream repository is pinned above Debian's by the script).
	Package = "syncthing"
	// User is the system account that runs the instance of the NAS.
	User = "syncthing"
	// Service is the package's template unit for that account.
	Service = "syncthing@" + User + ".service"
	// Home holds config.xml, the device keys and the database.
	Home = "/var/lib/syncthing"
	// GUIAddr is where its web interface and REST API listen (loopback only).
	GUIAddr = "127.0.0.1:8384"
	// Script installs it (packaging/scripts).
	Script = "install-syncthing.sh"
	// DropIn is the sandbox StrataOS adds to the unit.
	DropIn = "/etc/systemd/system/" + Service + ".d/strataos.conf"
	// GUIPort is the HTTPS port of the NAS that serves the web interface
	// to its administrators.
	GUIPort = 7447
)

// Repo are the files of the APT source written by the script.
var Repo = []string{"/etc/apt/sources.list.d/syncthing.sources", "/etc/apt/keyrings/syncthing.gpg", "/etc/apt/preferences.d/syncthing.pref"}

// Arches with packages in the upstream repository (one suite for every
// Debian release).
var Arches = []string{"amd64", "arm64", "armhf", "armel", "i386"}

// Supported tells whether the repository has packages for this processor.
func Supported(arch string) bool { return slices.Contains(Arches, arch) }

// KeyFiles are the files of Home that make the identity and settings of
// the instance (backed up, moved from a container). The database is not:
// Syncthing rebuilds it by scanning the folders.
var KeyFiles = []string{"config.xml", "cert.pem", "key.pem", "https-cert.pem", "https-key.pem"}

// DBDirs are the databases of Syncthing 2 (index-v2) and 1 (LevelDB),
// moved from a container so nothing is scanned again (Syncthing 2 converts
// a version 1 database by itself).
var DBDirs = []string{"index-v2", "index-v0.14.0.db"}

// Installed tells whether the package is installed (dpkg's file list,
// cheap enough for the App Center).
func Installed() bool {
	m, _ := filepath.Glob(DpkgInfo + "/" + Package + "*.list")
	for _, p := range m {
		base := strings.TrimSuffix(filepath.Base(p), ".list")
		if base == Package || strings.HasPrefix(base, Package+":") {
			return true
		}
	}
	return false
}

// DpkgInfo is dpkg's database folder (a variable for tests).
var DpkgInfo = "/var/lib/dpkg/info"
