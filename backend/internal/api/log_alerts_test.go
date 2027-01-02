package api

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"strataos/internal/store"
)

func TestLogAlertMatches(t *testing.T) {
	ev := store.Event{Level: "warning", Category: "backup", User: "alice", Message: "Backup Photos: finished"}
	for _, c := range []struct {
		name string
		rule store.LogAlert
		want bool
	}{
		{"off", store.LogAlert{MinLevel: "info"}, false},
		{"level reached", store.LogAlert{Enabled: true, MinLevel: "warning"}, true},
		{"level too low", store.LogAlert{Enabled: true, MinLevel: "error"}, false},
		{"category", store.LogAlert{Enabled: true, MinLevel: "info", Categories: []string{"auth", "backup"}}, true},
		{"other category", store.LogAlert{Enabled: true, MinLevel: "info", Categories: []string{"auth"}}, false},
		{"user", store.LogAlert{Enabled: true, MinLevel: "info", User: "Alice"}, true},
		{"other user", store.LogAlert{Enabled: true, MinLevel: "info", User: "bob"}, false},
		{"word", store.LogAlert{Enabled: true, MinLevel: "info", Keyword: "photos"}, true},
		{"absent word", store.LogAlert{Enabled: true, MinLevel: "info", Keyword: "music"}, false},
	} {
		if got := logAlertMatches(&c.rule, ev, "en"); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

// Matching events are told and kept, the newest first, never more than the
// burst; the client cannot write the history.
func TestLogAlerts(t *testing.T) {
	s := eventsServer(t)
	s.logAlertRoutes()
	feed = &mobileFeed{}
	defer func() { feed = &mobileFeed{} }()
	admin := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("admin", "admin", "192.0.2.9", time.Hour)}}
	if w := admin.req("PUT", "/api/system/log-alert", map[string]any{"enabled": true, "minLevel": "nope"}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad level: %d", w.Code)
	}
	w := admin.req("PUT", "/api/system/log-alert", map[string]any{"enabled": true, "minLevel": "warning", "keyword": "disk", "recent": []store.Event{{Message: "forged"}}})
	if w.Code >= 300 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	now := time.Now()
	sent := s.logAlert(store.Event{Level: "warning", Message: "other"}, nil, now)
	for i := range 15 {
		sent = s.logAlert(store.Event{Level: "error", Message: fmt.Sprintf("disk %d", i)}, sent, now)
	}
	s.bg.Wait()
	recent := func() (r []store.Event) {
		s.store.Read(func(st *store.State) { r = append(r, st.LogAlert.Recent...) })
		return
	}
	if r := recent(); len(r) != logAlertBurst || r[0].Message != "disk 0" {
		t.Fatalf("history: %+v", r)
	}
	if ev, _ := s.mobileFeedAll(); len(ev) != logAlertBurst {
		t.Fatalf("%d notifications", len(ev))
	}
	s.logAlert(store.Event{Level: "error", Message: "disk later"}, sent, now.Add(logAlertWindow))
	s.bg.Wait()
	if r := recent(); r[len(r)-1].Message != "disk later" {
		t.Fatal("still held back after the window")
	}
}

// Events recorded anywhere reach the rule, without blocking the store.
func TestWatchLogAlerts(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.LogAlert = store.LogAlert{Enabled: true, MinLevel: "error"}
		return nil
	})
	s.watchLogAlerts()
	s.store.Log("info", "system", "", "quiet")
	s.store.Log("error", "system", "", "loud")
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		s.store.Read(func(st *store.State) { n = len(st.LogAlert.Recent) })
		if n == 1 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d events told", n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
