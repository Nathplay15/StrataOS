package api

import (
	"context"
	"testing"
	"time"

	"strataos/internal/jobs"
)

func TestUpdateCheckDue(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	every := 10 * time.Minute
	cases := []struct {
		last time.Time
		want bool
	}{
		{time.Time{}, true},
		{now.Add(-time.Minute), false},
		{now.Add(-every + time.Second), false},
		{now.Add(-every), true},
		{now.Add(-time.Hour), true},
		{now.Add(time.Hour), true}, // the clock went back
	}
	for _, c := range cases {
		if got := updateCheckDue(c.last, now, every); got != c.want {
			t.Errorf("updateCheckDue(%v) = %v, want %v", c.last, got, c.want)
		}
	}
}

func TestLastUpdateCheckRoundTrip(t *testing.T) {
	s := newTestServer(t)
	if !s.lastUpdateCheck().IsZero() {
		t.Fatal("a new NAS has no check yet")
	}
	at := time.Date(2026, 12, 29, 8, 30, 0, 0, time.UTC)
	s.noteUpdateCheck(at)
	if got := s.lastUpdateCheck(); !got.Equal(at) {
		t.Fatalf("lastUpdateCheck = %v, want %v", got, at)
	}
}

// resetPendingCheck isolates the package state of the check between tests.
func resetPendingCheck(t *testing.T, busy bool) {
	t.Helper()
	old := aptIsBusy
	aptIsBusy = func() bool { return busy }
	pendingCheck.Lock()
	pendingCheck.job = ""
	pendingCheck.Unlock()
	t.Cleanup(func() {
		aptIsBusy = old
		pendingCheck.Lock()
		pendingCheck.job = ""
		pendingCheck.Unlock()
	})
}

func TestStartUpdateCheckRecent(t *testing.T) {
	resetPendingCheck(t, false)
	s := newTestServer(t)
	now := time.Now()
	s.noteUpdateCheck(now.Add(-2 * time.Minute))
	r := s.startUpdateCheck("admin", now)
	if r.Started || r.Running || r.Job != nil || r.LastCheck == nil {
		t.Fatalf("a recent check is reused: %+v", r)
	}
}

func TestStartUpdateCheckAptBusy(t *testing.T) {
	resetPendingCheck(t, true)
	s := newTestServer(t)
	r := s.startUpdateCheck("admin", time.Now())
	if r.Started || !r.Running {
		t.Fatalf("apt busy: no second check: %+v", r)
	}
}

func TestStartUpdateCheckJoinsRunning(t *testing.T) {
	resetPendingCheck(t, false)
	s := newTestServer(t)
	release := make(chan struct{})
	j := s.jobs.Start("apt", "Checking for updates", "admin", func(ctx context.Context, _ *jobs.Job) error {
		<-release
		return nil
	})
	defer close(release)
	pendingCheck.Lock()
	pendingCheck.job = j.ID
	pendingCheck.Unlock()
	r := s.startUpdateCheck("admin", time.Now())
	if r.Started || !r.Running || r.Job == nil || *r.Job != j.ID {
		t.Fatalf("the running check is joined: %+v", r)
	}
}
