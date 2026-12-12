package api

// Fleet actions: from the Multi-NAS console, trigger the routines and backup
// tasks of the watched NAS (they must allow it: the "actions" permission,
// off by default) and read an aggregated report of the whole fleet.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/store"
)

// fleetActionItem is one triggerable routine or backup task of a NAS, with
// the state of its last run.
type fleetActionItem struct {
	ID         string     `json:"id"`
	Kind       string     `json:"kind"` // routine | backup
	Name       string     `json:"name"`
	Enabled    bool       `json:"enabled,omitempty"` // routines only
	Running    bool       `json:"running,omitempty"`
	LastStatus string     `json:"lastStatus,omitempty"` // success | failed | running
	LastAt     *time.Time `json:"lastAt,omitempty"`
}

// fleetActionsLocal lists the triggerable routines and backups of this NAS.
func (s *Server) fleetActionsLocal() []fleetActionItem {
	out := []fleetActionItem{}
	s.store.Read(func(st *store.State) {
		for _, rt := range st.Routines {
			it := fleetActionItem{ID: rt.ID, Kind: "routine", Name: rt.Name, Enabled: rt.Enabled}
			if !rt.LastFired.IsZero() {
				t := rt.LastFired
				it.LastAt = &t
			}
			out = append(out, it)
		}
		for _, b := range st.Backups {
			it := fleetActionItem{ID: b.ID, Kind: "backup", Name: b.Name}
			if len(b.History) > 0 {
				h := b.History[0] // most recent first
				it.LastStatus = h.Status
				t := h.Started
				it.LastAt = &t
			}
			if _, busy := running.Load("backup-" + b.ID); busy {
				it.Running = true
				it.LastStatus = "running" // wins over the last history entry
			}
			out = append(out, it)
		}
	})
	return out
}

// ---- On a watched NAS ----

