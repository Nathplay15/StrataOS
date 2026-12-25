package api

import (
	"context"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"strataos/internal/docker"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// Services that most NAS never use are left stopped until a setting needs
// them (0.15.5), at start and after the settings change:
//   - wpa_supplicant.service, the D-Bus instance: StrataOS runs its own
//     wpa_supplicant@<link> for the Wi-Fi links it configures;
//   - winbind, until the NAS joins an Active Directory domain (the join
//     enables it);
//   - nmbd, the NetBIOS name service, unless turned off in the settings
//     (Settings.NoNetBIOS; on by default for Windows clients older than 10);
//   - the NUT units, until a UPS is configured (ups.Apply enables them);
//   - man-db.timer (manual page index of a server nobody reads man on);
//   - unattended-upgrades (apt-daily-upgrade.timer) while the StrataOS
//     maintenance window installs the security updates: one updater, the
//     one that knows the window, the tasks to wait for and the restore point;
//   - Docker, until the first container or stack exists (dockerWake starts it).

var serviceDefaultsMu sync.Mutex

// unitState returns "enabled"/"disabled"/… for each unit (one systemctl call).
func unitStates(units ...string) map[string]string {
	out, _ := sys.Run("systemctl", append([]string{"is-enabled"}, units...)...)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	m := map[string]string{}
	for i, u := range units {
		if i < len(lines) {
			m[u] = strings.TrimSpace(lines[i])
		}
	}
	return m
}

// dockerDormantFile marks Docker as stopped by StrataOS (no container, no
// stack): the API wakes it when something needs it.
func (s *Server) dockerDormantFile() string { return filepath.Join(s.dataDir, "docker-dormant") }

func (s *Server) applyServiceDefaults() {
	if os.Geteuid() != 0 {
		return
	}
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		return
	}
	serviceDefaultsMu.Lock()
	defer serviceDefaultsMu.Unlock()
	var set store.Settings
	var ad, ups bool
	var updates store.AutoUpdates
	s.store.Read(func(st *store.State) {
		set, updates = st.Settings, st.Updates
		ad = st.Directory.Type == "ad"
		ups = st.UPS != nil && st.UPS.Mode != "" && st.UPS.Mode != "off"
	})
	units := []string{"wpa_supplicant.service", "winbind.service", "nmbd.service", "nut-server.service", "nut-monitor.service",
		"nut-driver-enumerator.path", "nut-driver.target", "man-db.timer", "apt-daily-upgrade.timer"}
	st := unitStates(units...)
	disable := func(u string) {
		if st[u] == "enabled" {
			if _, err := sys.Run("systemctl", "disable", "--now", u); err == nil {
				slog.Info("service left stopped until needed", "unit", u)
			}
		}
	}
	enable := func(u string) {
		if st[u] == "disabled" {
			_, _ = sys.Run("systemctl", "enable", "--now", u)
		}
	}
	disable("wpa_supplicant.service")
	if !ad {
		disable("winbind.service")
	}
	if set.NoNetBIOS && !ad {
		disable("nmbd.service")
	} else {
		enable("nmbd.service")
	}
	if !ups && nutModeNone() {
		for _, u := range []string{"nut-monitor.service", "nut-server.service", "nut-driver-enumerator.path", "nut-driver.target"} {
			disable(u)
		}
	}
	disable("man-db.timer")
	uuMark := filepath.Join(s.dataDir, "unattended-upgrades-off")
	if updates.Security == store.UpdateInstall {
		if st["apt-daily-upgrade.timer"] == "enabled" {
			disable("apt-daily-upgrade.timer")
			_ = os.WriteFile(uuMark, nil, 0o600)
		}
	} else if _, err := os.Stat(uuMark); err == nil {
		// Turned off in StrataOS: Debian's own updater again, as before.
		enable("apt-daily-upgrade.timer")
		_ = os.Remove(uuMark)
	}
	s.dockerSleepIfUnused()
}

// nutModeNone tells whether NUT is configured by nobody (/etc/nut/nut.conf
// MODE=none, the package default, or no file): a UPS set up by hand outside
// StrataOS keeps its services.
func nutModeNone() bool {
	b, err := os.ReadFile("/etc/nut/nut.conf")
	if err != nil {
		return true
	}
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		if v, ok := strings.CutPrefix(l, "MODE="); ok {
			return strings.Trim(strings.TrimSpace(v), `"'`) == "none"
		}
	}
	return true
}

// dockerInstalled tells whether Docker Engine is installed (running or not).
func dockerInstalled() bool { return sys.Has("dockerd") }

// dockerSleepIfUnused stops Docker (and its socket and containerd) when it has
// no container and StrataOS no stack: about 100 MB of RAM and its timers.
func (s *Server) dockerSleepIfUnused() {
	if !dockerInstalled() {
		return
	}
	if _, err := os.Stat(s.dockerDormantFile()); err == nil {
		return
	}
	if dockerMoving.Load() {
		return
	}
	if n, err := os.ReadDir(filepath.Join(docker.DataRoot(), "containers")); err != nil || len(n) > 0 {
		return // containers (or unknown: leave it alone)
	}
	if n, _ := os.ReadDir(docker.StacksDir); len(n) > 0 {
		return
	}
	if err := os.WriteFile(s.dockerDormantFile(), []byte("Docker is stopped by StrataOS until an app, a stack or a container needs it.\n"), 0o600); err != nil {
		return
	}
	_, _ = sys.Run("systemctl", "disable", "--now", "docker.socket", "docker.service")
	_, _ = sys.Run("systemctl", "disable", "--now", "containerd.service")
	slog.Info("Docker left stopped until an app or a stack is installed")
}

// dockerDormant tells whether Docker sleeps (installed, stopped by StrataOS).
// The socket file stays when docker.socket stops (RemoveOnStop=no), so
// docker.Available is no guide: nothing answering on it is.
func (s *Server) dockerDormant() bool {
	if _, err := os.Stat(s.dockerDormantFile()); err != nil {
		return false
	}
	return dockerInstalled() && !dockerAnswers()
}

// dockerAnswers tells whether something accepts connections on the socket.
func dockerAnswers() bool {
	c, err := net.DialTimeout("unix", docker.Socket, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

var dockerWakeMu sync.Mutex

// dockerWake starts a sleeping Docker and waits for its socket.
func (s *Server) dockerWake(ctx context.Context) error {
	dockerWakeMu.Lock()
	defer dockerWakeMu.Unlock()
	if dockerMoving.Load() {
		return errDockerMoving
	}
	if !s.dockerDormant() {
		return nil
	}
	slog.Info("starting Docker: something needs it")
	_, _ = sys.Run("systemctl", "enable", "--now", "containerd.service")
	if _, err := sys.Run("systemctl", "enable", "--now", "docker.socket", "docker.service"); err != nil {
		return err
	}
	_ = os.Remove(s.dockerDormantFile())
	for i := 0; i < 60 && !dockerAnswers(); i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil
}
