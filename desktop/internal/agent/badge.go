package agent

// Problems of each NAS shown without opening the app: the agent reads the
// NAS's badge (GET /api/me/badge, NAS 0.16.1 for a device token) every
// minute, the window puts the number on the tray icon, and a problem that
// was not there before becomes one notification (event "problem"), not one
// per poll. What was already notified is kept in the account's folder
// (badge-seen.json), so a restart does not repeat it; a problem that went
// away for more than badgeForget and comes back is notified again. Since
// NAS 0.21 the number is the one of the NAS status ("2 things to look at")
// and the answer carries a summary (free space, RAID state, last backup)
// that the window writes in the tooltip and the menu of the tray.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"strataos-sync/internal/api"
)

// BadgeProblem is one thing the NAS counts (kind: storage, backup, update).
type BadgeProblem struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

// BadgeSummary is the NAS in a few values, for the tooltip of the tray
// (NAS 0.21; nil from older NAS): free space of the data volumes, the
// RAID state (ok, rebuilding, degraded, failed, none; "" for members) and
// the last successful backup of the NAS.
type BadgeSummary struct {
	Free       int64      `json:"free"`
	Total      int64      `json:"total"`
	Raid       string     `json:"raid,omitempty"`
	LastBackup *time.Time `json:"lastBackup,omitempty"`
	Backups    int        `json:"backups"`
}

// BadgeState is what the window shows for an account.
type BadgeState struct {
	// Supported: the NAS answers the badge to this device (0.16.1 and later).
	Supported bool `json:"supported"`
	Enabled   bool `json:"enabled"` // the user's own setting on the NAS
	// Count: the number of things to look at, the one of the NAS status
	// ("2 things to look at", NAS 0.21); Level: ok, warning, error.
	Count    int            `json:"count"`
	Level    string         `json:"level,omitempty"`
	Problems []BadgeProblem `json:"problems"`
	Summary  *BadgeSummary  `json:"summary,omitempty"`
	Checked  time.Time      `json:"checked,omitzero"`
}

const (
	badgeEvery     = time.Minute
	badgeEveryOld  = 30 * time.Minute // a NAS without the route: ask again now and then (updated?)
	badgeForget    = time.Hour        // gone this long, a problem is new again when it returns
	badgeSeenFile  = "badge-seen.json"
	badgeMaxNotify = 3 // at most this many notifications at once; the rest in one
)

// badgeFirstWait: the first poll, once the engines have started.
var badgeFirstWait = 5 * time.Second

var digits = regexp.MustCompile(`[0-9]+([.,][0-9]+)?`)

// badgeKey identifies a problem across polls: numbers change (a volume
// at 91 % then 92 %) without making it a new problem.
func badgeKey(p BadgeProblem) string {
	return p.Kind + "|" + digits.ReplaceAllString(strings.ToLower(strings.TrimSpace(p.Message)), "#")
}

// badgePage is the page of the window that deals with a problem.
func badgePage(p BadgeProblem) string {
	switch p.Kind {
	case "backup":
		return "backups"
	case "update":
		return "updates"
	}
	return "storage"
}

// badgeTracker remembers the problems seen and when they were last there.
type badgeTracker struct {
	Seen map[string]time.Time `json:"seen"`
}

// update records the problems of a poll and returns those to notify: not
// seen before, or gone for more than badgeForget.
func (b *badgeTracker) update(problems []BadgeProblem, now time.Time) []BadgeProblem {
	if b.Seen == nil {
		b.Seen = map[string]time.Time{}
	}
	var fresh []BadgeProblem
	done := map[string]bool{}
	for _, p := range problems {
		k := badgeKey(p)
		if done[k] {
			continue
		}
		done[k] = true
		if last, ok := b.Seen[k]; !ok || now.Sub(last) > badgeForget {
			fresh = append(fresh, p)
		}
		b.Seen[k] = now
	}
	// Forget what has been gone long enough (the file stays small).
	for k, t := range b.Seen {
		if now.Sub(t) > badgeForget {
			delete(b.Seen, k)
		}
	}
	return fresh
}

func loadTracker(dir string) *badgeTracker {
	t := &badgeTracker{}
	if b, err := os.ReadFile(filepath.Join(dir, badgeSeenFile)); err == nil {
		_ = json.Unmarshal(b, t)
	}
	return t
}

