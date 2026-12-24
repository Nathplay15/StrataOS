package api

// Computers seen from the NAS (Backup → Computers): every computer that
// backs up here — the StrataOS app of a computer reports its backup after
// each run, Macs are found by their Time Machine bundles — with its last
// backup, its size and health, an alert when one has not backed up for a
// while, and a file restored to the computer from the NAS (the app fetches
// it at its next contact) or downloaded when the app cannot.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"strataos/internal/backup"
	"strataos/internal/crypt"
	"strataos/internal/protect"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// computerHistoryDir is the history folder of the desktop app's backups
// (desktop/internal/backup.HistoryDir): not offered for a restore.
const computerHistoryDir = "StrataOS versions"

// computerRoot: the computers' folders are on the data volumes (a variable
// for the tests).
var computerRoot = storage.MountRoot

// computerView is a computer of the page.
type computerView struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // app | timemachine
	Name       string    `json:"name"`
	User       string    `json:"user,omitempty"`
	OS         string    `json:"os,omitempty"`
	App        string    `json:"app,omitempty"`
	Model      string    `json:"model,omitempty"`
	LastBackup time.Time `json:"lastBackup,omitzero"`
	LastRun    time.Time `json:"lastRun,omitzero"`
	Size       int64     `json:"size"`
	Files      int       `json:"files,omitempty"`
	Folders    []string  `json:"folders,omitempty"`
	Health     string    `json:"health"`
	Error      string    `json:"error,omitempty"`
	Dest       string    `json:"dest,omitempty"`
	Share      string    `json:"share,omitempty"`
	Online     bool      `json:"online,omitempty"`
	LastSeen   time.Time `json:"lastSeen,omitzero"`
	Restore    bool      `json:"restore,omitempty"` // the app can restore files asked from here
	Paired     bool      `json:"paired"`            // the app is still paired
	// Since 0.21.
	Enabled  bool      `json:"enabled,omitempty"`
	Paused   bool      `json:"paused,omitempty"`
	Plans    bool      `json:"plans,omitempty"`    // the app follows backup plans
	Restores bool      `json:"restores,omitempty"` // whole computer, dates, another computer
	Plan     string    `json:"plan,omitempty"`     // name of the plan of its account
	PlanID   string    `json:"planId,omitempty"`
	Applied  bool      `json:"applied,omitempty"` // the app follows that plan as it is now
	Running  bool      `json:"running,omitempty"`
	Waiting  string    `json:"waiting,omitempty"`
	NextRun  time.Time `json:"nextRun,omitzero"`
	Failed   int       `json:"failed,omitempty"`
	Cloud    int       `json:"cloud,omitempty"`
	InUse    int       `json:"inUse,omitempty"`
	EveryMin int       `json:"everyMin,omitempty"`
	KeepDays int       `json:"keepDays,omitempty"`
	RunNow   bool      `json:"runNow,omitempty"` // "Back up now" asked, not fetched yet
}

// computerReport is what the app sends (POST /api/sync/backup-report).
type computerReport struct {
	Name    string    `json:"name"`
	OS      string    `json:"os"`
	App     string    `json:"app"`
	Dest    string    `json:"dest"`
	Folders []string  `json:"folders"`
	Enabled bool      `json:"enabled"`
	Paused  bool      `json:"paused"`
	LastRun time.Time `json:"lastRun"`
	LastOK  time.Time `json:"lastOk"`
	Error   string    `json:"error"`
	Files   int       `json:"files"`
	Bytes   int64     `json:"bytes"`
	Restore bool      `json:"restore"`
	// Since 0.21 (desktop app 0.17).
	Plans    bool      `json:"plans"`
	Restores bool      `json:"restores"`
	Policy   string    `json:"policy"`
	Rev      string    `json:"rev"`
	Running  bool      `json:"running"`
	Waiting  string    `json:"waiting"`
	NextRun  time.Time `json:"nextRun"`
	Failed   int       `json:"failed"`
	Cloud    int       `json:"cloud"`
	InUse    int       `json:"inUse"`
	EveryMin int       `json:"everyMin"`
	KeepDays int       `json:"keepDays"`
}

