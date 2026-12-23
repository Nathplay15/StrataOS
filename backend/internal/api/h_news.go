package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/netguard"
	"strataos/internal/news"
	"strataos/internal/store"
)

// The News app: each account follows its own news feeds (internal/news),
// in folders, and may share a feed with people or groups. The NAS fetches
// the feeds in the background through netguard (public addresses only,
// size and time limits); the articles are sanitized before they are kept
// and their pictures are shown through the NAS (signed addresses only, so
// it is no open proxy) or not at all. Every route checks who may see the
// feed; another account's feed answers "not found".

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.NewsApp.Off {
		out = append(out, "news")
	}
	return out
}

type newsHolder struct {
	once sync.Once
	db   *news.Store
	key  []byte
	err  error
	kick chan struct{}
	mu   sync.Mutex
	// refreshed: when each account last asked to fetch its feeds now.
	refreshed map[string]time.Time
}

// newsStores: the feeds of each data folder, opened once.
var newsStores sync.Map // data dir → *newsHolder

func (s *Server) newsHolder() *newsHolder {
	v, _ := newsStores.LoadOrStore(s.dataDir, &newsHolder{kick: make(chan struct{}, 1), refreshed: map[string]time.Time{}})
	h := v.(*newsHolder)
	h.once.Do(func() {
		dir := filepath.Join(s.dataDir, "news")
		h.db, h.err = news.Open(dir)
		if h.err == nil {
			h.key, h.err = newsKey(filepath.Join(dir, "image.key"))
		}
	})
	return h
}

func (s *Server) newsDB() (*news.Store, error) {
	h := s.newsHolder()
	return h.db, h.err
}

// newsKey reads (or makes) the key that signs the picture addresses.
func newsKey(path string) ([]byte, error) {
	if b, err := os.ReadFile(path); err == nil && len(b) == 32 {
		return b, nil
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	return b, os.WriteFile(path, b, 0o600)
}

// newsKick asks the background loop to fetch the feeds due now.
func (s *Server) newsKick() {
	select {
	case s.newsHolder().kick <- struct{}{}:
	default:
	}
}

// newsGroupsOf returns the groups of an account (a variable for tests).
var newsGroupsOf = accounts.AllGroupNames

// newsGroups lists the groups feeds can be shared with (variable for tests).
var newsGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// newsClient reaches public addresses only (netguard), never a proxy.
var newsClient = netguard.Client(netguard.Options{Timeout: 25 * time.Second, MaxRedirects: 4})

// newsFetcher fetches the feeds (replaced in tests: no network).
var newsFetcher = func() *news.Fetcher {
	return &news.Fetcher{Client: newsClient, Blocked: func(err error) bool { return errors.Is(err, netguard.ErrBlocked) }}
}

// newsImageHTTP fetches a picture for the proxy (replaced in tests).
var newsImageHTTP = func(ctx context.Context, raw string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "StrataOS-News/1.0")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif;q=0.9")
	return newsClient.Do(req)
}

// newsAdds limits the feeds being added at once (each fetches a page),
// newsImages the pictures being fetched at once.
var (
	newsAdds   = make(chan struct{}, 3)
	newsImages = make(chan struct{}, 8)
)

const (
	newsDefaultInterval  = 60
	newsMinInterval      = 15
	newsDefaultRetention = 30
	newsDefaultMaxFeeds  = 200
	newsImageMax         = 8 << 20
)

type newsLimits struct {
	interval  time.Duration
	retention time.Duration
	maxFeeds  int
	noImages  bool
	off       bool
}

func (s *Server) newsLimits() newsLimits {
	var set store.NewsApp
	s.store.Read(func(st *store.State) { set = st.NewsApp })
	l := newsLimits{interval: time.Duration(set.IntervalMin) * time.Minute, retention: time.Duration(set.RetentionDays) * 24 * time.Hour,
		maxFeeds: set.MaxFeeds, noImages: set.NoImages, off: set.Off}
	if set.IntervalMin <= 0 {
		l.interval = newsDefaultInterval * time.Minute
	}
	l.interval = max(l.interval, newsMinInterval*time.Minute)
	if set.RetentionDays <= 0 {
		l.retention = newsDefaultRetention * 24 * time.Hour
	}
	if set.MaxFeeds <= 0 || set.MaxFeeds > news.MaxFeeds {
		l.maxFeeds = newsDefaultMaxFeeds
	}
	return l
}

