package syncthing

import (
	"encoding/xml"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"strataos/internal/mediasrv"
)

// Config is what StrataOS reads in a config.xml.
type Config struct {
	Folders []struct {
		ID    string `xml:"id,attr"`
		Label string `xml:"label,attr"`
		Path  string `xml:"path,attr"`
		Type  string `xml:"type,attr"`
	} `xml:"folder"`
	Devices []struct {
		ID   string `xml:"id,attr"`
		Name string `xml:"name,attr"`
	} `xml:"device"`
	GUI struct {
		APIKey string `xml:"apikey"`
	} `xml:"gui"`
}

// ParseConfig reads a config.xml.
func ParseConfig(b []byte) (Config, error) {
	var c Config
	if err := xml.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("config.xml: %w", err)
	}
	return c, nil
}

// Mount is a folder of the container (docker inspect: Source on the NAS,
// Destination in the container).
type Mount = mediasrv.Mount

// Copy is one file or folder copied from the container's home to Home.
type Copy struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Migration moves an App Center container to the package, keeping its
// settings, its device ID (cert.pem, key.pem: the devices paired with it
// know the NAS by it) and its database: what is copied, the paths of its
// folders on the NAS, and the folders the package is given.
type Migration struct {
	Home   string            `json:"home"` // the container's Syncthing home on the NAS
	Copies []Copy            `json:"copies"`
	Paths  map[string]string `json:"paths"` // folder path in the container → on the NAS
	Binds  []Bind            `json:"binds"`
	IDs    map[string]string `json:"ids"`              // share path → folder ID (a folder that is a whole share)
	Lost   []string          `json:"lost,omitempty"`   // folders not in a folder of the NAS (inside the container)
	Refuse []string          `json:"refuse,omitempty"` // folders that cannot be given (system folders…)
}

// hostPath maps a path of the container to the NAS through its mounts (the
// longest destination holding it); "" when no mount holds it.
func hostPath(mounts []Mount, p string) (string, bool) {
	best := -1
	for i, m := range mounts {
		if p == m.Destination || strings.HasPrefix(p, m.Destination+"/") {
			if best < 0 || len(m.Destination) > len(mounts[best].Destination) {
				best = i
			}
		}
	}
	if best < 0 {
		return "", false
	}
	m := mounts[best]
	return filepath.Join(m.Source, strings.TrimPrefix(p, m.Destination)), m.RW
}

// FindHome finds the container's Syncthing home on the NAS: the folder of
// a mount (linuxserver image: /config) or its config subfolder (official
// image: /var/syncthing/config) that holds config.xml.
func FindHome(mounts []Mount, exists func(string) bool) string {
	for _, dst := range []string{"/config", "/var/syncthing/config", "/var/syncthing"} {
		if src, _ := hostPath(mounts, dst); src != "" && mediasrv.ValidPath(src) == nil && exists(filepath.Join(src, "config.xml")) {
			return src
		}
	}
	return ""
}

// PlanMigration builds the move of the container whose mounts are given,
// from its config.xml (conf), the shared folders of the NAS and exists
// (what the home holds). ok is false when its home is not in a folder of
// the NAS (a named volume: nothing to copy from).
func PlanMigration(mounts []Mount, conf Config, home string, shares []mediasrv.Share, exists func(string) bool) (m Migration, ok bool) {
	if home == "" {
		return m, false
	}
	m.Home, m.Paths, m.IDs = home, map[string]string{}, map[string]string{}
	for _, f := range slices.Concat(KeyFiles, DBDirs) {
		if p := filepath.Join(home, f); exists(p) {
			m.Copies = append(m.Copies, Copy{p, filepath.Join(Home, f)})
		}
	}
	for _, f := range conf.Folders {
		if f.Path == "" || strings.HasPrefix(f.Path, "~") {
			m.Lost = append(m.Lost, f.Label+" ("+f.Path+")")
			continue
		}
		host, rw := hostPath(mounts, filepath.Clean(f.Path))
		if host == "" {
			m.Lost = append(m.Lost, f.Label+" ("+f.Path+")")
			continue
		}
		if mediasrv.ValidPath(host) != nil {
			m.Refuse = append(m.Refuse, f.Label+" ("+host+")")
			continue
		}
		m.Paths[f.Path] = host
		b := Bind{Src: host, Dst: host, RW: rw}
		if i := slices.IndexFunc(shares, func(s mediasrv.Share) bool { return s.Path == host }); i >= 0 {
			b.Share = shares[i].Name
			m.IDs[host] = f.ID
		}
		// A folder inside another one given: the outer one shows it.
		if slices.ContainsFunc(m.Binds, func(x Bind) bool { return x.Src == host }) {
			continue
		}
		m.Binds = append(m.Binds, b)
	}
	m.Binds = slices.DeleteFunc(m.Binds, func(b Bind) bool {
		return slices.ContainsFunc(m.Binds, func(o Bind) bool { return o.Src != b.Src && strings.HasPrefix(b.Src, o.Src+"/") && (o.RW || !b.RW) })
	})
	slices.SortFunc(m.Binds, func(x, y Bind) int { return strings.Compare(x.Src, y.Src) })
	return m, true
}

var folderTagRe = regexp.MustCompile(`<folder\s[^>]*>`)
var pathAttrRe = regexp.MustCompile(`(\spath=")([^"]*)(")`)

// RewritePaths changes the paths of the folders of a config.xml (top-level
// <folder> elements only, those in paths), keeping everything else as it
// is: Syncthing reads them at its next start and finds its files (and its
// .stfolder marker) at their path on the NAS.
func RewritePaths(conf []byte, paths map[string]string) []byte {
	return folderTagRe.ReplaceAllFunc(conf, func(tag []byte) []byte {
		return pathAttrRe.ReplaceAllFunc(tag, func(attr []byte) []byte {
			sm := pathAttrRe.FindSubmatch(attr)
			old := html.UnescapeString(string(sm[2]))
			if to, ok := paths[old]; ok {
				return []byte(string(sm[1]) + xmlEscape(to) + string(sm[3]))
			}
			return attr
		})
	})
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return strings.ReplaceAll(b.String(), `"`, "&#34;")
}
