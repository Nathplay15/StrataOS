package api

import (
	"net/http"
	"slices"
	"strings"
	"time"

	"strataos/internal/i18n"
	"strataos/internal/store"
)

// Logs › Alerts: a notification for each event matching the rule of the
// administrator (level, categories, user, word of the message).

const (
	maxLogAlerts = 50 // kept in the history
	// At most logAlertBurst notifications per logAlertWindow: an app failing in
	// a loop (or a channel whose failures are themselves events) cannot flood
	// the phones. The events held back stay in Logs.
	logAlertBurst  = 10
	logAlertWindow = 10 * time.Minute
)

var eventLevels = []string{"info", "warning", "error"}

func (s *Server) logAlertRoutes() {
	s.admin("GET /api/system/log-alert", func(r *http.Request) (any, error) {
		var a store.LogAlert
		s.store.Read(func(st *store.State) {
			a = st.LogAlert
			a.Categories, a.Recent = slices.Clone(a.Categories), slices.Clone(a.Recent)
		})
		if a.MinLevel == "" {
			a.MinLevel = "warning"
		}
		slices.Reverse(a.Recent)
		return a, nil
	})
	s.admin("PUT /api/system/log-alert", func(r *http.Request) (any, error) {
		var in store.LogAlert
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		in.User, in.Keyword = strings.TrimSpace(in.User), strings.TrimSpace(in.Keyword)
		if !slices.Contains(eventLevels, in.MinLevel) || len(in.Categories) > 100 || len(in.User) > 64 || len(in.Keyword) > 200 {
			return nil, badRequest("invalid request")
		}
		for _, c := range in.Categories {
			if c == "" || len(c) > 64 {
				return nil, badRequest("invalid request")
			}
		}
		err := s.store.Update(func(st *store.State) error {
			in.Recent = st.LogAlert.Recent // the history is not the client's to write
			st.LogAlert = in
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "system", "Log alerts changed")
		return nil, nil
	})
}

// logAlertMatches tells whether an event is one the rule asks for. The word is
// looked for in the English message and in the one shown to readers in lang.
func logAlertMatches(a *store.LogAlert, ev store.Event, lang string) bool {
	if !a.Enabled || slices.Index(eventLevels, ev.Level) < slices.Index(eventLevels, a.MinLevel) {
		return false
	}
	if len(a.Categories) > 0 && !slices.Contains(a.Categories, ev.Category) {
		return false
	}
	if a.User != "" && !strings.EqualFold(a.User, ev.User) {
		return false
	}
	if a.Keyword == "" {
		return true
	}
	word := strings.ToLower(a.Keyword)
	return strings.Contains(strings.ToLower(ev.Message), word) ||
		strings.Contains(strings.ToLower(i18n.Lines(lang, ev.Message)), word)
}

// watchLogAlerts tells the events recorded from now on that match the rule.
func (s *Server) watchLogAlerts() {
	events := make(chan store.Event, 256)
	s.store.OnEvent = func(ev store.Event) {
		select {
		case events <- ev:
		default: // a storm of events: they stay in Logs
		}
	}
	go func() {
		var sent []time.Time
		for {
			select {
			case <-s.loopStop:
				return
			case ev := <-events:
				sent = s.logAlert(ev, sent, time.Now())
			}
		}
	}()
}

// logAlert sends the notification of one event when the rule asks for it.
// sent: the times of the last ones, returned up to date.
func (s *Server) logAlert(ev store.Event, sent []time.Time, now time.Time) []time.Time {
	match := false
	s.store.Read(func(st *store.State) { match = logAlertMatches(&st.LogAlert, ev, st.MessageLang()) })
	if !match {
		return sent
	}
	sent = slices.DeleteFunc(sent, func(t time.Time) bool { return now.Sub(t) >= logAlertWindow })
	if len(sent) >= logAlertBurst {
		return sent
	}
	_ = s.store.Update(func(st *store.State) error {
		st.LogAlert.Recent = append(st.LogAlert.Recent, ev)
		if n := len(st.LogAlert.Recent); n > maxLogAlerts {
			st.LogAlert.Recent = slices.Clone(st.LogAlert.Recent[n-maxLogAlerts:])
		}
		return nil
	})
	s.notifyAsked(ev.Level, "Log alert", ev.Message)
	return append(sent, now)
}
