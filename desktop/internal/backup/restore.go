package backup

import (
	"path"
	"sort"
	"strings"
	"time"
)

// Item is a file of a backed-up folder as it was at some moment.
type Item struct {
	Rel     string    `json:"rel"`  // path in the folder
	NAS     string    `json:"nas"`  // its copy, relative to the destination
	Size    int64     `json:"size"` //
	MTime   time.Time `json:"mtime"`
	Version string    `json:"version,omitempty"`
	// Deleted: deleted on this computer since (only in the history now).
	Deleted bool `json:"deleted,omitempty"`
	// Earlier: the copy is an earlier one (the file changed since).
	Earlier bool `json:"earlier,omitempty"`
}

// Version is one copy of a file kept by the backup.
type Version struct {
	NAS     string    `json:"nas"`
	Until   time.Time `json:"until,omitzero"` // replaced or deleted at; zero: the latest copy
	Deleted bool      `json:"deleted,omitempty"`
	Size    int64     `json:"size"`
	MTime   time.Time `json:"mtime"`
}

// versions gathers the copies of every file of folder name: the latest
// (current) and the history, by path in the folder.
func versions(l Listing, name string) map[string][]Version {
	out := map[string][]Version{}
	cur := name + "/"
	hist := HistoryDir + "/" + name + "/"
	for p, e := range l.Files {
		switch {
		case strings.HasPrefix(p, cur):
			rel := strings.TrimPrefix(p, cur)
			out[rel] = append(out[rel], Version{NAS: p, Size: e.Size, MTime: time.UnixMilli(e.MTime)})
		case strings.HasPrefix(p, hist):
			t, del, ok := parseHistoryName(path.Base(p))
			if !ok {
				continue
			}
			rel := path.Dir(strings.TrimPrefix(p, hist))
			if rel == "." {
				continue
			}
			out[rel] = append(out[rel], Version{NAS: p, Until: t, Deleted: del, Size: e.Size, MTime: time.UnixMilli(e.MTime)})
		}
	}
	for rel, vs := range out {
		sort.Slice(vs, func(i, j int) bool {
			// History by time, the latest copy last.
			if vs[i].Until.IsZero() != vs[j].Until.IsZero() {
				return !vs[i].Until.IsZero()
			}
			return vs[i].Until.Before(vs[j].Until)
		})
		out[rel] = vs
	}
	return out
}

// Versions lists the copies of one file, newest first.
func Versions(l Listing, name, rel string) []Version {
	vs := versions(l, name)[rel]
	out := make([]Version, 0, len(vs))
	for i := len(vs) - 1; i >= 0; i-- {
		out = append(out, vs[i])
	}
	return out
}

// TreeAt is the folder name as it was at the moment at (zero: now, with
// the files deleted since kept in the history, marked Deleted).
//
// A copy moved into the history at T held the file's content until T: the
// file at a moment before T is the first copy whose time comes after it.
// Without such a copy, it is the latest copy. In both cases a content
// written after that moment (its modification time) did not exist yet: the
// file was created later, it is left out.
func TreeAt(l Listing, name string, at time.Time) []Item {
	var out []Item
	for rel, vs := range versions(l, name) {
		cur := vs[len(vs)-1]
		hasCurrent := cur.Until.IsZero()
		if at.IsZero() {
			if hasCurrent {
				out = append(out, Item{Rel: rel, NAS: cur.NAS, Size: cur.Size, MTime: cur.MTime, Version: version(l, cur.NAS)})
			} else {
				out = append(out, Item{Rel: rel, NAS: cur.NAS, Size: cur.Size, MTime: cur.MTime, Deleted: true})
			}
			continue
		}
		var pick *Version
		for i := range vs {
			if !vs[i].Until.IsZero() && vs[i].Until.After(at) {
				pick = &vs[i]
				break
			}
		}
		if pick == nil {
			if !hasCurrent {
				continue // deleted before that moment
			}
			pick = &cur
		}
		if pick.MTime.After(at) {
			continue // created after that moment
		}
		out = append(out, Item{Rel: rel, NAS: pick.NAS, Size: pick.Size, MTime: pick.MTime, Version: version(l, pick.NAS),
			Earlier: !pick.Until.IsZero() && !pick.Deleted, Deleted: !hasCurrent})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Rel < out[j].Rel })
	return out
}

func version(l Listing, p string) string { return l.Files[p].Version }

// Moments lists the times the backed-up folders changed (copies moved into
// the history), newest first, at most n: the dates the window offers.
func Moments(l Listing, n int) []time.Time {
	seen := map[int64]bool{}
	var out []time.Time
	for p := range l.Files {
		if !strings.HasPrefix(p, HistoryDir+"/") {
			continue
		}
		if t, _, ok := parseHistoryName(path.Base(p)); ok && !seen[t.Unix()] {
			seen[t.Unix()] = true
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].After(out[j]) })
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// Under keeps the items of a subfolder (dir "" : all) and lists its direct
// children: files, and folders with their file count.
func Under(items []Item, dir string) (files []Item, dirs map[string]int) {
	dirs = map[string]int{}
	pre := ""
	if dir != "" {
		pre = strings.Trim(dir, "/") + "/"
	}
	for _, it := range items {
		if !strings.HasPrefix(it.Rel, pre) {
			continue
		}
		rest := strings.TrimPrefix(it.Rel, pre)
		if d, _, ok := strings.Cut(rest, "/"); ok {
			dirs[d]++
		} else {
			files = append(files, it)
		}
	}
	return files, dirs
}

// Within lists the items at or below rel (a file, or a folder).
func Within(items []Item, rel string) []Item {
	rel = strings.Trim(rel, "/")
	var out []Item
	for _, it := range items {
		if rel == "" || it.Rel == rel || strings.HasPrefix(it.Rel, rel+"/") {
			out = append(out, it)
		}
	}
	return out
}
