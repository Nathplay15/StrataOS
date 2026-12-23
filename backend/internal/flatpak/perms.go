package flatpak

import (
	"slices"
	"strings"
)

// Permissions are what an app's sandbox lets it reach, said plainly (the
// interface translates the ids). The app runs as the TV account, so even
// "files" means the files that account may read, not the NAS's shares.
type Permissions struct {
	// Items, in this order when present:
	//   internet   it uses the Internet
	//   sound      it plays sound
	//   gamepads   gamepads and other input devices
	//   devices    all devices (gamepads, USB, webcams…)
	//   bluetooth  Bluetooth
	//   files-own  its own folders (Music, Videos, Downloads…)
	//   files-home the whole folder of the TV account
	//   files-all  every file and disk the TV account can read
	//   services   system services (disks, power…)
	//   programs   other programs of the session
	Items []string `json:"items"`
	// Weak: the sandbox does not really hold it in (all files, the
	// session or system bus, or Flatpak's own service, which can start
	// programs outside the sandbox).
	Weak bool `json:"weak"`
}

var permOrder = []string{"internet", "sound", "gamepads", "devices", "bluetooth", "files-own", "files-home", "files-all", "services", "programs"}

// ParsePermissions reads an app's metadata ([Context], the bus
// policies), as "flatpak info --show-metadata" prints it.
func ParsePermissions(metadata []byte) Permissions {
	kf := keyFile(metadata)
	ctx := kf["Context"]
	list := func(k string) []string {
		var out []string
		for _, v := range strings.Split(ctx[k], ";") {
			if v = strings.TrimSpace(v); v != "" && !strings.HasPrefix(v, "!") {
				out = append(out, v)
			}
		}
		return out
	}
	set := map[string]bool{}
	weak := false
	shared, sockets, devices, features := list("shared"), list("sockets"), list("devices"), list("features")
	if slices.Contains(shared, "network") {
		set["internet"] = true
	}
	if slices.Contains(sockets, "pulseaudio") {
		set["sound"] = true
	}
	if slices.Contains(devices, "all") {
		set["devices"] = true
	} else if slices.Contains(devices, "input") {
		set["gamepads"] = true
	}
	if slices.Contains(features, "bluetooth") {
		set["bluetooth"] = true
	}
	if slices.Contains(sockets, "system-bus") {
		set["services"], weak = true, true
	}
	if slices.Contains(sockets, "session-bus") {
		set["programs"], weak = true, true
	}
	for _, f := range list("filesystems") {
		f, _, _ = strings.Cut(f, ":") // :ro, :rw, :create
		switch {
		case f == "host" || f == "host-os" || f == "host-etc" || f == "/" || f == "/mnt" || f == "/media" || f == "/run/media" || f == "/srv":
			set["files-all"], weak = true, weak || f == "host" || f == "host-os" || f == "host-etc" || f == "/"
		case f == "home" || f == "~":
			set["files-home"] = true
		case strings.HasPrefix(f, "xdg-run/") || strings.HasPrefix(f, "xdg-config/") || strings.HasPrefix(f, "xdg-cache/") || strings.HasPrefix(f, "xdg-data/"):
			// Its own sockets and settings: nothing a person would call files.
		case strings.HasPrefix(f, "xdg-") || strings.HasPrefix(f, "~/"):
			set["files-own"] = true
		case strings.HasPrefix(f, "/"):
			set["files-all"] = true
		}
	}
	for _, bus := range []string{"Session Bus Policy", "System Bus Policy"} {
		for name, v := range kf[bus] {
			if v != "talk" && v != "own" {
				continue
			}
			switch {
			case name == "org.freedesktop.Flatpak" || strings.HasPrefix(name, "org.freedesktop.Flatpak."):
				set["programs"], weak = true, true
			case name == "org.bluez":
				set["bluetooth"] = true
			case bus == "System Bus Policy":
				set["services"] = true
			}
		}
	}
	p := Permissions{Items: []string{}, Weak: weak}
	for _, k := range permOrder {
		if set[k] {
			p.Items = append(p.Items, k)
		}
	}
	return p
}
