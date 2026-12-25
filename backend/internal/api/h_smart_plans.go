package api

// Disk test plans (0.24): Storage › Disks › Test plans shows and edits the
// scheduled SMART tests. A plan is a scheduled task of type "smart" (the
// same ones the recommended maintenance plan of the setup creates), run by
// the scheduler loop; this file runs them disk by disk, records one result
// per disk (store.SmartResult), follows each test until the disk reports its
// result and sends a notification when a test fails. "Test now" on a disk
// row records its result the same way.
//
// Sleeping disks: a scheduled quick test leaves a disk in standby alone when
// it was tested less than 30 days ago (smartplan.SkipAsleep); extended tests
// and "Test now" always run. Results are read without waking a disk.

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"strataos/internal/energy"
	"strataos/internal/i18n"
	"strataos/internal/scheduler"
	"strataos/internal/smartplan"
	"strataos/internal/storage"
	"strataos/internal/storagetools"
	"strataos/internal/store"
)

func init() {
	scheduler.SmartRunner = func(_ context.Context, sc store.Schedule, logf func(string, ...any)) (string, error) {
		s := reportServer.Load()
		if s == nil {
			return "", fmt.Errorf("the NAS is starting")
		}
		return s.runSmartPlan(sc, logf)
	}
}

// isExternalDisk: a USB disk or a memory card (never the system disk),
// like isExternal in the interface.
func isExternalDisk(d storage.BlockDevice) bool {
	return !d.System && (d.Transport == "usb" || d.Removable)
}

// planDisks resolves the disks of a plan: every internal disk for "all",
// else the disks named (stable by-id paths, or /dev names) still present.
// missing lists the named disks not found.
func planDisks(target string, disks []storage.BlockDevice) (out []storage.BlockDevice, missing []string) {
	all, names := smartplan.Targets(target)
	if all {
		for _, d := range disks {
			if !isExternalDisk(d) && d.DataOf == "" {
				out = append(out, d)
			}
		}
		return out, nil
	}
	for _, n := range names {
		real, err := filepath.EvalSymlinks(n)
		if err != nil {
			real = n
		}
		i := slices.IndexFunc(disks, func(d storage.BlockDevice) bool { return d.Path == real || d.Path == n })
		if i < 0 {
			missing = append(missing, n)
			continue
		}
		if !slices.ContainsFunc(out, func(d storage.BlockDevice) bool { return d.Path == disks[i].Path }) {
			out = append(out, disks[i])
		}
	}
	return out, missing
}

func diskKeyOf(d storage.BlockDevice) string {
	stable := storage.StableDiskPath(d.Path)
	if stable == d.Path {
		stable = ""
	}
	return smartplan.DiskKey(d.Serial, stable, d.Path)
}

// startSmartTest starts one test on one disk and records it. scheduled:
// from a plan, which may leave a sleeping disk alone.
func (s *Server) startSmartTest(d storage.BlockDevice, kind, planID, planName string, scheduled bool) store.SmartResult {
	now := time.Now()
	r := store.SmartResult{ID: shortID(), Disk: diskKeyOf(d), Device: d.Path, Model: firstNonEmpty(d.Model, d.Name), Serial: d.Serial, Kind: kind, Plan: planID, PlanName: planName, Started: now, Status: "running"}
	skip := false
	if scheduled && kind == "short" {
		var last time.Time
		s.store.Read(func(st *store.State) { last = smartplan.LastTested(st.SmartResults, r.Disk) })
		skip = smartplan.SkipAsleep(kind, energy.DiskState(d.Path) == "standby", last, now)
	}
	switch {
	case skip:
		r.Status, r.Ended, r.Message = "skipped", now, "The disk was asleep and was tested less than 30 days ago: left asleep"
	default:
		if err := storage.SmartTest(d.Path, kind); err != nil {
			r.Status, r.Ended, r.Message = "unsupported", now, err.Error()
		}
	}
	if err := s.store.Update(func(st *store.State) error {
		st.SmartResults = smartplan.Add(st.SmartResults, r)
		return nil
	}); err != nil {
		slog.Error("save SMART result", "err", err)
	}
	return r
}

