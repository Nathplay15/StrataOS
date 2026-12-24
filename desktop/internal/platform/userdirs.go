package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// KnownFolders are the keys of the user's folders a backup can name
// without a path (an administrator's backup plan does: the same plan fits
// a PC, a Mac and Linux).
var KnownFolders = []string{"documents", "desktop", "pictures", "music", "videos", "downloads"}

// knownNames: the English folder names in the home (Videos is Movies on a Mac).
var knownNames = map[string]string{"documents": "Documents", "desktop": "Desktop", "pictures": "Pictures", "music": "Music", "videos": "Videos", "downloads": "Downloads"}

// xdgKeys: the keys of user-dirs.dirs.
var xdgKeys = map[string]string{"documents": "XDG_DOCUMENTS_DIR", "desktop": "XDG_DESKTOP_DIR", "pictures": "XDG_PICTURES_DIR", "music": "XDG_MUSIC_DIR", "videos": "XDG_VIDEOS_DIR", "downloads": "XDG_DOWNLOAD_DIR"}

// UserFolders are the folders a backup offers first: Documents, Desktop
// and Pictures of the user (their localized names on Linux, from
// user-dirs.dirs; on Windows, the OneDrive copies when the known folders
// moved there).
func UserFolders() []string {
	var out []string
	for _, k := range []string{"documents", "desktop", "pictures"} {
		if p := KnownFolder(k); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// KnownFolder is the path of a folder of KnownFolders on this computer
// ("" when unknown or turned off). "~/rel" names a folder of the home.
func KnownFolder(key string) string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return knownFolder(key, home, runtime.GOOS, xdgConf, os.Getenv("OneDrive"), dirExists)
}

func xdgConf() string {
	home, _ := os.UserHomeDir()
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if cfg == "" {
		cfg = filepath.Join(home, ".config")
	}
	b, _ := os.ReadFile(filepath.Join(cfg, "user-dirs.dirs"))
	return string(b)
}

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func knownFolder(key, home, goos string, conf func() string, oneDrive string, exists func(string) bool) string {
	if rel, ok := strings.CutPrefix(key, "~/"); ok {
		rel = filepath.Clean(filepath.FromSlash(rel))
		if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return ""
		}
		return filepath.Join(home, rel)
	}
	name, ok := knownNames[key]
	if !ok {
		return ""
	}
	switch goos {
	case "linux":
		return xdgFolder(conf(), home, key)
	case "darwin":
		if key == "videos" {
			name = "Movies"
		}
	case "windows":
		p := filepath.Join(home, name)
		// Known folders moved to OneDrive (its backup of the PC).
		if oneDrive != "" && (key == "documents" || key == "desktop" || key == "pictures") && !exists(p) && exists(filepath.Join(oneDrive, name)) {
			return filepath.Join(oneDrive, name)
		}
		return p
	}
	return filepath.Join(home, name)
}

// xdgVals reads user-dirs.dirs (XDG_DOCUMENTS_DIR="$HOME/Documents").
func xdgVals(conf, home string) map[string]string {
	vals := map[string]string{}
	for _, line := range strings.Split(conf, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || strings.HasPrefix(k, "#") {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"`)
		v = strings.Replace(v, "$HOME", home, 1)
		if !filepath.IsAbs(v) {
			continue
		}
		vals[k] = filepath.Clean(v)
	}
	return vals
}

// xdgFolder is one folder of user-dirs.dirs; a missing entry takes the
// English name, one set to the home itself (the spec's "disabled") is "".
func xdgFolder(conf, home, key string) string {
	p, ok := xdgVals(conf, home)[xdgKeys[key]]
	if !ok {
		p = filepath.Join(home, knownNames[key])
	}
	if p == filepath.Clean(home) {
		return ""
	}
	return p
}

// xdgFolders reads Documents, Desktop and Pictures in user-dirs.dirs.
func xdgFolders(conf, home string) []string {
	var out []string
	for _, k := range []string{"documents", "desktop", "pictures"} {
		if p := xdgFolder(conf, home, k); p != "" {
			out = append(out, p)
		}
	}
	return out
}
