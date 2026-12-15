package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/sys"
)

func TestSelfCheck(t *testing.T) {
	ok := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.Write([]byte(`<div id="root"></div>`))
		}
	}))
	defer ok.Close()
	if p := selfCheck(ok.URL, nil); p != "" {
		t.Fatalf("healthy: %q", p)
	}
}

// After a rollback, the previous version tells the administrators.
func TestUpdateSelfCheckRolledBack(t *testing.T) {
	s := newTestServer(t)
	checkRun = func(string, ...string) (string, error) { return "", nil }
	defer func() { checkRun = sys.Run }()
	updateCheckFile = filepath.Join(t.TempDir(), "update-check.env")
	os.WriteFile(updateCheckFile, []byte("FROM=0.15.3\nTO=0.15.4\nSERVICES=\nROLLEDBACK=1\n"), 0o600)
	s.version = "0.15.3"
	s.updateSelfCheck("https://127.0.0.1:1", 0)
	if _, err := os.Stat(updateCheckFile); err == nil {
		t.Fatal("marker kept")
	}
	var last string
	s.store.Read(func(st *store.State) { last = st.Events[len(st.Events)-1].Message })
	if !strings.Contains(last, "0.15.3 was installed again") {
		t.Fatalf("logged %q", last)
	}
}

// stubCheckRun records systemctl/systemd-run calls; failEnable makes the
// persistent timer unit unavailable (hand-installed binary).
func stubCheckRun(t *testing.T, failEnable bool) *[]string {
	t.Helper()
	oldRun, oldFile := checkRun, updateCheckFile
	updateCheckFile = filepath.Join(t.TempDir(), "update-check.env")
	var cmds []string
	checkRun = func(name string, args ...string) (string, error) {
		cmds = append(cmds, name+" "+strings.Join(args, " "))
		if len(args) > 0 && args[0] == "is-active" {
			return "inactive", nil
		}
		if failEnable && len(args) > 0 && args[0] == "enable" {
			return "", fmt.Errorf("unit not found")
		}
		return "", nil
	}
	t.Cleanup(func() { checkRun, updateCheckFile = oldRun, oldFile })
	return &cmds
}

// Arming must enable the persistent timer (survives a reboot during the
// check window), not only a transient systemd-run timer, and record the
// deadline the script waits for.
func TestArmUpdateCheckPersistentTimer(t *testing.T) {
	cmds := stubCheckRun(t, false)
	s := &Server{}
	before := time.Now().Add(updateCheckDelay).Unix()
	s.armUpdateCheck(&jobs.Job{}, "0.18.5", "0.18.6")
	after := time.Now().Add(updateCheckDelay).Unix()
	m := readUpdateCheck()
	if m["FROM"] != "0.18.5" || m["TO"] != "0.18.6" {
		t.Fatalf("marker: %v", m)
	}
	deadline, err := strconv.ParseInt(m["DEADLINE"], 10, 64)
	if err != nil || deadline < before || deadline > after {
		t.Fatalf("deadline %q not in [%d,%d]", m["DEADLINE"], before, after)
	}
	joined := strings.Join(*cmds, ";")
	if !strings.Contains(joined, "systemctl enable --now strata-update-check.timer") {
		t.Fatalf("persistent timer not enabled: %s", joined)
	}
	if strings.Contains(joined, "systemd-run") {
		t.Fatalf("transient timer used although the persistent unit exists: %s", joined)
	}
	// Disarming disables the timer so it does not return at boot.
	*cmds = nil
	disarmUpdateCheck()
	if joined = strings.Join(*cmds, ";"); !strings.Contains(joined, "systemctl disable --now strata-update-check.timer") {
		t.Fatalf("timer not disabled on disarm: %s", joined)
	}
	if _, err := os.Stat(updateCheckFile); !os.IsNotExist(err) {
		t.Fatal("marker kept after disarm")
	}
}

// Without the persistent unit, arming falls back to the transient timer
// rather than leaving the update unchecked.
func TestArmUpdateCheckTransientFallback(t *testing.T) {
	cmds := stubCheckRun(t, true)
	s := &Server{}
	s.armUpdateCheck(&jobs.Job{}, "0.18.5", "0.18.6")
	joined := strings.Join(*cmds, ";")
	if !strings.Contains(joined, "systemd-run --unit=strata-update-check") {
		t.Fatalf("no transient fallback: %s", joined)
	}
	if readUpdateCheck() == nil {
		t.Fatal("marker removed although the fallback timer is armed")
	}
}

// A known self-check failure makes the rollback due now, preserving the
// fields the script and the report need.
func TestExpireUpdateCheck(t *testing.T) {
	stubCheckRun(t, false)
	os.WriteFile(updateCheckFile, []byte("FROM=0.18.5\nTO=0.18.6\nSERVICES=smbd,docker\nDEADLINE=9999999999\n"), 0o600)
	expireUpdateCheck()
	m := readUpdateCheck()
	if m["DEADLINE"] != "0" || m["FROM"] != "0.18.5" || m["TO"] != "0.18.6" || m["SERVICES"] != "smbd,docker" {
		t.Fatalf("expired marker: %v", m)
	}
}

// The new daemon re-arms its confirmation window from its own start (a
// slow install must not eat it), once only: a crash-looping daemon must
// not postpone the rollback forever, and a rollback made due on purpose
// (DEADLINE=0) is not re-armed.
func TestRearmUpdateCheck(t *testing.T) {
	stubCheckRun(t, false)
	past := time.Now().Add(-time.Hour).Unix()
	os.WriteFile(updateCheckFile, []byte("FROM=0.18.5\nTO=0.18.6\nSERVICES=smbd\nDEADLINE="+strconv.FormatInt(past, 10)+"\n"), 0o600)
	before := time.Now().Add(updateCheckDelay).Unix()
	rearmUpdateCheck(readUpdateCheck())
	after := time.Now().Add(updateCheckDelay).Unix()
	m := readUpdateCheck()
	deadline, err := strconv.ParseInt(m["DEADLINE"], 10, 64)
	if err != nil || deadline < before || deadline > after || m["REARMED"] != "1" || m["FROM"] != "0.18.5" || m["SERVICES"] != "smbd" {
		t.Fatalf("re-armed marker: %v", m)
	}
	// Second start: no further postponement.
	rearmUpdateCheck(m)
	if got := readUpdateCheck()["DEADLINE"]; got != m["DEADLINE"] {
		t.Fatalf("deadline re-armed twice: %s -> %s", m["DEADLINE"], got)
	}
	// A failed self-check made the rollback due: re-arming must not undo it.
	expireUpdateCheck()
	rearmUpdateCheck(readUpdateCheck())
	if got := readUpdateCheck()["DEADLINE"]; got != "0" {
		t.Fatalf("due rollback re-armed: DEADLINE=%s", got)
	}
}
