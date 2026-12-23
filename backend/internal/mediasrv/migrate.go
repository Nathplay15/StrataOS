package mediasrv

import (
	"path/filepath"
	"slices"
	"strings"
)

// Mount is a folder of the container (docker inspect: Source on the NAS,
// Destination in the container).
type Mount struct {
	Source      string `json:"source"`
	Destination string `json:"destination"`
	RW          bool   `json:"rw"`
}

// Copy is one folder copied from the container's data to the package's.
type Copy struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Migration moves a container install to the package keeping its data:
// what is copied, and the shares at the paths the container saw them at,
// so the libraries, watched states and playlists stay valid.
type Migration struct {
	Config string `json:"config"` // the container's /config on the NAS
	Copies []Copy `json:"copies"`
	Binds  []Bind `json:"binds"`
}

// containerOwn are the container folders that hold the server's own data
// (not media): never given to the package as a share.
var containerOwn = []string{"/config", "/cache", "/transcode", "/transcodes", "/tmp"}

// PlanMigration builds the migration of the container whose mounts are
// given. exists tells whether a path exists on the NAS (the layout of the
// /config folder differs between images). ok is false when the container
// has no /config folder on the NAS (a named volume: nothing to copy from).
func PlanMigration(d *Def, mounts []Mount, exists func(string) bool) (m Migration, ok bool) {
	for _, mt := range mounts {
		if mt.Destination == "/config" {
			m.Config = mt.Source
		}
	}
	if m.Config == "" || ValidPath(m.Config) != nil {
		return m, false
	}
	for _, mt := range mounts {
		if slices.Contains(containerOwn, mt.Destination) || ValidPath(mt.Source) != nil || ValidPath(mt.Destination) != nil {
			continue
		}
		m.Binds = append(m.Binds, Bind{Src: mt.Source, Dst: mt.Destination, RW: mt.RW})
	}
	cfg := m.Config
	switch d.ID {
	case "jellyfin":
		// Official image: data folder /config, settings /config/config.
		// linuxserver image: settings /config, data /config/data.
		data, conf := cfg, filepath.Join(cfg, "config")
		if !exists(filepath.Join(conf, "system.xml")) && exists(filepath.Join(cfg, "data")) {
			data, conf = filepath.Join(cfg, "data"), cfg
		}
		m.Copies = append(m.Copies, Copy{conf, "/etc/jellyfin"})
		for _, sub := range []string{"data", "metadata", "plugins", "root"} {
			if p := filepath.Join(data, sub); exists(p) {
				m.Copies = append(m.Copies, Copy{p, "/var/lib/jellyfin/" + sub})
			}
		}
	case "plex":
		m.Copies = append(m.Copies, Copy{filepath.Join(cfg, "Library"), "/var/lib/plexmediaserver/Library"})
	}
	return m, true
}

// containerPath tells whether p is a path inside the container that the
// package does not have (a transcoding folder of the container).
func containerPath(p string) bool {
	for _, c := range containerOwn {
		if p == c || strings.HasPrefix(p, c+"/") {
			return true
		}
	}
	return false
}
