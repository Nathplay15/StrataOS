package filelock

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"

	"strataos/internal/sys"
)

// Labels are coloured tags on the files and folders of a shared folder,
// shared by everyone who can read it: those who can write there create,
// change and put labels; everyone else sees them and filters by them.
// They are keyed by the path of the shared folder, and the items by their
// path relative to it ("Plans/house.pdf").

// Colors a label may have (the interface draws them).
var Colors = []string{"red", "orange", "yellow", "green", "teal", "blue", "purple", "pink", "gray"}

// Limits of the labels.
const (
	MaxLabelsPerShare = 50
	MaxTaggedPerShare = 50000
	MaxLabelName      = 40
)

// Label is one label of a shared folder.
type Label struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
}

// ShareLabels are the labels of one shared folder and what carries them.
type ShareLabels struct {
	Labels []Label `json:"labels"`
	// Items: relative path → label IDs.
	Items map[string][]string `json:"items,omitempty"`
}

// LabelStore holds the labels of every shared folder, in one JSON file.
type LabelStore struct {
	mu     sync.RWMutex
	file   string
	shares map[string]*ShareLabels
}

// Validation errors (shown as they are).
var (
	ErrLabelName    = errors.New("give the label a name (40 characters at most)")
	ErrLabelColor   = errors.New("unknown label colour")
	ErrLabelExists  = errors.New("a label with this name already exists in this shared folder")
	ErrLabelUnknown = errors.New("label not found")
	ErrTooManyLabel = errors.New("too many labels in this shared folder")
	ErrTooManyItems = errors.New("too many labelled items in this shared folder")
)

// OpenLabels loads the labels saved in file ("" keeps them in memory only).
func OpenLabels(file string) (*LabelStore, error) {
	s := &LabelStore{file: file, shares: map[string]*ShareLabels{}}
	if file == "" {
		return s, nil
	}
	b, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s.shares); err != nil {
		s.shares = map[string]*ShareLabels{}
		return s, err
	}
	for k, v := range s.shares {
		if v == nil {
			delete(s.shares, k)
			continue
		}
		if v.Items == nil {
			v.Items = map[string][]string{}
		}
	}
	return s, nil
}

func (s *LabelStore) save() {
	if s.file == "" {
		return
	}
	b, err := json.Marshal(s.shares)
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(s.file), 0o700)
	_ = sys.WriteFileAtomic(s.file, b, 0o600)
}

func cleanName(n string) (string, error) {
	n = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, n))
	if n == "" || len([]rune(n)) > MaxLabelName {
		return "", ErrLabelName
	}
	return n, nil
}

// cleanRel normalizes a path relative to the shared folder ("" = refused).
func cleanRel(rel string) string {
	rel = strings.Trim(path.Clean("/"+filepath.ToSlash(rel)), "/")
	if rel == "" || rel == "." {
		return ""
	}
	return rel
}

func (s *LabelStore) share(sh string, create bool) *ShareLabels {
	v := s.shares[sh]
	if v == nil && create {
		v = &ShareLabels{Labels: []Label{}, Items: map[string][]string{}}
		s.shares[sh] = v
	}
	return v
}

// Of returns the labels of a shared folder (never nil).
func (s *LabelStore) Of(sh string) []Label {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v := s.shares[sh]; v != nil {
		return slices.Clone(v.Labels)
	}
	return []Label{}
}

