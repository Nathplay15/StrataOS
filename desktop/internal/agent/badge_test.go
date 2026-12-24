package agent

import (
	"context"
	"encoding/json"
	"strataos-sync/internal/app"
	"testing"
	"time"
)

func TestBadgeKeyAndPage(t *testing.T) {
	a := BadgeProblem{Kind: "storage", Message: "Volume main is 91% full"}
	b := BadgeProblem{Kind: "storage", Message: "Volume main is 92.5% full"}
	if badgeKey(a) != badgeKey(b) {
		t.Fatal("a number change made a new problem")
	}
	if badgeKey(a) == badgeKey(BadgeProblem{Kind: "backup", Message: a.Message}) {
		t.Fatal("kinds mixed")
	}
	if badgePage(BadgeProblem{Kind: "backup"}) != "backups" || badgePage(a) != "storage" || badgePage(BadgeProblem{Kind: "update"}) != "updates" {
		t.Fatal("pages")
	}
}

// A problem is notified once, not at every poll; it is new again after
// being gone for badgeForget; the state survives a restart.
func TestBadgeDeduplication(t *testing.T) {
	dir := t.TempDir()
	tr := loadTracker(dir)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	disk := BadgeProblem{Kind: "storage", Message: "Disk sdb: 8 reallocated sectors"}
	full := BadgeProblem{Kind: "storage", Message: "Volume main is 91% full"}
	if got := tr.update([]BadgeProblem{disk, disk}, now); len(got) != 1 {
		t.Fatalf("first poll: %v", got)
	}
	for i := 1; i <= 5; i++ {
		if got := tr.update([]BadgeProblem{disk}, now.Add(time.Duration(i)*time.Minute)); len(got) != 0 {
			t.Fatalf("poll %d repeated: %v", i, got)
		}
	}
	now = now.Add(5 * time.Minute)
	if got := tr.update([]BadgeProblem{disk, full}, now.Add(time.Minute)); len(got) != 1 || got[0] != full {
		t.Fatalf("new problem: %v", got)
	}
	tr.save(dir)
	// Restart: nothing repeated.
	tr = loadTracker(dir)
	now = now.Add(2 * time.Minute)
	full2 := BadgeProblem{Kind: "storage", Message: "Volume main is 93% full"}
	if got := tr.update([]BadgeProblem{disk, full2}, now); len(got) != 0 {
		t.Fatalf("after restart: %v", got)
	}
	// Gone briefly: not new. Gone for long: new again.
	if got := tr.update(nil, now.Add(time.Minute)); len(got) != 0 {
		t.Fatal(got)
	}
	if got := tr.update([]BadgeProblem{disk}, now.Add(30*time.Minute)); len(got) != 0 {
		t.Fatalf("back after 30 minutes: %v", got)
	}
	if got := tr.update([]BadgeProblem{disk}, now.Add(30*time.Minute+badgeForget+time.Minute)); len(got) != 1 {
		t.Fatalf("back after more than an hour: %v", got)
	}
	if len(tr.Seen) != 1 {
		t.Fatalf("forgotten problems kept: %v", tr.Seen)
	}
}

