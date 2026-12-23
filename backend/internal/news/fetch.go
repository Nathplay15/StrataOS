package news

import (
	"context"
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Fetching: the HTTP client is given by the caller (the NAS uses netguard:
// only public addresses, redirects checked, no proxy). Every answer is read
// up to MaxBody; a slow site is cut by the client's timeout.

// MaxBody is the largest feed (or page) read.
const MaxBody = 5 << 20

// Errors said to people (the interface translates them; keep in step with
// frontend/src/i18n/server.ts).
const (
	ErrUnreachable = "The site cannot be reached."
	ErrGone        = "The site no longer has this feed (page not found)."
	ErrRefused     = "The site refused to give the feed."
	ErrNotAFeed    = "The site sent something that is not a news feed."
	ErrTooLarge    = "The feed is too large."
	ErrPrivate     = "Only public sites can be followed."
	ErrSlowDown    = "The site asks to wait before fetching again."
)

// Fetcher fetches feeds.
type Fetcher struct {
	Client *http.Client
	// Blocked tells whether an error means the address is not public.
	Blocked func(error) bool
}

// PeopleError is a fetch failure said for people.
type PeopleError struct{ Msg string }

func (e *PeopleError) Error() string { return e.Msg }

func perr(msg string) error { return &PeopleError{Msg: msg} }

// answer is what a site answered.
type answer struct {
	body        []byte
	final       string
	ctype       string
	etag, lm    string
	notModified bool
	retryAfter  time.Duration
	status      int
}

func (f *Fetcher) get(ctx context.Context, raw, etag, lm string) (*answer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, perr(ErrUnreachable)
	}
	req.Header.Set("User-Agent", "StrataOS-News/1.0 (+feed reader of a home NAS)")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/feed+json, application/xml;q=0.9, text/xml;q=0.9, text/html;q=0.7, */*;q=0.5")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lm != "" {
		req.Header.Set("If-Modified-Since", lm)
	}
	resp, err := f.Client.Do(req)
	if err != nil {
		if f.Blocked != nil && f.Blocked(err) {
			return nil, perr(ErrPrivate)
		}
		return nil, perr(ErrUnreachable)
	}
	defer resp.Body.Close()
	a := &answer{status: resp.StatusCode, final: raw, etag: resp.Header.Get("ETag"), lm: resp.Header.Get("Last-Modified")}
	if resp.Request != nil && resp.Request.URL != nil {
		a.final = resp.Request.URL.String()
	}
	if len(a.etag) > 200 {
		a.etag = ""
	}
	if len(a.lm) > 100 {
		a.lm = ""
	}
	switch {
	case resp.StatusCode == http.StatusNotModified:
		a.notModified = true
		return a, nil
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable:
		if s, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && s > 0 {
			a.retryAfter = time.Duration(min(s, 86400)) * time.Second
		}
		return a, perr(ErrSlowDown)
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return a, perr(ErrGone)
	case resp.StatusCode != http.StatusOK:
		return a, perr(ErrRefused)
	}
	if resp.ContentLength > MaxBody {
		return a, perr(ErrTooLarge)
	}
	a.ctype, _, _ = mime.ParseMediaType(resp.Header.Get("Content-Type"))
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBody+1))
	if err != nil {
		return a, perr(ErrUnreachable)
	}
	if len(body) > MaxBody {
		return a, perr(ErrTooLarge)
	}
	a.body = body
	return a, nil
}

// Fetch reads a source. interval is the normal time until the next fetch;
// failures, the failures in a row so far (the wait doubles with each, up to
// a day).
func (f *Fetcher) Fetch(ctx context.Context, d Due, interval time.Duration, failures int) Result {
	a, err := f.get(ctx, d.URL, d.ETag, d.LastModified)
	if err != nil {
		wait := interval
		for i := 0; i <= failures && wait < 24*time.Hour; i++ {
			wait *= 2
		}
		if a != nil && a.retryAfter > wait {
			wait = a.retryAfter
		}
		return Result{Err: err.Error(), Next: min(wait, 24*time.Hour), ETag: d.ETag, LastModified: d.LastModified}
	}
	if a.notModified {
		return Result{Next: interval, ETag: d.ETag, LastModified: d.LastModified}
	}
	base, _ := url.Parse(a.final)
	feed, parseErr := Parse(a.body, base)
	if parseErr != nil {
		return Result{Err: ErrNotAFeed, Next: interval * 2}
	}
	return Result{Feed: feed, Final: a.final, ETag: a.etag, LastModified: a.lm, Next: interval}
}

// Resolve finds the feed of an address someone typed: the feed itself, or
// the first feed a web page announces. It returns the feed's address and
// what it holds now.
func (f *Fetcher) Resolve(ctx context.Context, raw string) (string, *Feed, error) {
	a, err := f.get(ctx, raw, "", "")
	if err != nil {
		return "", nil, err
	}
	base, _ := url.Parse(a.final)
	if feed, err := Parse(a.body, base); err == nil {
		return a.final, feed, nil
	}
	if !LooksLikeHTML(a.body) && a.ctype != "text/html" {
		return "", nil, perr(ErrNotAFeed)
	}
	for _, cand := range Discover(a.body, base) {
		b, err := f.get(ctx, cand, "", "")
		if err != nil {
			continue
		}
		cb, _ := url.Parse(b.final)
		if feed, err := Parse(b.body, cb); err == nil {
			return b.final, feed, nil
		}
	}
	return "", nil, perr(ErrNoFeedOnPage)
}

// ErrNoFeedOnPage: a web page without a feed.
const ErrNoFeedOnPage = "No news feed found at this address. Look for an \"RSS\" link on the site and paste its address."

// IsPeople tells whether err is a fetch failure said for people.
func IsPeople(err error) bool {
	var pe *PeopleError
	return errors.As(err, &pe)
}
