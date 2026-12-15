package api

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/sys"
)

// Post-update self-check. Before installing a new StrataOS package, the
// running version writes updateCheckFile (the version it comes from, the
// services running, and the deadline by which the new version must confirm
// itself) and enables the persistent strata-update-check.timer, which runs
// scripts/update-check every minute and shortly after every boot. The timer
// is an enabled unit, not a transient systemd-run one: a reboot or power
// cut during the check window cannot lose the rollback. The new version, at
// its start, checks that its API and web interface answer and that those
// services still run, then removes the file and disables the timer. If it
// cannot (it does not start, or a check fails), the script installs the
// previous package again once the deadline passes, retrying a failed apt
// instead of giving up on the first failure; that version then finds the
// file marked ROLLEDBACK and tells the administrators.

var (
	updateCheckFile  = "/var/lib/strata/update-check.env"
	updateCheckDelay = 10 * time.Minute
	versionRe        = regexp.MustCompile(`^[0-9A-Za-z.~+:-]{1,64}$`)
	checkedServices  = []string{"smbd", "nfs-server", "docker", "libvirtd"}
	// checkRun runs systemctl and systemd-run (tests replace it).
	checkRun = sys.Run
)

func activeServices() []string {
	var out []string
	for _, u := range checkedServices {
		if o, _ := checkRun("systemctl", "is-active", u); strings.TrimSpace(o) == "active" {
			out = append(out, u)
		}
	}
	return out
}

// armUpdateCheck runs just before the package is installed.
func (s *Server) armUpdateCheck(j *jobs.Job, from, to string) {
	if !versionRe.MatchString(from) || !versionRe.MatchString(to) || from == to {
		return
	}
	deadline := time.Now().Add(updateCheckDelay).Unix()
	body := "FROM=" + from + "\nTO=" + to + "\nSERVICES=" + strings.Join(activeServices(), ",") +
		"\nDEADLINE=" + strconv.FormatInt(deadline, 10) + "\n"
	if err := sys.WriteFileAtomic(updateCheckFile, []byte(body), 0o600); err != nil {
		j.Logf("Self-check after the update not armed: %v", err)
		return
	}
	if err := ensureUpdateCheckTimer(); err != nil {
		j.Logf("Self-check after the update not armed: %v", err)
		os.Remove(updateCheckFile)
		return
	}
	j.Logf("Self-check armed: without an answer of StrataOS %s within %s, %s is installed again", to, updateCheckDelay, from)
}

// ensureUpdateCheckTimer enables and starts the persistent timer unit, so
// the check survives a reboot during the window. Installations without the
// unit (a binary dropped in by hand) fall back to the old transient
// systemd-run timer — still armed, just not reboot-proof.
func ensureUpdateCheckTimer() error {
	_, _ = checkRun("systemctl", "stop", "strata-update-check.timer")
	if _, err := checkRun("systemctl", "enable", "--now", "strata-update-check.timer"); err == nil {
		return nil
	}
	_, _ = checkRun("systemctl", "daemon-reload")
	if _, err := checkRun("systemctl", "enable", "--now", "strata-update-check.timer"); err == nil {
		return nil
	}
	_, err := checkRun("systemd-run", "--unit=strata-update-check", "--collect", "--on-active="+updateCheckDelay.String(),
		"--timer-property=AccuracySec=15s", scriptsDir+"/update-check")
	return err
}

// disarmUpdateCheck: the check is resolved (confirmed, reported, or the
// update did not happen). The timer is disabled, not just stopped, so it
// does not come back at the next boot.
func disarmUpdateCheck() {
	_, _ = checkRun("systemctl", "disable", "--now", "strata-update-check.timer")
	os.Remove(updateCheckFile)
}

