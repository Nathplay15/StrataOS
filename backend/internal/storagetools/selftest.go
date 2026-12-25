package storagetools

import (
	"context"
	"strings"
	"time"

	"strataos/internal/smartplan"
	"strataos/internal/sys"
)

// SelfTestState reads where the SMART self-test of a disk stands, for the
// disk test plans (0.24). noWake: a sleeping disk is left asleep and
// reported as such (asleep true, empty state).
func SelfTestState(dev string, noWake bool) (st smartplan.State, asleep bool) {
	args := []string{"-j", "-c", "-l", "selftest", dev}
	if noWake {
		args = append([]string{"-n", "standby"}, args...)
	}
	out, _ := sys.RunOpts(context.Background(), sys.Opts{AllowCodes: []int{-2}, Timeout: time.Minute}, "smartctl", args...)
	if noWake && sleepingOutput(out) {
		return st, true
	}
	s := parseSelfTest([]byte(out))
	return smartplan.State{Running: s.Running, Passed: s.Passed, Result: s.Result}, false
}

// sleepingOutput: smartctl -n standby stopped because the disk sleeps.
func sleepingOutput(out string) bool {
	return strings.Contains(out, "STANDBY") || strings.Contains(out, "SLEEP")
}
