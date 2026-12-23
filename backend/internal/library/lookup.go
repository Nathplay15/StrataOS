package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/netguard"
)

// Looking up a book by its ISBN on Open Library (openlibrary.org, run by
// the Internet Archive; no key needed). What comes back is untrusted: it
// goes through the guarded client (public addresses only, https), is
// size-limited, cleaned like a form, and only ever shown as text. Open
// Library asks to keep the traffic low: one request at a time, at most one
// a second, answers kept for a day, a limit per account, and a User-Agent
// that says what is asking.

// Base addresses (variables for the tests).
var (
	OpenLibraryURL = "https://openlibrary.org"
	CoversURL      = "https://covers.openlibrary.org"
)

// UserAgent tells Open Library what is asking (no personal data).
const UserAgent = "StrataOS-HomeLibrary/1.0 (home NAS app; occasional ISBN lookups by its users)"

// lookupClient only reaches public addresses, over https (a variable for
// the tests).
var lookupClient = netguard.Client(netguard.Options{Timeout: 15 * time.Second, HTTPSOnly: true, MaxRedirects: 3})

// Limits of the lookups.
const (
	maxAnswer    = 1 << 20 // bytes of a JSON answer
	maxCoverSize = 8 << 20 // bytes of a cover picture
	cacheFor     = 24 * time.Hour
	cacheMax     = 2000
	// PerUserHour: lookups (with their covers) an account can make in an hour.
	PerUserHour = 120
)

// ErrLookupBusy: too many lookups (this account, or Open Library asked to slow down).
var ErrLookupBusy = errors.New("too many lookups for now: wait a little, or type the details yourself")

// ErrLookupFailed: Open Library could not be reached or answered badly.
var ErrLookupFailed = errors.New("Open Library cannot be reached at the moment: type the details yourself, or try again later")

// Found is what a lookup found about a code.
type Found struct {
	Found     bool   `json:"found"`
	Code      string `json:"code"`
	Kind      string `json:"kind,omitempty"`
	Title     string `json:"title,omitempty"`
	Creators  string `json:"creators,omitempty"`
	Publisher string `json:"publisher,omitempty"`
	Year      int    `json:"year,omitempty"`
	Series    string `json:"series,omitempty"`
	// CoverID: the Open Library cover number (0: none).
	CoverID int `json:"coverId,omitempty"`
	// Source: "openlibrary" when found there.
	Source string `json:"source,omitempty"`
}

// Lookup asks Open Library about codes, politely.
type Lookup struct {
	mu     sync.Mutex
	cache  map[string]cached
	covers map[int]coverImages
	users  map[string][]time.Time
	// slot serializes the requests and spaces them out.
	slot     chan struct{}
	last     time.Time
	backoff  time.Time
	now      func() time.Time
	interval time.Duration
}

type cached struct {
	f  Found
	at time.Time
}

// coverImages: a cover fetched and re-encoded (shown in the form, then
// kept with the item when it is saved).
type coverImages struct {
	cover, thumb []byte
	at           time.Time
}

const (
	coverCacheFor = 30 * time.Minute
	coverCacheMax = 40
)

// NewLookup makes a lookup with its own cache and limits.
func NewLookup() *Lookup {
	return &Lookup{cache: map[string]cached{}, covers: map[int]coverImages{}, users: map[string][]time.Time{}, slot: make(chan struct{}, 1), now: time.Now, interval: time.Second}
}

// allow counts a request of user against their hourly limit.
func (l *Lookup) allow(user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	ts := l.users[user][:0]
	for _, t := range l.users[user] {
		if now.Sub(t) < time.Hour {
			ts = append(ts, t)
		}
	}
	if len(ts) >= PerUserHour {
		l.users[user] = ts
		return false
	}
	l.users[user] = append(ts, now)
	if len(l.users) > 1000 { // forget the idle ones
		for u, t := range l.users {
			if len(t) == 0 || now.Sub(t[len(t)-1]) >= time.Hour {
				delete(l.users, u)
			}
		}
	}
	return true
}

