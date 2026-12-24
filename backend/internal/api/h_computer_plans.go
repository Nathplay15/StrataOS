package api

// Backup plans of the computers (Backup → Computers → Backup plans): an
// administrator says what the StrataOS app of the accounts' computers backs
// up, when, how long earlier versions stay and what is left out. The app
// gets its plan in the answer to its backup report (h_computers.go) and
// follows it: a new plan turns the backup on with its folders, a locked
// one cannot be turned off or changed on the computer.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"strataos/internal/accounts"
	"strataos/internal/store"
)

// planFolderKeys are the folders a plan names without a path (the app
// finds them on Windows, macOS and Linux, in the system's language).
var planFolderKeys = []string{"documents", "desktop", "pictures", "music", "videos", "downloads"}

// userGroups is accounts.UserGroups (replaced in tests).
var userGroups = accounts.UserGroups

// planFolderMu: one private folder created at a time for the plans.
var planFolderMu sync.Mutex

// planPolicy is a plan as the app reads it (desktop internal/backup.Policy).
type planPolicy struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Rev          string   `json:"rev"`
	Folders      []string `json:"folders"`
	Exclude      []string `json:"exclude,omitempty"`
	EveryMin     int      `json:"everyMin"`
	FromHour     int      `json:"fromHour,omitempty"`
	ToHour       int      `json:"toHour,omitempty"`
	KeepDays     int      `json:"keepDays"`
	KeepVersions int      `json:"keepVersions,omitempty"`
	OnBattery    bool     `json:"onBattery,omitempty"`
	Locked       bool     `json:"locked,omitempty"`
}

func planPolicyOf(p *store.ComputerPlan) *planPolicy {
	if p == nil {
		return nil
	}
	return &planPolicy{ID: p.ID, Name: p.Name, Rev: p.Rev, Folders: p.Folders, Exclude: p.Exclude, EveryMin: p.EveryMin, FromHour: p.FromHour, ToHour: p.ToHour,
		KeepDays: p.KeepDays, KeepVersions: p.KeepVersions, OnBattery: p.OnBattery, Locked: p.Locked}
}

// planFor is the plan of an account: the first that names it or one of its
// groups, else the first that names nobody.
func planFor(plans []*store.ComputerPlan, user string, groups []string) *store.ComputerPlan {
	var all *store.ComputerPlan
	for _, p := range plans {
		if len(p.Users) == 0 && len(p.Groups) == 0 {
			if all == nil {
				all = p
			}
			continue
		}
		if slices.Contains(p.Users, user) || slices.ContainsFunc(p.Groups, func(g string) bool { return slices.Contains(groups, g) }) {
			return p
		}
	}
	return all
}