// runSmartPlan runs a test plan: one test per disk, a result each.
func (s *Server) runSmartPlan(sc store.Schedule, logf func(string, ...any)) (string, error) {
	all, err := storage.ListDisks()
	if err != nil {
		return "", err
	}
	disks, missing := planDisks(sc.Target, all)
	for _, m := range missing {
		logf("Disk %s not found: it is no longer connected", m)
	}
	if len(disks) == 0 {
		return "", fmt.Errorf("no disk to test")
	}
	started, skipped, refused := 0, 0, []string{}
	for _, d := range disks {
		r := s.startSmartTest(d, sc.SmartTest, sc.ID, sc.Name, true)
		switch r.Status {
		case "running":
			started++
			logf("SMART %s test started on %s", sc.SmartTest, d.Path)
		case "skipped":
			skipped++
			logf("%s is asleep: left asleep", d.Path)
		default:
			refused = append(refused, d.Path)
			logf("%s: %s", d.Path, r.Message)
		}
	}
	if started == 0 && skipped == 0 {
		return "", fmt.Errorf("no disk accepted the SMART test (%s)", strings.Join(refused, ", "))
	}
	msg := fmt.Sprintf(i18n.Plural(started, "SMART %s test started on %d disk", "SMART %s test started on %d disks"), sc.SmartTest, started)
	if skipped > 0 {
		msg = fmt.Sprintf("SMART %s test started on %d disk(s), %d asleep left alone", sc.SmartTest, started, skipped)
	}
	if len(refused) > 0 {
		msg += "; not supported: " + strings.Join(refused, ", ")
	}
	return msg, nil
}

// smartResultsLoop follows the running tests until their disk reports a result.
func (s *Server) smartResultsLoop() {
	for {
		select {
		case <-s.loopStop:
			return
		case <-time.After(2 * time.Minute):
		}
		s.checkSmartResults(time.Now())
	}
}

func (s *Server) checkSmartResults(now time.Time) {
	var runs []store.SmartResult
	s.store.Read(func(st *store.State) {
		for _, r := range st.SmartResults {
			if r.Status == "running" {
				runs = append(runs, r)
			}
		}
	})
	if len(runs) == 0 {
		return
	}
	disks, _ := storage.ListDisks()
	for _, r := range runs {
		dev := ""
		for _, d := range disks {
			if (r.Serial != "" && d.Serial == r.Serial) || (r.Serial == "" && d.Path == r.Device) {
				dev = d.Path
			}
		}
		var st smartplan.State
		if dev != "" {
			// A sleeping disk is read once the test is overdue only.
			var asleep bool
			st, asleep = storagetools.SelfTestState(dev, now.Sub(r.Started) < smartplan.MaxRun)
			if asleep {
				continue
			}
		} else if now.Sub(r.Started) < smartplan.MaxRun {
			continue // unplugged for now
		}
		status, msg, done := smartplan.Outcome(st, r.Started, now)
		if dev == "" && done {
			status, msg = "aborted", "The disk is no longer connected"
		}
		if !done {
			continue
		}
		_ = s.store.Update(func(stt *store.State) error {
			for i := range stt.SmartResults {
				if stt.SmartResults[i].ID == r.ID {
					stt.SmartResults[i].Status, stt.SmartResults[i].Message, stt.SmartResults[i].Ended = status, msg, now
				}
			}
			return nil
		})
		name := firstNonEmpty(r.Model, r.Device)
		if r.Serial != "" {
			name += " (" + r.Serial + ")"
		}
		switch status {
		case "failed":
			s.store.Log("error", "storage", "", fmt.Sprintf("SMART %s test failed on the disk %s: %s", r.Kind, name, msg))
			s.notifyKey("error", "Disk test failed", "The SMART test of the disk {0} failed: {1}. Check your backups and plan to replace the disk.", name, msg)
		case "passed":
			s.store.Log("info", "storage", "", fmt.Sprintf("SMART %s test passed on the disk %s", r.Kind, name))
		}
	}
}

