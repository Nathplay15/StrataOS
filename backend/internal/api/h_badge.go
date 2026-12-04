package api

// The number on the icon of the installed web app (0.16, Badging API): how
// many things need the administrator's attention, counted the same way for
// the open app (GET /api/me/badge) and for the push notifications (the
// "badge" field the service worker applies). Counted: a disk that fails or
// weakens, a RAID array, ZFS pool or Btrfs volume in trouble, a volume
// unmounted or nearly full, a backup or cloud copy whose last run failed or
// that has no recent success. Not counted: passing CPU or memory peaks and
// operations in progress (a rebuild). Members who are not administrators
// get no number (they cannot act on these).

import (
	"net/http"
	"strings"
	"time"

	"strataos/internal/protect"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// badgeProblem is one thing the badge counts.
type badgeProblem struct {
	Kind    string `json:"kind"` // storage | backup
	Message string `json:"message"`
}

// badgeProblems picks the problems the badge counts among the alerts of
// the NAS and its backup copies.
func badgeProblems(alerts []alert, copies []protect.Copy) []badgeProblem {
	out := []badgeProblem{}
	for _, a := range alerts {
		if strings.HasPrefix(a.Key, "resource:") || strings.HasPrefix(a.Key, "progress:") {
			continue
		}
		if a.Level != "error" && a.Level != "warning" && a.Level != "critical" {
			continue
		}
		out = append(out, badgeProblem{Kind: "storage", Message: a.Message})
	}
	for _, c := range copies {
		if c.Healthy || c.Why == "disabled" || c.Why == "" {
			continue
		}
		out = append(out, badgeProblem{Kind: "backup", Message: c.Name + ": " + c.Why})
	}
	return out
}

// badgeCount is the number shown on the icon (0: no badge).
func (s *Server) badgeList() []badgeProblem {
	raids, _ := storage.ListRaid()
	pools, _ := storage.ListZPools(false)
	return badgeProblems(s.alerts(raids, pools, s.volumeSummaries(raids, pools)), s.protectionCopies(time.Now()))
}

func (s *Server) badgeRoutes() {
	s.user("GET /api/me/badge", func(r *http.Request) (any, error) {
		off := false
		s.store.Read(func(st *store.State) {
			if u := st.User(userOf(r)); u != nil {
				off = u.BadgeOff
			}
		})
		problems := []badgeProblem{}
		if isAdmin(r) {
			problems = s.badgeList()
		}
		count := len(problems)
		if off {
			count = 0
		}
		return map[string]any{"enabled": !off, "count": count, "problems": problems}, nil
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
