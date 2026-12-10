package api

// What the NAS already told about its current problems (0.17.1). Until then
// the health watcher kept the alerts it had sent in memory: every restart of
// the service (each update) sent every current warning again, to the phones
// and the notification centre. The memory is now a file of the data folder:
// an alert is sent once, then only when it gets worse (warning → error),
// comes back after it was gone for a while, or after the reminder interval
// (Settings.AlertRemindDays, weekly by default). "I know, stop reminding me"
// (POST /api/alerts/known) silences one alert until it gets worse; it stays
// listed, marked as known.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"strataos/internal/store"
	"strataos/internal/sys"
)

// alertMemo is what was told about one alert (by its dedupKey).
type alertMemo struct {
	Level   string    `json:"level"`
	Message string    `json:"message,omitempty"`
	First   time.Time `json:"first"`
	Sent    time.Time `json:"sent"` // last notification
	Seen    time.Time `json:"seen"` // last check that found it
	// Known: the administrator asked not to be reminded, at KnownLevel.
	Known      bool   `json:"known,omitempty"`
	KnownLevel string `json:"knownLevel,omitempty"`
}

// alertGone: an alert absent for longer than this is over; when it comes
// back, it is a new problem and is notified. Shorter absences (a disk asleep,
// a check that failed once, the restart of an update) are the same problem.
const alertGone = 6 * time.Hour

// alertForget: what is kept of an alert that ended, for the history.
const alertForget = 30 * 24 * time.Hour

func alertSeverity(level string) int {
	switch level {
	case "error":
		return 2
	case "warning":
		return 1
	}
	return 0
}

// alertSend is an alert to tell, and whether it is a reminder.
type alertSend struct {
	alert
	Reminder bool
}

// decideAlerts updates mem with the alerts of a check and returns those to
// notify. Progress alerts are left out (the progress tracker tells them).
// remind <= 0: no reminders.
func decideAlerts(mem map[string]*alertMemo, list []alert, now time.Time, remind time.Duration) []alertSend {
	var out []alertSend
	cur := map[string]bool{}
	for _, a := range list {
		k := a.dedupKey()
		if strings.HasPrefix(k, "progress:") || cur[k] {
			continue
		}
		cur[k] = true
		m := mem[k]
		switch {
		case m == nil:
			mem[k] = &alertMemo{Level: a.Level, Message: a.Message, First: now, Sent: now, Seen: now}
			out = append(out, alertSend{alert: a})
			continue
		case now.Sub(m.Seen) > alertGone:
			// Over, and back: a new problem (known or not).
			*m = alertMemo{Level: a.Level, Message: a.Message, First: now, Sent: now}
			out = append(out, alertSend{alert: a})
		case alertSeverity(a.Level) > alertSeverity(m.Level):
			// Worse: told even when known.
			if m.Known && alertSeverity(a.Level) > alertSeverity(m.KnownLevel) {
				m.Known, m.KnownLevel = false, ""
			}
			m.Sent = now
			out = append(out, alertSend{alert: a})
		case m.Known:
		case remind > 0 && now.Sub(m.Sent) >= remind:
			m.Sent = now
			out = append(out, alertSend{alert: a, Reminder: true})
		}
		m.Level, m.Message, m.Seen = a.Level, a.Message, now
	}
	for k, m := range mem {
		if !cur[k] && now.Sub(m.Seen) > alertForget {
			delete(mem, k)
		}
	}
	return out
}

// alertMemory is the file of alertMemo (alerts-told.json in the data folder).
type alertMemory struct {
	mu     sync.Mutex
	path   string
	loaded bool
	m      map[string]*alertMemo
}

func (s *Server) alertMem() *alertMemory {
	s.alertMemOnce.Do(func() {
		s.alertMemory = &alertMemory{path: filepath.Join(s.dataDir, "alerts-told.json")}
	})
	return s.alertMemory
}