// Create adds a label to a shared folder.
func (s *LabelStore) Create(sh, name, color string) (Label, error) {
	name, err := cleanName(name)
	if err != nil {
		return Label{}, err
	}
	if !slices.Contains(Colors, color) {
		return Label{}, ErrLabelColor
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.share(sh, true)
	if len(v.Labels) >= MaxLabelsPerShare {
		return Label{}, ErrTooManyLabel
	}
	for _, l := range v.Labels {
		if strings.EqualFold(l.Name, name) {
			return Label{}, ErrLabelExists
		}
	}
	l := Label{ID: NewToken(), Name: name, Color: color}
	v.Labels = append(v.Labels, l)
	s.save()
	return l, nil
}

// Update renames or recolours a label.
func (s *LabelStore) Update(sh, id, name, color string) (Label, error) {
	name, err := cleanName(name)
	if err != nil {
		return Label{}, err
	}
	if !slices.Contains(Colors, color) {
		return Label{}, ErrLabelColor
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.share(sh, false)
	if v == nil {
		return Label{}, ErrLabelUnknown
	}
	i := slices.IndexFunc(v.Labels, func(l Label) bool { return l.ID == id })
	if i < 0 {
		return Label{}, ErrLabelUnknown
	}
	for _, l := range v.Labels {
		if l.ID != id && strings.EqualFold(l.Name, name) {
			return Label{}, ErrLabelExists
		}
	}
	v.Labels[i].Name, v.Labels[i].Color = name, color
	s.save()
	return v.Labels[i], nil
}

// Delete removes a label and takes it off every item.
func (s *LabelStore) Delete(sh, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.share(sh, false)
	if v == nil {
		return ErrLabelUnknown
	}
	i := slices.IndexFunc(v.Labels, func(l Label) bool { return l.ID == id })
	if i < 0 {
		return ErrLabelUnknown
	}
	v.Labels = slices.Delete(v.Labels, i, i+1)
	for k, ids := range v.Items {
		ids = slices.DeleteFunc(ids, func(x string) bool { return x == id })
		if len(ids) == 0 {
			delete(v.Items, k)
		} else {
			v.Items[k] = ids
		}
	}
	s.save()
	return nil
}

// Set puts a label on items (on) or takes it off.
func (s *LabelStore) Set(sh, id string, rels []string, on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.share(sh, false)
	if v == nil || !slices.ContainsFunc(v.Labels, func(l Label) bool { return l.ID == id }) {
		return ErrLabelUnknown
	}
	for _, raw := range rels {
		rel := cleanRel(raw)
		if rel == "" {
			continue
		}
		ids := v.Items[rel]
		has := slices.Contains(ids, id)
		switch {
		case on && !has:
			if len(ids) == 0 && len(v.Items) >= MaxTaggedPerShare {
				return ErrTooManyItems
			}
			v.Items[rel] = append(ids, id)
		case !on && has:
			ids = slices.DeleteFunc(slices.Clone(ids), func(x string) bool { return x == id })
			if len(ids) == 0 {
				delete(v.Items, rel)
			} else {
				v.Items[rel] = ids
			}
		}
	}
	s.save()
	return nil
}

// In returns the label IDs of the direct children of the folder dir
// (relative to the shared folder, "" for its top), by name.
func (s *LabelStore) In(sh, dir string) map[string][]string {
	dir = cleanRel(dir)
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string][]string{}
	v := s.shares[sh]
	if v == nil {
		return out
	}
	for k, ids := range v.Items {
		parent := path.Dir(k)
		if parent == "." {
			parent = ""
		}
		if parent == dir {
			out[path.Base(k)] = slices.Clone(ids)
		}
	}
	return out
}

// For returns the label IDs of one item.
func (s *LabelStore) For(sh, rel string) []string {
	rel = cleanRel(rel)
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v := s.shares[sh]; v != nil {
		return slices.Clone(v.Items[rel])
	}
	return nil
}

// Find lists the items carrying label id inside the folder under
// ("" for the whole shared folder), sorted.
func (s *LabelStore) Find(sh, id, under string) []string {
	under = cleanRel(under)
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := []string{}
	v := s.shares[sh]
	if v == nil {
		return out
	}
	for k, ids := range v.Items {
		if under != "" && k != under && !strings.HasPrefix(k, under+"/") {
			continue
		}
		if slices.Contains(ids, id) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// Tagged is an item carrying a label (Labelled).
type Tagged struct {
	Share string
	Rel   string
	Label Label
}

// Labelled lists, over every shared folder, the items carrying a label
// match accepts (one entry per item, its first such label), at most max,
// sorted by label name then path. The caller checks who may see them.
func (s *LabelStore) Labelled(match func(Label) bool, max int) []Tagged {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Tagged
	shares := make([]string, 0, len(s.shares))
	for k := range s.shares {
		shares = append(shares, k)
	}
	sort.Strings(shares)
	for _, sh := range shares {
		v := s.shares[sh]
		labels := map[string]Label{}
		for _, l := range v.Labels {
			if match(l) {
				labels[l.ID] = l
			}
		}
		if len(labels) == 0 {
			continue
		}
		var mine []Tagged
		for rel, ids := range v.Items {
			for _, id := range ids {
				if l, ok := labels[id]; ok {
					mine = append(mine, Tagged{Share: sh, Rel: rel, Label: l})
					break
				}
			}
		}
		sort.Slice(mine, func(i, j int) bool {
			if mine[i].Label.Name != mine[j].Label.Name {
				return strings.ToLower(mine[i].Label.Name) < strings.ToLower(mine[j].Label.Name)
			}
			return mine[i].Rel < mine[j].Rel
		})
		out = append(out, mine...)
		if len(out) >= max {
			return out[:max]
		}
	}
	return out
}

// Move carries the labels of a renamed or moved item (and what is inside
// it) within a shared folder, or to another one (toShare != sh: the labels
// with the same name there, created when missing).
func (s *LabelStore) Move(sh, from, toShare, to string) {
	from, to = cleanRel(from), cleanRel(to)
	if from == "" || to == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.shares[sh]
	if v == nil {
		return
	}
	moved := map[string][]string{}
	for k, ids := range v.Items {
		if k == from || strings.HasPrefix(k, from+"/") {
			moved[to+strings.TrimPrefix(k, from)] = ids
			delete(v.Items, k)
		}
	}
	if len(moved) == 0 {
		return
	}
	dst := v
	remap := func(id string) string { return id }
	if toShare != sh {
		dst = s.share(toShare, true)
		byID := map[string]Label{}
		for _, l := range v.Labels {
			byID[l.ID] = l
		}
		remap = func(id string) string {
			l, ok := byID[id]
			if !ok {
				return ""
			}
			for _, d := range dst.Labels {
				if strings.EqualFold(d.Name, l.Name) {
					return d.ID
				}
			}
			if len(dst.Labels) >= MaxLabelsPerShare {
				return ""
			}
			n := Label{ID: NewToken(), Name: l.Name, Color: l.Color}
			dst.Labels = append(dst.Labels, n)
			return n.ID
		}
	}
	for k, ids := range moved {
		var out []string
		for _, id := range ids {
			if n := remap(id); n != "" && !slices.Contains(out, n) {
				out = append(out, n)
			}
		}
		if len(out) > 0 {
			dst.Items[k] = out
		}
	}
	s.save()
}

// Forget drops the labels of a deleted item (and inside it).
func (s *LabelStore) Forget(sh, rel string) {
	rel = cleanRel(rel)
	if rel == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.shares[sh]
	if v == nil {
		return
	}
	changed := false
	for k := range v.Items {
		if k == rel || strings.HasPrefix(k, rel+"/") {
			delete(v.Items, k)
			changed = true
		}
	}
	if changed {
		s.save()
	}
}

// ForgetShare drops the labels of a removed shared folder.
func (s *LabelStore) ForgetShare(sh string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.shares[sh]; ok {
		delete(s.shares, sh)
		s.save()
	}
}

// Prune drops the items that no longer exist (exists gets the shared
// folder and the relative path), and the shared folders keep returns
// false for. It returns how many items were dropped.
func (s *LabelStore) Prune(keep func(sh string) bool, exists func(sh, rel string) bool) int {
	s.mu.RLock()
	type item struct{ sh, rel string }
	var check []item
	var dropShares []string
	for sh, v := range s.shares {
		if keep != nil && !keep(sh) {
			dropShares = append(dropShares, sh)
			continue
		}
		for k := range v.Items {
			check = append(check, item{sh, k})
		}
	}
	s.mu.RUnlock()
	var gone []item
	if exists != nil {
		for _, it := range check {
			if !exists(it.sh, it.rel) {
				gone = append(gone, it)
			}
		}
	}
	if len(gone) == 0 && len(dropShares) == 0 {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sh := range dropShares {
		delete(s.shares, sh)
	}
	for _, it := range gone {
		if v := s.shares[it.sh]; v != nil {
			delete(v.Items, it.rel)
		}
	}
	s.save()
	return len(gone)
}

// All returns a copy of everything (the configuration backup).
func (s *LabelStore) All() map[string]ShareLabels {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]ShareLabels{}
	for k, v := range s.shares {
		c := ShareLabels{Labels: slices.Clone(v.Labels), Items: map[string][]string{}}
		for p, ids := range v.Items {
			c.Items[p] = slices.Clone(ids)
		}
		out[k] = c
	}
	return out
}

// Has reports whether a shared folder has labels.
func (s *LabelStore) Has(sh string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := s.shares[sh]
	return v != nil && len(v.Labels) > 0
}

// Import adds the labels of a backup to a shared folder that has none
// (labels already there are never overwritten).
func (s *LabelStore) Import(sh string, in ShareLabels) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if v := s.shares[sh]; v != nil && len(v.Labels) > 0 {
		return nil
	}
	v := &ShareLabels{Labels: []Label{}, Items: map[string][]string{}}
	ids := map[string]bool{}
	for _, l := range in.Labels {
		name, err := cleanName(l.Name)
		if err != nil || l.ID == "" || !slices.Contains(Colors, l.Color) || ids[l.ID] || len(v.Labels) >= MaxLabelsPerShare {
			continue
		}
		ids[l.ID] = true
		v.Labels = append(v.Labels, Label{ID: l.ID, Name: name, Color: l.Color})
	}
	for p, list := range in.Items {
		rel := cleanRel(p)
		if rel == "" || len(v.Items) >= MaxTaggedPerShare {
			continue
		}
		var keep []string
		for _, id := range list {
			if ids[id] && !slices.Contains(keep, id) {
				keep = append(keep, id)
			}
		}
		if len(keep) > 0 {
			v.Items[rel] = keep
		}
	}
	s.shares[sh] = v
	s.save()
	return nil
}