// get makes one request to Open Library: one at a time, a second apart,
// and none for a while after it asked to slow down.
func (l *Lookup) get(ctx context.Context, u string, limit int64) ([]byte, int, error) {
	select {
	case l.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, ErrLookupBusy
	}
	defer func() { <-l.slot }()
	l.mu.Lock()
	wait := l.interval - l.now().Sub(l.last)
	slow := l.now().Before(l.backoff)
	l.mu.Unlock()
	if slow {
		return nil, 0, ErrLookupBusy
	}
	if wait > 0 {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, 0, ErrLookupBusy
		}
	}
	defer func() {
		l.mu.Lock()
		l.last = l.now()
		l.mu.Unlock()
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json, image/jpeg;q=0.9, */*;q=0.1")
	resp, err := lookupClient.Do(req)
	if err != nil {
		return nil, 0, ErrLookupFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
		l.mu.Lock()
		l.backoff = l.now().Add(5 * time.Minute)
		l.mu.Unlock()
		return nil, resp.StatusCode, ErrLookupBusy
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, resp.StatusCode, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, ErrLookupFailed
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, 0, ErrLookupFailed
	}
	if int64(len(b)) > limit {
		return nil, 0, ErrLookupFailed
	}
	return b, resp.StatusCode, nil
}

// olBook is the part of an Open Library "data" answer kept here.
type olBook struct {
	Title       string                  `json:"title"`
	Subtitle    string                  `json:"subtitle"`
	Authors     []struct{ Name string } `json:"authors"`
	Publishers  []struct{ Name string } `json:"publishers"`
	PublishDate string                  `json:"publish_date"`
	Subjects    []struct{ Name string } `json:"subjects"`
	Cover       struct {
		Medium string `json:"medium"`
		Large  string `json:"large"`
	} `json:"cover"`
}

var (
	yearRe    = regexp.MustCompile(`\b(1[0-9]{3}|20[0-9]{2})\b`)
	coverIDRe = regexp.MustCompile(`/b/id/([0-9]{1,12})-[SML]\.jpg$`)
	comicRe   = regexp.MustCompile(`(?i)\b(comic|comics|bandes? dessin[ée]es?|graphic novels?|manga|cartoons and comics)\b`)
)

func names(list []struct{ Name string }, n int) string {
	var out []string
	for _, x := range list {
		if s := CleanLine(x.Name); s != "" && len(out) < n {
			out = append(out, s)
		}
	}
	return strings.Join(out, ", ")
}

// parseBook reads an Open Library answer for the key ("ISBN:<code>").
func parseBook(b []byte, key string) (Found, bool) {
	var m map[string]olBook
	if json.Unmarshal(b, &m) != nil {
		return Found{}, false
	}
	bk, ok := m[key]
	if !ok {
		return Found{}, false
	}
	title := CleanLine(bk.Title)
	if title == "" {
		return Found{}, false
	}
	if sub := CleanLine(bk.Subtitle); sub != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(sub)) {
		title += " : " + sub
	}
	f := Found{Found: true, Kind: "book", Source: "openlibrary",
		Title:     Truncate(title, MaxTitle),
		Creators:  Truncate(names(bk.Authors, 6), MaxCreators),
		Publisher: Truncate(names(bk.Publishers, 2), MaxShort),
	}
	if y := yearRe.FindString(bk.PublishDate); y != "" {
		f.Year, _ = strconv.Atoi(y)
		if f.Year > time.Now().Year()+1 {
			f.Year = 0
		}
	}
	for _, s := range bk.Subjects {
		if comicRe.MatchString(s.Name) {
			f.Kind = "comic"
			break
		}
	}
	for _, c := range []string{bk.Cover.Large, bk.Cover.Medium} {
		if m := coverIDRe.FindStringSubmatch(c); m != nil {
			f.CoverID, _ = strconv.Atoi(m[1])
			break
		}
	}
	return f, true
}

// Find looks a code up (normalized: NormalizeCode) for user. Only books
// (ISBN) are looked up; other codes come back not found.
func (l *Lookup) Find(ctx context.Context, user, code string) (Found, error) {
	if !IsISBN(code) {
		return Found{Code: code}, nil
	}
	l.mu.Lock()
	c, ok := l.cache[code]
	l.mu.Unlock()
	if ok && l.now().Sub(c.at) < cacheFor {
		return c.f, nil
	}
	if !l.allow(user) {
		return Found{}, ErrLookupBusy
	}
	f := Found{Code: code}
	keys := []string{code}
	if i10 := ISBN10(code); i10 != "" {
		keys = append(keys, i10)
	}
	for _, k := range keys {
		u := fmt.Sprintf("%s/api/books?bibkeys=%s&format=json&jscmd=data", OpenLibraryURL, url.QueryEscape("ISBN:"+k))
		b, _, err := l.get(ctx, u, maxAnswer)
		if err != nil {
			return Found{}, err
		}
		if got, ok := parseBook(b, "ISBN:"+k); ok {
			got.Code = code
			f = got
			break
		}
	}
	l.mu.Lock()
	if len(l.cache) >= cacheMax {
		for k, v := range l.cache {
			if l.now().Sub(v.at) >= cacheFor || len(l.cache) >= cacheMax {
				delete(l.cache, k)
			}
		}
	}
	l.cache[code] = cached{f: f, at: l.now()}
	l.mu.Unlock()
	return f, nil
}

// Cover fetches an Open Library cover by its number (the large picture,
// as sent: the caller re-encodes it). It returns nil without error when
// there is none.
func (l *Lookup) Cover(ctx context.Context, user string, id int) ([]byte, error) {
	if id <= 0 || id > 999_999_999_999 {
		return nil, errors.New("invalid cover")
	}
	if !l.allow(user) {
		return nil, ErrLookupBusy
	}
	u := fmt.Sprintf("%s/b/id/%d-L.jpg?default=false", CoversURL, id)
	b, status, err := l.get(ctx, u, maxCoverSize)
	if err != nil || status == http.StatusNotFound {
		return nil, err
	}
	return b, nil
}

// CoverImages returns an Open Library cover re-encoded by encode (the stored
// cover and its small copy), fetched once and kept a while; ok is false
// when Open Library has no picture for it.
func (l *Lookup) CoverImages(ctx context.Context, user string, id int, encode func([]byte) ([]byte, []byte, error)) (cover, thumb []byte, ok bool, err error) {
	l.mu.Lock()
	c, hit := l.covers[id]
	l.mu.Unlock()
	if hit && l.now().Sub(c.at) < coverCacheFor {
		return c.cover, c.thumb, c.cover != nil, nil
	}
	raw, err := l.Cover(ctx, user, id)
	if err != nil {
		return nil, nil, false, err
	}
	if raw != nil {
		if cover, thumb, err = encode(raw); err != nil {
			return nil, nil, false, ErrLookupFailed
		}
	}
	l.mu.Lock()
	now := l.now()
	for k, v := range l.covers {
		if now.Sub(v.at) >= coverCacheFor || len(l.covers) >= coverCacheMax {
			delete(l.covers, k)
		}
	}
	l.covers[id] = coverImages{cover: cover, thumb: thumb, at: now}
	l.mu.Unlock()
	return cover, thumb, cover != nil, nil
}

// UseClientForTests makes the lookups go through c to base (a test server
// on loopback, which the guarded client refuses); it returns the undo.
func UseClientForTests(c *http.Client, base string) func() {
	oldC, oldU, oldCov := lookupClient, OpenLibraryURL, CoversURL
	lookupClient, OpenLibraryURL, CoversURL = c, base, base
	return func() { lookupClient, OpenLibraryURL, CoversURL = oldC, oldU, oldCov }
}
