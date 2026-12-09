package platform

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// UserFolders are the folders a backup offers first: Documents, Desktop
// and Pictures of the user (their localized names on Linux, from
// user-dirs.dirs; on Windows, the OneDrive copies when the known folders
// moved there).
func UserFolders() []string {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	if runtime.GOOS == "linux" {
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		b, _ := os.ReadFile(filepath.Join(cfg, "user-dirs.dirs"))
		return xdgFolders(string(b), home)
	}
	var out []string
	for _, n := range []string{"Documents", "Desktop", "Pictures"} {
		p := filepath.Join(home, n)
		if runtime.GOOS == "windows" {
			if od := os.Getenv("OneDrive"); od != "" {
				if st, err := os.Stat(filepath.Join(od, n)); err == nil && st.IsDir() {
					if _, err := os.Stat(p); err != nil {
						p = filepath.Join(od, n)
					}
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// xdgFolders reads Documents, Desktop and Pictures in user-dirs.dirs
// (XDG_DOCUMENTS_DIR="$HOME/Documents"); missing entries take the English
// names. A folder set to the home itself (the spec's "disabled") is left out.
func xdgFolders(conf, home string) []string {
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
	var out []string
	for _, k := range []struct{ key, def string }{{"XDG_DOCUMENTS_DIR", "Documents"}, {"XDG_DESKTOP_DIR", "Desktop"}, {"XDG_PICTURES_DIR", "Pictures"}} {
		p, ok := vals[k.key]
		if !ok {
			p = filepath.Join(home, k.def)
		}
		if p == filepath.Clean(home) {
			continue
		}
		out = append(out, p)
	}
	return out
}
