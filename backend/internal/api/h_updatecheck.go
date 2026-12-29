package api

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"strataos/internal/jobs"
)

// Update check on opening Control Panel › Update & restore: the page asks
// for a check every time it opens, and the NAS refreshes its package lists
// at most once per updateCheckEvery. A second visit (or a second
// administrator) within that time gets the last result at once, and a check
// already running is joined, never started twice. The time of the last
// refresh of the package lists, whoever ran it (this check, the Search
// button, the nightly updates), is kept in DataDir/updates-checked.

var (
	updateCheckEvery = 10 * time.Minute
	// pendingCheck is the job of the check in progress ("" when none).
	pendingCheck struct {
		sync.Mutex
		job string
	}
	// aptIsBusy says whether apt runs outside StrataOS's jobs (tests replace it).
	aptIsBusy = aptBusy
)

func (s *Server) checkedFile() string { return filepath.Join(s.dataDir, "updates-checked") }

// lastUpdateCheck is when the package lists were last refreshed (zero if
// never, as far as StrataOS knows).
func (s *Server) lastUpdateCheck() time.Time {
	b, err := os.ReadFile(s.checkedFile())
	if err != nil {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(string(b)))
	if err != nil {
		return time.Time{}
	}
	return t
}

// noteUpdateCheck records a refresh of the package lists.
func (s *Server) noteUpdateCheck(t time.Time) {
	if s.dataDir == "" {
		return
	}
	_ = os.WriteFile(s.checkedFile(), []byte(t.UTC().Format(time.RFC3339)+"\n"), 0o644)
}

// updateCheckDue: a new check is needed (none yet, the last one is older
// than every, or the clock went back).
func updateCheckDue(last, now time.Time, every time.Duration) bool {
	return last.IsZero() || now.Before(last) || now.Sub(last) >= every
}

// updateCheckResult is the answer of POST /api/system/updates/check.
type updateCheckResult struct {
	// Started: a check was started now (job); Running: one was already
	// running (job, when StrataOS runs it).
	Started   bool       `json:"started"`
	Running   bool       `json:"running"`
	Job       *string    `json:"job"`
	LastCheck *time.Time `json:"lastCheck"`
}

func (s *Server) updateCheckRoutes() {
	s.admin("POST /api/system/updates/check", func(r *http.Request) (any, error) {
		return s.startUpdateCheck(userOf(r), time.Now()), nil
	})
}

func (s *Server) startUpdateCheck(user string, now time.Time) updateCheckResult {
	res := updateCheckResult{}
	if last := s.lastUpdateCheck(); !last.IsZero() {
		res.LastCheck = &last
	}
	pendingCheck.Lock()
	defer pendingCheck.Unlock()
	if pendingCheck.job != "" {
		if j, ok := s.jobs.Get(pendingCheck.job); ok && j.Status == jobs.Running {
			id := j.ID
			res.Running, res.Job = true, &id
			return res
		}
		pendingCheck.job = ""
	}
	if aptIsBusy() {
		res.Running = true
		return res
	}
	var last time.Time
	if res.LastCheck != nil {
		last = *res.LastCheck
	}
	if !updateCheckDue(last, now, updateCheckEvery) {
		return res
	}
	j := s.jobs.Start("apt", "Checking for updates", user, s.updateJob("check", false))
	pendingCheck.job = j.ID
	id := j.ID
	res.Started, res.Job = true, &id
	return res
}