// The agent's poll: unsupported NAS, a problem notified once with its page,
// the badge in the state, nothing when the user turned notifications off.
func TestBadgePolling(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, _ := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	tr := &badgeTracker{}
	ctx := context.Background()

	if d := a.badgeOnce(ctx, x, tr); d != badgeEveryOld {
		t.Fatalf("old NAS: next poll in %v", d)
	}
	if s := a.badges.get(MainAccount); s == nil || s.Supported {
		t.Fatalf("old NAS: %+v", s)
	}

	problems := func(n int) string {
		l := []BadgeProblem{}
		for i := range n {
			l = append(l, BadgeProblem{Kind: []string{"storage", "backup"}[i%2], Message: "problem " + string(rune('A'+i))})
		}
		b, _ := json.Marshal(map[string]any{"enabled": true, "count": n, "problems": l})
		return string(b)
	}
	nas.mu.Lock()
	nas.badge = problems(2)
	nas.mu.Unlock()
	seq := a.events.last()
	if d := a.badgeOnce(ctx, x, tr); d != badgeEvery {
		t.Fatalf("next poll in %v", d)
	}
	_, evs := a.events.wait(ctx, seq, 0)
	var got []Event
	for _, e := range evs {
		if e.Kind == "problem" {
			got = append(got, e)
		}
	}
	if len(got) != 2 || got[0].Page != "storage" || got[1].Page != "backups" || got[0].Body != "problem A" {
		t.Fatalf("problem events: %+v", got)
	}
	if s := a.badges.get(MainAccount); s == nil || !s.Supported || s.Count != 2 {
		t.Fatalf("state: %+v", s)
	}
	// The next poll repeats nothing.
	seq = a.events.last()
	a.badgeOnce(ctx, x, tr)
	_, evs = a.events.wait(ctx, seq, 0)
	for _, e := range evs {
		if e.Kind == "problem" {
			t.Fatalf("repeated: %+v", e)
		}
	}
	// Many at once: badgeMaxNotify notifications, the last one says how many more.
	nas.mu.Lock()
	nas.badge = problems(7)
	nas.mu.Unlock()
	seq = a.events.last()
	a.badgeOnce(ctx, x, tr)
	_, evs = a.events.wait(ctx, seq, 0)
	got = nil
	for _, e := range evs {
		if e.Kind == "problem" {
			got = append(got, e)
		}
	}
	if len(got) != badgeMaxNotify || got[len(got)-1].More != 7-2-badgeMaxNotify {
		t.Fatalf("grouped: %+v", got)
	}
	// Turned off on the NAS: no number, no problem.
	nas.mu.Lock()
	nas.badge = `{"enabled":false,"count":0,"problems":[]}`
	nas.mu.Unlock()
	a.badgeOnce(ctx, x, tr)
	if s := a.badges.get(MainAccount); s.Count != 0 || s.Enabled {
		t.Fatalf("off: %+v", s)
	}
	// Notifications off in the app: the badge is read, nothing is notified.
	off := false
	if err := x.app.UpdateSettings(app.Settings{Notify: &off}); err != nil {
		t.Fatal(err)
	}
	nas.mu.Lock()
	nas.badge = `{"enabled":true,"count":1,"problems":[{"kind":"storage","message":"brand new"}]}`
	nas.mu.Unlock()
	seq = a.events.last()
	a.badgeOnce(ctx, x, tr)
	_, evs = a.events.wait(ctx, seq, 0)
	for _, e := range evs {
		if e.Kind == "problem" {
			t.Fatalf("notified with notifications off: %+v", e)
		}
	}
	if s := a.badges.get(MainAccount); s.Count != 1 {
		t.Fatalf("count with notifications off: %+v", s)
	}
}

// The summary of a NAS 0.21 reaches the window; a small move of the free
// space does not count as a change, a new backup or RAID state does.
func TestBadgeSummary(t *testing.T) {
	accountLoops = false
	defer func() { accountLoops = true }()
	nas := newFakeNAS(t)
	a, _ := newTestAgent(t, nas, nil)
	x, _ := a.account(MainAccount)
	nas.mu.Lock()
	nas.badge = `{"enabled":true,"count":0,"level":"ok","problems":[],"summary":{"free":400,"total":1000,"raid":"ok","lastBackup":"2026-12-20T03:00:00Z","backups":1}}`
	nas.mu.Unlock()
	a.badgeOnce(context.Background(), x, &badgeTracker{})
	s := a.badges.get(MainAccount)
	if s == nil || s.Level != "ok" || s.Summary == nil || s.Summary.Free != 400 || s.Summary.Raid != "ok" || s.Summary.LastBackup == nil || s.Summary.Backups != 1 {
		t.Fatalf("%+v", s)
	}

	last := time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC)
	later := last.Add(24 * time.Hour)
	base := BadgeSummary{Free: 400, Total: 1000, Raid: "ok", LastBackup: &last, Backups: 1}
	for _, c := range []struct {
		b    *BadgeSummary
		same bool
	}{
		{&BadgeSummary{Free: 405, Total: 1000, Raid: "ok", LastBackup: &last, Backups: 1}, true},
		{&BadgeSummary{Free: 300, Total: 1000, Raid: "ok", LastBackup: &last, Backups: 1}, false},
		{&BadgeSummary{Free: 400, Total: 1000, Raid: "degraded", LastBackup: &last, Backups: 1}, false},
		{&BadgeSummary{Free: 400, Total: 1000, Raid: "ok", LastBackup: &later, Backups: 1}, false},
		{&BadgeSummary{Free: 400, Total: 1000, Raid: "ok", Backups: 1}, false},
		{nil, false},
	} {
		if got := sameSummary(&base, c.b); got != c.same {
			t.Errorf("%+v: same %v", c.b, got)
		}
	}
	if !sameSummary(nil, nil) {
		t.Fatal("nil")
	}
}
