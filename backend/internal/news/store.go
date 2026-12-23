// Package news keeps the feeds of the News app: each account follows its
// own feeds (RSS, Atom, JSON Feed), sorted in folders, and can share a feed
// with people or groups of the NAS. The articles are fetched by the NAS in
// the background (internal/api) and kept a few weeks; read and starred
// articles are kept per account.
//
// Files, under the data folder (readable by root only):
//
//	<dir>/subs.json                  the feeds followed, by account
//	<dir>/sources/<id>.json          a feed's address, state and articles
//	<dir>/content/<id>/<item>.html   the (sanitized) text of an article
//	<dir>/users/<hex name>.json      read articles and preferences of an account
//	<dir>/users/<hex name>.star.json starred articles (a copy, kept)
//
// A feed's address is fetched once however many accounts follow it (a
// "source"); its articles are only shown to the accounts that follow it or
// that it is shared with.
package news

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Limits.
const (
	MaxFeeds    = 300 // feeds an account follows
	MaxFolder   = 60  // characters of a folder name
	MaxTitle    = 200 // characters of a feed's name
	MaxItems    = 200 // articles kept per feed
	MaxStarred  = 500 // starred articles per account
	MaxShare    = 100 // accounts and groups a feed is shared with
	MaxSummary  = 300 // characters of an article's summary
	MaxURL      = 2000
	MaxMarkMany = 5000 // articles marked read in one call
)

var (
	ErrNotFound = errors.New("feed not found")
	ErrOwner    = errors.New("only the person who added this feed can do this")
	ErrExists   = errors.New("you already follow this feed")
	ErrTooMany  = errors.New("too many feeds")
	ErrNoItem   = errors.New("article not found")
)

// ValidationError is a refused input, said for people.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(msg string) error { return &ValidationError{Msg: msg} }

// Share says who a feed is shared with, besides the account that added it.
type Share struct {
	Users  []string `json:"users"`
	Groups []string `json:"groups"`
}

// Sub is a feed followed by an account.
type Sub struct {
	ID      string    `json:"id"`
	Owner   string    `json:"owner"`
	Source  string    `json:"source"`
	URL     string    `json:"url"`
	Title   string    `json:"title"` // chosen by the owner ("": the feed's own)
	Folder  string    `json:"folder"`
	Share   Share     `json:"share"`
	Created time.Time `json:"created"`
}

// Item is an article of a feed (its text is in its own file).
type Item struct {
	ID        string    `json:"id"`
	GUID      string    `json:"guid"`
	Title     string    `json:"title"`
	Link      string    `json:"link"`
	Author    string    `json:"author,omitempty"`
	Summary   string    `json:"summary"`
	Image     string    `json:"image,omitempty"`
	Published time.Time `json:"published"`
	Seen      time.Time `json:"seen"`
}

// Source is a feed address fetched by the NAS.
type Source struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	Title        string    `json:"title"`
	Site         string    `json:"site"`
	ETag         string    `json:"etag,omitempty"`
	LastModified string    `json:"lastModified,omitempty"`
	Checked      time.Time `json:"checked"` // last try
	OK           time.Time `json:"ok"`      // last success
	Error        string    `json:"error,omitempty"`
	Failures     int       `json:"failures,omitempty"`
	Next         time.Time `json:"next"`
	Items        []Item    `json:"items"`
}

// Starred is a copy of a starred article: it stays when the feed drops it.
type Starred struct {
	Item
	Source  string    `json:"source"`
	Feed    string    `json:"feed"`
	Content string    `json:"content"`
	At      time.Time `json:"at"`
}

// Prefs are an account's choices.
type Prefs struct {
	// NoImages: the articles are shown without their pictures.
	NoImages bool `json:"noImages,omitempty"`
	// Large: larger text in the reading view (TV, tablet).
	Large bool `json:"large,omitempty"`
}

type userState struct {
	Read    map[string]int64 `json:"read"` // source/item → when
	Prefs   Prefs            `json:"prefs"`
	starred []Starred
}

// Who is the account asking, with its groups.
type Who struct {
	User   string
	Groups []string
}

// Store holds the feeds of the NAS.
type Store struct {
	dir     string
	mu      sync.Mutex
	subs    map[string]*Sub
	sources map[string]*Source
	users   map[string]*userState
	now     func() time.Time
}

var idRe = regexp.MustCompile(`^[a-f0-9]{16}$`)

