package removable

import (
	"os"
	"os/user"
	"path/filepath"
	"runtime"
)

// Roots are the folders where the system mounts removable volumes
// (STRATAOS_MEDIA_ROOTS, a list of folders, replaces them: tests and demos).
func Roots() []string {
	if l := os.Getenv("STRATAOS_MEDIA_ROOTS"); l != "" {
		return filepath.SplitList(l)
	}
	switch runtime.GOOS {
	case "darwin":
		return []string{"/Volumes"}
	case "windows":
		return nil // drive letters: Drives()
	}
	name := os.Getenv("USER")
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	return []string{filepath.Join("/media", name), filepath.Join("/run/media", name), "/media"}
}

// Current lists the volumes with photos plugged in now.
func Current() []Volume {
	if runtime.GOOS == "windows" {
		var out []Volume
		for _, d := range Drives() {
			if v, ok := Check(d, driveLabel(d)); ok {
				out = append(out, v)
			}
		}
		return out
	}
	// macOS mounts the system disk in /Volumes too: it has no DCIM at its top.
	return Find(Roots())
}