func (s *Server) fleetActionPeerRoutes() {
	s.fleetPeer("GET /api/fleet/peer/actions", "", false, func(r *http.Request, m store.FleetManager) (any, error) {
		return map[string]any{"actions": s.fleetActionsLocal(), "access": accessOf(m)}, nil
	})
	s.fleetPeer("POST /api/fleet/peer/actions/run", "actions", true, func(r *http.Request, m store.FleetManager) (any, error) {
		var req struct {
			Kind string `json:"kind"`
			ID   string `json:"id"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		user := m.Name + " (console)"
		switch req.Kind {
		case "routine":
			list := s.routineCopies(req.ID)
			if len(list) == 0 {
				return nil, notFound("unknown routine")
			}
			rt := &list[0]
			if !rt.Enabled {
				return nil, &Error{Status: http.StatusConflict, Msg: "this routine is disabled"}
			}
			_, detail := routineTriggered(rt, s.routineState())
			s.fireRoutine(rt, detail)
			s.store.Log("info", "fleet", user, fmt.Sprintf("Routine %s started by the console %s", rt.Name, m.Name))
			return map[string]any{"started": true, "kind": req.Kind, "id": req.ID, "name": rt.Name}, nil
		case "backup":
			j, err := s.runBackup(req.ID, user, true)
			if err != nil {
				return nil, err
			}
			return map[string]any{"started": true, "kind": req.Kind, "id": req.ID, "job": j}, nil
		}
		return nil, badRequest("invalid kind")
	})
}

// ---- On the console NAS ----

// fleetActionRow is one NAS of the aggregated report.
type fleetActionRow struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Host    string            `json:"host"`
	Online  bool              `json:"online"`
	Error   string            `json:"error,omitempty"`
	Access  *fleetAccess      `json:"access,omitempty"`
	Actions []fleetActionItem `json:"actions"`
}

// fleetActionResult is the answer of one NAS to a run request.
type fleetActionResult struct {
	Member string `json:"member"`
	Name   string `json:"name"`
	Host   string `json:"host"`
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Item   string `json:"item,omitempty"` // name of the routine or backup
	Job    string `json:"job,omitempty"`  // job id, for backups
}

func (s *Server) fleetActionRoutes() {
	// Aggregated report of the whole fleet: this NAS first, then the members.
	s.admin("GET /api/fleet/actions", func(r *http.Request) (any, error) {
		var members []store.FleetMember
		s.store.Read(func(st *store.State) { members = append([]store.FleetMember{}, st.Fleet.Members...) })
		out := make([]fleetActionRow, len(members)+1)
		host, _ := hostname()
		out[0] = fleetActionRow{ID: "local", Name: host, Online: true, Actions: s.fleetActionsLocal()}
		var wg sync.WaitGroup
		for i, m := range members {
			wg.Add(1)
			go func() {
				defer wg.Done()
				rw := fleetActionRow{ID: m.ID, Name: m.Name, Host: m.Host, Actions: []fleetActionItem{}}
				ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
				defer cancel()
				var res struct {
					Actions []fleetActionItem `json:"actions"`
					Access  fleetAccess       `json:"access"`
				}
				switch err := fleetCall(ctx, m, http.MethodGet, "/api/fleet/peer/actions", nil, &res); {
				case errors.As(err, new(*peerError)):
					rw.Error = err.Error()
				case err != nil:
					rw.Error = err.Error()
				default:
					rw.Online = true
					rw.Actions = res.Actions
					rw.Access = &res.Access
				}
				out[i+1] = rw
			}()
		}
		wg.Wait()
		return out, nil
	})

	// Run routines or backup tasks on several NAS at once. Each target names
	// its NAS and its own action id (ids are per NAS), so the same-named
	// routine can be started on the whole fleet in one call.
	s.admin("POST /api/fleet/actions/run", func(r *http.Request) (any, error) {
		var req struct {
			Targets []struct {
				Member string `json:"member"`
				Kind   string `json:"kind"`
				ID     string `json:"id"`
			} `json:"targets"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Targets) == 0 || len(req.Targets) > 200 {
			return nil, badRequest("select at least one NAS")
		}
		uniq := make([]string, 0, len(req.Targets))
		for _, t := range req.Targets {
			if t.Kind != "routine" && t.Kind != "backup" {
				return nil, badRequest("invalid kind")
			}
			if t.Member == "" || t.ID == "" {
				return nil, badRequest("invalid target: member and id are required")
			}
			if !slices.Contains(uniq, t.Member) {
				uniq = append(uniq, t.Member)
			}
		}
		members, err := s.fleetSelect(uniq)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]store.FleetMember, len(members))
		for _, m := range members {
			byID[m.ID] = m
		}
		results := make([]fleetActionResult, len(req.Targets))
		var wg sync.WaitGroup
		for i, t := range req.Targets {
			wg.Add(1)
			go func() {
				defer wg.Done()
				m := byID[t.Member]
				res := fleetActionResult{Member: m.ID, Name: m.Name, Host: m.Host}
				var out struct {
					Started bool          `json:"started"`
					Name    string        `json:"name"`
					Job     jobs.Snapshot `json:"job"`
				}
				ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
				defer cancel()
				if err := fleetCall(ctx, m, http.MethodPost, "/api/fleet/peer/actions/run", map[string]string{"kind": t.Kind, "id": t.ID}, &out); err != nil {
					res.Error = err.Error()
				} else {
					res.OK = out.Started
					res.Item = out.Name
					res.Job = out.Job.ID
				}
				results[i] = res
			}()
		}
		wg.Wait()
		started, failed := 0, 0
		for _, x := range results {
			if x.OK {
				started++
			} else {
				failed++
			}
		}
		s.audit(r, "fleet", fmt.Sprintf("Fleet run of %d action(s) on %d NAS (%d failed)", len(req.Targets), len(members), failed))
		return map[string]any{"results": results, "started": started, "failed": failed}, nil
	})
}