func hashID(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:8])
}

// SourceID is the id of a feed address.
func SourceID(u string) string { return hashID("src:" + u) }

// Open loads the feeds of dir (created if missing).
func Open(dir string) (*Store, error) {
	for _, d := range []string{dir, filepath.Join(dir, "sources"), filepath.Join(dir, "content"), filepath.Join(dir, "users")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	_ = os.Chmod(dir, 0o700)
	s := &Store{dir: dir, subs: map[string]*Sub{}, sources: map[string]*Source{}, users: map[string]*userState{}, now: time.Now}
	var subs []*Sub
	if b, err := os.ReadFile(filepath.Join(dir, "subs.json")); err == nil {
		_ = json.Unmarshal(b, &subs)
	}
	for _, sb := range subs {
		if sb != nil && idRe.MatchString(sb.ID) && idRe.MatchString(sb.Source) {
			s.subs[sb.ID] = sb
		}
	}
	ents, _ := os.ReadDir(filepath.Join(dir, "sources"))
	for _, e := range ents {
		id := strings.TrimSuffix(e.Name(), ".json")
		if !idRe.MatchString(id) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, "sources", e.Name()))
		if err != nil {
			continue
		}
		var src Source
		if json.Unmarshal(b, &src) != nil || src.ID != id {
			continue
		}
		s.sources[id] = &src
	}
	// A followed feed without its source (a crash between two writes, a
	// restored list): it is fetched again.
	for _, sb := range s.subs {
		if s.sources[sb.Source] == nil && sb.URL != "" && SourceID(sb.URL) == sb.Source {
			s.sources[sb.Source] = &Source{ID: sb.Source, URL: sb.URL, Items: []Item{}}
		}
	}
	return s, nil
}

// SetClock replaces the clock (tests).
func (s *Store) SetClock(now func() time.Time) { s.now = now }

