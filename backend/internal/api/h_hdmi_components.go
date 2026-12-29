package api

// The TV components (Kodi, RetroArch, Android/Waydroid) are Debian
// packages. The system updates already bring them when they are installed
// in the maintenance window; this adds what they needed to update on their
// own: a daily check of APT for newer packages, shown in the TV settings,
// an optional automatic install, and a one-click update.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"strataos/internal/components"
	"strataos/internal/jobs"
	"strataos/internal/sys"
)

// componentsEvery: how often APT is checked for newer TV components.
const componentsEvery = 24 * time.Hour

// tvComponentStatus is the state of the APT check of the TV components.
type tvComponentStatus struct {
	Checked time.Time `json:"checked,omitzero"`
	// Error and Updates are always present (never omitted): the interface
	// reads them, and an absent key crashed pages before (0.15.1).
	Error   string                 `json:"error"`
	Auto    bool                   `json:"auto"`
	Updates []components.PkgUpdate `json:"updates"`
}

func (s *Server) tvComponentsFile() string { return filepath.Join(s.dataDir, "tv-components.json") }

func (s *Server) tvComponentsChecked() tvComponentStatus {
	var c tvComponentStatus
	if b, err := os.ReadFile(s.tvComponentsFile()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	if c.Updates == nil {
		c.Updates = []components.PkgUpdate{}
	}
	c.Auto = s.hdmiSettings().Apps.AutoComponents
	return c
}

// tvComponentsCheck asks APT for newer TV component packages (at most once
// a day, unless forced) and records the answer.
func (s *Server) tvComponentsCheck(ctx context.Context, force bool) (tvComponentStatus, error) {
	c := s.tvComponentsChecked()
	if !force && time.Since(c.Checked) < componentsEvery {
		return c, nil
	}
	c.Checked = time.Now().UTC().Truncate(time.Second)
	c.Error = ""
	if err := components.AptUpdate(); err != nil {
		c.Error = err.Error()
	} else {
		updates, installed, err := components.TVUpdates()
		if err != nil {
			c.Error = err.Error()
		} else {
			c.Updates = updates
			slog.Info("tv components: apt check", "installed", installed, "updates", len(updates))
		}
	}
	c.Auto = s.hdmiSettings().Apps.AutoComponents
	if b, err := json.Marshal(c); err == nil {
		_ = os.WriteFile(s.tvComponentsFile(), b, 0o644)
	}
	return c, nil
}

// validateTVPackages keeps only the known TV component packages, sorted, and
// refuses anything else (never a free-form package name).
func validateTVPackages(pkgs []string) ([]string, error) {
	known := components.TVPackageNames()
	names := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		if _, ok := known[p]; !ok {
			return nil, badRequest("not a TV component package: " + p)
		}
		names = append(names, p)
	}
	if len(names) == 0 {
		return nil, badRequest("nothing to update")
	}
	slices.Sort(names)
	return names, nil
}

// tvComponentsInstall updates the given TV component packages with APT.
func (s *Server) tvComponentsInstall(ctx context.Context, pkgs []string, logf func(string, ...any)) error {
	names, err := validateTVPackages(pkgs)
	if err != nil {
		return err
	}
	logf("Installing %v", names)
	return tvAptInstall(ctx, names)
}

// tvAptInstall installs the packages with APT (test seam: the tests never
// run the real apt-get).
var tvAptInstall = func(ctx context.Context, names []string) error {
	_, err := sys.RunOpts(ctx, sys.Opts{Timeout: 30 * time.Minute, Env: []string{"DEBIAN_FRONTEND=noninteractive"}}, "apt-get", append([]string{"install", "-y", "--no-install-recommends"}, names...)...)
	return err
}

func (s *Server) hdmiComponentsRoutes() {
	s.admin("GET /api/system/hdmi/components", func(r *http.Request) (any, error) {
		c := s.tvComponentsChecked()
		return map[string]any{"checked": isoOrEmpty(c.Checked), "error": c.Error, "auto": c.Auto, "updates": c.Updates}, nil
	})
	s.admin("POST /api/system/hdmi/components/check", func(r *http.Request) (any, error) {
		c, err := s.tvComponentsCheck(r.Context(), true)
		return map[string]any{"checked": isoOrEmpty(c.Checked), "error": c.Error, "auto": c.Auto, "updates": c.Updates}, err
	})
	s.admin("POST /api/system/hdmi/components/update", func(r *http.Request) (any, error) {
		var req struct {
			Packages []string `json:"packages"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Packages) == 0 {
			c := s.tvComponentsChecked()
			for _, u := range c.Updates {
				req.Packages = append(req.Packages, u.Name)
			}
		}
		// Validate before starting the job: never a free-form name.
		if _, err := validateTVPackages(req.Packages); err != nil {
			return nil, err
		}
		s.audit(r, "system", "Updating the TV components")
		return s.jobs.Start("install", "Update the TV components", userOf(r), func(ctx context.Context, j *jobs.Job) error {
			componentMu.Lock()
			defer componentMu.Unlock()
			j.SetProgress(-1)
			return s.tvComponentsInstall(ctx, req.Packages, j.Logf)
		}), nil
	})
}
