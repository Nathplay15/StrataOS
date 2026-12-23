package music

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"strataos/internal/sys"
)

// Limits of the playlists and favourites.
const (
	MaxName          = 120  // characters of a playlist name
	MaxDescription   = 1000 // characters
	MaxPlaylistSongs = 5000
	MaxPlaylists     = 500 // per account
	MaxFavorites     = 20000
	MaxShare         = 100 // accounts and groups a playlist is shared with
)

var (
	ErrNotFound = errors.New("playlist not found")
	ErrReadOnly = errors.New("this playlist is shared with you read only")
	ErrOwner    = errors.New("only the owner of the playlist can do this")
	ErrConflict = errors.New("the playlist was changed meanwhile")
	ErrTooMany  = errors.New("too many playlists")
)

// ValidationError is a refused value, with a message for the user.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(msg string) error { return &ValidationError{msg} }

// Share says who a playlist is shared with, besides its owner.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
	// Edit: they can add and remove songs (otherwise they only listen).
	Edit bool `json:"edit,omitempty"`
}

// Playlist is a list of songs of an account. Songs are kept by path: each
// reader only gets the ones they may read.
type Playlist struct {
	ID          string    `json:"id"`
	Owner       string    `json:"owner"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Tracks      []string  `json:"tracks"`
	Share       Share     `json:"share"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`
	UpdatedBy   string    `json:"updatedBy"`
	Rev         int       `json:"rev"`
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Owns tells whether w owns the playlist.
func (p *Playlist) Owns(w Who) bool { return p.Owner == w.User }

// CanRead tells whether w may listen to the playlist.
func (p *Playlist) CanRead(w Who) bool {
	if p.Owns(w) || (w.User != "" && slices.Contains(p.Share.Users, w.User)) {
		return true
	}
	for _, g := range p.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// CanEdit tells whether w may change the songs of the playlist.
func (p *Playlist) CanEdit(w Who) bool { return p.Owns(w) || (p.Share.Edit && p.CanRead(w)) }

// Shared tells whether anyone but the owner has the playlist.
func (p *Playlist) Shared() bool { return len(p.Share.Users)+len(p.Share.Groups) > 0 }

func (p *Playlist) clone() Playlist {
	c := *p
	c.Tracks = slices.Clone(p.Tracks)
	c.Share.Users = slices.Clone(p.Share.Users)
	c.Share.Groups = slices.Clone(p.Share.Groups)
	return c
}

// Lists keeps the playlists and favourites of every account in one file.
type Lists struct {
	file string
	mu   sync.Mutex
	d    listsData
}

type listsData struct {
	Playlists []*Playlist `json:"playlists"`
	// Favorites: account → song paths, newest first.
	Favorites map[string][]string `json:"favorites"`
}

var idRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

// ValidID tells whether s is the form of a playlist id.
func ValidID(s string) bool { return idRe.MatchString(s) }

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// OpenLists loads the playlists kept in dir (lists.json).
func OpenLists(dir string) (*Lists, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &Lists{file: filepath.Join(dir, "lists.json"), d: listsData{Favorites: map[string][]string{}}}
	b, err := os.ReadFile(l.file)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &l.d); err != nil {
		return nil, err
	}
	if l.d.Favorites == nil {
		l.d.Favorites = map[string][]string{}
	}
	l.d.Playlists = slices.DeleteFunc(l.d.Playlists, func(p *Playlist) bool { return p == nil || !ValidID(p.ID) })
	return l, nil
}

func (l *Lists) saveLocked() error {
	b, err := json.Marshal(l.d)
	if err != nil {
		return err
	}
	return sys.WriteFileAtomic(l.file, b, 0o600)
}

func (l *Lists) find(id string) *Playlist {
	for _, p := range l.d.Playlists {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// Playlists returns the playlists w may listen to, by name.
func (l *Lists) Playlists(w Who) []Playlist {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Playlist{}
	for _, p := range l.d.Playlists {
		if p.CanRead(w) {
			out = append(out, p.clone())
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return Fold(out[i].Name) < Fold(out[j].Name) })
	return out
}

// Get returns a playlist w may listen to (ErrNotFound otherwise: another
// account's private playlist is not revealed).
func (l *Lists) Get(id string, w Who) (Playlist, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.find(id)
	if p == nil || !p.CanRead(w) {
		return Playlist{}, ErrNotFound
	}
	return p.clone(), nil
}

func cleanText(s string, max int, what string) (string, error) {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n') || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if utf8.RuneCountInString(s) > max {
		return "", invalid(what)
	}
	return s, nil
}

// Edit is a change of a playlist; nil fields are left as they are.
type Edit struct {
	Name        *string   `json:"name"`
	Description *string   `json:"description"`
	Tracks      *[]string `json:"-"` // song paths, checked by the caller
	// Rev: the revision the change was made on (0: no check).
	Rev int `json:"rev"`
}

func (e Edit) apply(p *Playlist) error {
	if e.Name != nil {
		n, err := cleanText(*e.Name, MaxName, "The name of the playlist is too long.")
		if err != nil {
			return err
		}
		n = strings.ReplaceAll(n, "\n", " ")
		if n == "" {
			return invalid("Give the playlist a name.")
		}
		p.Name = n
	}
	if e.Description != nil {
		d, err := cleanText(*e.Description, MaxDescription, "The description of the playlist is too long.")
		if err != nil {
			return err
		}
		p.Description = d
	}
	if e.Tracks != nil {
		t := *e.Tracks
		if len(t) > MaxPlaylistSongs {
			return invalid("A playlist holds at most 5000 songs.")
		}
		p.Tracks = slices.Clone(t)
	}
	return nil
}

// Create makes a playlist of w.
func (l *Lists) Create(w Who, e Edit) (Playlist, error) {
	if e.Name == nil {
		return Playlist{}, invalid("Give the playlist a name.")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, p := range l.d.Playlists {
		if p.Owner == w.User {
			n++
		}
	}
	if n >= MaxPlaylists {
		return Playlist{}, ErrTooMany
	}
	now := time.Now().UTC()
	p := &Playlist{ID: newID(), Owner: w.User, Tracks: []string{}, Share: Share{Users: []string{}, Groups: []string{}}, Created: now, Updated: now, UpdatedBy: w.User, Rev: 1}
	if err := e.apply(p); err != nil {
		return Playlist{}, err
	}
	l.d.Playlists = append(l.d.Playlists, p)
	if err := l.saveLocked(); err != nil {
		l.d.Playlists = l.d.Playlists[:len(l.d.Playlists)-1]
		return Playlist{}, err
	}
	return p.clone(), nil
}

// Update changes a playlist w may edit. A change of name or description is
// for the owner; the songs for whoever may edit.
func (l *Lists) Update(id string, w Who, e Edit) (Playlist, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.find(id)
	if p == nil || !p.CanRead(w) {
		return Playlist{}, ErrNotFound
	}
	if !p.CanEdit(w) {
		return Playlist{}, ErrReadOnly
	}
	if (e.Name != nil || e.Description != nil) && !p.Owns(w) {
		return Playlist{}, ErrOwner
	}
	if e.Rev != 0 && e.Rev != p.Rev {
		return Playlist{}, ErrConflict
	}
	c := p.clone()
	if err := e.apply(&c); err != nil {
		return Playlist{}, err
	}
	c.Updated, c.UpdatedBy, c.Rev = time.Now().UTC(), w.User, p.Rev+1
	old := *p
	*p = c
	if err := l.saveLocked(); err != nil {
		*p = old
		return Playlist{}, err
	}
	return p.clone(), nil
}

// SetShare changes who the playlist is shared with (owner only); valid
// says whether an account or group name exists.
func (l *Lists) SetShare(id string, w Who, sh Share, validUser, validGroup func(string) bool) (Playlist, error) {
	users, groups := []string{}, []string{}
	for _, u := range sh.Users {
		if u == w.User || slices.Contains(users, u) {
			continue
		}
		if !validUser(u) {
			return Playlist{}, invalid("unknown account: " + u)
		}
		users = append(users, u)
	}
	for _, g := range sh.Groups {
		if slices.Contains(groups, g) {
			continue
		}
		if !validGroup(g) {
			return Playlist{}, invalid("unknown group: " + g)
		}
		groups = append(groups, g)
	}
	if len(users)+len(groups) > MaxShare {
		return Playlist{}, invalid("Too many people and groups.")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.find(id)
	if p == nil || !p.CanRead(w) {
		return Playlist{}, ErrNotFound
	}
	if !p.Owns(w) {
		return Playlist{}, ErrOwner
	}
	old := p.Share
	p.Share = Share{Users: users, Groups: groups, Edit: sh.Edit}
	p.Rev++
	if err := l.saveLocked(); err != nil {
		p.Share = old
		p.Rev--
		return Playlist{}, err
	}
	return p.clone(), nil
}

// Delete removes a playlist (owner only).
func (l *Lists) Delete(id string, w Who) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	p := l.find(id)
	if p == nil || !p.CanRead(w) {
		return ErrNotFound
	}
	if !p.Owns(w) {
		return ErrOwner
	}
	old := l.d.Playlists
	l.d.Playlists = slices.DeleteFunc(slices.Clone(old), func(x *Playlist) bool { return x.ID == id })
	if err := l.saveLocked(); err != nil {
		l.d.Playlists = old
		return err
	}
	return nil
}

// Favorites returns the favourite song paths of an account, newest first.
func (l *Lists) Favorites(user string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.d.Favorites[user])
}

// SetFavorite marks (or unmarks) a song as a favourite of the account.
func (l *Lists) SetFavorite(user, path string, on bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	old := l.d.Favorites[user]
	cur := slices.DeleteFunc(slices.Clone(old), func(p string) bool { return p == path })
	if on {
		if len(cur) >= MaxFavorites {
			return invalid("Too many favourite songs.")
		}
		cur = append([]string{path}, cur...)
	}
	if len(cur) == 0 {
		delete(l.d.Favorites, user)
	} else {
		l.d.Favorites[user] = cur
	}
	if err := l.saveLocked(); err != nil {
		l.d.Favorites[user] = old
		return err
	}
	return nil
}

// ForgetUser removes the playlists and favourites of a deleted account,
// and the account from the sharing of the others.
func (l *Lists) ForgetUser(name string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.d.Playlists = slices.DeleteFunc(l.d.Playlists, func(p *Playlist) bool { return p.Owner == name })
	for _, p := range l.d.Playlists {
		p.Share.Users = slices.DeleteFunc(p.Share.Users, func(u string) bool { return u == name })
	}
	delete(l.d.Favorites, name)
	_ = l.saveLocked()
}

// Backup is what the configuration backup keeps of the music app.
type Backup struct {
	Playlists []Playlist          `json:"playlists,omitempty"`
	Favorites map[string][]string `json:"favorites,omitempty"`
}

// Export returns every playlist and favourite (configuration backup).
func (l *Lists) Export() *Backup {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.d.Playlists) == 0 && len(l.d.Favorites) == 0 {
		return nil
	}
	b := &Backup{Favorites: map[string][]string{}}
	for _, p := range l.d.Playlists {
		b.Playlists = append(b.Playlists, p.clone())
	}
	for u, f := range l.d.Favorites {
		b.Favorites[u] = slices.Clone(f)
	}
	return b
}

// Has tells whether a playlist exists.
func (l *Lists) Has(id string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.find(id) != nil
}

// Import adds a playlist of a backup (an existing one is left as it is).
func (l *Lists) Import(p Playlist) error {
	if !ValidID(p.ID) || p.Owner == "" {
		return invalid("invalid playlist")
	}
	c := p.clone()
	if err := (Edit{Name: &c.Name, Description: &c.Description, Tracks: &c.Tracks}).apply(&c); err != nil {
		return err
	}
	if c.Tracks == nil {
		c.Tracks = []string{}
	}
	if c.Share.Users == nil {
		c.Share.Users = []string{}
	}
	if c.Share.Groups == nil {
		c.Share.Groups = []string{}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.find(c.ID) != nil {
		return nil
	}
	l.d.Playlists = append(l.d.Playlists, &c)
	return l.saveLocked()
}

// ImportFavorites adds the favourites of an account missing here.
func (l *Lists) ImportFavorites(user string, paths []string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	cur := l.d.Favorites[user]
	for _, p := range paths {
		if len(cur) >= MaxFavorites {
			break
		}
		if !slices.Contains(cur, p) {
			cur = append(cur, p)
		}
	}
	if len(cur) > 0 {
		l.d.Favorites[user] = cur
	}
	return l.saveLocked()
}
