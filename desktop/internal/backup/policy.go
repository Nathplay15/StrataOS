package backup

// The backup plan an administrator of the NAS sets for the computers
// (Backup → Computers → Backup plans on the NAS), the time window of the
// backups and the files left out.

import (
	"errors"
	"path"
	"slices"
	"strings"
	"time"
)

// Policy is a backup plan of the NAS, as the NAS sends it to this
// computer (POST /api/sync/backup-report answers it).
type Policy struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Rev changes with any change of the plan on the NAS.
	Rev string `json:"rev,omitempty"`
	// Folders: keys of platform.KnownFolders (documents, desktop…) or
	// "~/rel" for a folder of the home.
	Folders      []string `json:"folders,omitempty"`
	Exclude      []string `json:"exclude,omitempty"`
	EveryMin     int      `json:"everyMin,omitempty"`
	FromHour     int      `json:"fromHour,omitempty"`
	ToHour       int      `json:"toHour,omitempty"`
	KeepDays     int      `json:"keepDays,omitempty"`
	KeepVersions int      `json:"keepVersions,omitempty"`
	OnBattery    bool     `json:"onBattery,omitempty"`
	// Locked: the user of the computer cannot turn the backup off, pause
	// it, change these settings or remove the plan's folders.
	Locked bool `json:"locked,omitempty"`
}

// ErrInUse: a file another program keeps open without sharing it (a
// mailbox of Outlook, a database): tried again at the next backup.
var ErrInUse = errors.New("in use by another program")

// Effective is the configuration the backup runs with: the plan's
// settings over the computer's own, the exclusions of both.
func (c Config) Effective() Config {
	p := c.Policy
	if p == nil {
		return c
	}
	c.EveryMin, c.FromHour, c.ToHour, c.KeepDays, c.KeepVersions, c.OnBattery = p.EveryMin, p.FromHour, p.ToHour, p.KeepDays, p.KeepVersions, p.OnBattery
	ex := slices.Clone(p.Exclude)
	for _, e := range c.Exclude {
		if !slices.Contains(ex, e) {
			ex = append(ex, e)
		}
	}
	c.Exclude = ex
	if p.Locked {
		c.Enabled, c.Paused = true, false
	}
	return c
}

// Locked: the plan of the NAS decides, the computer's user cannot change it.
func (c Config) Locked() bool { return c.Policy != nil && c.Policy.Locked }

// Windowed: backups only start between FromHour and ToHour.
func (c Config) Windowed() bool {
	return c.FromHour != c.ToHour && c.FromHour >= 0 && c.FromHour < 24 && c.ToHour >= 0 && c.ToHour < 24
}

// InWindow: a backup may start at t (local time).
func (c Config) InWindow(t time.Time) bool {
	if !c.Windowed() {
		return true
	}
	h := t.Hour()
	if c.FromHour < c.ToHour {
		return h >= c.FromHour && h < c.ToHour
	}
	return h >= c.FromHour || h < c.ToHour // over midnight
}

// NextWindow is when the window opens next after t (t when it is open).
func (c Config) NextWindow(t time.Time) time.Time {
	if c.InWindow(t) {
		return t
	}
	n := time.Date(t.Year(), t.Month(), t.Day(), c.FromHour, 0, 0, 0, t.Location())
	if !n.After(t) {
		n = n.AddDate(0, 0, 1)
	}
	return n
}

// CleanPatterns keeps the usable exclusion patterns (trimmed, valid, at
// most 100, no duplicate).
func CleanPatterns(in []string) []string {
	out := []string{}
	for _, p := range in {
		p = strings.Trim(strings.TrimSpace(strings.ReplaceAll(p, `\`, "/")), "/")
		if p == "" || len(p) > 200 || slices.Contains(out, p) {
			continue
		}
		if _, err := path.Match(p, ""); err != nil {
			continue
		}
		out = append(out, p)
		if len(out) == 100 {
			break
		}
	}
	return out
}

// matcher leaves out files and folders by name or path: a pattern without
// "/" is matched on the name, one with "/" on the path in the backed-up
// folder (a folder matched leaves out what it holds). Case is ignored:
// "*.ISO" leaves out "film.iso".
type matcher struct {
	names, paths []string
}

func newMatcher(defaults, extra []string) matcher {
	var m matcher
	for _, p := range append(slices.Clone(defaults), extra...) {
		p = strings.ToLower(p)
		if strings.Contains(p, "/") {
			m.paths = append(m.paths, strings.Trim(p, "/"))
		} else {
			m.names = append(m.names, p)
		}
	}
	return m
}

func (m matcher) match(rel string) bool {
	rel = strings.ToLower(rel)
	name := path.Base(rel)
	for _, p := range m.names {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	for _, p := range m.paths {
		if ok, _ := path.Match(p, rel); ok {
			return true
		}
	}
	return false
}