// newsCtx checks that the app is on and returns the store and the caller.
func (s *Server) newsCtx(r *http.Request) (*news.Store, news.Who, error) {
	if s.newsLimits().off {
		return nil, news.Who{}, forbidden("The News app is turned off by the administrator.")
	}
	db, err := s.newsDB()
	if err != nil {
		return nil, news.Who{}, err
	}
	me := userOf(r)
	return db, news.Who{User: me, Groups: newsGroupsOf(me)}, nil
}

// newsErr turns the errors of the news store into API errors.
func newsErr(err error) error {
	var ve *news.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case news.IsPeople(err):
		return badRequest(err.Error())
	case errors.Is(err, news.ErrNotFound):
		return notFound("feed not found")
	case errors.Is(err, news.ErrNoItem):
		return notFound("article not found")
	case errors.Is(err, news.ErrOwner):
		return forbidden("Only the person who added this feed can do this.")
	case errors.Is(err, news.ErrExists):
		return &Error{Status: http.StatusConflict, Msg: "You already follow this feed."}
	case errors.Is(err, news.ErrTooMany):
		return badRequest("You follow the most feeds allowed: remove some first.")
	}
	return err
}

// newsSign signs a picture address for the proxy.
func newsSign(key []byte, u string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(u))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:18])
}

// newsImageFunc shows the pictures through the NAS, or not at all.
func (s *Server) newsImageFunc(user string) news.ImageFunc {
	db, err := s.newsDB()
	if err != nil || s.newsLimits().noImages || db.Prefs(user).NoImages {
		return func(string) string { return "" }
	}
	key := s.newsHolder().key
	return func(abs string) string {
		if len(abs) > 2000 {
			return ""
		}
		return "/api/news/img?u=" + url.QueryEscape(abs) + "&s=" + newsSign(key, abs)
	}
}

// newsItems shows a list of articles: their pictures through the proxy.
func newsItems(list []news.ItemView, img news.ImageFunc) []news.ItemView {
	for i := range list {
		if list[i].Image != "" {
			list[i].Image = img(list[i].Image)
		}
	}
	return nonNil(list)
}

// newsResolve finds and reads the feed of an address someone typed.
func (s *Server) newsResolve(ctx context.Context, raw string) (string, *news.Feed, error) {
	u, err := news.CheckURL(raw)
	if err != nil {
		return "", nil, err
	}
	pu, _ := url.Parse(u)
	if netguard.CheckURL(pu, false) != nil {
		return "", nil, badRequest(news.ErrPrivate)
	}
	select {
	case newsAdds <- struct{}{}:
		defer func() { <-newsAdds }()
	default:
		return "", nil, &Error{Status: http.StatusTooManyRequests, Msg: "Other feeds are being added: try again in a moment."}
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	return newsFetcher().Resolve(ctx, u)
}

// newsFetchOne fetches a source now and saves what it holds.
func (s *Server) newsFetchOne(ctx context.Context, db *news.Store, d news.Due, l newsLimits) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	r := newsFetcher().Fetch(ctx, d, l.interval, d.Failures)
	_ = db.Record(d.ID, r, l.retention)
}

// newsTick fetches the feeds that are due (a few at a time).
func (s *Server) newsTick(ctx context.Context) {
	l := s.newsLimits()
	if l.off {
		return
	}
	db, err := s.newsDB()
	if err != nil {
		return
	}
	due := db.Due(time.Now(), 40)
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, d := range due {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			s.newsFetchOne(ctx, db, d, l)
		}()
	}
	wg.Wait()
}

// newsLoop fetches the due feeds every minute (at once after a kick) and
// forgets old read marks every few hours.
func (s *Server) newsLoop() {
	h := s.newsHolder()
	lastPrune := time.Now()
	for {
		select {
		case <-time.After(time.Minute):
		case <-h.kick:
		case <-s.loopStop:
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-s.loopStop:
				cancel()
			case <-ctx.Done():
			}
		}()
		s.newsTick(ctx)
		if time.Since(lastPrune) > 6*time.Hour {
			lastPrune = time.Now()
			if db, err := s.newsDB(); err == nil {
				db.Prune()
			}
		}
		cancel()
	}
}

// newsUserGone forgets the feeds of a deleted account.
func (s *Server) newsUserGone(name string) {
	if db, err := s.newsDB(); err == nil {
		db.ForgetUser(name)
	}
}

func newsBool(v string) bool { return v == "1" || v == "true" }