func (am *alertMemory) loadLocked() {
	if am.loaded {
		return
	}
	am.loaded = true
	am.m = map[string]*alertMemo{}
	if b, err := os.ReadFile(am.path); err == nil {
		_ = json.Unmarshal(b, &am.m)
		if am.m == nil {
			am.m = map[string]*alertMemo{}
		}
	}
}

func (am *alertMemory) saveLocked() {
	b, err := json.Marshal(am.m)
	if err == nil {
		_ = sys.WriteFileAtomic(am.path, b, 0o600)
	}
}

// decide runs decideAlerts on the stored memory and saves it.
func (am *alertMemory) decide(list []alert, now time.Time, remind time.Duration) []alertSend {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.loadLocked()
	out := decideAlerts(am.m, list, now, remind)
	am.saveLocked()
	return out
}

// known reports the alerts marked known.
func (am *alertMemory) known() map[string]bool {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.loadLocked()
	out := map[string]bool{}
	for k, m := range am.m {
		if m.Known {
			out[k] = true
		}
	}
	return out
}

// setKnown marks (or unmarks) a current alert as known.
func (am *alertMemory) setKnown(key string, known bool) bool {
	am.mu.Lock()
	defer am.mu.Unlock()
	am.loadLocked()
	m := am.m[key]
	if m == nil {
		return false
	}
	m.Known = known
	m.KnownLevel = ""
	if known {
		m.KnownLevel = m.Level
	}
	am.saveLocked()
	return true
}

// remindEvery is the reminder interval of the settings.
func (s *Server) remindEvery() time.Duration {
	var days int
	s.store.Read(func(st *store.State) { days = st.Settings.AlertRemindDays })
	switch {
	case days < 0:
		return 0
	case days == 0:
		days = 7
	}
	return time.Duration(days) * 24 * time.Hour
}

// tellAlerts logs and notifies the alerts of a check that are new, worse or
// due for a reminder.
func (s *Server) tellAlerts(list []alert) {
	for _, a := range s.alertMem().decide(list, time.Now(), s.remindEvery()) {
		subject := firstNonEmpty(a.Subject, "Alert")
		if !a.Reminder {
			s.store.Log(a.Level, "health", "", a.Message)
		}
		s.notify(a.Level, subject, a.Message)
	}
}

// markKnown fills the ID and Known fields of alerts for the interface.
func (s *Server) markKnown(list []alert) []alert {
	known := s.alertMem().known()
	for i := range list {
		k := list[i].dedupKey()
		if strings.HasPrefix(k, "progress:") {
			continue
		}
		list[i].ID, list[i].Known = k, known[k]
	}
	return list
}

func (s *Server) alertRoutes() {
	// "I know, stop reminding me" on a current alert (and its undo).
	s.admin("POST /api/alerts/known", func(r *http.Request) (any, error) {
		var req struct {
			ID    string `json:"id"`
			Known bool   `json:"known"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.ID == "" || len(req.ID) > 600 || strings.HasPrefix(req.ID, "progress:") {
			return nil, badRequest("invalid alert")
		}
		if !s.alertMem().setKnown(req.ID, req.Known) {
			return nil, notFound("this alert is over or was never sent")
		}
		if req.Known {
			s.audit(r, "health", "Stopped the reminders of an alert: "+req.ID)
		} else {
			s.audit(r, "health", "Restored the reminders of an alert: "+req.ID)
		}
		return map[string]any{"ok": true}, nil
	})
}

// loadWatchState reads the state a watcher keeps between restarts (a JSON
// file of the data folder); v keeps its value when there is none.
func (s *Server) loadWatchState(name string, v any) {
	if b, err := os.ReadFile(filepath.Join(s.dataDir, name)); err == nil {
		_ = json.Unmarshal(b, v)
	}
}

// saveWatchState writes it.
func (s *Server) saveWatchState(name string, v any) {
	if b, err := json.Marshal(v); err == nil {
		_ = sys.WriteFileAtomic(filepath.Join(s.dataDir, name), b, 0o600)
	}
}
