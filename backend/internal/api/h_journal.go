package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"strataos/internal/accounts"
	"strataos/internal/journal"
	"strataos/internal/photos"
	"strataos/internal/store"
)

// The Journal app ("Journal et souvenirs"): entries mixing a few words, a
// day, a place and photos of the Photos app (internal/journal), private or
// shared read only with people or groups, kept in <data dir>/journal.
//
// Every route checks that the caller may read the entry (another account's
// private entry answers "not found"); only its author changes it. Photos are
// paths of the photo index: the author must be able to read a photo to add
// it, and a photo is shown, to the author and to the readers, only while the
// author can still read it now (shares and ACLs, checked on each request) —
// the rule of the shared albums.

// journalStores: the entries of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var journalStores sync.Map // data dir → *journalHolder

type journalHolder struct {
	once sync.Once
	db   *journal.Store
	err  error
}

func (s *Server) journalDB() (*journal.Store, error) {
	v, _ := journalStores.LoadOrStore(s.dataDir, &journalHolder{})
	h := v.(*journalHolder)
	h.once.Do(func() { h.db, h.err = journal.Open(filepath.Join(s.dataDir, "journal")) })
	return h.db, h.err
}

// journalGroupsOf returns the groups of an account (a variable for tests).
var journalGroupsOf = accounts.AllGroupNames

// journalGroups lists the groups entries can be shared with (a variable for tests).
var journalGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// journalUserGone forgets the entries of a deleted account.
func (s *Server) journalUserGone(name string) {
	if db, err := s.journalDB(); err == nil {
		db.ForgetUser(name)
	}
}

// journalCtx checks that the app is on and returns the store and the caller.
func (s *Server) journalCtx(r *http.Request) (*journal.Store, journal.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.JournalApp.Off })
	if off {
		return nil, journal.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Journal app is turned off by the administrator."}
	}
	db, err := s.journalDB()
	if err != nil {
		return nil, journal.Who{}, err
	}
	me := userOf(r)
	return db, journal.Who{User: me, Groups: journalGroupsOf(me)}, nil
}

// journalErr turns the errors of the journal store into API errors.
func journalErr(err error) error {
	var ve *journal.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, journal.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, journal.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, journal.ErrTooMany):
		return badRequest("Too many memories on this account.")
	}
	return err
}

func journalBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, journal.MaxText+(journal.MaxPhotos+2)*journal.MaxPath)
}

// journalPhoto is a photo of an entry as the interface shows it.
type journalPhoto struct {
	Path  string  `json:"path"`
	Date  int64   `json:"date,omitempty"`
	Video bool    `json:"video,omitempty"`
	Lat   float64 `json:"lat,omitempty"`
	Lon   float64 `json:"lon,omitempty"`
}

// journalView is an entry for the caller.
type journalView struct {
	ID     string         `json:"id"`
	Owner  string         `json:"owner"`
	Mine   bool           `json:"mine"`
	Title  string         `json:"title"`
	Text   string         `json:"text"`
	Cut    bool           `json:"cut,omitempty"` // text shortened (list)
	Day    string         `json:"day"`
	Place  journal.Place  `json:"place"`
	Photos []journalPhoto `json:"photos"`
	// PhotoCount: photos shown (Photos may hold only the first ones).
	PhotoCount int `json:"photoCount"`
	// Missing: photos the author cannot read any more (moved, deleted,
	// disk away, access closed); only the author is told.
	Missing  int            `json:"missing,omitempty"`
	Shared   bool           `json:"shared"`
	Share    *journal.Share `json:"share,omitempty"` // the author only
	YearsAgo int            `json:"yearsAgo,omitempty"`
	Created  time.Time      `json:"created"`
	Updated  time.Time      `json:"updated"`
}

// journalViewer builds the views of one request: the photo predicate of
// each author is made once (the ACL cache lives in it).
type journalViewer struct {
	s      *Server
	w      journal.Who
	allows map[string]func(string) bool
}

func (s *Server) journalViewer(w journal.Who) *journalViewer {
	return &journalViewer{s: s, w: w, allows: map[string]func(string) bool{}}
}

func (v *journalViewer) allow(owner string) func(string) bool {
	if v.allows[owner] == nil {
		v.allows[owner] = v.s.ownerAllow(owner)
	}
	return v.allows[owner]
}

// visible: the photo is in the index and its author can read it now.
func (v *journalViewer) visible(e *journal.Entry, p string) (photos.Item, bool) {
	it, ok := photos.Default.Get(p)
	if !ok || !v.allow(e.Owner)(p) {
		return photos.Item{}, false
	}
	return it, true
}

