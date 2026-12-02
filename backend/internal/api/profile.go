package api

import (
	"context"
	"log/slog"
	"os"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/system"
)

// The low-resource profile, for a NAS with 2 GB of RAM or less or a
// Raspberry Pi (automatic), or chosen in the settings: a tighter Go memory
// limit, compressed swap in RAM (zram, zstd, half the RAM), a journal kept
// under 100 MB, and the background indexing of the full-text search and the
// photos off unless turned on.

const lowRAM = 2304 << 20 // "2 GB" boards report a little less than 2 GiB, 2.25 GiB leaves room

// profileAuto tells whether the hardware calls for the low-resource profile,
// and why.
func profileAuto() (bool, string) {
	if b, err := os.ReadFile("/proc/device-tree/model"); err == nil && strings.Contains(string(b), "Raspberry Pi") {
		return true, "raspberry-pi"
	}
	if t := system.MemInfo()["MemTotal"]; t > 0 && t <= lowRAM {
		return true, "ram"
	}
	return false, ""
}

// lowResource tells whether the low-resource profile is in effect.
func (s *Server) lowResource() bool {
	var p string
	s.store.Read(func(st *store.State) { p = st.Settings.ResourceProfile })
	switch p {
	case "low":
		return true
	case "normal":
		return false
	}
	auto, _ := profileAuto()
	return auto
}

// backgroundIndexing tells whether the full-text and photo indexes refresh
// by themselves.
func (s *Server) backgroundIndexing() bool {
	var m string
	s.store.Read(func(st *store.State) { m = st.Settings.BackgroundIndex })
	switch m {
	case "on":
		return true
	case "off":
		return false
	}
	return !s.lowResource()
}

// goMemory sets the Go garbage collector for the profile and the RAM, unless
// GOMEMLIMIT or GOGC are set in the environment (a systemd drop-in wins):
// a soft limit of a quarter of the RAM (a sixth, at least 160 MiB, and GC
// at 50 % growth in the low-resource profile).
func goMemory(low bool) {
	total := system.MemInfo()["MemTotal"]
	if total <= 0 {
		return
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		limit := total / 4
		if low {
			limit = max(total/6, 160<<20)
		}
		debug.SetMemoryLimit(limit)
	}
	if os.Getenv("GOGC") == "" {
		if low {
			debug.SetGCPercent(50)
		} else {
			debug.SetGCPercent(100)
		}
	}
}

const (
	zramConf      = "/etc/systemd/zram-generator.conf"
	journaldDrop  = "/etc/systemd/journald.conf.d/50-strataos-low-resource.conf"
	profileMarker = "# Written by StrataOS (low-resource profile)"
)

var profileMu sync.Mutex

// applyProfile puts the system in step with the profile: at start and when
// the settings change.
func (s *Server) applyProfile() {
	profileMu.Lock()
	defer profileMu.Unlock()
	low := s.lowResource()
	goMemory(low)
	if os.Geteuid() != 0 {
		return
	}
	journal := profileMarker + "\n[Journal]\nSystemMaxUse=100M\nRuntimeMaxUse=50M\n"
	if low {
		if writeIfChanged(journaldDrop, journal) {
			_, _ = sys.Run("systemctl", "restart", "systemd-journald.service")
		}
	} else if ours(journaldDrop) {
		_ = os.Remove(journaldDrop)
		_, _ = sys.Run("systemctl", "restart", "systemd-journald.service")
	}
	s.applyZram(low)
}

// applyZram turns the zram swap on or off. systemd-zram-generator is installed
// when the profile needs it (it is in the Raspberry Pi image); its default
// configuration (/usr/lib) is replaced by ours, so that installing it never
// adds swap to a NAS of the normal profile.
func (s *Server) applyZram(low bool) {
	const on = profileMarker + "\n[zram0]\nzram-size = ram / 2\ncompression-algorithm = zstd\nswap-priority = 100\n"
	const off = profileMarker + "\n# No zram swap outside the low-resource profile.\n"
	installed := sys.Has("/usr/lib/systemd/system-generators/zram-generator")
	if low && !installed {
		s.bg.Go(func() {
			if _, err := sys.RunOpts(context.Background(), sys.Opts{Timeout: 10 * time.Minute, Env: []string{"DEBIAN_FRONTEND=noninteractive", "APT_LISTCHANGES_FRONTEND=none"}},
				"apt-get", "install", "-y", "--no-install-recommends", "systemd-zram-generator"); err != nil {
				slog.Warn("low-resource profile: zram swap not installed", "err", err)
				return
			}
			s.applyZram(s.lowResource())
		})
		return
	}
	if !installed {
		return
	}
	want := off
	if low {
		want = on
	}
	if _, err := os.Stat(zramConf); err == nil && !ours(zramConf) {
		return // the administrator's own configuration
	}
	if !writeIfChanged(zramConf, want) {
		return
	}
	_, _ = sys.Run("systemctl", "daemon-reload")
	if low {
		_, _ = sys.Run("systemctl", "restart", "systemd-zram-setup@zram0.service")
	} else {
		_, _ = sys.Run("systemctl", "stop", "systemd-zram-setup@zram0.service")
	}
}

// ours tells whether a file was written by applyProfile.
func ours(p string) bool {
	b, err := os.ReadFile(p)
	return err == nil && strings.HasPrefix(string(b), profileMarker)
}

// writeIfChanged writes content to p when it differs, and tells whether it did.
func writeIfChanged(p, content string) bool {
	if b, err := os.ReadFile(p); err == nil && string(b) == content {
		return false
	}
	if err := os.MkdirAll(dirOf(p), 0o755); err != nil {
		return false
	}
	return sys.WriteFileAtomic(p, []byte(content), 0o644) == nil
}

func dirOf(p string) string {
	if i := strings.LastIndexByte(p, '/'); i > 0 {
		return p[:i]
	}
	return "."
}
