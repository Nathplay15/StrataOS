package api

// Disk health assistant (0.19.1): each disk gets a plain verdict from its
// SMART history (health.Predict) — fine, keep an eye on it, replace it in
// the coming weeks, replace it now — with its reason in one sentence. A
// disk to replace becomes one alert (told once, alert_memory.go) and one
// item of the home status, whose "See" opens the Disks page; a running
// replacement is an item too, with its progress, until it ends.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"strataos/internal/health"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// diskFacts gathers what the prediction reads about a disk: its history,
// with the current reading at the end when it is newer.
func (s *Server) diskFacts(d storage.BlockDevice, info *storage.SmartInfo, now time.Time) health.DiskFacts {
	f := health.DiskFacts{Kind: d.Kind}
	if info != nil && info.Standby {
		// A sleeping disk keeps the verdict of its last reading.
		if e, ok := smartCache.Load(d.Path); ok {
			last := e.(smartEntry).info
			info = &last
		} else {
			info = nil
		}
	}
	if info != nil {
		f.Passed = info.Passed
	}
	if s.hist != nil {
		if h := s.hist.Disk(d.Model, d.Serial, d.Path); h != nil {
			f.Points = h.Points
		}
	}
	if info != nil && info.Available && !info.Standby {
		if n := len(f.Points); n == 0 || now.Unix()-f.Points[n-1].T >= 60 {
			f.Points = append(f.Points, health.Point{T: now.Unix(), SmartSample: info.Sample()})
		}
	}
	return f
}

// diskVerdict is the health verdict of a disk (info: its current reading,
// nil when it could not be read).
func (s *Server) diskVerdict(d storage.BlockDevice, info *storage.SmartInfo) health.Verdict {
	now := time.Now()
	return health.Predict(s.diskFacts(d, info, now), now)
}

// replaceDiskKey identifies the "replace this disk" alert of a disk: one key
// for both levels, so "within weeks" turning into "now" is told again (it
// got worse) and nothing else is.
func replaceDiskKey(path, serial string) string {
	return "disk-replace:" + firstNonEmpty(serial, path)
}

// verdictAlert is the alert of a disk to replace (nil when the verdict does
// not ask for it).
func verdictAlert(d storage.BlockDevice, v health.Verdict) *alert {
	var level, format string
	switch v.Level {
	case health.VerdictNow:
		level, format = "error", "Disk %s (S/N %s) should be replaced now: %s"
	case health.VerdictSoon:
		level, format = "warning", "Disk %s (S/N %s) should be replaced in the coming weeks: %s"
	default:
		return nil
	}
	return &alert{Level: level, Message: fmt.Sprintf(format, diskAlertName(d.Model, d.Path), firstNonEmpty(d.Serial, "?"), v.Text()),
		Key: replaceDiskKey(d.Path, d.Serial), Subject: "Disk to replace", Replace: &storage.ReplaceSel{Disk: d.Path}}
}

// diskAlertsOf is the alert of one disk read by the health watcher: a
// failed SMART check, a disk to replace, or early signs of wear.
func diskAlertsOf(d storage.BlockDevice, info *storage.SmartInfo, v health.Verdict) []alert {
	switch {
	case info.Passed != nil && !*info.Passed:
		return []alert{{Level: "error", Message: fmt.Sprintf("Disk %s (S/N %s) fails its SMART health check: replace it", diskAlertName(d.Model, d.Path), firstNonEmpty(d.Serial, "?")), Key: failingDiskKey(d.Path, d.Serial), Subject: "Failing disk", Replace: &storage.ReplaceSel{Disk: d.Path}}}
	case verdictAlert(d, v) != nil:
		return []alert{*verdictAlert(d, v)}
	case len(info.Warnings) > 0:
		msg := fmt.Sprintf("Disk %s (S/N %s) is getting weak: %s. Check your backups and plan its replacement", diskAlertName(d.Model, d.Path), firstNonEmpty(d.Serial, "?"), strings.Join(info.Warnings, ", "))
		return []alert{{Level: "warning", Message: msg, Key: weakDiskKey(d.Path, d.Serial, info.Warnings), Subject: "Disk weakening", Replace: &storage.ReplaceSel{Disk: d.Path}}}
	}
	return nil
}

// replaceItems are the running disk replacements, as status items with
// their progress: the rebuild is followed to its end from the home page.
func (s *Server) replaceItems(st *store.State) []statusItem {
	var out []statusItem
	for _, r := range st.DiskReplacements {
		if !r.Finished.IsZero() {
			continue
		}
		v := s.replaceView(*r)
		out = append(out, statusItem{Level: "warning", Key: "A disk is being replaced in {0}: rebuild at {1}%",
			Args: []string{r.Name, strconv.Itoa(int(math.Floor(v.Progress)))}, Action: "/storage/disks", Area: "storage"})
	}
	return out
}
