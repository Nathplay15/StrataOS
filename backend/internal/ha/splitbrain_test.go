package ha

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/store"
)

// stubHA redirects the latch/state/config files to a temp dir and records
// the systemctl commands instead of running them.
func stubHA(t *testing.T) *[]string {
	t.Helper()
	dir := t.TempDir()
	oldLatch, oldState, oldConf, oldRun := SplitBrainFile, StateFile, KeepalivedConf, runCmd
	SplitBrainFile = filepath.Join(dir, "ha-split-brain")
	StateFile = filepath.Join(dir, "run", "ha-state")
	KeepalivedConf = filepath.Join(dir, "keepalived.conf")
	var cmds []string
	runCmd = func(name string, args ...string) (string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "is-active" {
			return "active", nil
		}
		return "", nil
	}
	t.Cleanup(func() {
		SplitBrainFile, StateFile, KeepalivedConf, runCmd = oldLatch, oldState, oldConf, oldRun
	})
	return &cmds
}

func TestDecideSplitBrain(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	latch := SplitBrainLatch{Peer: "10.0.0.1", VIP: "10.0.0.100/24", Since: now.Add(-time.Minute), Until: now.Add(9 * time.Minute)}
	for _, tc := range []struct {
		name      string
		latched   bool
		latch     SplitBrainLatch
		peerState string
		reachable bool
		want      SplitBrainDecision
	}{
		{"both master, not latched", false, SplitBrainLatch{}, "MASTER", true, SplitBrainStepDown},
		{"primary backup, not latched", false, SplitBrainLatch{}, "BACKUP", true, SplitBrainNone},
		{"primary unreachable, not latched", false, SplitBrainLatch{}, "", false, SplitBrainNone},
		// The audit finding: a plain restart + 10 min in-memory latch let
		// the secondary become MASTER again while the primary still was.
		// Latched + primary still MASTER must renew, never resume.
		{"latched, primary still master", true, latch, "MASTER", true, SplitBrainRenew},
		{"latched, primary stepped down", true, latch, "BACKUP", true, SplitBrainClearResume},
		{"latched, primary fault", true, latch, "FAULT", true, SplitBrainClearResume},
		{"latched, primary unreachable, latch fresh", true, latch, "", false, SplitBrainWait},
		{"latched, primary unreachable, latch expired", true, SplitBrainLatch{Until: now.Add(-time.Second)}, "", false, SplitBrainClearResume},
		{"latched, primary master even after expiry", true, SplitBrainLatch{Until: now.Add(-time.Hour)}, "MASTER", true, SplitBrainRenew},
		// An empty/unknown state is not evidence the primary stepped
		// down (its state file may be missing while it holds the
		// address): only explicit BACKUP/FAULT clear at once; unknown
		// waits like an unreachable primary.
		{"latched, primary state empty", true, latch, "", true, SplitBrainWait},
		{"latched, primary state unknown", true, latch, "STOP", true, SplitBrainWait},
		{"latched, primary state garbage", true, latch, "???", true, SplitBrainWait},
		{"latched, primary state empty, latch expired", true, SplitBrainLatch{Until: now.Add(-time.Second)}, "", true, SplitBrainClearResume},
	} {
		if got := DecideSplitBrain(now, tc.latch, tc.latched, tc.peerState, tc.reachable); got != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, got, tc.want)
		}
	}
}

// The step-down must survive a daemon/machine restart: the latch is a file,
// and keepalived is disabled (not merely restarted), so a reboot cannot
// resurrect the second MASTER.
func TestStepDownSplitBrainDurable(t *testing.T) {
	cmds := stubHA(t)
	now := time.Unix(1_700_000_000, 0)
	if err := StepDownSplitBrain("10.0.0.1", "10.0.0.100/24", now); err != nil {
		t.Fatal(err)
	}
	l, latched := ReadSplitBrainLatch()
	if !latched || l.Peer != "10.0.0.1" || l.VIP != "10.0.0.100/24" || !l.Since.Equal(now) || !l.Until.Equal(now.Add(SplitBrainLatchDuration)) {
		t.Fatalf("latch read back: %+v latched=%v", l, latched)
	}
	joined := strings.Join(*cmds, ";")
	if !strings.Contains(joined, "systemctl disable --now keepalived.service") {
		t.Fatalf("keepalived not disabled durably, commands: %s", joined)
	}
	if strings.Contains(joined, "restart") {
		t.Fatalf("step-down restarted keepalived (the old, non-durable release): %s", joined)
	}
	if State() != "STOP" {
		t.Fatalf("state file %q, want STOP (a stale MASTER keeps publishing shares)", State())
	}
	// Renewal extends the latch and re-enforces the stop.
	later := now.Add(5 * time.Minute)
	if err := RenewSplitBrainLatch(l, later); err != nil {
		t.Fatal(err)
	}
	l, _ = ReadSplitBrainLatch()
	if !l.Since.Equal(now) || !l.Until.Equal(later.Add(SplitBrainLatchDuration)) {
		t.Fatalf("renewed latch: %+v", l)
	}
}

