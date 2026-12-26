package storagetools

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"strataos/internal/smartplan"
)

// SAS/SCSI disks (0.25): their self-test log is read from smartctl's
// scsi_self_test_<n> entries (testdata/README.md says where each sample
// comes from); ATA and NVMe are read as before.
func TestParseSCSISelfTest(t *testing.T) {
	read := func(name string) selfTest {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		return parseSelfTest(b)
	}
	yes, no := true, false
	for _, c := range []struct {
		file    string
		running bool
		passed  *bool
		result  string
		noLog   bool
		longMin int
	}{
		{"smartctl-scsi-seagate-st20000nm002d-passed.json", false, &yes, "Completed", false, 1708},
		{"smartctl-scsi-seagate-st20000nm002d-aborted-before.json", false, &yes, "Completed", false, 1721},
		{"smartctl-scsi-ibm-s7aq3p0-failed.json", false, &no, "Failed in segment", false, 460},
		{"smartctl-scsi-running-derived.json", true, nil, "", false, 1708},
		{"smartctl-scsi-nolog-derived.json", false, nil, "", true, 0},
	} {
		st := read(c.file)
		if st.Running != c.running || st.Result != c.result || st.NoLog != c.noLog || st.LongMin != c.longMin || st.ShortMin != 2 {
			t.Errorf("%s: %+v", c.file, st)
		}
		if (st.Passed == nil) != (c.passed == nil) || (st.Passed != nil && *st.Passed != *c.passed) {
			t.Errorf("%s: passed %v, want %v", c.file, st.Passed, c.passed)
		}
	}
}

// The state of a SAS disk becomes a result as for the other disks: passed,
// failed (with the disk's words), aborted, still running, or "unsupported"
// at once for a disk without a self-test log (not "aborted: the disk gave
// no result" after five minutes).
func TestSCSIOutcome(t *testing.T) {
	start := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	at := start.Add(3 * time.Minute)
	for _, c := range []struct {
		file, status, msg string
		done              bool
	}{
		{"smartctl-scsi-seagate-st20000nm002d-passed.json", "passed", "Completed", true},
		{"smartctl-scsi-ibm-s7aq3p0-failed.json", "failed", "Failed in segment", true},
		{"smartctl-scsi-running-derived.json", "running", "", false},
		{"smartctl-scsi-nolog-derived.json", "unsupported", "The disk keeps no self-test log: it gives no result", true},
	} {
		b, _ := os.ReadFile(filepath.Join("testdata", c.file))
		s := parseSelfTest(b)
		status, msg, done := smartplan.Outcome(smartplan.State{Running: s.Running, Passed: s.Passed, Result: s.Result, NoLog: s.NoLog}, start, at)
		if status != c.status || msg != c.msg || done != c.done {
			t.Errorf("%s: %s %q %v", c.file, status, msg, done)
		}
	}
	// Aborted entries keep the disk's words.
	aborted := []byte(`{"device":{"protocol":"SCSI"},"smartctl":{"exit_status":0},"scsi_self_test_0":{"code":{"value":1,"string":"Background short"},"result":{"value":1,"string":"Aborted (by user command)"},"power_on_time":{"hours":12}}}`)
	s := parseSelfTest(aborted)
	if status, msg, _ := smartplan.Outcome(smartplan.State{Running: s.Running, Passed: s.Passed, Result: s.Result}, start, at); status != "aborted" || msg != "Aborted (by user command)" {
		t.Errorf("aborted: %s %q", status, msg)
	}
	// An empty log with no failed command: the test may not be logged yet.
	empty := parseSelfTest([]byte(`{"device":{"protocol":"SCSI"},"smartctl":{"exit_status":0}}`))
	if empty.NoLog || empty.Running || empty.Passed != nil {
		t.Errorf("empty log: %+v", empty)
	}
}

// smartctl -n standby stopping on a sleeping SAS disk is seen as asleep
// (LOW POWER too); ATA disks unchanged.
func TestSleepingOutputSCSI(t *testing.T) {
	for _, f := range []string{"smartctl-scsi-standby-derived.json", "smartctl-scsi-lowpower-derived.json"} {
		b, _ := os.ReadFile(filepath.Join("testdata", f))
		if !sleepingOutput(string(b)) {
			t.Errorf("%s not seen asleep", f)
		}
	}
	for _, f := range []string{"smartctl-scsi-seagate-st20000nm002d-passed.json", "smartctl-scsi-running-derived.json", "smartctl-scsi-nolog-derived.json"} {
		b, _ := os.ReadFile(filepath.Join("testdata", f))
		if sleepingOutput(string(b)) {
			t.Errorf("%s seen asleep", f)
		}
	}
	if !sleepingOutput(`{"smartctl":{"messages":[{"string":"Device is in STANDBY mode, exit(2)"}]}}`) {
		t.Error("ATA standby not seen")
	}
}
