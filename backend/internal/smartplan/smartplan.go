// Package smartplan holds the rules of the disk test plans (0.24): which
// disks a plan tests, when a quick test leaves a sleeping disk alone, how
// the state a disk reports becomes a result, and how many results are kept.
//
// A test plan is a scheduled task of type "smart" (store.Schedule), the same
// task the recommended maintenance plan of the setup creates: there is one
// scheduler, and the Test plans page shows and edits these tasks.
package smartplan

import (
	"slices"
	"strings"
	"time"

	"strataos/internal/store"
)

// All is the target of a plan that tests every internal disk.
const All = "all"

// Targets reads Schedule.Target: "all" (or empty) for every internal disk,
// else the disks named, separated by commas or spaces.
func Targets(target string) (all bool, disks []string) {
	t := strings.TrimSpace(target)
	if t == "" || t == All {
		return true, nil
	}
	for _, d := range strings.Fields(strings.ReplaceAll(t, ",", " ")) {
		if !slices.Contains(disks, d) {
			disks = append(disks, d)
		}
	}
	return false, disks
}

// JoinTargets writes a list of disks as Schedule.Target ("all" when empty).
func JoinTargets(disks []string) string {
	if len(disks) == 0 {
		return All
	}
	return strings.Join(disks, ",")
}

// QuickSkipWindow: a quick test leaves a sleeping disk asleep when the disk
// was tested less than this ago. Waking a disk to read a two-minute test is
// not worth the spin-up; a disk that sleeps all the time is still tested
// about once a month. Extended tests always run.
const QuickSkipWindow = 30 * 24 * time.Hour

// SkipAsleep says whether a scheduled test leaves a sleeping disk alone.
func SkipAsleep(kind string, asleep bool, lastTested, now time.Time) bool {
	if kind != "short" || !asleep {
		return false
	}
	return !lastTested.IsZero() && now.Sub(lastTested) < QuickSkipWindow
}

// State is what a disk says of its self-test (smartctl -c -l selftest).
type State struct {
	Running bool
	Passed  *bool  // result of the newest test in the disk's log
	Result  string // its text
	// NoLog: the disk keeps no self-test log (some SAS/SCSI disks and
	// virtual ones): it will never give a result.
	NoLog bool
}

// MaxRun: a test still not finished after this is given up (a long test on
// a large disk takes up to about 20 hours).
const MaxRun = 30 * time.Hour

// Outcome turns the state of a disk into the status of a running result.
// done is false while the test runs.
func Outcome(st State, started, now time.Time) (status, msg string, done bool) {
	age := now.Sub(started)
	if st.Running {
		if age > MaxRun {
			return "aborted", "The disk gave no result", true
		}
		return "running", "", false
	}
	r := strings.ToLower(st.Result)
	switch {
	case st.NoLog:
		return "unsupported", "The disk keeps no self-test log: it gives no result", true
	case strings.Contains(r, "abort") || strings.Contains(r, "interrupt"):
		return "aborted", st.Result, true
	case st.Passed != nil && *st.Passed:
		return "passed", st.Result, true
	case st.Passed != nil:
		return "failed", st.Result, true
	}
	// No state yet: the disk may take a moment to report the new test.
	if age < 5*time.Minute {
		return "running", "", false
	}
	return "aborted", "The disk gave no result", true
}

// MaxResults bounds the whole list.
const MaxResults = 500

// Add puts r first (newest first) and keeps store.MaxSmartResultsPerDisk
// results per disk.
func Add(list []store.SmartResult, r store.SmartResult) []store.SmartResult {
	out := make([]store.SmartResult, 0, len(list)+1)
	out = append(out, r)
	per := map[string]int{r.Disk: 1}
	for _, x := range list {
		if per[x.Disk] >= store.MaxSmartResultsPerDisk || len(out) >= MaxResults {
			continue
		}
		per[x.Disk]++
		out = append(out, x)
	}
	return out
}

// LastTested is when the newest test that really ran on a disk started
// (skipped and unsupported ones do not count).
func LastTested(list []store.SmartResult, disk string) time.Time {
	for _, x := range list {
		if x.Disk == disk && x.Status != "skipped" && x.Status != "unsupported" {
			return x.Started
		}
	}
	return time.Time{}
}

// DiskKey identifies a disk across reboots: serial, else the stable path.
func DiskKey(serial, stable, dev string) string {
	switch {
	case serial != "":
		return serial
	case stable != "":
		return stable
	}
	return dev
}