// view makes the caller's view; maxPhotos and maxText shorten it for lists (0: all).
func (v *journalViewer) view(e *journal.Entry, maxPhotos, maxText int) journalView {
	out := journalView{ID: e.ID, Owner: e.Owner, Mine: e.Owns(v.w), Title: e.Title, Text: e.Text, Day: e.Day, Place: e.Place,
		Photos: []journalPhoto{}, Shared: e.Shared(), Created: e.Created, Updated: e.Updated}
	if maxText > 0 && utf8.RuneCountInString(out.Text) > maxText {
		out.Text, out.Cut = string([]rune(out.Text)[:maxText])+"…", true
	}
	for _, p := range e.Photos {
		it, ok := v.visible(e, p)
		if !ok {
			out.Missing++
			continue
		}
		out.PhotoCount++
		if maxPhotos <= 0 || len(out.Photos) < maxPhotos {
			out.Photos = append(out.Photos, journalPhoto{Path: p, Date: it.Date, Video: it.Video, Lat: it.Lat, Lon: it.Lon})
		}
	}
	if out.Mine {
		sh := e.Share
		out.Share = &sh
	} else {
		out.Missing = 0
	}
	return out
}

// journalInput is what the editor sends.
type journalInput struct {
	journal.Input
	Share *journal.Share `json:"share"`
}

// checkPhotos keeps the photos the caller may add: indexed, and readable by
// the caller now.
func (s *Server) journalCheckPhotos(r *http.Request, in *journal.Input) error {
	allow := s.aclAllow(r)
	for _, p := range in.Photos {
		if _, ok := photos.Default.Get(p); !ok || !allow(p) {
			return notFound("photo not found: " + filepath.Base(p))
		}
	}
	return nil
}

// journalCheckShare checks the people and groups an entry is shared with:
// a name that does not exist refuses the whole share (a typo must not
// share with a stranger, nor silently with nobody).
func (s *Server) journalCheckShare(sh journal.Share) (journal.Share, error) {
	users, err := s.usersExist(sh.Users)
	if err != nil {
		return journal.Share{}, err
	}
	groups := journalGroups()
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) {
			return journal.Share{}, badRequest("unknown group: " + g)
		}
	}
	return journal.Share{Users: users, Groups: sh.Groups}, nil
}