// migrateSmartTargets: plans made before 0.24 may name disks by their
// /dev name (sdb), which changes with the disk order: they get the stable
// by-id name of the same disk.
func (s *Server) migrateSmartTargets() {
	_ = s.store.Update(func(st *store.State) error {
		for _, sc := range st.Schedules {
			if sc.Type != "smart" {
				continue
			}
			all, disks := smartplan.Targets(sc.Target)
			if all {
				continue
			}
			changed := false
			for i, d := range disks {
				if !strings.HasPrefix(d, "/dev/disk/") {
					if id := storage.StableDiskPath(d); id != d {
						disks[i], changed = id, true
					}
				}
			}
			if changed {
				sc.Target = smartplan.JoinTargets(disks)
			}
		}
		return nil
	})
}

// smartDiskOption is a disk a plan can test.
type smartDiskOption struct {
	ID       string `json:"id"` // what a plan stores: the stable path
	Device   string `json:"device"`
	Key      string `json:"key"` // SmartResult.Disk
	Model    string `json:"model"`
	Serial   string `json:"serial,omitempty"`
	Kind     string `json:"kind,omitempty"`
	External bool   `json:"external,omitempty"`
	Standby  bool   `json:"standby,omitempty"`
}

func (s *Server) smartPlanRoutes() {
	// The plans, the disks they can test, the standby delay of the disks.
	s.admin("GET /api/storage/test-plans", func(r *http.Request) (any, error) {
		plans := []scheduleView{}
		s.store.Read(func(st *store.State) {
			for _, sc := range st.Schedules {
				if sc.Type != "smart" {
					continue
				}
				v := scheduleView{Schedule: *sc}
				if c, err := scheduler.ParseCron(sc.Cron); err == nil && sc.Enabled {
					if n := c.Next(time.Now()); !n.IsZero() {
						v.NextRun = &n
					}
				}
				_, v.Running = running.Load(sc.ID)
				if v.History == nil {
					v.History = []store.ScheduleRun{}
				}
				plans = append(plans, v)
			}
		})
		opts := []smartDiskOption{}
		if disks, err := storage.ListDisks(); err == nil {
			for _, d := range disks {
				opts = append(opts, smartDiskOption{ID: storage.StableDiskPath(d.Path), Device: d.Path, Key: diskKeyOf(d), Model: firstNonEmpty(d.Model, d.Name), Serial: d.Serial, Kind: d.Kind, External: isExternalDisk(d), Standby: energy.DiskState(d.Path) == "standby"})
			}
		}
		c := s.energyConfig()
		return map[string]any{"plans": plans, "disks": opts, "spindownMin": c.SpindownMin, "skipDays": int(smartplan.QuickSkipWindow.Hours() / 24)}, nil
	})

	// Results, newest first (?disk=<key> for one disk).
	s.admin("GET /api/storage/disks/smart-results", func(r *http.Request) (any, error) {
		disk := r.URL.Query().Get("disk")
		out := []store.SmartResult{}
		s.store.Read(func(st *store.State) {
			for _, x := range st.SmartResults {
				if disk == "" || x.Disk == disk {
					out = append(out, x)
				}
			}
		})
		return out, nil
	})
}

// testNow is "Test now" on a disk row: the test starts and its result is
// recorded (unsupported when the disk refuses it).
func (s *Server) testNow(r *http.Request, device, kind string) (any, error) {
	if kind != "short" && kind != "long" {
		return nil, badRequest("test type must be short or long")
	}
	disks, err := storage.ListDisks()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(disks, func(d storage.BlockDevice) bool { return d.Path == device })
	if i < 0 {
		// A data partition or a path not listed: started as before, unrecorded.
		if err := storage.SmartTest(device, kind); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "storage", fmt.Sprintf("SMART %s test started on %s", kind, device))
		return nil, nil
	}
	res := s.startSmartTest(disks[i], kind, "", "", false)
	if res.Status == "unsupported" {
		return nil, badRequest(res.Message)
	}
	s.audit(r, "storage", fmt.Sprintf("SMART %s test started on %s", kind, device))
	return res, nil
}
