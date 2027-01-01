package api

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	stdmaps "maps"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"strataos/internal/docker"
	"strataos/internal/health"
	"strataos/internal/i18n"
	"strataos/internal/photos"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/system"
)

func gb(n int64) string {
	switch {
	case n >= 1e12:
		return fmt.Sprintf("%.2f TB", float64(n)/1e12)
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	default:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	}
}

func uptimeDays() int {
	b, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0
	}
	f, _ := strconv.ParseFloat(strings.Fields(string(b))[0], 64)
	return int(f / 86400)
}

// reportDue tells which report is due at this minute ("" = none): weekly on
// Mondays, monthly on the 1st, at 8 AM.
func (s *Server) reportDue(tick time.Time) string {
	if tick.Hour() != 8 || tick.Minute() != 0 {
		return ""
	}
	var p string
	s.store.Read(func(st *store.State) { p = st.Settings.ReportPeriod() })
	if (p == "weekly" && tick.Weekday() == time.Monday) || (p == "monthly" && tick.Day() == 1) {
		return p
	}
	return ""
}

func signedGB(n int64) string {
	if n < 0 {
		return "-" + gb(-n)
	}
	return "+" + gb(n)
}

// healthReport summarises the health of the NAS over the last week or month,
// short enough to read on a phone. Each line is a server text, translated
// into the notification language by sendNotification.
func (s *Server) healthReport(period string) (string, string) {
	host, _ := hostname()
	days := 30
	subject := "Monthly report of " + host
	if period == "weekly" {
		days, subject = 7, "Weekly report of "+host
	}
	now := time.Now()
	since := now.AddDate(0, 0, -days)
	var b strings.Builder
	raids, _ := storage.ListRaid()
	pools, _ := storage.ListZPools(false)
	vols := s.volumeSummaries(raids, pools)
	alerts := s.alerts(raids, pools, vols)

	b.WriteString("💾 Storage\n")
	for _, v := range vols {
		pct := 0.0
		if v.Total > 0 {
			pct = float64(v.Used) / float64(v.Total) * 100
		}
		if g, ok := health.Growth(s.hist.Volume(v.Name), since); ok {
			fmt.Fprintf(&b, "• %s: %s used of %s (%.0f%%), %s in %d days\n", v.Name, gb(v.Used), gb(v.Total), pct, signedGB(g), days)
		} else {
			fmt.Fprintf(&b, "• %s: %s used of %s (%.0f%%)\n", v.Name, gb(v.Used), gb(v.Total), pct)
		}
	}
	if len(vols) == 0 {
		b.WriteString("• no volume\n")
	}
	// Insight: snapshots are the first line of defense against ransomware
	// and bad manipulations; a stale schedule defeats it silently.
	snapCount, staleSnaps := 0, []string{}
	s.store.Read(func(st *store.State) {
		for _, sc := range st.Schedules {
			if sc.Type != "snapshot" || !sc.Enabled {
				continue
			}
			snapCount++
			var last time.Time
			for _, h := range sc.History {
				if h.Status == "success" && h.Started.After(last) {
					last = h.Started
				}
			}
			if !last.IsZero() && now.Sub(last) > 30*24*time.Hour {
				staleSnaps = append(staleSnaps, fmt.Sprintf(i18n.Plural(int(now.Sub(last).Hours()/24), "• snapshots of %s: last one %d day ago, check the schedule", "• snapshots of %s: last one %d days ago, check the schedule"), sc.Name, int(now.Sub(last).Hours()/24)))
			}
		}
	})
	if len(vols) > 0 && snapCount == 0 {
		b.WriteString("• no snapshot schedule: your data has no point-in-time copies, schedule snapshots in Scheduled Tasks\n")
	}
	for _, l := range staleSnaps {
		b.WriteString(l + "\n")
	}

	b.WriteString("\n🩺 Health\n")
	if len(alerts) == 0 {
		b.WriteString("• everything is healthy: disks, RAID arrays, ZFS pools and volumes\n")
	}
	for _, a := range alerts {
		fmt.Fprintf(&b, "• %s\n", a.Message)
	}
	disks, _ := storage.ListDisks()
	fmt.Fprintf(&b, i18n.Plural(len(disks), "• %d disk monitored\n", "• %d disks monitored\n"), len(disks))
	for _, d := range disks {
		h := s.hist.Disk(d.Model, d.Serial, d.Path)
		if h == nil {
			continue
		}
		name := strings.TrimSpace(strings.TrimPrefix(d.Path, "/dev/") + " " + d.Model)
		last, first := h.Points[len(h.Points)-1], health.Since(h.Points, since)
		if first != nil {
			for _, c := range health.Trends(baselineOf(first.SmartSample), last.SmartSample) {
				if c.Field != "wear" && c.Field != "sp" {
					fmt.Fprintf(&b, "• %s: %s went from %d to %d\n", name, health.CounterName(c.Field), c.From, c.To)
				}
			}
		}
		if d.Kind == "ssd" || d.Kind == "nvme" {
			w := health.WearOf(h.Points)
			switch {
			case w.PercentUsed == nil:
			case w.RemainingDays != nil && *w.RemainingDays < 730:
				fmt.Fprintf(&b, "• %s: SSD wear %d%%, about %d months left\n", name, *w.PercentUsed, max(*w.RemainingDays/30, 1))
			default:
				fmt.Fprintf(&b, "• %s: SSD wear %d%%\n", name, *w.PercentUsed)
			}
		}
		if last.SmartSample.Reallocated != nil && *last.SmartSample.Reallocated > 0 {
			fmt.Fprintf(&b, i18n.Plural(int(*last.SmartSample.Reallocated), "• %s: %d reallocated sector: watch this disk and plan its replacement\n", "• %s: %d reallocated sectors: watch this disk and plan its replacement\n"), name, *last.SmartSample.Reallocated)
		}
	}

	var backupsOK, backupsKO, cloudOK, cloudKO, avScans, avInfected int
	var lastFail, quotaLines []string
	var failedLogins, blocked, ransom, ups int
	s.store.Read(func(st *store.State) {
		for _, t := range st.Backups {
			for _, h := range t.History {
				if h.Started.Before(since) {
					continue
				}
				if h.Status == "success" {
					backupsOK++
				} else {
					backupsKO++
					lastFail = append(lastFail, t.Name)
				}
			}
		}
		for _, t := range st.Clouds {
			for _, h := range t.History {
				if h.Started.After(since) {
					if h.Status == "success" {
						cloudOK++
					} else {
						cloudKO++
					}
				}
			}
		}
		for _, sc := range st.Schedules {
			if sc.Type != "antivirus" {
				continue
			}
			for _, h := range sc.History {
				if h.Started.After(since) {
					avScans++
					if h.Status != "success" {
						avInfected++
					}
				}
			}
		}
		for _, sh := range st.Shares {
			if sh.QuotaGB > 0 {
				quotaLines = append(quotaLines, fmt.Sprintf("• %s: %s of %.0f GB", sh.Name, gb(sh.Used), sh.QuotaGB))
			}
		}
		for _, e := range st.Events {
			if e.Time.Before(since) {
				continue
			}
			switch {
			case e.Category == "auth" && e.Level == "warning":
				failedLogins++
			case e.Category == "guard" && e.Level == "warning":
				blocked++
			case e.Category == "ransomware" && e.Level == "error":
				ransom++
			case e.Category == "ups" && e.Level != "info":
				ups++
			}
		}
	})
	fmt.Fprintf(&b, "\n📦 Backups (%d days)\n", days)
	if backupsOK+backupsKO == 0 {
		b.WriteString("• no backup ran: consider scheduling one\n")
	} else {
		fmt.Fprintf(&b, "• %d succeeded, %d failed", backupsOK, backupsKO)
		if len(lastFail) > 0 {
			fmt.Fprintf(&b, " (%s)", strings.Join(uniq(lastFail), ", "))
		}
		b.WriteString("\n")
	}
	if cloudOK+cloudKO > 0 {
		fmt.Fprintf(&b, "• cloud sync: %d succeeded, %d failed\n", cloudOK, cloudKO)
	}
	if avScans > 0 {
		fmt.Fprintf(&b, i18n.Plural(avScans, "• antivirus: %d scan, %d with infected files\n", "• antivirus: %d scans, %d with infected files\n"), avScans, avInfected)
	}
	if len(quotaLines) > 0 {
		b.WriteString("\nShared folder quotas\n" + strings.Join(quotaLines, "\n") + "\n")
	}

	// Energy of the last month (0.19.1), in the monthly report.
	if period != "weekly" {
		b.WriteString(s.energyReportLines(now))
	}

	// New photos and albums of the period (roadmap 0.15, monthly report).
	b.WriteString("\n📷 Photos\n")
	newPhotos := 0
	for _, it := range photos.Default.List(func(string) bool { return true }) {
		if it.Mtime >= since.Unix() {
			newPhotos++
		}
	}
	newAlbums := 0
	s.store.Read(func(st *store.State) {
		for _, a := range st.Photos.Albums {
			if a.Created.After(since) {
				newAlbums++
			}
		}
	})
	switch {
	case newPhotos == 0 && newAlbums == 0:
		b.WriteString("• no new photo\n")
	case newAlbums == 0:
		fmt.Fprintf(&b, i18n.Plural(newPhotos, "• %d new photo or video\n", "• %d new photos and videos\n"), newPhotos)
	default:
		fmt.Fprintf(&b, "• new photos and videos: %d, new albums: %d\n", newPhotos, newAlbums)
	}

	b.WriteString("\n📱 Applications\n")
	ctr := map[string]int{"running": 0, "total": 0}
	if docker.Available() {
		var list []struct {
			State string `json:"State"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}}, nil, &list) == nil {
			ctr["total"] = len(list)
			for _, c := range list {
				if c.State == "running" {
					ctr["running"]++
				}
			}
		}
	}
	if ctr["total"] > 0 {
		fmt.Fprintf(&b, "• containers: %d, running: %d\n", ctr["total"], ctr["running"])
	}
	var events []store.Event
	s.store.Read(func(st *store.State) { events = slices.Clone(st.Events) })
	updated := updatedApps(events, since)
	if len(updated) == 0 {
		b.WriteString("• no app updated\n")
	} else {
		names := uniq(updated)
		more := ""
		if len(names) > 5 {
			names, more = names[:5], "…"
		}
		fmt.Fprintf(&b, "• apps updated: %s%s\n", strings.Join(names, ", "), more)
	}
	// Insight: an app not recreated for months runs images that miss
	// security fixes. Its last update is when its newest container was
	// created (an install, an update or a change of its settings), or a
	// later update event; the stack folder's date says nothing about it.
	if stacks, err := docker.ListStacks(context.Background(), s.docker); err == nil && docker.Available() {
		var list []struct {
			Created int64             `json:"Created"`
			Labels  map[string]string `json:"Labels"`
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if s.docker.Call(ctx, "GET", "/containers/json", map[string][]string{"all": {"1"}}, nil, &list) == nil {
			created := map[string]time.Time{}
			for _, c := range list {
				if p := c.Labels["com.docker.compose.project"]; p != "" {
					if t := time.Unix(c.Created, 0); t.After(created[p]) {
						created[p] = t
					}
				}
			}
			var names []string
			for _, k := range stacks {
				names = append(names, k.Name)
			}
			if stale := staleApps(names, created, events, now); len(stale) > 0 {
				more := ""
				if len(stale) > 5 {
					stale, more = stale[:5], "…"
				}
				fmt.Fprintf(&b, "• not updated in over 6 months: %s%s — check for image updates\n", strings.Join(stale, ", "), more)
			}
		}
	}

	b.WriteString("\n🔄 Updates\n")
	if n := aptInstalledSince(since); n > 0 {
		fmt.Fprintf(&b, i18n.Plural(n, "• %d package installed\n", "• %d packages installed\n"), n)
	}
	info := s.updateInfo(false)
	if info.Candidate != "" {
		fmt.Fprintf(&b, "• StrataOS %s is available\n", info.Candidate)
	}
	if info.System > 0 {
		fmt.Fprintf(&b, i18n.Plural(info.System, "• %d update available\n", "• %d updates available\n"), info.System)
	} else {
		b.WriteString("• the system is up to date\n")
	}

	run := s.evalAdvisor()
	fmt.Fprintf(&b, "\n🔒 Security\n• security score: %d/100\n", run.Score)
	n := 0
	for _, it := range run.Items {
		if it.Severity == "high" && !it.Ignored && n < 3 {
			fmt.Fprintf(&b, "• %s\n", it.Title)
			n++
		}
	}

	b.WriteString("\n📋 Events\n")
	if failedLogins+blocked+ransom+ups == 0 {
		b.WriteString("• nothing notable\n")
	}
	if failedLogins > 0 {
		fmt.Fprintf(&b, i18n.Plural(failedLogins, "• %d failed sign-in\n", "• %d failed sign-ins\n"), failedLogins)
	}
	if blocked > 0 {
		fmt.Fprintf(&b, i18n.Plural(blocked, "• %d address blocked\n", "• %d addresses blocked\n"), blocked)
	}
	if ransom > 0 {
		fmt.Fprintf(&b, i18n.Plural(ransom, "• %d ransomware alert\n", "• %d ransomware alerts\n"), ransom)
	}
	if ups > 0 {
		fmt.Fprintf(&b, i18n.Plural(ups, "• %d power event (UPS)\n", "• %d power events (UPS)\n"), ups)
	}
	fmt.Fprintf(&b, i18n.Plural(uptimeDays(), "\n🖥 System\n• StrataOS %s, running for %d day\n", "\n🖥 System\n• StrataOS %s, running for %d days\n"), s.version, uptimeDays())
	if mem := system.MemInfo(); mem["MemTotal"] > 0 {
		fmt.Fprintf(&b, "• Memory: %s used of %s\n", gb(mem["MemTotal"]-mem["MemAvailable"]), gb(mem["MemTotal"]))
	}
	return subject, b.String()
}

// baselineOf turns a past reading into the baseline of health.Trends, to
// list what got worse since then.
func baselineOf(p storage.SmartSample) map[string]int64 {
	b := map[string]int64{}
	for f, v := range map[string]*int64{"re": p.Reallocated, "pe": p.Pending, "un": p.Uncorrectable, "crc": p.CRCErrors, "me": p.MediaErrors} {
		if v != nil {
			b[f] = *v
		}
	}
	return b
}

// aptInstalledSince counts the packages installed or upgraded since a date
// (the apt history and its previous rotation).
func aptInstalledSince(since time.Time) int {
	n := 0
	if b, err := os.ReadFile("/var/log/apt/history.log"); err == nil {
		n += health.AptInstalled(string(b), since)
	}
	if f, err := os.Open("/var/log/apt/history.log.1.gz"); err == nil {
		defer f.Close()
		if z, err := gzip.NewReader(f); err == nil {
			if b, err := io.ReadAll(io.LimitReader(z, 64<<20)); err == nil {
				n += health.AptInstalled(string(b), since)
			}
		}
	}
	return n
}

// updatedApps lists the containers and stacks updated since a time, one
// entry per successful update (manual or automatic): the events
// "Container X updated (image)" and "Stack X updated". The audit lines
// "Updating …" are requests (they may fail, "all containers" is no app).
func updatedApps(events []store.Event, since time.Time) []string {
	var out []string
	for _, e := range events {
		if e.Time.Before(since) || e.Category != "docker" {
			continue
		}
		if rest, ok := strings.CutPrefix(e.Message, "Container "); ok {
			if name, _, ok := strings.Cut(rest, " updated ("); ok {
				out = append(out, name)
			}
		} else if rest, ok := strings.CutPrefix(e.Message, "Stack "); ok {
			if name, ok := strings.CutSuffix(rest, " updated"); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

// staleApps lists the stacks whose last update is more than 6 months old:
// the creation of their newest container, or a later "Stack X updated"
// event. Stacks without containers (never started) are left out.
func staleApps(stacks []string, created map[string]time.Time, events []store.Event, now time.Time) []string {
	last := stdmaps.Clone(created)
	for _, e := range events {
		if e.Category != "docker" {
			continue
		}
		if rest, ok := strings.CutPrefix(e.Message, "Stack "); ok {
			if name, ok := strings.CutSuffix(rest, " updated"); ok && e.Time.After(last[name]) {
				if _, known := last[name]; known {
					last[name] = e.Time
				}
			}
		}
	}
	var out []string
	for _, n := range stacks {
		if t, ok := last[n]; ok && now.Sub(t) > 182*24*time.Hour {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func uniq(l []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range l {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

func (s *Server) reportRoutes() {
	// Sends the report now (weekly or monthly, default: the chosen period).
	s.admin("POST /api/settings/report", func(r *http.Request) (any, error) {
		var req struct {
			Period string `json:"period"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var lang, period string
		s.store.Read(func(st *store.State) { lang, period = st.MessageLang(), st.Settings.ReportPeriod() })
		if req.Period == "weekly" || req.Period == "monthly" {
			period = req.Period
		}
		subject, body := s.healthReport(period)
		shown := i18n.Lines(lang, body)
		if _, err := s.sendNotificationEx("", subject, body, &notifMedia{Asked: true}); err != nil {
			return map[string]string{"report": shown, "warning": err.Error()}, nil
		}
		return map[string]string{"report": shown}, nil
	})
}