func writeAtomic(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) saveSubs() error {
	list := make([]*Sub, 0, len(s.subs))
	for _, sb := range s.subs {
		list = append(list, sb)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return writeAtomic(filepath.Join(s.dir, "subs.json"), list)
}

func (s *Store) saveSource(src *Source) error {
	return writeAtomic(filepath.Join(s.dir, "sources", src.ID+".json"), src)
}

func (s *Store) userFile(name, ext string) string {
	return filepath.Join(s.dir, "users", hex.EncodeToString([]byte(name))+ext)
}

func (s *Store) user(name string) *userState {
	if u := s.users[name]; u != nil {
		return u
	}
	u := &userState{Read: map[string]int64{}}
	if b, err := os.ReadFile(s.userFile(name, ".json")); err == nil {
		_ = json.Unmarshal(b, u)
	}
	if u.Read == nil {
		u.Read = map[string]int64{}
	}
	if b, err := os.ReadFile(s.userFile(name, ".star.json")); err == nil {
		_ = json.Unmarshal(b, &u.starred)
	}
	s.users[name] = u
	return u
}

func (s *Store) saveUser(name string, starred bool) error {
	u := s.user(name)
	if starred {
		if err := writeAtomic(s.userFile(name, ".star.json"), u.starred); err != nil {
			return err
		}
	}
	return writeAtomic(s.userFile(name, ".json"), u)
}

/* ---------- Text ---------- */

// CleanText removes control characters, invalid UTF-8 and surrounding spaces.
func CleanText(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u2028' || r == '\u2029' || r == '\ufeff' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func checkLen(s string, max int, tooLong string) (string, error) {
	s = CleanText(s)
	if utf8.RuneCountInString(s) > max {
		return "", invalid(tooLong)
	}
	return s, nil
}

// Refusals said to people.
const (
	msgTitleLong  = "The name is too long (200 characters at most)."
	msgFolderLong = "The folder name is too long (60 characters at most)."
)

// CheckURL accepts a feed address (http or https, no credentials). The
// address itself is checked again by the NAS when it connects (netguard).
func CheckURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if raw == "" || len(raw) > MaxURL || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", invalid("Enter the address of a site or of its news feed (https://…).")
	}
	if u.User != nil {
		return "", invalid("An address with a name and password cannot be followed.")
	}
	u.Fragment = ""
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

/* ---------- Access ---------- */

func (sb *Sub) owns(w Who) bool { return sb.Owner == w.User }

func (sb *Sub) canRead(w Who) bool {
	if sb.owns(w) || (w.User != "" && slices.Contains(sb.Share.Users, w.User)) {
		return true
	}
	for _, g := range sb.Share.Groups {
		if slices.Contains(w.Groups, g) {
			return true
		}
	}
	return false
}

// visibleSubs are the feeds w follows or receives.
func (s *Store) visibleSubs(w Who) []*Sub {
	var out []*Sub
	for _, sb := range s.subs {
		if sb.canRead(w) {
			out = append(out, sb)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.owns(w) != b.owns(w) {
			return a.owns(w)
		}
		return strings.ToLower(s.subTitle(a)) < strings.ToLower(s.subTitle(b))
	})
	return out
}

// canReadSource: w follows a feed of this source or receives one.
func (s *Store) canReadSource(w Who, src string) bool {
	for _, sb := range s.subs {
		if sb.Source == src && sb.canRead(w) {
			return true
		}
	}
	return false
}

func (s *Store) subTitle(sb *Sub) string {
	if sb.Title != "" {
		return sb.Title
	}
	if src := s.sources[sb.Source]; src != nil && src.Title != "" {
		return src.Title
	}
	if u, err := url.Parse(sb.URL); err == nil {
		return u.Host
	}
	return sb.URL
}

/* ---------- Feeds ---------- */

// FeedView is a feed as an account sees it.
type FeedView struct {
	ID      string    `json:"id"`
	Source  string    `json:"source"`
	URL     string    `json:"url"`
	Site    string    `json:"site"`
	Title   string    `json:"title"`
	Folder  string    `json:"folder"`
	Owner   string    `json:"owner"`
	Mine    bool      `json:"mine"`
	Shared  bool      `json:"shared"`
	Share   Share     `json:"share"` // the owner only sees it
	Unread  int       `json:"unread"`
	Total   int       `json:"total"`
	OK      time.Time `json:"ok"`
	Checked time.Time `json:"checked"`
	Error   string    `json:"error"`
	Created time.Time `json:"created"`
}

func (s *Store) view(sb *Sub, w Who, u *userState) FeedView {
	v := FeedView{ID: sb.ID, Source: sb.Source, URL: sb.URL, Title: s.subTitle(sb), Folder: sb.Folder, Owner: sb.Owner,
		Mine: sb.owns(w), Shared: len(sb.Share.Users)+len(sb.Share.Groups) > 0, Created: sb.Created,
		Share: Share{Users: []string{}, Groups: []string{}}}
	if v.Mine {
		v.Share = Share{Users: slices.Clone(sb.Share.Users), Groups: slices.Clone(sb.Share.Groups)}
		if v.Share.Users == nil {
			v.Share.Users = []string{}
		}
		if v.Share.Groups == nil {
			v.Share.Groups = []string{}
		}
	}
	if src := s.sources[sb.Source]; src != nil {
		v.Site, v.OK, v.Checked, v.Error, v.Total = src.Site, src.OK, src.Checked, src.Error, len(src.Items)
		for _, it := range src.Items {
			if _, ok := u.Read[src.ID+"/"+it.ID]; !ok {
				v.Unread++
			}
		}
	}
	return v
}

// Feeds lists the feeds w follows, then those shared with w.
func (s *Store) Feeds(w Who) []FeedView {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	out := []FeedView{}
	for _, sb := range s.visibleSubs(w) {
		out = append(out, s.view(sb, w, u))
	}
	return out
}

// Feed returns one feed w can see.
func (s *Store) Feed(w Who, id string) (FeedView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.subs[id]
	if sb == nil || !sb.canRead(w) {
		return FeedView{}, ErrNotFound
	}
	return s.view(sb, w, s.user(w.User)), nil
}

// Owned counts the feeds an account follows.
func (s *Store) Owned(user string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, sb := range s.subs {
		if sb.Owner == user {
			n++
		}
	}
	return n
}

// FeedInput is a new feed.
type FeedInput struct {
	URL    string `json:"url"`
	Title  string `json:"title"`
	Folder string `json:"folder"`
}

// Add makes w follow a feed address (already checked and resolved by the
// caller: the address of the feed itself). The returned flag tells whether
// the NAS fetches this address for the first time.
func (s *Store) Add(w Who, in FeedInput, max int) (FeedView, bool, error) {
	u, err := CheckURL(in.URL)
	if err != nil {
		return FeedView{}, false, err
	}
	title, err := checkLen(in.Title, MaxTitle, msgTitleLong)
	if err != nil {
		return FeedView{}, false, err
	}
	folder, err := checkLen(in.Folder, MaxFolder, msgFolderLong)
	if err != nil {
		return FeedView{}, false, err
	}
	if max <= 0 || max > MaxFeeds {
		max = MaxFeeds
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sid := SourceID(u)
	n := 0
	for _, sb := range s.subs {
		if sb.Owner == w.User {
			n++
			if sb.Source == sid {
				return FeedView{}, false, ErrExists
			}
		}
	}
	if n >= max {
		return FeedView{}, false, ErrTooMany
	}
	fresh := false
	src := s.sources[sid]
	if src == nil {
		fresh = true
		src = &Source{ID: sid, URL: u, Items: []Item{}, Next: s.now()}
		s.sources[sid] = src
		if err := s.saveSource(src); err != nil {
			delete(s.sources, sid)
			return FeedView{}, false, err
		}
	}
	sb := &Sub{ID: hashID(fmt.Sprintf("sub:%s:%s:%d", w.User, u, s.now().UnixNano())), Owner: w.User, Source: sid, URL: u,
		Title: title, Folder: folder, Share: Share{Users: []string{}, Groups: []string{}}, Created: s.now().UTC()}
	s.subs[sb.ID] = sb
	if err := s.saveSubs(); err != nil {
		delete(s.subs, sb.ID)
		return FeedView{}, false, err
	}
	return s.view(sb, w, s.user(w.User)), fresh, nil
}

// Update renames a feed or moves it to another folder (nil: unchanged).
func (s *Store) Update(w Who, id string, title, folder *string) (FeedView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.subs[id]
	if sb == nil || !sb.canRead(w) {
		return FeedView{}, ErrNotFound
	}
	if !sb.owns(w) {
		return FeedView{}, ErrOwner
	}
	cp := *sb
	if title != nil {
		t, err := checkLen(*title, MaxTitle, msgTitleLong)
		if err != nil {
			return FeedView{}, err
		}
		cp.Title = t
	}
	if folder != nil {
		f, err := checkLen(*folder, MaxFolder, msgFolderLong)
		if err != nil {
			return FeedView{}, err
		}
		cp.Folder = f
	}
	s.subs[id] = &cp
	if err := s.saveSubs(); err != nil {
		s.subs[id] = sb
		return FeedView{}, err
	}
	return s.view(&cp, w, s.user(w.User)), nil
}

// SetShare shares a feed (replacing the list; empty: private).
func (s *Store) SetShare(w Who, id string, sh Share) (FeedView, error) {
	if len(sh.Users)+len(sh.Groups) > MaxShare {
		return FeedView{}, invalid("A feed can be shared with 100 people or groups at most.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.subs[id]
	if sb == nil || !sb.canRead(w) {
		return FeedView{}, ErrNotFound
	}
	if !sb.owns(w) {
		return FeedView{}, ErrOwner
	}
	clean := Share{Users: []string{}, Groups: []string{}}
	for _, u := range sh.Users {
		if u = strings.TrimSpace(u); u != "" && u != w.User && !slices.Contains(clean.Users, u) {
			clean.Users = append(clean.Users, u)
		}
	}
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(clean.Groups, g) {
			clean.Groups = append(clean.Groups, g)
		}
	}
	cp := *sb
	cp.Share = clean
	s.subs[id] = &cp
	if err := s.saveSubs(); err != nil {
		s.subs[id] = sb
		return FeedView{}, err
	}
	return s.view(&cp, w, s.user(w.User)), nil
}

// Remove stops following a feed (its owner only). A source nobody follows
// any more goes with its articles.
func (s *Store) Remove(w Who, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.subs[id]
	if sb == nil || !sb.canRead(w) {
		return ErrNotFound
	}
	if !sb.owns(w) {
		return ErrOwner
	}
	delete(s.subs, id)
	if err := s.saveSubs(); err != nil {
		s.subs[id] = sb
		return err
	}
	s.dropOrphan(sb.Source)
	return nil
}

func (s *Store) dropOrphan(src string) {
	for _, sb := range s.subs {
		if sb.Source == src {
			return
		}
	}
	delete(s.sources, src)
	_ = os.Remove(filepath.Join(s.dir, "sources", src+".json"))
	_ = os.RemoveAll(filepath.Join(s.dir, "content", src))
}

// ForgetUser removes an account's feeds, read marks and stars, and takes it
// out of the feeds shared with it.
func (s *Store) ForgetUser(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var srcs []string
	for id, sb := range s.subs {
		if sb.Owner == name {
			delete(s.subs, id)
			srcs = append(srcs, sb.Source)
			continue
		}
		if i := slices.Index(sb.Share.Users, name); i >= 0 {
			cp := *sb
			cp.Share.Users = slices.Delete(slices.Clone(sb.Share.Users), i, i+1)
			s.subs[id] = &cp
		}
	}
	_ = s.saveSubs()
	for _, src := range srcs {
		s.dropOrphan(src)
	}
	delete(s.users, name)
	_ = os.Remove(s.userFile(name, ".json"))
	_ = os.Remove(s.userFile(name, ".star.json"))
}

// OPML lists the feeds an account follows, for an export.
func (s *Store) OPML(w Who) []OPMLFeed {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []OPMLFeed{}
	for _, sb := range s.visibleSubs(w) {
		if sb.owns(w) {
			out = append(out, OPMLFeed{URL: sb.URL, Title: s.subTitle(sb), Folder: sb.Folder})
		}
	}
	return out
}

// Folders lists the folders of an account's feeds.
func (s *Store) Folders(w Who) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, sb := range s.subs {
		if sb.owns(w) && sb.Folder != "" && !slices.Contains(out, sb.Folder) {
			out = append(out, sb.Folder)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return out
}

/* ---------- Articles ---------- */

// ItemView is an article as an account sees it.
type ItemView struct {
	Item
	Source    string `json:"source"`
	Feed      string `json:"feed"`      // a feed of the account showing it
	FeedTitle string `json:"feedTitle"` // its name
	Read      bool   `json:"read"`
	Starred   bool   `json:"starred"`
	Content   string `json:"content,omitempty"`
}

// Query selects articles.
type Query struct {
	Feed    string // a feed (sub) id
	Folder  string
	Unread  bool
	Starred bool
	Search  string
	Offset  int
	Limit   int
}

// Items lists the articles of the feeds w sees (newest first) and how many
// match in all.
func (s *Store) Items(w Who, q Query) ([]ItemView, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 50
	}
	search := strings.ToLower(CleanText(q.Search))
	match := func(it *Item, feed string) bool {
		return search == "" || strings.Contains(strings.ToLower(it.Title), search) ||
			strings.Contains(strings.ToLower(it.Summary), search) || strings.Contains(strings.ToLower(feed), search)
	}
	var all []ItemView
	if q.Starred {
		for _, st := range u.starred {
			if q.Feed != "" {
				if sb := s.subs[q.Feed]; sb == nil || sb.Source != st.Source {
					continue
				}
			}
			if !match(&st.Item, st.Feed) {
				continue
			}
			_, read := u.Read[st.Source+"/"+st.ID]
			all = append(all, ItemView{Item: st.Item, Source: st.Source, Feed: s.feedFor(w, st.Source), FeedTitle: st.Feed, Read: read, Starred: true})
		}
	} else {
		seen := map[string]bool{}
		for _, sb := range s.visibleSubs(w) {
			if seen[sb.Source] || (q.Feed != "" && sb.ID != q.Feed) || (q.Folder != "" && (!sb.owns(w) || sb.Folder != q.Folder)) {
				continue
			}
			seen[sb.Source] = true
			src := s.sources[sb.Source]
			if src == nil {
				continue
			}
			title := s.subTitle(sb)
			for i := range src.Items {
				it := &src.Items[i]
				key := src.ID + "/" + it.ID
				_, read := u.Read[key]
				if (q.Unread && read) || !match(it, title) {
					continue
				}
				all = append(all, ItemView{Item: *it, Source: src.ID, Feed: sb.ID, FeedTitle: title, Read: read, Starred: u.isStarred(src.ID, it.ID)})
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Published.After(all[j].Published) })
	total := len(all)
	if q.Offset < 0 || q.Offset > total {
		q.Offset = total
	}
	end := min(q.Offset+q.Limit, total)
	return slices.Clone(all[q.Offset:end]), total
}

// feedFor is a feed of w with this source (own first), "" when none.
func (s *Store) feedFor(w Who, src string) string {
	for _, sb := range s.visibleSubs(w) {
		if sb.Source == src {
			return sb.ID
		}
	}
	return ""
}

func (u *userState) isStarred(src, id string) bool {
	return slices.ContainsFunc(u.starred, func(st Starred) bool { return st.Source == src && st.ID == id })
}

func (s *Store) contentPath(src, id string) string {
	return filepath.Join(s.dir, "content", src, id+".html")
}

// Item returns an article with its (sanitized) text: from its feed, or the
// copy kept when w starred it.
func (s *Store) Item(w Who, src, id string) (ItemView, error) {
	if !idRe.MatchString(src) || !idRe.MatchString(id) {
		return ItemView{}, ErrNoItem
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	_, read := u.Read[src+"/"+id]
	if s.canReadSource(w, src) {
		if source := s.sources[src]; source != nil {
			for _, it := range source.Items {
				if it.ID == id {
					b, _ := os.ReadFile(s.contentPath(src, id))
					sb := s.feedFor(w, src)
					title := source.Title
					if x := s.subs[sb]; x != nil {
						title = s.subTitle(x)
					}
					return ItemView{Item: it, Source: src, Feed: sb, FeedTitle: title, Read: read, Starred: u.isStarred(src, id), Content: string(b)}, nil
				}
			}
		}
	}
	for _, st := range u.starred {
		if st.Source == src && st.ID == id {
			return ItemView{Item: st.Item, Source: src, Feed: s.feedFor(w, src), FeedTitle: st.Feed, Read: read, Starred: true, Content: st.Content}, nil
		}
	}
	return ItemView{}, ErrNoItem
}

// Ref names an article.
type Ref struct {
	Source string `json:"source"`
	ID     string `json:"id"`
}

// MarkRead marks articles read (or unread) for w; articles w cannot see are
// left alone.
func (s *Store) MarkRead(w Who, refs []Ref, read bool) error {
	if len(refs) > MaxMarkMany {
		return invalid("Too many articles at once.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	now := s.now().Unix()
	for _, r := range refs {
		if !idRe.MatchString(r.Source) || !idRe.MatchString(r.ID) {
			continue
		}
		key := r.Source + "/" + r.ID
		if !read {
			delete(u.Read, key)
			continue
		}
		if s.hasItem(w, r.Source, r.ID) || u.isStarred(r.Source, r.ID) {
			u.Read[key] = now
		}
	}
	return s.saveUser(w.User, false)
}

func (s *Store) hasItem(w Who, src, id string) bool {
	source := s.sources[src]
	if source == nil || !s.canReadSource(w, src) {
		return false
	}
	return slices.ContainsFunc(source.Items, func(it Item) bool { return it.ID == id })
}

// MarkAllRead marks read every article of a feed, a folder or all feeds
// (published before "before" when it is set). It returns how many.
func (s *Store) MarkAllRead(w Who, feed, folder string, before time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	now := s.now().Unix()
	n := 0
	for _, sb := range s.visibleSubs(w) {
		if (feed != "" && sb.ID != feed) || (folder != "" && (!sb.owns(w) || sb.Folder != folder)) {
			continue
		}
		src := s.sources[sb.Source]
		if src == nil {
			continue
		}
		for _, it := range src.Items {
			if !before.IsZero() && it.Published.After(before) {
				continue
			}
			key := src.ID + "/" + it.ID
			if _, ok := u.Read[key]; !ok {
				u.Read[key] = now
				n++
			}
		}
	}
	return n, s.saveUser(w.User, false)
}

// Star keeps (or forgets) a copy of an article for w.
func (s *Store) Star(w Who, src, id string, on bool) error {
	if !idRe.MatchString(src) || !idRe.MatchString(id) {
		return ErrNoItem
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.user(w.User)
	i := slices.IndexFunc(u.starred, func(st Starred) bool { return st.Source == src && st.ID == id })
	if !on {
		if i >= 0 {
			u.starred = slices.Delete(u.starred, i, i+1)
			return s.saveUser(w.User, true)
		}
		return nil
	}
	if i >= 0 {
		return nil
	}
	if !s.hasItem(w, src, id) {
		return ErrNoItem
	}
	if len(u.starred) >= MaxStarred {
		return invalid("You keep 500 starred articles already: remove the star of old ones first.")
	}
	source := s.sources[src]
	var it Item
	for _, x := range source.Items {
		if x.ID == id {
			it = x
		}
	}
	b, _ := os.ReadFile(s.contentPath(src, id))
	feed := source.Title
	if x := s.subs[s.feedFor(w, src)]; x != nil {
		feed = s.subTitle(x)
	}
	u.starred = append(u.starred, Starred{Item: it, Source: src, Feed: feed, Content: string(b), At: s.now().UTC()})
	return s.saveUser(w.User, true)
}

// Prefs returns an account's choices.
func (s *Store) Prefs(user string) Prefs {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.user(user).Prefs
}

// SetPrefs saves an account's choices.
func (s *Store) SetPrefs(user string, p Prefs) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.user(user).Prefs = p
	return s.saveUser(user, false)
}

// Counts: what an administrator sees.
type Counts struct {
	Feeds   int `json:"feeds"`   // followed, all accounts
	Sources int `json:"sources"` // addresses fetched
	Items   int `json:"items"`
	Failing int `json:"failing"`
}

// Stats counts the feeds of the NAS.
func (s *Store) Stats() Counts {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := Counts{Feeds: len(s.subs), Sources: len(s.sources)}
	for _, src := range s.sources {
		c.Items += len(src.Items)
		if src.Error != "" {
			c.Failing++
		}
	}
	return c
}

/* ---------- Fetching ---------- */

// Due is a source to fetch.
type Due struct {
	ID, URL, ETag, LastModified string
	Checked                     time.Time
	Failures                    int
}

func due(src *Source) Due {
	return Due{ID: src.ID, URL: src.URL, ETag: src.ETag, LastModified: src.LastModified, Checked: src.Checked, Failures: src.Failures}
}

// Due lists the sources to fetch now (at most max, the most late first).
func (s *Store) Due(now time.Time, max int) []Due {
	s.mu.Lock()
	defer s.mu.Unlock()
	var list []*Source
	for _, src := range s.sources {
		if !src.Next.After(now) {
			list = append(list, src)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Next.Before(list[j].Next) })
	out := []Due{}
	for i, src := range list {
		if i == max {
			break
		}
		out = append(out, due(src))
	}
	return out
}

// Source returns the fetch state of a source w can see.
func (s *Store) Source(w Who, feed string) (Due, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.subs[feed]
	if sb == nil || !sb.canRead(w) {
		return Due{}, ErrNotFound
	}
	src := s.sources[sb.Source]
	if src == nil {
		return Due{}, ErrNotFound
	}
	return due(src), nil
}

// SourcesOf lists the sources of the feeds w sees.
func (s *Store) SourcesOf(w Who) []Due {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Due{}
	seen := map[string]bool{}
	for _, sb := range s.visibleSubs(w) {
		if src := s.sources[sb.Source]; src != nil && !seen[src.ID] {
			seen[src.ID] = true
			out = append(out, due(src))
		}
	}
	return out
}

// Result is the outcome of a fetch.
type Result struct {
	Feed         *Feed // nil: unchanged (304) or failed
	Final        string
	ETag         string
	LastModified string
	Err          string // said for people ("" when it worked)
	Next         time.Duration
}

// Record saves a fetch: the new articles, or the error. retention: how long
// an article no longer in the feed is kept.
func (s *Store) Record(id string, r Result, retention time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.sources[id]
	if src == nil {
		return ErrNotFound
	}
	now := s.now().UTC()
	src.Checked = now
	src.Next = now.Add(r.Next)
	if r.Err != "" {
		src.Error = r.Err
		src.Failures++
		return s.saveSource(src)
	}
	src.Error, src.Failures, src.OK = "", 0, now
	if r.ETag != "" || r.LastModified != "" || r.Feed != nil {
		src.ETag, src.LastModified = r.ETag, r.LastModified
	}
	if r.Feed != nil {
		s.merge(src, r.Feed, r.Final, retention, now)
	}
	return s.saveSource(src)
}

func (s *Store) merge(src *Source, f *Feed, final string, retention time.Duration, now time.Time) {
	if f.Title != "" {
		src.Title = Clip(f.Title, MaxTitle)
	}
	if f.Site != "" {
		src.Site = f.Site
	}
	base, _ := url.Parse(final)
	if base == nil {
		base, _ = url.Parse(src.URL)
	}
	old := map[string]Item{}
	for _, it := range src.Items {
		old[it.ID] = it
	}
	inFeed := map[string]bool{}
	var items []Item
	_ = os.MkdirAll(filepath.Join(s.dir, "content", src.ID), 0o700)
	for _, e := range f.Items {
		id := hashID(e.GUID)
		if inFeed[id] {
			continue
		}
		inFeed[id] = true
		ib := base
		if e.Link != "" {
			if u, err := url.Parse(e.Link); err == nil {
				ib = u
			}
		}
		content, first := Sanitize(e.Content, ib, nil)
		it := Item{ID: id, GUID: Clip(e.GUID, 500), Title: e.Title, Link: e.Link, Author: e.Author,
			Summary: PlainText(content, MaxSummary), Image: e.Image, Published: e.Published, Seen: now}
		if it.Image == "" {
			it.Image = first
		}
		if o, ok := old[id]; ok {
			it.Seen = o.Seen
			if it.Published.IsZero() {
				it.Published = o.Published
			}
		}
		if it.Published.IsZero() || it.Published.After(now.Add(time.Hour)) {
			it.Published = it.Seen
		}
		if it.Title == "" {
			it.Title = Clip(it.Summary, 120)
		}
		if b, err := os.ReadFile(s.contentPath(src.ID, id)); err != nil || string(b) != content {
			_ = os.WriteFile(s.contentPath(src.ID, id), []byte(content), 0o600)
		}
		items = append(items, it)
	}
	// Articles gone from the feed stay a while.
	for _, it := range src.Items {
		if !inFeed[it.ID] && now.Sub(it.Seen) < retention && now.Sub(it.Published) < retention {
			items = append(items, it)
		}
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].Published.After(items[j].Published) })
	if len(items) > MaxItems {
		items = items[:MaxItems]
	}
	keep := map[string]bool{}
	for _, it := range items {
		keep[it.ID] = true
	}
	for id := range old {
		if !keep[id] {
			_ = os.Remove(s.contentPath(src.ID, id))
		}
	}
	if items == nil {
		items = []Item{}
	}
	src.Items = items
}

// Prune forgets the read marks of articles that are gone.
func (s *Store) Prune() {
	s.mu.Lock()
	defer s.mu.Unlock()
	ents, _ := os.ReadDir(filepath.Join(s.dir, "users"))
	for _, e := range ents {
		hexName, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || strings.HasSuffix(hexName, ".star") {
			continue
		}
		b, err := hex.DecodeString(hexName)
		if err != nil {
			continue
		}
		name := string(b)
		u := s.user(name)
		changed := false
		for key := range u.Read {
			src, id, _ := strings.Cut(key, "/")
			source := s.sources[src]
			if (source == nil || !slices.ContainsFunc(source.Items, func(it Item) bool { return it.ID == id })) && !u.isStarred(src, id) {
				delete(u.Read, key)
				changed = true
			}
		}
		if changed {
			_ = s.saveUser(name, false)
		}
		if len(s.users) > 50 {
			delete(s.users, name) // keep memory small on large NASes
		}
	}
}

/* ---------- Configuration backup ---------- */

// Backup is what the configuration backup keeps: the feeds followed (not
// the articles).
func (s *Store) Backup() []Sub {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Sub{}
	for _, sb := range s.subs {
		out = append(out, *sb)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Has tells whether a feed (sub) exists, or the same owner already follows
// its address.
func (s *Store) Has(sb Sub) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subs[sb.ID] != nil {
		return true
	}
	for _, x := range s.subs {
		if x.Owner == sb.Owner && x.Source == sb.Source {
			return true
		}
	}
	return false
}

// Import adds a feed from a configuration backup (nothing when it exists).
func (s *Store) Import(sb Sub) error {
	u, err := CheckURL(sb.URL)
	if err != nil || !idRe.MatchString(sb.ID) || sb.Owner == "" {
		return invalid("Invalid feed in the backup.")
	}
	if s.Has(sb) {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sb.URL = u
	sb.Source = SourceID(u)
	sb.Title, _ = checkLen(sb.Title, MaxTitle, msgTitleLong)
	sb.Folder, _ = checkLen(sb.Folder, MaxFolder, msgFolderLong)
	if sb.Share.Users == nil {
		sb.Share.Users = []string{}
	}
	if sb.Share.Groups == nil {
		sb.Share.Groups = []string{}
	}
	if s.sources[sb.Source] == nil {
		src := &Source{ID: sb.Source, URL: u, Items: []Item{}, Next: s.now()}
		s.sources[src.ID] = src
		if err := s.saveSource(src); err != nil {
			return err
		}
	}
	cp := sb
	s.subs[sb.ID] = &cp
	return s.saveSubs()
}
