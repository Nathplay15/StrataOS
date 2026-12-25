package api

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"strataos/internal/protect"
	"strataos/internal/remote"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/system"
)

// "Is everything OK?": one answer for the Overview banner, the desktop
// widget and the bell. Every problem of the NAS is one item — the alerts
// (disks, volumes, space, resources), the backups whose last run failed, a
// backup USB disk that is not plugged in, updates waiting — with a level, a
// server text key and its arguments (rendered in the reader's language) and
// the page that deals with it. The four cards of the Overview (space,
// protection, updates, access) come with it.

// statusItem is one thing to look at.
type statusItem struct {
	Level string `json:"level"` // error | warning
	// Key is an English server text ({0}, {1}… are Args).
	Key  string   `json:"key"`
	Args []string `json:"args,omitempty"`
	// Action: the page that deals with it (a route of the interface).
	Action string `json:"action,omitempty"`
	// Area: storage | backup | update | system.
	Area string `json:"area"`
	// Known: an alert the administrators chose not to be reminded of
	// (shown, not counted).
	Known bool `json:"known,omitempty"`
}

type homeStatus struct {
	// Level: ok | warning | error (red: a disk missing, a volume
	// unavailable, almost no space left).
	Level string       `json:"level"`
	Items []statusItem `json:"items"`
	// Space of the data volumes (USB disks left out).
	Space struct {
		Free  int64 `json:"free"`
		Total int64 `json:"total"`
	} `json:"space"`
	// Protection: the copies of the 3-2-1 rule and the last successful
	// backup (administrators only).
	Protection *statusProtection `json:"protection,omitempty"`
	// Updates: uptodate | auto | available | restart | failed (administrators).
	Updates string `json:"updates,omitempty"`
	// Remote: how the NAS is reached from outside ("" none; administrators).
	Remote []string `json:"remote,omitempty"`
	// Notes: work in progress worth a line, not counted as things to look
	// at (the first synchronisation of a new RAID array).
	Notes []statusItem `json:"notes,omitempty"`
}

// raidNotes: a new array being synchronised for the first time, as progress
// (level info): it can already be used.
func raidNotes(raids []storage.RaidArray) []statusItem {
	var out []statusItem
	for _, r := range raids {
		if r.InitialSync {
			out = append(out, statusItem{Level: "info", Key: "Preparing the RAID {0} ({1} %): you can already use it",
				Args: []string{firstNonEmpty(r.Label, r.Name), fmt.Sprintf("%.0f", r.SyncProgress)}, Action: "/storage/raid", Area: "storage"})
		}
	}
	return out
}

type statusProtection struct {
	Copies      int        `json:"copies"`
	Tasks       int        `json:"tasks"`
	LastSuccess *time.Time `json:"lastSuccess,omitempty"`
	// RuleMet: 3 copies, on 2 kinds of media, 1 away from home.
	RuleMet bool `json:"ruleMet"`
	// NotCounting: the enabled backups left out of the count, and why
	// ("last run failed", "no recent success", "disk not connected").
	NotCounting []statusCopy `json:"notCounting,omitempty"`
}

type statusCopy struct {
	Name string `json:"name"`
	Why  string `json:"why"`
}

// protectionOf sums up the 3-2-1 assessment for the home card: the copies
// that count, and the backups that do not, each with its reason.
func protectionOf(r protect.Rule321) (copies int, met bool, out []statusCopy) {
	for _, c := range r.List {
		if !c.Healthy && c.Why != "" && c.Why != "disabled" {
			out = append(out, statusCopy{Name: c.Name, Why: c.Why})
		}
	}
	return r.Copies, r.OK, out
}

// backupItems: the enabled backups whose last run failed, and those whose
// USB disk is not plugged in while they are scheduled.
func backupItems(st *store.State, mounted func(string) bool) []statusItem {
	var out []statusItem
	for _, b := range st.Backups {
		if !b.Enabled {
			continue
		}
		if b.DestType == "local" && b.Cron != "" {
			if vol := storage.VolumeMountpoint(storage.MountRoot, b.DestPath); vol != "" && !mounted(vol) {
				out = append(out, statusItem{Level: "warning", Key: "The disk of the backup “{0}” is not connected", Args: []string{b.Name}, Action: "/backup", Area: "backup"})
				continue
			}
		}
		if len(b.History) > 0 && b.History[0].Status == "failed" { // newest first
			out = append(out, statusItem{Level: "warning", Key: "The backup “{0}” failed", Args: []string{b.Name}, Action: "/backup", Area: "backup"})
		}
	}
	for _, c := range st.Clouds {
		if c.Enabled && len(c.History) > 0 && c.History[0].Status == "failed" {
			out = append(out, statusItem{Level: "warning", Key: "The cloud sync “{0}” failed", Args: []string{c.Name}, Action: "/cloudsync", Area: "backup"})
		}
	}
	return out
}

// lastBackupSuccess is the newest successful run of the backups.
func lastBackupSuccess(st *store.State) *time.Time {
	var last time.Time
	for _, b := range st.Backups {
		for _, h := range b.History {
			if h.Status == "success" && h.Started.After(last) {
				last = h.Started
			}
		}
	}
	if last.IsZero() {
		return nil
	}
	return &last
}

