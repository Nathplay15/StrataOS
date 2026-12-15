package ha

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"strataos/internal/store"
	"strataos/internal/sys"
)

// Split-brain step-down, durable across daemon and machine restarts.
//
// When a secondary holds the shared address while the primary answers and
// also holds it, restarting keepalived is not a step-down: with nopreempt
// and VRRP adverts that do not reach it (the very partition that caused the
// split-brain), it becomes MASTER again within seconds, and an in-memory
// anti-flap latch then prevented any new release for 10 minutes — two
// MASTERs serving the same data for that whole window, repeatedly.
//
// Instead the secondary records a latch on disk first, then disables and
// stops keepalived: "disable" removes the boot enablement, so a reboot
// cannot resurrect the second MASTER either. The latch is only cleared
// once the primary is observed NOT master (prompt hand-over), or, if the
// primary stays unreachable until the latch expires, by resuming VRRP and
// letting the election decide (the primary may simply be dead: failover
// must not be blocked forever). While the primary is confirmed MASTER the
// latch is renewed, never released into a known split-brain.

// SplitBrainFile is the persistent latch (tests replace it).
var SplitBrainFile = "/var/lib/strata/ha-split-brain"

// SplitBrainLatchDuration bounds how long an unreachable primary keeps the
// secondary stepped down before VRRP is resumed.
const SplitBrainLatchDuration = 10 * time.Minute

// runCmd runs systemctl (tests replace it).
var runCmd = sys.Run

// SplitBrainLatch is the on-disk record of a step-down.
type SplitBrainLatch struct {
	Peer  string
	VIP   string
	Since time.Time
	Until time.Time // earliest resume while the primary is unreachable
}

// ReadSplitBrainLatch returns the latch and whether one is recorded. A
// corrupt file still counts as latched (fail-safe: stay stepped down until
// the primary is probed), with a zero Until so the probe decides at once.
func ReadSplitBrainLatch() (SplitBrainLatch, bool) {
	b, err := os.ReadFile(SplitBrainFile)
	if err != nil {
		return SplitBrainLatch{}, false
	}
	var l SplitBrainLatch
	for _, line := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		switch k {
		case "PEER":
			l.Peer = v
		case "VIP":
			l.VIP = v
		case "SINCE":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				l.Since = time.Unix(n, 0)
			}
		case "UNTIL":
			if n, err := strconv.ParseInt(v, 10, 64); err == nil {
				l.Until = time.Unix(n, 0)
			}
		}
	}
	return l, true
}

func writeSplitBrainLatch(l SplitBrainLatch) error {
	if err := os.MkdirAll(filepath.Dir(SplitBrainFile), 0o700); err != nil {
		return err
	}
	body := "PEER=" + l.Peer + "\nVIP=" + l.VIP +
		"\nSINCE=" + strconv.FormatInt(l.Since.Unix(), 10) +
		"\nUNTIL=" + strconv.FormatInt(l.Until.Unix(), 10) + "\n"
	return sys.WriteFileAtomic(SplitBrainFile, []byte(body), 0o600)
}

// ClearSplitBrainLatch forgets the step-down (unpairing, a new pairing, or
// the primary observed not master). Resuming keepalived is the caller's
// job (ApplyKeepalived).
func ClearSplitBrainLatch() { _ = os.Remove(SplitBrainFile) }

// ResumeStaleLatch forgets a latch recorded for another pairing (peer or
// VIP changed) and resumes keepalived for the current configuration. The
// latch must be cleared before ApplyKeepalived — latched, it would keep
// keepalived stopped — but if resuming fails, the latch is written back:
// cleared and not resumed, nothing would ever retry (the HA loop only
// probes while latched or MASTER, and keepalived stays disabled), so the
// secondary would stay out of the election forever. Restored, the next
// loop tick takes the stale-latch path again.
func ResumeStaleLatch(c store.HA, l SplitBrainLatch) error {
	ClearSplitBrainLatch()
	if err := ApplyKeepalived(c); err != nil {
		_ = writeSplitBrainLatch(l)
		return err
	}
	return nil
}