// rewriteUpdateCheck replaces the given keys of the marker, preserving the
// others.
func rewriteUpdateCheck(set map[string]string) {
	b, err := os.ReadFile(updateCheckFile)
	if err != nil {
		return
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		k, _, _ := strings.Cut(l, "=")
		if l != "" && set[k] == "" {
			lines = append(lines, l)
		}
	}
	for _, k := range []string{"DEADLINE", "REARMED"} { // stable order
		if set[k] != "" {
			lines = append(lines, k+"="+set[k])
		}
	}
	_ = sys.WriteFileAtomic(updateCheckFile, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
}

// expireUpdateCheck makes the rollback due now (the daemon knows the check
// failed: no point waiting for the deadline), preserving the other fields.
func expireUpdateCheck() {
	rewriteUpdateCheck(map[string]string{"DEADLINE": "0"})
}

// rearmUpdateCheck gives the new daemon its full confirmation window from
// its own start: the deadline was set when the install started, and a slow
// install (or a slow first boot) must not leave the timer rolling back a
// version that has not had its chance to answer. Once only (REARMED): a
// daemon crash-looping must not postpone the rollback forever. postinst
// re-arms too, at the end of the installation; this covers a daemon that
// starts long after it (reboot during the window).
func rearmUpdateCheck(m map[string]string) {
	if m["REARMED"] != "" || m["DEADLINE"] == "0" {
		return // already re-armed, or the rollback was made due on purpose
	}
	deadline := time.Now().Add(updateCheckDelay).Unix()
	rewriteUpdateCheck(map[string]string{
		"DEADLINE": strconv.FormatInt(deadline, 10),
		"REARMED":  "1",
	})
}

func readUpdateCheck() map[string]string {
	b, err := os.ReadFile(updateCheckFile)
	if err != nil {
		return nil
	}
	m := map[string]string{}
	for _, l := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			m[k] = v
		}
	}
	return m
}

// updateSelfCheck runs at the start of the daemon.
func (s *Server) updateSelfCheck(base string, wait time.Duration) {
	m := readUpdateCheck()
	if m == nil {
		return
	}
	if m["ROLLEDBACK"] != "" {
		disarmUpdateCheck()
		msg := "StrataOS " + m["TO"] + " did not pass its checks after the update: version " + m["FROM"] + " was installed again"
		if m["ROLLBACKFAILED"] != "" {
			msg = "StrataOS " + m["TO"] + " did not pass its checks after the update, and installing " + m["FROM"] + " again failed: see the system log"
		}
		s.store.Log("error", "system", "", msg)
		s.notify("error", "StrataOS update undone", msg)
		return
	}
	// A marker still there means the check is unresolved: make sure the
	// persistent timer is armed even if the version that wrote the marker
	// only had the transient one (or the machine rebooted since). From
	// here a reboot cannot lose the rollback.
	if err := ensureUpdateCheckTimer(); err != nil {
		slog.Error("post-update check timer not armed", "err", err)
	}
	if m["TO"] != "" && m["TO"] != s.version && !strings.HasPrefix(m["TO"], s.version) {
		// Started before the update finished (or another version): the
		// timer decides.
		return
	}
	// This is the new version: its confirmation window runs from now, not
	// from when the install started.
	rearmUpdateCheck(m)
	time.Sleep(wait)
	if problem := selfCheck(base, strings.Split(m["SERVICES"], ",")); problem != "" {
		slog.Error("post-update self-check failed", "problem", problem)
		s.store.Log("error", "system", "", "Self-check after the update failed: "+problem)
		// Do not wait for the deadline: it is due now. The timer stays
		// armed, so a failed apt is retried instead of abandoned.
		expireUpdateCheck()
		_, _ = checkRun("systemctl", "start", "--no-block", "strata-update-check.service")
		return
	}
	disarmUpdateCheck()
	s.store.Log("info", "system", "", "Update to StrataOS "+s.version+" checked: the interface and the services answer")
	if !s.spaceSettings().NoCleanup {
		s.spaceJob("update", "", nil)
	}
}

// selfBase is the address the daemon reaches itself at (its own HTTPS port).
func (s *Server) selfBase() string {
	port := "7443"
	if s.certs != nil && s.certs.HTTPSPort != "" {
		port = s.certs.HTTPSPort
	}
	return "https://127.0.0.1:" + port
}

// selfCheck returns what does not work ("" when everything does).
func selfCheck(base string, services []string) string {
	// Its own certificate, on the loopback.
	c := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}} //nolint:gosec
	get := func(p string) (int, string, error) {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", base+p, nil)
		resp, err := c.Do(req)
		if err != nil {
			return 0, "", err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		return resp.StatusCode, string(b), nil
	}
	var last string
	for range 6 { // up to a minute: the service may still be starting
		last = ""
		if code, _, err := get("/api/setup"); err != nil || code != 200 {
			last = "the API does not answer"
		} else if code, body, err := get("/"); err != nil || code != 200 || !strings.Contains(body, `id="root"`) {
			last = "the web interface does not answer"
		} else {
			for _, u := range services {
				if u == "" {
					continue
				}
				if o, _ := checkRun("systemctl", "is-active", u); strings.TrimSpace(o) != "active" {
					last = "the service " + u + " is not running"
					break
				}
			}
		}
		if last == "" {
			return ""
		}
		time.Sleep(10 * time.Second)
	}
	return last
}