func appComputerID(device string) string { return "app-" + device }

func tmComputerID(p string) string {
	h := sha256.Sum256([]byte(p))
	return "tm-" + hex.EncodeToString(h[:6])
}

// timeMachineComputers lists the Macs backing up to Time Machine shares.
func (s *Server) timeMachineComputers() []computerView {
	var list []store.Share
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.TimeMachine && sh.SMB {
				list = append(list, *sh)
			}
		}
	})
	out := []computerView{}
	for _, sh := range list {
		if sh.Encrypted && !crypt.Mounted(sh.Path) {
			continue
		}
		for _, b := range backup.TimeMachineBackups(sh.Path) {
			name := strings.TrimSuffix(strings.TrimSuffix(b.Name, ".sparsebundle"), ".backupbundle")
			out = append(out, computerView{ID: tmComputerID(b.Path), Kind: "timemachine", Name: name, OS: "macOS", Model: b.Model,
				LastBackup: b.LastBackup, Size: b.Size, Dest: b.Path, Share: sh.Name, Paired: true})
		}
	}
	return out
}

// computers is the list of the page, the worst health first.
func (s *Server) computers(now time.Time) ([]computerView, []computerView) {
	var reports []store.ComputerBackup
	devices := map[string]store.MobileDevice{}
	owners := map[string]string{}
	days := 0
	var plans []*store.ComputerPlan
	s.store.Read(func(st *store.State) {
		days = st.Protection.AlertDays()
		for _, p := range st.Protection.ComputerPlans {
			pc := *p
			plans = append(plans, &pc)
		}
		for _, c := range st.Protection.Computers {
			reports = append(reports, *c)
		}
		for _, u := range st.Users {
			for _, d := range u.MobileDevices {
				if d.Kind == "desktop" {
					devices[d.ID], owners[d.ID] = d, u.Username
				}
			}
		}
	})
	out := []computerView{}
	seen := map[string]bool{}
	groups := map[string][]string{}
	planOf := func(user string) *store.ComputerPlan {
		if len(plans) == 0 {
			return nil
		}
		g, ok := groups[user]
		if !ok {
			g = userGroups(user)
			groups[user] = g
		}
		return planFor(plans, user, g)
	}
	other := []computerView{}
	for _, c := range reports {
		v := computerView{ID: appComputerID(c.Device), Kind: "app", Name: c.Name, User: c.User, OS: c.OS, App: c.App, LastBackup: c.LastOK, LastRun: c.LastRun,
			Size: c.Bytes, Files: c.Files, Folders: c.Folders, Error: c.Error, Dest: c.Dest, Restore: c.Restore,
			Enabled: c.Enabled, Paused: c.Paused, Plans: c.Plans, Restores: c.Restores, Running: c.Running, Waiting: c.Waiting, NextRun: c.NextRun,
			Failed: c.Failed, Cloud: c.Cloud, InUse: c.InUse, EveryMin: c.EveryMin, KeepDays: c.KeepDays, RunNow: c.RunNow}
		if p := planOf(c.User); p != nil {
			v.Plan, v.PlanID, v.Applied = p.Name, p.ID, c.Plans && c.Plan == p.ID && c.PlanRev == p.Rev
		}
		v.Health = protect.ComputerHealth(c.LastOK, c.Error, c.Enabled, c.Paused, days, now)
		if d, ok := devices[c.Device]; ok && owners[c.Device] == c.User {
			v.Paired, v.LastSeen = true, d.LastSeen
			v.Online = now.Sub(d.LastSeen) < 15*time.Minute
			seen[c.Device] = true
		} else {
			v.Restore, v.Restores = false, false // nobody to ask any more: download instead
		}
		v.Share = s.shareOfPath(c.Dest)
		if c.Dest == "" && c.LastOK.IsZero() && !c.Enabled && v.Paired {
			// The app reports, its backup is not set up: with the others.
			other = append(other, v)
			continue
		}
		out = append(out, v)
	}
	for _, tm := range s.timeMachineComputers() {
		tm.Health = protect.TimeMachineHealth(tm.LastBackup, days, now)
		out = append(out, tm)
	}
	rank := map[string]int{protect.ComputerLate: 0, protect.ComputerFailing: 1, protect.ComputerNever: 2, protect.ComputerOff: 3, protect.ComputerOK: 4}
	sort.SliceStable(out, func(i, j int) bool {
		if rank[out[i].Health] != rank[out[j].Health] {
			return rank[out[i].Health] < rank[out[j].Health]
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	// Computers with the app but no backup reported: the backup is not
	// set up there, or the app is older than this page.
	for id, d := range devices {
		if !seen[id] {
			other = append(other, computerView{ID: appComputerID(id), Kind: "app", Name: d.Name, User: owners[id], OS: d.OS, App: d.App, LastSeen: d.LastSeen,
				Online: now.Sub(d.LastSeen) < 15*time.Minute, Paired: true, Health: protect.ComputerNever})
		}
	}
	sort.Slice(other, func(i, j int) bool { return other[i].LastSeen.After(other[j].LastSeen) })
	return out, other
}

func (s *Server) shareOfPath(p string) string {
	name := ""
	s.store.Read(func(st *store.State) {
		best := 0
		for _, sh := range st.Shares {
			if (p == sh.Path || strings.HasPrefix(p, sh.Path+"/")) && len(sh.Path) > best {
				name, best = sh.Name, len(sh.Path)
			}
		}
	})
	return name
}

// computerDest is the folder of an app computer on the NAS.
func (s *Server) computerDest(id string) (store.ComputerBackup, error) {
	var c *store.ComputerBackup
	s.store.Read(func(st *store.State) {
		for _, x := range st.Protection.Computers {
			if appComputerID(x.Device) == id {
				cc := *x
				c = &cc
			}
		}
	})
	if c == nil {
		if strings.HasPrefix(id, "tm-") {
			return store.ComputerBackup{}, badRequest("a Time Machine backup is restored from the Mac: open Time Machine there, or Migration Assistant for a new Mac")
		}
		return store.ComputerBackup{}, notFound("computer not found")
	}
	if !strings.HasPrefix(c.Dest, computerRoot+"/") {
		return *c, notFound("the folder of this computer is not on a volume of the NAS")
	}
	return *c, nil
}

// historyMoments lists the moments of a backup's history (the names of the
// copies in "StrataOS versions" start with their time), newest first: the
// dates a restore offers. At most max moments, and a bounded walk.
func historyMoments(dest string, max int) []time.Time {
	rt, err := os.OpenRoot(dest)
	if err != nil {
		return []time.Time{}
	}
	defer rt.Close()
	seen := map[int64]bool{}
	out := []time.Time{}
	n := 0
	_ = fs.WalkDir(rt.FS(), computerHistoryDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > 200000 {
			return fs.SkipAll
		}
		if d.IsDir() || d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		stamp, _, ok := strings.Cut(d.Name(), " ")
		if !ok {
			return nil
		}
		t, err := time.Parse("20060102T150405Z", stamp)
		if err == nil && !seen[t.Unix()] {
			seen[t.Unix()] = true
			out = append(out, t)
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].After(out[j]) })
	if len(out) > max {
		out = out[:max]
	}
	return out
}

// computerRel checks a path inside a computer's folder: relative, no
// "..", not in the history folder.
func computerRel(p string) (string, error) {
	p = strings.Trim(path.Clean("/"+strings.ReplaceAll(p, "\\", "/")), "/")
	if p == "." {
		p = ""
	}
	if strings.Contains(p, "\x00") || p == computerHistoryDir || strings.HasPrefix(p, computerHistoryDir+"/") {
		return "", badRequest("invalid path")
	}
	return p, nil
}

func (s *Server) computerRoutes() {
	// ---- The app of a computer ----
	s.syncRaw("POST /api/sync/backup-report", func(r *http.Request) (any, error) {
		dev := deviceFrom(r.Context())
		if dev == nil {
			return nil, forbidden("only the StrataOS app of a computer reports its backup")
		}
		var rep computerReport
		if err := decode(r, &rep); err != nil {
			return nil, err
		}
		if rep.Dest != "" || !rep.Plans {
			rep.Dest = filepath.Clean("/" + rep.Dest)
			if !strings.HasPrefix(rep.Dest, computerRoot+"/") {
				return nil, badRequest("the backup folder must be on the NAS")
			}
		}
		if len(rep.Folders) > 64 {
			rep.Folders = rep.Folders[:64]
		}
		for i, f := range rep.Folders {
			rep.Folders[i] = cleanLabel(f, 128)
		}
		now := time.Now()
		var reqs []map[string]string
		// The plan of the account (the groups are read outside the lock).
		var plan *store.ComputerPlan
		if rep.Plans {
			var plans []*store.ComputerPlan
			s.store.Read(func(st *store.State) {
				for _, p := range st.Protection.ComputerPlans {
					pc := *p
					plans = append(plans, &pc)
				}
			})
			if len(plans) > 0 {
				plan = planFor(plans, dev.user, userGroups(dev.user))
			}
		}
		dest := ""
		if plan != nil && rep.Dest == "" {
			dest = s.planDest(r, plan, dev.user, firstNonEmpty(rep.Name, dev.id))
		}
		run := false
		err := s.store.Update(func(st *store.State) error {
			u := st.User(dev.user)
			if u == nil || u.MobileDevice(dev.id) == nil {
				return forbidden("device not found")
			}
			d := u.MobileDevice(dev.id)
			if d.Kind != "desktop" {
				return forbidden("only the StrataOS app of a computer reports its backup")
			}
			p := &st.Protection
			var c *store.ComputerBackup
			for _, x := range p.Computers {
				if x.Device == dev.id && x.User == dev.user {
					c = x
				}
			}
			if c == nil {
				c = &store.ComputerBackup{User: dev.user, Device: dev.id}
				p.Computers = append(p.Computers, c)
			}
			c.Name = cleanLabel(firstNonEmpty(rep.Name, d.Name), 64)
			c.OS, c.App = cleanLabel(firstNonEmpty(rep.OS, d.OS), 64), cleanLabel(firstNonEmpty(rep.App, d.App), 32)
			c.Dest, c.Folders, c.Enabled, c.Paused = rep.Dest, rep.Folders, rep.Enabled, rep.Paused
			if !rep.LastOK.IsZero() && rep.LastOK.After(c.LastOK) {
				c.Alerted = false // backed up again: the next gap gets its alert
			}
			c.LastRun, c.LastOK, c.Error = rep.LastRun, rep.LastOK, cleanLabel(rep.Error, 300)
			c.Files, c.Bytes, c.Restore, c.Reported = rep.Files, rep.Bytes, rep.Restore, now
			c.Plans, c.Restores, c.Plan, c.PlanRev = rep.Plans, rep.Restores, cleanLabel(rep.Policy, 32), cleanLabel(rep.Rev, 32)
			c.Running, c.Waiting, c.NextRun, c.Failed, c.Cloud, c.InUse = rep.Running, cleanLabel(rep.Waiting, 16), rep.NextRun, rep.Failed, rep.Cloud, rep.InUse
			c.EveryMin, c.KeepDays = rep.EveryMin, rep.KeepDays
			run, c.RunNow = c.RunNow, false
			for _, q := range p.ComputerRestores {
				if q.Device == dev.id && q.User == dev.user && (q.Status == "pending" || q.Status == "sent") {
					q.Status = "sent"
					m := map[string]string{"id": q.ID, "path": q.Path}
					if q.Source != "" {
						m["source"] = q.Source
					}
					if !q.At.IsZero() {
						m["at"] = q.At.UTC().Format(time.RFC3339)
					}
					reqs = append(reqs, m)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if reqs == nil {
			reqs = []map[string]string{}
		}
		return map[string]any{"restores": reqs, "plans": true, "plan": planPolicyOf(plan), "dest": dest, "run": run}, nil
	})

	s.syncRaw("POST /api/sync/backup-restores/{id}", func(r *http.Request) (any, error) {
		dev := deviceFrom(r.Context())
		if dev == nil {
			return nil, forbidden("only the StrataOS app of a computer answers a restore")
		}
		var req struct {
			OK      bool   `json:"ok"`
			Message string `json:"message"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var name, file string
		err := s.store.Update(func(st *store.State) error {
			for _, q := range st.Protection.ComputerRestores {
				if q.ID == r.PathValue("id") && q.Device == dev.id && q.User == dev.user {
					q.Status, q.Message, q.Done = "done", cleanLabel(req.Message, 300), time.Now()
					if !req.OK {
						q.Status = "failed"
					}
					file = path.Base(q.Path)
					for _, c := range st.Protection.Computers {
						if c.Device == dev.id {
							name = c.Name
						}
					}
					return nil
				}
			}
			return notFound("restore not found")
		})
		if err == nil {
			if req.OK {
				s.store.Log("info", "backup", dev.user, fmt.Sprintf("%s restored %s", name, file))
			} else {
				s.store.Log("warning", "backup", dev.user, fmt.Sprintf("%s could not restore %s: %s", name, file, req.Message))
			}
		}
		return nil, err
	})

	// ---- The page ----
	s.admin("GET /api/computers", func(r *http.Request) (any, error) {
		list, other := s.computers(time.Now())
		var restores []store.ComputerRestore
		days := 0
		s.store.Read(func(st *store.State) {
			days = st.Protection.AlertDays()
			for _, q := range st.Protection.ComputerRestores {
				restores = append(restores, *q)
			}
		})
		slices.Reverse(restores) // newest first
		if restores == nil {
			restores = []store.ComputerRestore{}
		}
		plans := []store.ComputerPlan{}
		s.store.Read(func(st *store.State) {
			for _, p := range st.Protection.ComputerPlans {
				plans = append(plans, *p)
			}
		})
		return map[string]any{"computers": list, "other": other, "alertDays": days, "restores": restores, "plans": plans}, nil
	})

	s.admin("PUT /api/computers/settings", func(r *http.Request) (any, error) {
		var req struct {
			AlertDays int `json:"alertDays"` // 0: never
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.AlertDays < 0 || req.AlertDays > 365 {
			return nil, badRequest("choose between 1 and 365 days")
		}
		err := s.store.Update(func(st *store.State) error {
			st.Protection.ComputerAlertDays = req.AlertDays
			if req.AlertDays == 0 {
				st.Protection.ComputerAlertDays = -1
			}
			return nil
		})
		if err == nil {
			s.audit(r, "backup", fmt.Sprintf("Computers: alert after %d days without a backup (0: never)", req.AlertDays))
		}
		return nil, err
	})

	// Forget a computer (its backup on the NAS stays).
	s.admin("DELETE /api/computers/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		var name string
		err := s.store.Update(func(st *store.State) error {
			p := &st.Protection
			n := len(p.Computers)
			p.Computers = slices.DeleteFunc(p.Computers, func(c *store.ComputerBackup) bool {
				if appComputerID(c.Device) == id {
					name = c.Name
					return true
				}
				return false
			})
			if len(p.Computers) == n {
				return notFound("computer not found")
			}
			p.ComputerRestores = slices.DeleteFunc(p.ComputerRestores, func(q *store.ComputerRestore) bool { return appComputerID(q.Device) == id })
			return nil
		})
		if err == nil {
			s.audit(r, "backup", "Computers: forgot "+name+" (its backup is kept)")
		}
		return nil, err
	})

	// The files of a computer's backup, one folder at a time.
	s.admin("GET /api/computers/{id}/files", func(r *http.Request) (any, error) {
		c, err := s.computerDest(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		rel, err := computerRel(r.URL.Query().Get("path"))
		if err != nil {
			return nil, err
		}
		rt, err := os.OpenRoot(c.Dest)
		if err != nil {
			return nil, notFound("the backup folder of this computer was not found")
		}
		defer rt.Close()
		dir := rel
		if dir == "" {
			dir = "."
		}
		f, err := rt.Open(dir)
		if err != nil {
			return nil, notFound("folder not found")
		}
		defer f.Close()
		ents, err := f.ReadDir(-1)
		if err != nil {
			return nil, notFound("folder not found")
		}
		type entry struct {
			Name  string    `json:"name"`
			Path  string    `json:"path"`
			Dir   bool      `json:"dir"`
			Size  int64     `json:"size"`
			MTime time.Time `json:"mtime"`
		}
		out := []entry{}
		for _, e := range ents {
			if rel == "" && e.Name() == computerHistoryDir || e.Type()&fs.ModeSymlink != 0 {
				continue
			}
			info, err := e.Info()
			if err != nil {
				continue
			}
			out = append(out, entry{Name: e.Name(), Path: path.Join(rel, e.Name()), Dir: e.IsDir(), Size: info.Size(), MTime: info.ModTime()})
		}
		sort.Slice(out, func(i, j int) bool {
			if out[i].Dir != out[j].Dir {
				return out[i].Dir
			}
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		})
		return map[string]any{"path": rel, "entries": out}, nil
	})

	// Restore a file or folder to the computer: the app fetches it at its
	// next contact and puts it back where it was (next to the current
	// file when there is one: nothing is overwritten).
	s.admin("POST /api/computers/{id}/restore", func(r *http.Request) (any, error) {
		c, err := s.computerDest(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		var req struct {
			Path string `json:"path"`
			// At: as it was then (RFC 3339; "": the latest copies).
			At string `json:"at"`
			// From: another computer of the same account whose backup
			// comes to this one ("": this computer's own backup).
			From string `json:"from"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		rel, err := computerRel(req.Path)
		if err != nil {
			return nil, badRequest("choose a file or a folder")
		}
		if !c.Restore {
			return nil, badRequest("the StrataOS app of this computer cannot restore files asked from the NAS: update it, or download the file")
		}
		var at time.Time
		if req.At != "" {
			if at, err = time.Parse(time.RFC3339, req.At); err != nil {
				return nil, badRequest("invalid date")
			}
		}
		if (rel == "" || !at.IsZero() || req.From != "") && !c.Restores {
			return nil, badRequest("the StrataOS app of this computer restores one file or folder at a time, as it is now: update it to restore everything, a date or another computer")
		}
		src, from := c, ""
		if req.From != "" && req.From != r.PathValue("id") {
			o, err := s.computerDest(req.From)
			if err != nil {
				return nil, err
			}
			if o.User != c.User {
				return nil, badRequest("a computer only gets the backups of its own account")
			}
			src, from = o, o.Name
		}
		rt, err := os.OpenRoot(src.Dest)
		if err != nil {
			return nil, notFound("the backup folder of this computer was not found")
		}
		if rel != "" {
			_, err = rt.Lstat(rel)
		}
		rt.Close()
		if err != nil {
			return nil, notFound("file not found")
		}
		target := src.Dest
		if rel != "" {
			target += "/" + rel
		}
		q := &store.ComputerRestore{ID: shortID(), User: c.User, Device: c.Device, Path: target, By: userOf(r), Created: time.Now(), Status: "pending", At: at, From: from}
		if from != "" {
			q.Source = src.Dest
		}
		err = s.store.Update(func(st *store.State) error {
			p := &st.Protection
			// Old answers go: the 50 newest stay, and a request the computer
			// never fetched fails after 30 days.
			for _, x := range p.ComputerRestores {
				if x.Status == "pending" && time.Since(x.Created) > 30*24*time.Hour {
					x.Status, x.Message, x.Done = "failed", "the computer did not connect to the NAS", time.Now()
				}
			}
			p.ComputerRestores = append(p.ComputerRestores, q)
			if n := len(p.ComputerRestores); n > 50 {
				p.ComputerRestores = p.ComputerRestores[n-50:]
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		what := rel
		if what == "" {
			what = "/"
		}
		switch day := at.Local().Format("2006-01-02 15:04"); {
		case from != "" && !at.IsZero():
			s.audit(r, "backup", fmt.Sprintf("Computers: asked %s to restore %s from the backup of %s, as on %s", c.Name, what, from, day))
		case from != "":
			s.audit(r, "backup", fmt.Sprintf("Computers: asked %s to restore %s from the backup of %s", c.Name, what, from))
		case !at.IsZero():
			s.audit(r, "backup", fmt.Sprintf("Computers: asked %s to restore %s as on %s", c.Name, what, day))
		default:
			s.audit(r, "backup", fmt.Sprintf("Computers: asked %s to restore %s", c.Name, what))
		}
		return q, nil
	})

	// "Back up now": the app gets it at its next report (within minutes).
	s.admin("POST /api/computers/{id}/run", func(r *http.Request) (any, error) {
		var name string
		err := s.store.Update(func(st *store.State) error {
			for _, c := range st.Protection.Computers {
				if appComputerID(c.Device) == r.PathValue("id") {
					if !c.Plans {
						return badRequest("the StrataOS app of this computer cannot be asked to back up from the NAS: update it")
					}
					c.RunNow, name = true, c.Name
					return nil
				}
			}
			return notFound("computer not found")
		})
		if err == nil {
			s.audit(r, "backup", "Computers: asked "+name+" to back up now")
		}
		return nil, err
	})

	// The dates a restore of a computer's backup can go back to.
	s.admin("GET /api/computers/{id}/moments", func(r *http.Request) (any, error) {
		c, err := s.computerDest(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return historyMoments(c.Dest, 200), nil
	})

	// Download a file of a computer's backup (when the app cannot restore it).
	s.adminRaw("GET /api/computers/{id}/download", func(w http.ResponseWriter, r *http.Request) {
		c, err := s.computerDest(r.PathValue("id"))
		if err != nil {
			writeErr(w, err)
			return
		}
		rel, err := computerRel(r.URL.Query().Get("path"))
		if err != nil || rel == "" {
			writeErr(w, badRequest("choose a file"))
			return
		}
		rt, err := os.OpenRoot(c.Dest)
		if err != nil {
			writeErr(w, notFound("the backup folder of this computer was not found"))
			return
		}
		defer rt.Close()
		f, err := rt.Open(rel)
		if err != nil {
			writeErr(w, notFound("file not found"))
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			writeErr(w, badRequest("only a file can be downloaded"))
			return
		}
		s.audit(r, "backup", fmt.Sprintf("Computers: downloaded %s from the backup of %s", rel, c.Name))
		name := path.Base(rel)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
		http.ServeContent(w, r, name, st.ModTime(), f)
	})
}

// computerAlerts sends the "not backed up for N days" alert, once per gap
// and per computer (run every hour by the scheduler).
func (s *Server) computerAlerts(now time.Time) {
	days := 0
	s.store.Read(func(st *store.State) { days = st.Protection.AlertDays() })
	if days == 0 {
		return
	}
	list, _ := s.computers(now)
	var late []computerView
	tmLate := []string{}
	_ = s.store.Update(func(st *store.State) error {
		p := &st.Protection
		for _, v := range list {
			switch v.Kind {
			case "app":
				for _, c := range p.Computers {
					if appComputerID(c.Device) == v.ID && protect.NeedsAlert(v.Health, c.Alerted) {
						c.Alerted = true
						late = append(late, v)
					}
				}
			case "timemachine":
				if v.Health == protect.ComputerLate {
					tmLate = append(tmLate, v.Dest)
					if !slices.Contains(p.TMAlerted, v.Dest) {
						late = append(late, v)
					}
				}
			}
		}
		p.TMAlerted = tmLate // a Mac backed up again leaves the list
		return nil
	})
	for _, v := range late {
		since := "never"
		if !v.LastBackup.IsZero() {
			since = v.LastBackup.Local().Format("2006-01-02")
		}
		msg := fmt.Sprintf("The computer %s has not been backed up for more than %d days (last backup: %s).", v.Name, days, since)
		s.store.Log("warning", "backup", v.User, msg)
		s.notifyKey("warning", "A computer is not backed up", "The computer {0} has not been backed up for more than {1} days (last backup: {2}).", v.Name, fmt.Sprint(days), since)
	}
}