// While latched, applying a configuration (member/token update from the
// primary) writes the file but must not restart keepalived; clearing the
// latch resumes it; unpairing forgets the latch.
func TestApplyKeepalivedRespectsLatch(t *testing.T) {
	cmds := stubHA(t)
	// SelfIP reads the real interface: point it at loopback via a VIP on
	// 127.0.0.0/8 so the test does not depend on the host network.
	c := store.HA{Role: "secondary", PeerHost: "127.0.0.2", VIP: "127.0.0.100/8", Interface: "lo", AuthPass: "abcdef01", Peers: []string{"127.0.0.2"}}
	if SelfIP(c.Interface, c.VIP) == "" {
		t.Skip("no loopback IPv4 in this environment")
	}
	now := time.Unix(1_700_000_000, 0)
	if err := StepDownSplitBrain(c.PeerHost, c.VIP, now); err != nil {
		t.Fatal(err)
	}
	*cmds = nil
	if err := ApplyKeepalived(c); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(*cmds, ";")
	if strings.Contains(joined, "restart") || strings.Contains(joined, "enable") {
		t.Fatalf("latched apply resurrected keepalived: %s", joined)
	}
	if _, err := os.Stat(KeepalivedConf); err != nil {
		t.Fatalf("configuration not written while latched: %v", err)
	}
	ClearSplitBrainLatch()
	*cmds = nil
	if err := ApplyKeepalived(c); err != nil {
		t.Fatal(err)
	}
	if joined = strings.Join(*cmds, ";"); !strings.Contains(joined, "systemctl enable keepalived.service") || !strings.Contains(joined, "systemctl restart keepalived.service") {
		t.Fatalf("cleared latch did not resume keepalived: %s", joined)
	}
	// Unpairing forgets a latch.
	if err := StepDownSplitBrain(c.PeerHost, c.VIP, now); err != nil {
		t.Fatal(err)
	}
	if err := ApplyKeepalived(store.HA{}); err != nil {
		t.Fatal(err)
	}
	if _, latched := ReadSplitBrainLatch(); latched {
		t.Fatal("latch kept after unpairing")
	}
}

// A corrupt latch file still counts as latched (stay stepped down until the
// primary is probed), with a zero expiry so the probe decides at once.
func TestCorruptLatchFailsSafe(t *testing.T) {
	stubHA(t)
	if err := os.WriteFile(SplitBrainFile, []byte("garbage\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, latched := ReadSplitBrainLatch()
	if !latched || !l.Until.IsZero() {
		t.Fatalf("corrupt latch: %+v latched=%v", l, latched)
	}
	now := time.Unix(1_700_000_000, 0)
	if got := DecideSplitBrain(now, l, latched, "MASTER", true); got != SplitBrainRenew {
		t.Fatalf("corrupt latch + primary MASTER: got %v, want renew", got)
	}
}

// A stale latch (another pairing) whose resume fails must be restored:
// cleared and not resumed, the HA loop would never retry (it only probes
// while latched or MASTER) and keepalived would stay disabled forever.
func TestResumeStaleLatchRetries(t *testing.T) {
	cmds := stubHA(t)
	c := store.HA{Role: "secondary", PeerHost: "127.0.0.2", VIP: "127.0.0.100/8", Interface: "lo", AuthPass: "abcdef01", Peers: []string{"127.0.0.2"}}
	if SelfIP(c.Interface, c.VIP) == "" {
		t.Skip("no loopback IPv4 in this environment")
	}
	now := time.Unix(1_700_000_000, 0)
	stale := SplitBrainLatch{Peer: "10.0.0.9", VIP: "10.0.0.99/24", Since: now, Until: now.Add(SplitBrainLatchDuration)}
	if err := writeSplitBrainLatch(stale); err != nil {
		t.Fatal(err)
	}
	// Resume fails (keepalived restart refused): the latch comes back.
	goodRun := runCmd
	runCmd = func(name string, args ...string) (string, error) {
		*cmds = append(*cmds, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "restart" {
			return "", errors.New("restart refused")
		}
		return "", nil
	}
	if err := ResumeStaleLatch(c, stale); err == nil {
		t.Fatal("failed resume reported as success")
	}
	l, latched := ReadSplitBrainLatch()
	if !latched || l.Peer != stale.Peer || l.VIP != stale.VIP {
		t.Fatalf("latch not restored after a failed resume: %+v latched=%v", l, latched)
	}
	// Next tick retries and succeeds: latch gone, keepalived resumed.
	runCmd = goodRun
	*cmds = nil
	if err := ResumeStaleLatch(c, stale); err != nil {
		t.Fatalf("stale latch resume retry: %v", err)
	}
	if _, latched := ReadSplitBrainLatch(); latched {
		t.Fatal("latch kept after a successful resume")
	}
	if joined := strings.Join(*cmds, ";"); !strings.Contains(joined, "systemctl restart keepalived.service") {
		t.Fatalf("keepalived not resumed: %s", joined)
	}
}