// cleanPlanFolder checks a folder of a plan: a known key or "~/rel".
func cleanPlanFolder(f string) (string, bool) {
	f = strings.TrimSpace(f)
	if slices.Contains(planFolderKeys, f) {
		return f, true
	}
	rel, ok := strings.CutPrefix(strings.ReplaceAll(f, `\`, "/"), "~/")
	if !ok {
		return "", false
	}
	rel = path.Clean(strings.Trim(rel, "/"))
	if rel == "." || rel == ".." || strings.HasPrefix(rel, "../") || strings.ContainsAny(rel, "\x00:") || len(rel) > 200 {
		return "", false
	}
	return "~/" + rel, true
}

// cleanPatterns keeps the usable exclusions (like the app's).
func cleanPatterns(in []string) ([]string, error) {
	out := []string{}
	for _, p := range in {
		p = strings.Trim(strings.TrimSpace(strings.ReplaceAll(p, `\`, "/")), "/")
		if p == "" || slices.Contains(out, p) {
			continue
		}
		if _, err := path.Match(p, ""); err != nil || len(p) > 200 || strings.ContainsRune(p, 0) {
			return nil, badRequest("invalid pattern: " + p)
		}
		out = append(out, p)
	}
	if len(out) > 100 {
		return nil, badRequest("at most 100 patterns")
	}
	return out, nil
}

// validPlan cleans a plan and sets its revision.
func validPlan(p *store.ComputerPlan, users map[string]bool) error {
	p.Name = cleanLabel(p.Name, 64)
	if p.Name == "" {
		return badRequest("give the plan a name")
	}
	if p.ID == "" {
		p.ID = shortID()
	}
	if len(p.ID) > 32 || strings.Trim(p.ID, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
		return badRequest("invalid id")
	}
	var folders []string
	for _, f := range p.Folders {
		c, ok := cleanPlanFolder(f)
		if !ok {
			return badRequest("invalid folder: " + f)
		}
		if !slices.Contains(folders, c) {
			folders = append(folders, c)
		}
	}
	if len(folders) == 0 {
		return badRequest("choose at least one folder")
	}
	if len(folders) > 32 {
		return badRequest("at most 32 folders")
	}
	p.Folders = folders
	ex, err := cleanPatterns(p.Exclude)
	if err != nil {
		return err
	}
	p.Exclude = ex
	if p.EveryMin == 0 {
		p.EveryMin = 60
	}
	if p.EveryMin < 15 || p.EveryMin > 1440 {
		return badRequest("back up every 15 minutes to once a day")
	}
	if p.FromHour < 0 || p.FromHour > 23 || p.ToHour < 0 || p.ToHour > 23 {
		return badRequest("hours go from 0 to 23")
	}
	if p.KeepDays == 0 {
		p.KeepDays = 30
	}
	if p.KeepDays < 1 || p.KeepDays > 3650 {
		return badRequest("keep earlier versions 1 to 3650 days")
	}
	if p.KeepVersions < 0 || p.KeepVersions > 1000 {
		return badRequest("keep 0 (no limit) to 1000 versions")
	}
	var us []string
	for _, u := range p.Users {
		u = strings.TrimSpace(u)
		if u == "" || slices.Contains(us, u) {
			continue
		}
		if users != nil && !users[u] {
			return badRequest("unknown account: " + u)
		}
		us = append(us, u)
	}
	p.Users = us
	var gs []string
	for _, g := range p.Groups {
		g = strings.TrimSpace(g)
		if g != "" && !slices.Contains(gs, g) && len(g) <= 64 {
			gs = append(gs, g)
		}
	}
	p.Groups = gs
	p.Rev = ""
	b, _ := json.Marshal(p)
	h := sha256.Sum256(b)
	p.Rev = hex.EncodeToString(h[:6])
	return nil
}

// planDest is the folder a computer without one backs up to under its
// plan: <the account's private shared folder>/Backups/<computer>, the
// folder created when the plan says so. "" when there is none.
func (s *Server) planDest(r *http.Request, p *store.ComputerPlan, user, computer string) string {
	planFolderMu.Lock()
	defer planFolderMu.Unlock()
	name := strings.Map(func(c rune) rune {
		if c == '/' || c == '\\' || c < 0x20 || c == ':' {
			return '-'
		}
		return c
	}, computer)
	name = strings.TrimLeft(strings.TrimSpace(name), ".")
	if name == "" {
		name = "Computer"
	}
	find := func() string {
		best, rank := "", 3
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				if sh.Encrypted || !sharePrivate(*sh, user) || !strings.HasPrefix(sh.Path, computerRoot+"/") {
					continue
				}
				r := 2
				switch {
				case strings.EqualFold(sh.Name, user):
					r = 0
				case strings.EqualFold(sh.Name, user+"-backups"):
					r = 1
				}
				if r < rank {
					best, rank = sh.Path, r
				}
			}
		})
		return best
	}
	if d := find(); d != "" {
		return d + "/Backups/" + name
	}
	if !p.CreateFolder {
		return ""
	}
	var share store.Share
	var mount string
	s.store.Read(func(st *store.State) {
		mount = privateFolderVolume(st)
		share = store.Share{SMB: true, Browseable: true, RecycleBin: true, Permissions: map[string]string{user: "rw"}}
		share.Name = privateFolderName(st, mount, user)
	})
	if mount == "" || share.Name == "" {
		return ""
	}
	share.Path = filepath.Join(mount, share.Name)
	if _, err := s.saveShare(r, share, "", true, ""); err != nil {
		s.store.Log("warning", "backup", user, fmt.Sprintf("Backup plan %s: the private folder of %s could not be created: %v", p.Name, user, err))
		return ""
	}
	s.store.Log("info", "backup", user, fmt.Sprintf("Backup plan %s: private shared folder %s created for the backups of %s", p.Name, share.Name, user))
	if d := find(); d != "" {
		return d + "/Backups/" + name
	}
	return ""
}

func (s *Server) computerPlanRoutes() {
	s.admin("GET /api/computers/plans", func(r *http.Request) (any, error) {
		out := []store.ComputerPlan{}
		s.store.Read(func(st *store.State) {
			for _, p := range st.Protection.ComputerPlans {
				out = append(out, *p)
			}
		})
		return out, nil
	})
	// The whole list, in order (the first that names an account applies).
	s.admin("PUT /api/computers/plans", func(r *http.Request) (any, error) {
		var req []store.ComputerPlan
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req) > 50 {
			return nil, badRequest("at most 50 plans")
		}
		users := map[string]bool{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				users[u.Username] = true
			}
		})
		ids := map[string]bool{}
		for i := range req {
			if err := validPlan(&req[i], users); err != nil {
				return nil, err
			}
			if ids[req[i].ID] {
				return nil, badRequest("two plans have the same id")
			}
			ids[req[i].ID] = true
		}
		var names []string
		err := s.store.Update(func(st *store.State) error {
			st.Protection.ComputerPlans = nil
			for i := range req {
				p := req[i]
				st.Protection.ComputerPlans = append(st.Protection.ComputerPlans, &p)
				names = append(names, p.Name)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", fmt.Sprintf("Computers: backup plans saved (%s)", strings.Join(names, ", ")))
		return req, nil
	})
}