// stopKeepalivedDurably disables and stops keepalived, so neither a daemon
// restart nor a reboot brings the VIP back, and records STOP so a stale
// MASTER state file never keeps this NAS publishing the shares.
func stopKeepalivedDurably() error {
	_, err := runCmd("systemctl", "disable", "--now", "keepalived.service")
	if err != nil {
		// Disable may fail where stop still works (or the reverse): try
		// plain stop before giving up, the latch file stays either way and
		// the HA loop keeps enforcing it.
		if _, serr := runCmd("systemctl", "stop", "keepalived.service"); serr == nil {
			err = nil
		}
	}
	_ = os.MkdirAll(filepath.Dir(StateFile), 0o755)
	_ = sys.WriteFileAtomic(StateFile, []byte("STOP\n"), 0o644)
	return err
}

// StepDownSplitBrain records the latch first (a power cut right after must
// still find this NAS stepped down), then stops keepalived durably.
func StepDownSplitBrain(peer, vip string, now time.Time) error {
	l := SplitBrainLatch{Peer: peer, VIP: vip, Since: now, Until: now.Add(SplitBrainLatchDuration)}
	if err := writeSplitBrainLatch(l); err != nil {
		return err
	}
	return stopKeepalivedDurably()
}

// RenewSplitBrainLatch extends the step-down while the primary is still
// confirmed MASTER, and re-enforces the stop (keepalived may have been
// restarted by hand or by a reboot whose disable did not stick).
func RenewSplitBrainLatch(l SplitBrainLatch, now time.Time) error {
	if l.Since.IsZero() {
		l.Since = now
	}
	l.Until = now.Add(SplitBrainLatchDuration)
	if err := writeSplitBrainLatch(l); err != nil {
		return err
	}
	return stopKeepalivedDurably()
}

// EnforceSplitBrainLatch re-stops keepalived without touching the latch
// timestamps (the HA loop calls it whenever the state file says MASTER
// while latched).
func EnforceSplitBrainLatch() error { return stopKeepalivedDurably() }

// SplitBrainDecision is what the HA loop should do after probing the
// primary. peerReachable distinguishes "the primary answered BACKUP" from
// "the primary did not answer at all".
type SplitBrainDecision int

const (
	SplitBrainNone        SplitBrainDecision = iota // nothing to do
	SplitBrainStepDown                              // both MASTER: latch + stop, durably
	SplitBrainRenew                                 // latched, primary still MASTER: renew + stop
	SplitBrainWait                                  // latched, primary unreachable, latch not expired
	SplitBrainClearResume                           // clear the latch and resume VRRP
)

// DecideSplitBrain is the pure decision behind the HA loop's guard. Only
// an explicit BACKUP or FAULT from the primary clears the latch at once:
// an empty or unknown state (the peer API answered, but its keepalived
// state file is missing or unreadable — it may still hold the address)
// is not evidence that it stepped down, so it is treated like an
// unreachable primary: wait for the latch to expire, then let the
// election decide.
func DecideSplitBrain(now time.Time, l SplitBrainLatch, latched bool, peerState string, peerReachable bool) SplitBrainDecision {
	if !latched {
		// The caller only probes when this secondary itself is MASTER.
		if peerReachable && peerState == "MASTER" {
			return SplitBrainStepDown
		}
		return SplitBrainNone
	}
	if peerReachable {
		switch peerState {
		case "MASTER":
			return SplitBrainRenew // never release into a known split-brain
		case "BACKUP", "FAULT":
			return SplitBrainClearResume // the primary stepped down: take over / hand back
		}
		// Empty/unknown state: no positive evidence, fall through to the
		// unreachable handling below.
	}
	if now.Before(l.Until) {
		return SplitBrainWait
	}
	// Unreachable (or state unknown) for the whole latch: the primary may
	// be dead. Resume VRRP and let the election decide; if it is in fact
	// MASTER and its adverts still do not reach us, the next probe
	// latches again.
	return SplitBrainClearResume
}