func (s *Server) newsRoutes() {
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		s.newsLoop()
	}()

	// The feeds of the caller (own, then shared with them), folders, choices.
	s.user("GET /api/news", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		l := s.newsLimits()
		return map[string]any{
			"feeds": db.Feeds(w), "folders": db.Folders(w), "prefs": db.Prefs(w.User),
			"images": !l.noImages, "maxFeeds": l.maxFeeds, "intervalMin": int(l.interval / time.Minute),
		}, nil
	})

	// Follows a feed: the address of the feed or of a site announcing one.
	s.user("POST /api/news/feeds", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var in news.FeedInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		l := s.newsLimits()
		if db.Owned(w.User) >= l.maxFeeds {
			return nil, newsErr(news.ErrTooMany)
		}
		final, feed, err := s.newsResolve(r.Context(), in.URL)
		if err != nil {
			return nil, newsErr(err)
		}
		in.URL = final
		fv, _, err := db.Add(w, in, l.maxFeeds)
		if err != nil {
			return nil, newsErr(err)
		}
		_ = db.Record(fv.Source, news.Result{Feed: feed, Final: final, Next: l.interval}, l.retention)
		pu, _ := url.Parse(final)
		s.audit(r, "news", "Follows the news feed of "+pu.Hostname())
		return db.Feed(w, fv.ID)
	})

	s.user("PUT /api/news/feeds/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Title  *string `json:"title"`
			Folder *string `json:"folder"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		fv, err := db.Update(w, r.PathValue("id"), req.Title, req.Folder)
		return fv, newsErr(err)
	})

	s.user("DELETE /api/news/feeds/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		fv, err := db.Feed(w, r.PathValue("id"))
		if err != nil {
			return nil, newsErr(err)
		}
		if err := db.Remove(w, fv.ID); err != nil {
			return nil, newsErr(err)
		}
		s.audit(r, "news", "Stopped following the news feed "+strconv.Quote(fv.Title))
		return nil, nil
	})

	// Shares a feed with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/news/feeds/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var req news.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Feed(w, r.PathValue("id")); err != nil {
			return nil, newsErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > news.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := newsGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		fv, err := db.SetShare(w, r.PathValue("id"), news.Share{Users: users, Groups: req.Groups})
		if err != nil {
			return nil, newsErr(err)
		}
		who := slices.Clone(fv.Share.Users)
		for _, g := range fv.Share.Groups {
			who = append(who, "@"+g)
		}
		if len(who) == 0 {
			s.audit(r, "news", "News feed "+strconv.Quote(fv.Title)+" made private")
		} else {
			s.audit(r, "news", fmt.Sprintf("News feed %q shared with %s", fv.Title, strings.Join(who, ", ")))
		}
		return fv, nil
	})

	// Fetches one feed, or all the caller's feeds, now (at most every 2 minutes).
	refresh := func(r *http.Request, feed string) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var list []news.Due
		if feed != "" {
			d, err := db.Source(w, feed)
			if err != nil {
				return nil, newsErr(err)
			}
			list = []news.Due{d}
		} else {
			h := s.newsHolder()
			h.mu.Lock()
			last := h.refreshed[w.User]
			if time.Since(last) < time.Minute {
				h.mu.Unlock()
				return map[string]int{"fetched": 0}, nil
			}
			h.refreshed[w.User] = time.Now()
			h.mu.Unlock()
			list = db.SourcesOf(w)
		}
		l := s.newsLimits()
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		sem := make(chan struct{}, 4)
		var wg sync.WaitGroup
		n := 0
		for _, d := range list {
			if time.Since(d.Checked) < 2*time.Minute {
				continue
			}
			n++
			sem <- struct{}{}
			wg.Add(1)
			go func() {
				defer func() { <-sem; wg.Done() }()
				s.newsFetchOne(ctx, db, d, l)
			}()
		}
		wg.Wait()
		return map[string]int{"fetched": n}, nil
	}
	s.user("POST /api/news/refresh", func(r *http.Request) (any, error) { return refresh(r, "") })
	s.user("POST /api/news/feeds/{id}/refresh", func(r *http.Request) (any, error) { return refresh(r, r.PathValue("id")) })

	// The articles: ?feed= &folder= &unread=1 &starred=1 &q= &offset= &limit=
	s.user("GET /api/news/items", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		list, total := db.Items(w, news.Query{Feed: q.Get("feed"), Folder: q.Get("folder"), Unread: newsBool(q.Get("unread")),
			Starred: newsBool(q.Get("starred")), Search: q.Get("q"), Offset: qInt(r, "offset", 0), Limit: qInt(r, "limit", 50)})
		return map[string]any{"items": newsItems(list, s.newsImageFunc(w.User)), "total": total}, nil
	})

	// An article with its text (sanitized again, pictures through the NAS).
	s.user("GET /api/news/items/{source}/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.Item(w, r.PathValue("source"), r.PathValue("id"))
		if err != nil {
			return nil, newsErr(err)
		}
		img := s.newsImageFunc(w.User)
		it.Content, _ = news.Sanitize(it.Content, nil, img)
		if it.Image != "" {
			it.Image = img(it.Image)
		}
		return it, nil
	})

	// Marks an article read or unread, starred or not.
	s.user("PUT /api/news/items/{source}/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Read    *bool `json:"read"`
			Starred *bool `json:"starred"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		src, id := r.PathValue("source"), r.PathValue("id")
		if _, err := db.Item(w, src, id); err != nil {
			return nil, newsErr(err)
		}
		if req.Starred != nil {
			if err := db.Star(w, src, id, *req.Starred); err != nil {
				return nil, newsErr(err)
			}
		}
		if req.Read != nil {
			if err := db.MarkRead(w, []news.Ref{{Source: src, ID: id}}, *req.Read); err != nil {
				return nil, newsErr(err)
			}
		}
		return nil, nil
	})

	// Marks many articles read: a list, or a whole feed, folder or everything.
	s.user("POST /api/news/read", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Items  []news.Ref `json:"items"`
			Read   *bool      `json:"read"`
			Feed   string     `json:"feed"`
			Folder string     `json:"folder"`
			Before time.Time  `json:"before"`
			All    bool       `json:"all"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Items) > 0 {
			read := req.Read == nil || *req.Read
			return map[string]int{"marked": len(req.Items)}, newsErr(db.MarkRead(w, req.Items, read))
		}
		if req.Feed == "" && req.Folder == "" && !req.All {
			return nil, badRequest("say which articles to mark read")
		}
		if req.Feed != "" {
			if _, err := db.Feed(w, req.Feed); err != nil {
				return nil, newsErr(err)
			}
		}
		n, err := db.MarkAllRead(w, req.Feed, req.Folder, req.Before)
		return map[string]int{"marked": n}, newsErr(err)
	})

	s.user("GET /api/news/prefs", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		return db.Prefs(w.User), nil
	})

	s.user("PUT /api/news/prefs", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		p := db.Prefs(w.User)
		if err := decode(r, &p); err != nil {
			return nil, err
		}
		return p, db.SetPrefs(w.User, p)
	})

	// Who a feed can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/news/people", func(r *http.Request) (any, error) {
		if _, _, err := s.newsCtx(r); err != nil {
			return nil, err
		}
		me := userOf(r)
		users := []string{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if u.Username != me && !u.Disabled {
					users = append(users, u.Username)
				}
			}
		})
		slices.Sort(users)
		return map[string][]string{"users": users, "groups": nonNil(newsGroups())}, nil
	})

	// The latest unread headlines, for the TV (read only).
	s.user("GET /api/news/tv", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		list, total := db.Items(w, news.Query{Unread: true, Limit: max(1, min(qInt(r, "limit", 12), 30))})
		return map[string]any{"items": newsItems(list, s.newsImageFunc(w.User)), "unread": total}, nil
	})

	// The caller's feeds as an OPML file (for another news reader).
	s.record("GET /api/news/opml", "user")
	s.userRaw("GET /api/news/opml", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.newsCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		body := news.WriteOPML("StrataOS News – "+who.User, db.OPML(who), time.Now())
		name := "news-" + news.SafeFileName(who.User) + ".opml"
		h := w.Header()
		h.Set("Content-Type", "text/x-opml; charset=utf-8")
		h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write(body)
	})

	// Follows the feeds of an OPML file (raw body). The feeds are fetched in
	// the background; those already followed are left.
	s.user("POST /api/news/opml", func(r *http.Request) (any, error) {
		db, w, err := s.newsCtx(r)
		if err != nil {
			return nil, err
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, news.MaxOPML+1))
		if err != nil {
			return nil, badRequest("The file could not be read.")
		}
		l := s.newsLimits()
		left := l.maxFeeds - db.Owned(w.User)
		if left <= 0 {
			return nil, newsErr(news.ErrTooMany)
		}
		list, err := news.ParseOPML(body, 2000)
		if err != nil {
			return nil, badRequest("This file is not a list of feeds (OPML).")
		}
		added, known, refused, over := 0, 0, 0, 0
		for _, f := range list {
			u, err := url.Parse(f.URL)
			if err != nil || netguard.CheckURL(u, false) != nil {
				refused++
				continue
			}
			if added >= left {
				over++
				continue
			}
			title := news.Clip(news.CleanText(f.Title), news.MaxTitle)
			folder := news.Clip(news.CleanText(f.Folder), news.MaxFolder)
			_, _, err = db.Add(w, news.FeedInput{URL: f.URL, Title: title, Folder: folder}, l.maxFeeds)
			switch {
			case err == nil:
				added++
			case errors.Is(err, news.ErrExists):
				known++
			default:
				refused++
			}
		}
		if added > 0 {
			s.newsKick()
			s.audit(r, "news", fmt.Sprintf("Imported %d news feeds (OPML)", added))
		}
		return map[string]int{"found": len(list), "added": added, "known": known, "refused": refused, "over": over}, nil
	})

	// A picture of an article, fetched by the NAS (only addresses signed by
	// the NAS itself: no open proxy). Only images, never SVG; sandboxed.
	s.record("GET /api/news/img", "user")
	s.userRaw("GET /api/news/img", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.newsCtx(r); err != nil {
			writeErr(w, err)
			return
		}
		if s.newsLimits().noImages {
			writeErr(w, forbidden("Pictures of the articles are turned off by the administrator."))
			return
		}
		raw, sig := r.URL.Query().Get("u"), r.URL.Query().Get("s")
		if raw == "" || !hmac.Equal([]byte(sig), []byte(newsSign(s.newsHolder().key, raw))) {
			writeErr(w, notFound("picture not found"))
			return
		}
		u, err := url.Parse(raw)
		if err != nil || netguard.CheckURL(u, false) != nil {
			writeErr(w, notFound("picture not found"))
			return
		}
		select {
		case newsImages <- struct{}{}:
			defer func() { <-newsImages }()
		case <-time.After(10 * time.Second):
			writeErr(w, &Error{Status: http.StatusServiceUnavailable, Msg: "busy"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		resp, err := newsImageHTTP(ctx, u.String())
		if err != nil {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: "The picture could not be fetched."})
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength > newsImageMax {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: "The picture could not be fetched."})
			return
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, newsImageMax+1))
		if err != nil || len(body) > newsImageMax {
			writeErr(w, &Error{Status: http.StatusBadGateway, Msg: "The picture could not be fetched."})
			return
		}
		ctype := newsImageType(body)
		if ctype == "" {
			writeErr(w, &Error{Status: http.StatusUnsupportedMediaType, Msg: "not a picture"})
			return
		}
		h := w.Header()
		h.Set("Content-Type", ctype)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		h.Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = w.Write(body)
	})

	s.admin("GET /api/news/settings", func(r *http.Request) (any, error) {
		return s.newsSettings(), nil
	})

	// Changes the settings: only the fields sent change.
	s.admin("PUT /api/news/settings", func(r *http.Request) (any, error) {
		var req store.NewsApp
		s.store.Read(func(st *store.State) { req = st.NewsApp })
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.IntervalMin < 0 || (req.IntervalMin > 0 && req.IntervalMin < newsMinInterval) || req.IntervalMin > 7*24*60 ||
			req.RetentionDays < 0 || req.RetentionDays > 3650 || req.MaxFeeds < 0 || req.MaxFeeds > news.MaxFeeds {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.NewsApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "news", "News app turned off")
		} else {
			s.audit(r, "news", "News app settings saved")
		}
		return s.newsSettings(), nil
	})
}

// newsImageType finds the type of a picture from its first bytes (never
// from what the site says); "" when it is not a picture shown safely.
func newsImageType(b []byte) string {
	head := b[:min(len(b), 512)]
	ct, _, _ := strings.Cut(http.DetectContentType(head), ";")
	switch ct {
	case "image/jpeg", "image/png", "image/gif", "image/webp", "image/bmp", "image/x-icon", "image/vnd.microsoft.icon":
		return ct
	}
	if len(b) > 12 && bytes.Equal(b[4:8], []byte("ftyp")) && (bytes.Equal(b[8:12], []byte("avif")) || bytes.Equal(b[8:12], []byte("avis"))) {
		return "image/avif"
	}
	return ""
}

// newsSettings is the administrator's view of the app.
func (s *Server) newsSettings() map[string]any {
	var set store.NewsApp
	s.store.Read(func(st *store.State) { set = st.NewsApp })
	l := s.newsLimits()
	counts := news.Counts{}
	if db, err := s.newsDB(); err == nil {
		counts = db.Stats()
	}
	return map[string]any{"off": set.Off, "intervalMin": int(l.interval / time.Minute), "retentionDays": int(l.retention / (24 * time.Hour)),
		"maxFeeds": l.maxFeeds, "noImages": set.NoImages, "count": counts.Feeds, "sources": counts.Sources, "items": counts.Items, "failing": counts.Failing}
}
