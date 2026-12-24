package api

// The app icon badge (0.16 Badging API, 0.21 on every app): how many things
// need the administrator's attention, and a short summary of the NAS (free
// space, RAID state, last backup) for the tooltip of the desktop app's
// tray, the notification behind the Android launcher's dot and the like.
// The number is the one of the "Is everything OK?" status (status.go): the
// icon says 2 when the Overview says "2 things to look at", counted the
// same way for the open app (GET /api/me/badge) and for the push
// notifications (the "badge" field the service worker applies). Alerts the
// administrators chose not to be reminded of are not counted. Members who
// are not administrators get no number (they cannot act on these), only
// the free space.

import (
	"net/http"
	"strings"
	"time"

	"strataos/internal/i18n"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// badgeProblem is one thing the badge counts.
type badgeProblem struct {
	Kind    string `json:"kind"`    // storage | backup | update
	Message string `json:"message"` // English server text (rendered in the caller's language)
}

// badgeSummary is the state of the NAS in a few values, for the line
// beside the icon (each app writes it in its own language).
type badgeSummary struct {
	// Free and Total: the space of the data volumes (USB disks left out).
	Free  int64 `json:"free"`
	Total int64 `json:"total"`
	// Raid: ok | rebuilding | degraded | failed | none (no RAID array, ZFS
	// pool or multi-disk Btrfs volume); "" for members.
	Raid string `json:"raid,omitempty"`
	// LastBackup: the newest successful backup run (administrators, nil
	// when there was none); Backups: the enabled backup tasks.
	LastBackup *time.Time `json:"lastBackup,omitempty"`
	Backups    int        `json:"backups"`
}

// badgeInfo is the answer of GET /api/me/badge (enabled is added there).
type badgeInfo struct {
	// Level: ok | warning | error, as the status.
	Level    string         `json:"level"`
	Count    int            `json:"count"`
	Problems []badgeProblem `json:"problems"`
	Summary  badgeSummary   `json:"summary"`
}

// badgeKind is the kind of problem of a status item (the page that deals with it).
func badgeKind(area string) string {
	switch area {
	case "backup", "update":
		return area
	}
	return "storage"
}

// badgeOf turns the status into the badge: the items that are counted
// (not the known ones), one problem each. A status in red or orange with
// nothing counted (a volume almost full whose alert is known) still counts
// one, as the Overview says "1 thing to look at".
func badgeOf(h homeStatus) badgeInfo {
	b := badgeInfo{Level: h.Level, Problems: []badgeProblem{}}
	for _, it := range h.Items {
		if it.Known {
			continue
		}
		b.Problems = append(b.Problems, badgeProblem{Kind: badgeKind(it.Area), Message: i18n.Key("en", it.Key, it.Args...)})
	}
	if len(b.Problems) == 0 && h.Level != "ok" && h.Level != "" {
		b.Problems = append(b.Problems, badgeProblem{Kind: "storage", Message: "Almost no space left, or a volume is unavailable"})
	}
	b.Count = len(b.Problems)
	b.Summary.Free, b.Summary.Total = h.Space.Free, h.Space.Total
	if h.Protection != nil {
		b.Summary.LastBackup = h.Protection.LastSuccess
		b.Summary.Backups = h.Protection.Tasks
	}
	return b
}

// raidState is the worst state of the redundant storage: the mdadm
// arrays, the ZFS pools and the Btrfs volumes that lost a disk.
func raidState(raids []storage.RaidArray, pools []storage.ZPool, vols []volumeSummary) string {
	rank := map[string]int{"none": 0, "ok": 1, "rebuilding": 2, "degraded": 3, "failed": 4}
	worst := "none"
	see := func(s string) {
		if rank[s] > rank[worst] {
			worst = s
		}
	}
	for _, r := range raids {
		switch r.Health {
		case "healthy":
			see("ok")
		case "rebuilding", "degraded":
			see(r.Health)
		default: // failed, inactive: the data of the array is not reachable
			see("failed")
		}
	}
	for _, p := range pools {
		switch strings.ToUpper(p.Health) {
		case "ONLINE":
			see("ok")
		case "DEGRADED":
			see("degraded")
		default: // FAULTED, UNAVAIL, SUSPENDED, OFFLINE
			see("failed")
		}
	}
	for _, v := range vols {
		if v.Kind == "btrfs" && v.Health == "degraded" {
			see("degraded")
		}
	}
	return worst
}

// badge computes the badge of the NAS for an administrator or a member.
func (s *Server) badge(admin bool) badgeInfo {
	raids, _ := storage.ListRaid()
	pools, _ := storage.ListZPools(false)
	vols := s.volumeSummaries(raids, pools)
	h := s.homeStatus(s.markKnown(s.alerts(raids, pools, vols)), vols, admin)
	b := badgeOf(h)
	if admin {
		b.Summary.Raid = raidState(raids, pools, vols)
	} else {
		b.Level, b.Count, b.Problems = "ok", 0, []badgeProblem{}
	}
	return b
}

func (s *Server) badgeRoutes() {
	s.user("GET /api/me/badge", func(r *http.Request) (any, error) {
		off := false
		s.store.Read(func(st *store.State) {
			if u := st.User(userOf(r)); u != nil {
				off = u.BadgeOff
			}
		})
		b := s.badge(isAdmin(r))
		count := b.Count
		if off {
			count = 0
		}
		return map[string]any{"enabled": !off, "count": count, "level": b.Level, "problems": b.Problems, "summary": b.Summary}, nil
	})
	s.user("PUT /api/me/badge", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		return map[string]any{"enabled": req.Enabled}, s.store.Update(func(st *store.State) error {
			u := st.User(userOf(r))
			if u == nil {
				return errUnauthorized
			}
			u.BadgeOff = !req.Enabled
			return nil
		})
	})
}
