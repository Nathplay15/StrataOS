package api

import (
	"testing"

	"strataos/internal/store"
)

// A kind turned off reaches neither the bell nor the channels; what the
// administrator asked for and explicit sends still do. By default (and after
// an upgrade) every kind is on.
func TestNotificationKindsOff(t *testing.T) {
	s := newTestServer(t)
	feed = &mobileFeed{}
	defer func() { feed = &mobileFeed{} }()
	count := func() int { ev, _ := s.mobileFeedAll(); return len(ev) }
	s.sendNotification("warning", "Alert", "Volume data is 93% full")
	if count() != 1 {
		t.Fatal("every kind must be on by default")
	}
	_ = s.store.Update(func(st *store.State) error { st.Settings.NotifyKindsOff = []string{"storage", "report"}; return nil })
	s.sendNotification("error", "Alert", "Volume data is 99% full")
	s.sendNotification("", "Weekly report of nas", "x") // a scheduled report
	if count() != 1 {
		t.Fatalf("kinds off still sent: %d", count())
	}
	s.sendNotification("error", "Backup failed", "x")                                              // another kind
	s.sendNotification("", "Test de notification", "x")                                            // explicit
	s.sendNotificationEx("warning", "My routine", "Volume data is full", &notifMedia{Asked: true}) // a routine
	s.sendNotificationEx("", "Weekly report of nas", "x", &notifMedia{Asked: true})                // "Send now"
	if count() != 5 {
		t.Fatalf("got %d notifications, want 5", count())
	}
}

func TestValidNotifKinds(t *testing.T) {
	if validNotifKinds(nil) != nil || validNotifKinds([]string{"update", "vm"}) != nil {
		t.Error("valid kinds refused")
	}
	if validNotifKinds([]string{"nope"}) == nil {
		t.Error("unknown kind accepted")
	}
	// Every kind of the rules has its switch.
	known := map[string]bool{}
	for _, k := range notifKinds {
		known[k] = true
	}
	for _, r := range notifRules {
		if !known[r.k.Kind] {
			t.Errorf("kind %q has no switch", r.k.Kind)
		}
	}
}

func TestNotifKindOfSubjects(t *testing.T) {
	for subject, kind := range map[string]string{
		"Backup failed": "backup", "Restore test failed": "backup", "Disk missing": "storage", "System disk nearly full": "storage",
		"Debian upgrade failed": "update", "Firewall restored": "security", "Scheduled shutdown postponed": "power", "High availability": "network",
	} {
		if k := notifKindOf(subject, "x"); k.Kind != kind {
			t.Errorf("%s: %s, want %s", subject, k.Kind, kind)
		}
	}
}