// updatesState sums up the updates: restart > failed > available > auto > uptodate.
func updatesState(u store.AutoUpdates, reboot bool) (string, *statusItem) {
	switch {
	case reboot:
		return "restart", &statusItem{Level: "warning", Key: "An update waits for a restart of the NAS", Action: "/system/updates", Area: "update"}
	case u.Last != nil && u.Last.Status == "failed":
		return "failed", &statusItem{Level: "warning", Key: "The last automatic update failed", Action: "/system/updates", Area: "update"}
	case u.Last != nil && (u.Last.Available > 0 || u.Last.Offered != ""):
		return "available", &statusItem{Level: "warning", Key: "Updates are ready to install", Action: "/system/updates", Area: "update"}
	case u.Enabled():
		return "auto", nil
	}
	return "uptodate", nil
}

// alertItem turns an alert into a status item.
func alertItem(a alert) statusItem {
	action := "/storage/volumes"
	switch {
	case a.Replace != nil:
		action = "/storage/disks"
	case strings.HasPrefix(a.Key, "resource:"):
		action = "/system/monitor"
	}
	return statusItem{Level: a.Level, Key: a.Message, Action: action, Area: "storage", Known: a.Known}
}

// statusLevel: red for the problems that put data at risk now (an error
// alert: a disk or a volume gone, a failing disk; a volume unavailable;
// less than 5 % free), orange for anything else to look at.
func statusLevel(items []statusItem, vols []volumeSummary) string {
	level := "ok"
	for _, it := range items {
		if it.Known {
			continue
		}
		if it.Level == "error" {
			return "error"
		}
		level = "warning"
	}
	for _, v := range vols {
		if v.USB {
			continue
		}
		if v.Health == "unmounted" || v.Health == "failed" || (v.Total > 0 && v.Free*100 < v.Total*5) {
			return "error"
		}
	}
	return level
}

var remoteCache struct {
	sync.Mutex
	at   time.Time
	list []string
}

// remoteAccess lists how the NAS is reached from outside (cached a minute:
// Tailscale is asked with a command).
func (s *Server) remoteAccess() []string {
	remoteCache.Lock()
	defer remoteCache.Unlock()
	if time.Since(remoteCache.at) < time.Minute && remoteCache.list != nil {
		return remoteCache.list
	}
	list := []string{}
	s.store.Read(func(st *store.State) {
		if st.Remote.Proxy.Enabled && slices.ContainsFunc(st.Remote.Proxy.Domains, func(d *store.AppDomain) bool { return !d.LANOnly }) {
			list = append(list, "domain")
		}
		if st.Remote.Tunnel.Enabled {
			list = append(list, "Cloudflare Tunnel")
		}
		if st.VPN.Enabled {
			list = append(list, "WireGuard")
		}
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if remote.TailscaleInstalled() && remote.TailscaleStatus(ctx).LoggedIn {
		list = append(list, "Tailscale")
	}
	remoteCache.at, remoteCache.list = time.Now(), list
	return list
}

// homeStatus is the answer of the Overview, the widget and the bell.
// Plain users get what concerns them: the storage holding their files.
func (s *Server) homeStatus(alerts []alert, vols []volumeSummary, admin bool) homeStatus {
	h := homeStatus{Items: []statusItem{}}
	var replacing []statusItem
	if admin {
		s.store.Read(func(st *store.State) { replacing = s.replaceItems(st) })
	}
	for _, a := range alerts {
		// A running replacement tells its rebuild itself (disk_health.go).
		if len(replacing) > 0 && strings.HasPrefix(a.Key, "progress:") {
			continue
		}
		it := alertItem(a)
		if !admin && it.Level != "error" {
			continue
		}
		h.Items = append(h.Items, it)
	}
	for _, v := range vols {
		if !v.USB && v.Health != "unmounted" {
			h.Space.Free += v.Free
			h.Space.Total += v.Total
		}
	}
	if admin {
		var u store.AutoUpdates
		var tasks int
		s.store.Read(func(st *store.State) {
			h.Items = append(h.Items, backupItems(st, storage.IsMountpoint)...)
			h.Protection = &statusProtection{LastSuccess: lastBackupSuccess(st)}
			for _, b := range st.Backups {
				if b.Enabled {
					tasks++
				}
			}
			u = st.Updates
		})
		h.Protection.Tasks = tasks
		h.Protection.Copies = 1
		if tasks > 0 {
			h.Protection.Copies, h.Protection.RuleMet, h.Protection.NotCounting = protectionOf(protect.Assess(s.protectionCopies(time.Now())))
		}
		state, item := updatesState(u, system.RebootRequired())
		h.Updates = state
		if item != nil {
			h.Items = append(h.Items, *item)
		}
		h.Remote = s.remoteAccess()
		h.Items = append(h.Items, replacing...)
	}
	// Red first, then orange; known alerts last.
	rank := func(it statusItem) int {
		switch {
		case it.Known:
			return 2
		case it.Level == "error":
			return 0
		}
		return 1
	}
	sort.SliceStable(h.Items, func(i, j int) bool { return rank(h.Items[i]) < rank(h.Items[j]) })
	h.Level = statusLevel(h.Items, vols)
	return h
}
