package api

import (
	"log/slog"
	"net/http"
	"strings"

	"strataos/internal/store"
	"strataos/internal/vms"
)

// Experimental features (0.27): what is not finished yet — Android apps on
// the TV, macOS virtual machines, the ChatGPT account sign-in of the
// assistant, Btrfs RAID 5 and 6 (store/experimental.go) — stays out of the
// menus, the launcher, the search and the App Center, and its endpoints
// refuse, until an administrator turns on Settings → Experimental
// features. A NAS that already used one before 0.27 has it turned on at its
// first start (migrateExperimental).

// errExperimentalOff answers an experimental feature's endpoint while the
// setting is off.
var errExperimentalOff = &Error{Status: http.StatusConflict, Msg: "This is an experimental feature: an administrator can turn on Settings → Experimental features to use it"}

// experimentalOn reports whether the experimental features are offered.
func (s *Server) experimentalOn() bool {
	on := false
	s.store.Read(func(st *store.State) { on = st.UI.Experimental })
	return on
}

// needExperimental refuses while the experimental features are off.
func (s *Server) needExperimental() error {
	if s.experimentalOn() {
		return nil
	}
	return errExperimentalOff
}

// experimentalProfile: a Btrfs data profile that is experimental.
func experimentalProfile(p string) bool {
	p = strings.ToLower(strings.TrimSpace(p))
	return p == "raid5" || p == "raid6"
}

// experimentalStillOn: why the setting cannot be turned off yet (a feature
// that keeps running), "" when it can.
var experimentalStillOn = map[string]string{
	store.ExpAndroid: "Android apps are still turned on for the TV: turn them off first (TV and HDMI → Apps on the TV)",
	store.ExpChatGPT: "A ChatGPT account is still set up for the assistant: remove it first (App settings → Assistant)",
}

// migrateExperimental turns the setting on, once, for a NAS upgraded from
// before 0.27 that already uses an experimental feature.
func (s *Server) migrateExperimental() {
	found, err := s.store.MigrateExperimental(vms.MacOSImagesPresent())
	if err != nil {
		slog.Warn("experimental features", "err", err)
		return
	}
	if len(found) > 0 {
		s.store.Log("info", "system", "", "Experimental features kept on: this NAS already uses them ("+strings.Join(found, ", ")+")")
	}
}

func (s *Server) experimentalRoutes() {
	// What the setting turns on, and what of it this NAS uses.
	s.admin("GET /api/ui/experimental", func(r *http.Request) (any, error) {
		out := map[string]any{}
		s.store.Read(func(st *store.State) {
			inUse := st.ExperimentalInUse()
			if inUse == nil {
				inUse = []string{}
			}
			out["enabled"], out["inUse"] = st.UI.Experimental, inUse
		})
		return out, nil
	})
	s.admin("PUT /api/ui/experimental", func(r *http.Request) (any, error) {
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Enabled == nil {
			return nil, badRequest("invalid request")
		}
		err := s.store.Update(func(st *store.State) error {
			if !*req.Enabled {
				// Nothing experimental may keep running hidden.
				for _, id := range st.ExperimentalActive() {
					if msg := experimentalStillOn[id]; msg != "" {
						return &Error{Status: http.StatusConflict, Msg: msg}
					}
				}
			}
			st.UI.Experimental, st.UI.ExperimentalChecked = *req.Enabled, true
			return nil
		})
		if err != nil {
			return nil, err
		}
		if *req.Enabled {
			s.audit(r, "system", "Experimental features turned on")
		} else {
			s.audit(r, "system", "Experimental features turned off")
		}
		return s.uiInfo(true), nil
	})
}