func (s *Server) journalRoutes() {
	// The entries the caller may read, newest day first.
	// ?q= words, ?from= ?to= days (YYYY-MM-DD), ?who=mine|shared, ?full=1
	// whole texts and every photo (the book).
	s.user("GET /api/journal/entries", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query()
		from, to, who := q.Get("from"), q.Get("to"), q.Get("who")
		if (from != "" && !journal.ValidDay(from)) || (to != "" && !journal.ValidDay(to)) {
			return nil, badRequest("invalid day")
		}
		maxPhotos, maxText := 6, 600
		if q.Get("full") == "1" {
			maxPhotos, maxText = 0, 0
		}
		v := s.journalViewer(w)
		out := []journalView{}
		for _, e := range db.List(w) {
			switch {
			case from != "" && e.Day < from, to != "" && e.Day > to:
				continue
			case who == "mine" && !e.Owns(w), who == "shared" && e.Owns(w):
				continue
			case !journal.Matches(&e, q.Get("q")):
				continue
			}
			out = append(out, v.view(&e, maxPhotos, maxText))
		}
		return map[string]any{"entries": out}, nil
	})

	s.user("POST /api/journal/entries", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		journalBody(r)
		var in journalInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := in.Clean(); err != nil {
			return nil, journalErr(err)
		}
		if err := s.journalCheckPhotos(r, &in.Input); err != nil {
			return nil, err
		}
		var sh journal.Share
		if in.Share != nil {
			if sh, err = s.journalCheckShare(*in.Share); err != nil {
				return nil, err
			}
		}
		e, err := db.Create(w, in.Input, sh)
		if err != nil {
			return nil, journalErr(err)
		}
		return s.journalViewer(w).view(&e, 0, 0), nil
	})

	s.user("GET /api/journal/entries/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		e, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, journalErr(err)
		}
		return s.journalViewer(w).view(&e, 0, 0), nil
	})

	// Saves the author's changes: the photos sent replace the entry's
	// (those the author cannot read any more are not sent back, and go).
	s.user("PUT /api/journal/entries/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		journalBody(r)
		var in journalInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, journalErr(err)
		}
		if !cur.Owns(w) {
			return nil, journalErr(journal.ErrOwner)
		}
		if err := in.Clean(); err != nil {
			return nil, journalErr(err)
		}
		if err := s.journalCheckPhotos(r, &in.Input); err != nil {
			return nil, err
		}
		var sh journal.Share
		if in.Share != nil {
			if sh, err = s.journalCheckShare(*in.Share); err != nil {
				return nil, err
			}
		}
		e, err := db.Update(w, cur.ID, in.Input)
		if err != nil {
			return nil, journalErr(err)
		}
		if in.Share != nil {
			if e, err = db.SetShare(w, cur.ID, sh); err != nil {
				return nil, journalErr(err)
			}
		}
		return s.journalViewer(w).view(&e, 0, 0), nil
	})

	// Who else may read the entry (empty lists: private again).
	s.user("PUT /api/journal/entries/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		var req journal.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		cur, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, journalErr(err)
		}
		if !cur.Owns(w) {
			return nil, journalErr(journal.ErrOwner)
		}
		sh, err := s.journalCheckShare(req)
		if err != nil {
			return nil, err
		}
		e, err := db.SetShare(w, cur.ID, sh)
		if err != nil {
			return nil, journalErr(err)
		}
		return s.journalViewer(w).view(&e, 0, 0), nil
	})

	s.user("DELETE /api/journal/entries/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		if err := db.Delete(w, r.PathValue("id")); err != nil {
			return nil, journalErr(err)
		}
		return nil, nil
	})

	// A photo of an entry, as a thumbnail (size s or l): for its author and
	// its readers, while the author can still read it.
	s.userRaw("GET /api/journal/entries/{id}/photo", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.journalCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		e, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, journalErr(err))
			return
		}
		p := filepath.Clean(r.URL.Query().Get("path"))
		if !slices.Contains(e.Photos, p) {
			writeErr(w, notFound("photo not found"))
			return
		}
		it, ok := s.journalViewer(who).visible(&e, p)
		if !ok {
			writeErr(w, notFound("photo not found"))
			return
		}
		size := r.URL.Query().Get("size")
		if size != "l" {
			size = "s"
		}
		thumb, err := photos.Thumb(r.Context(), it, size)
		if err != nil {
			writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()})
			return
		}
		f, err := os.Open(thumb)
		if err != nil {
			writeErr(w, notFound("thumbnail unavailable"))
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=604800")
		http.ServeContent(w, r, "photo.jpg", time.Unix(it.Mtime, 0), f)
	})

	// "One year ago today": the entries written about this day in earlier
	// years, and the caller's photos taken that day (counts and a few).
	s.user("GET /api/journal/onthisday", func(r *http.Request) (any, error) {
		db, w, err := s.journalCtx(r)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		v := s.journalViewer(w)
		entries := []journalView{}
		for _, e := range db.OnThisDay(w, now) {
			jv := v.view(&e, 6, 600)
			jv.YearsAgo, _ = journal.SameDay(e.Day, now)
			entries = append(entries, jv)
		}
		type photoDay struct {
			Year     int      `json:"year"`
			YearsAgo int      `json:"yearsAgo"`
			Day      string   `json:"day"`
			Count    int      `json:"count"`
			Items    []string `json:"items"`
		}
		days := []photoDay{}
		for _, m := range photos.Memories(photos.Default.List(s.aclAllow(r)), now) {
			d := photoDay{Year: m.Year, YearsAgo: m.YearsAgo, Day: time.Date(m.Year, now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Format(time.DateOnly), Count: m.Count, Items: []string{}}
			for _, it := range m.Items {
				if len(d.Items) == journal.MaxPhotos {
					break
				}
				d.Items = append(d.Items, it.Path)
			}
			days = append(days, d)
		}
		return map[string]any{"today": now.Format(time.DateOnly), "entries": entries, "photos": days}, nil
	})

	// Towns of the offline list: ?q= by name, or ?lat=&lon= the nearest
	// (the place of a photo). Nothing leaves the NAS.
	s.user("GET /api/journal/places", func(r *http.Request) (any, error) {
		if _, _, err := s.journalCtx(r); err != nil {
			return nil, err
		}
		q := r.URL.Query()
		out := []photos.Place{}
		if q.Has("lat") {
			lat, e1 := strconv.ParseFloat(q.Get("lat"), 64)
			lon, e2 := strconv.ParseFloat(q.Get("lon"), 64)
			if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
				return nil, badRequest("invalid position")
			}
			if p, ok := photos.Nearest(lat, lon); ok {
				out = append(out, p)
			}
			return out, nil
		}
		name := q.Get("q")
		if utf8.RuneCountInString(name) > journal.MaxPlace {
			return nil, badRequest("invalid search")
		}
		return photos.SearchPlaces(name, 8), nil
	})

	// The accounts and groups an entry can be shared with.
	s.user("GET /api/journal/people", func(r *http.Request) (any, error) {
		if _, _, err := s.journalCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(journalGroups())}, nil
	})

	s.admin("GET /api/journal/settings", func(r *http.Request) (any, error) {
		return s.journalSettings(), nil
	})

	s.admin("PUT /api/journal/settings", func(r *http.Request) (any, error) {
		var req store.JournalApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.JournalApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "journal", "Journal app turned off")
		} else {
			s.audit(r, "journal", "Journal app turned on")
		}
		return s.journalSettings(), nil
	})
}

// journalSettings is the administrator's view of the app.
func (s *Server) journalSettings() map[string]any {
	var set store.JournalApp
	s.store.Read(func(st *store.State) { set = st.JournalApp })
	count := 0
	if db, err := s.journalDB(); err == nil {
		count = db.Count()
	}
	return map[string]any{"off": set.Off, "count": count}
}