func (b *badgeTracker) save(dir string) {
	if data, err := json.Marshal(b); err == nil {
		_ = os.WriteFile(filepath.Join(dir, badgeSeenFile), data, 0o600)
	}
}

// badges holds the state of every account.
type badges struct {
	mu    sync.Mutex
	state map[string]BadgeState
}

func (b *badges) get(id string) *BadgeState {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.state[id]
	if !ok {
		return nil
	}
	return &s
}

func (b *badges) set(id string, s BadgeState) (changed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == nil {
		b.state = map[string]BadgeState{}
	}
	old, ok := b.state[id]
	b.state[id] = s
	return !ok || old.Count != s.Count || old.Supported != s.Supported || old.Enabled != s.Enabled || old.Level != s.Level || !sameSummary(old.Summary, s.Summary)
}

// sameSummary: the line of the tray would not change.
func sameSummary(a, b *BadgeSummary) bool {
	if a == nil || b == nil {
		return a == b
	}
	if (a.LastBackup == nil) != (b.LastBackup == nil) || (a.LastBackup != nil && !a.LastBackup.Equal(*b.LastBackup)) {
		return false
	}
	// The free space moves all the time: a change of more than 1 % of the total.
	diff := a.Free - b.Free
	if diff < 0 {
		diff = -diff
	}
	return a.Raid == b.Raid && a.Backups == b.Backups && a.Total == b.Total && diff*100 <= a.Total
}

// fetchBadge reads the badge of the NAS. errBadgeUnsupported: the NAS
// refuses it to a device (before 0.16.1) or does not have it.
func fetchBadge(ctx context.Context, c *api.Client) (BadgeState, error) {
	var r struct {
		Enabled  bool           `json:"enabled"`
		Count    int            `json:"count"`
		Level    string         `json:"level"`
		Problems []BadgeProblem `json:"problems"`
		Summary  *BadgeSummary  `json:"summary"`
	}
	if err := c.Call(ctx, "GET", "/api/me/badge", nil, nil, &r); err != nil {
		if s := api.StatusOf(err); s == http.StatusForbidden || s == http.StatusNotFound || s == http.StatusMethodNotAllowed {
			return BadgeState{}, errBadgeUnsupported
		}
		return BadgeState{}, err
	}
	if r.Problems == nil {
		r.Problems = []BadgeProblem{}
	}
	return BadgeState{Supported: true, Enabled: r.Enabled, Count: r.Count, Level: r.Level, Problems: r.Problems, Summary: r.Summary, Checked: time.Now()}, nil
}

var errBadgeUnsupported = errors.New("the NAS does not give its badge to this device")

// pollBadge follows the badge of an account until ctx ends.
func (a *Agent) pollBadge(ctx context.Context, x *account) {
	tracker := loadTracker(x.app.Store.Dir)
	wait := badgeFirstWait
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = a.badgeOnce(ctx, x, tracker)
	}
}

// badgeOnce polls once and returns the time until the next poll.
func (a *Agent) badgeOnce(ctx context.Context, x *account, tracker *badgeTracker) time.Duration {
	c := x.app.Client()
	if c == nil {
		return badgeEvery
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	st, err := fetchBadge(cctx, c)
	cancel()
	if errors.Is(err, errBadgeUnsupported) {
		if a.badges.set(x.id, BadgeState{Problems: []BadgeProblem{}}) {
			a.events.add(Event{Kind: "changed", Account: x.id})
		}
		return badgeEveryOld
	}
	if err != nil {
		return badgeEvery // unreachable: keep the last state
	}
	refreshWake(ctx, c, x.app.Store.Dir) // the NAS answers: keep how to wake it
	if !st.Enabled {
		st.Problems = []BadgeProblem{}
	}
	fresh := tracker.update(st.Problems, time.Now())
	tracker.save(x.app.Store.Dir)
	if a.badges.set(x.id, st) {
		a.events.add(Event{Kind: "changed", Account: x.id})
	}
	if x.app.Config().NoNotify {
		return badgeEvery
	}
	for i, p := range fresh {
		if i == badgeMaxNotify-1 && len(fresh) > badgeMaxNotify {
			a.events.add(Event{Kind: "problem", Account: x.id, Body: p.Message, Page: badgePage(p), More: len(fresh) - i - 1})
			break
		}
		a.events.add(Event{Kind: "problem", Account: x.id, Body: p.Message, Page: badgePage(p)})
	}
	return badgeEvery
}
