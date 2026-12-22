package api

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/garden"
	"strataos/internal/i18n"
	"strataos/internal/store"
)

// The Plants and garden app: the family's house and garden plants
// (internal/garden) with photos, their care (watering, feeding, repotting)
// and a reminder the day it is due, a journal of the garden, and the
// vegetables each account grows (the sowing and harvest calendar itself is
// built into the interface). Plants are private or shared with people or
// groups, to see them or to look after them too. Kept in <data dir>/garden.
// Every route checks that the caller may read (or change) what it asks
// for; another account's private plant answers "not found".

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.GardenApp.Off {
		out = append(out, "garden")
	}
	return out
}

// gardenStores: the garden of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var gardenStores sync.Map // data dir → *gardenHolder

type gardenHolder struct {
	once sync.Once
	db   *garden.Store
	err  error
}

func (s *Server) gardenDir() string { return filepath.Join(s.dataDir, "garden") }

func (s *Server) gardenDB() (*garden.Store, error) {
	v, _ := gardenStores.LoadOrStore(s.dataDir, &gardenHolder{})
	h := v.(*gardenHolder)
	h.once.Do(func() { h.db, h.err = garden.Open(s.gardenDir()) })
	return h.db, h.err
}

// gardenUsed tells whether the app was ever used on this NAS (its folder
// is made the first time a page opens it).
func (s *Server) gardenUsed() bool {
	_, err := os.Stat(s.gardenDir())
	return err == nil
}

// gardenGroupsOf returns the groups of an account (a variable for tests).
var gardenGroupsOf = accounts.AllGroupNames

// gardenGroups lists the groups plants can be shared with (variable for tests).
var gardenGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// gardenUserGone forgets the plants and journal of a deleted account.
func (s *Server) gardenUserGone(name string) {
	if !s.gardenUsed() {
		return
	}
	if db, err := s.gardenDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	gardenDefaultQuotaMB = 1024
	gardenDefaultPhotoMB = 15
)

func gardenLimits(st *store.State) (quota, photo int64) {
	q, p := st.GardenApp.QuotaMB, st.GardenApp.PhotoMB
	if q <= 0 {
		q = gardenDefaultQuotaMB
	}
	if p <= 0 {
		p = gardenDefaultPhotoMB
	}
	return int64(q) << 20, int64(p) << 20
}

// gardenCtx checks that the app is on and returns the store and the caller.
func (s *Server) gardenCtx(r *http.Request) (*garden.Store, garden.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.GardenApp.Off })
	if off {
		return nil, garden.Who{}, forbidden("The Plants and garden app is turned off by the administrator.")
	}
	db, err := s.gardenDB()
	if err != nil {
		return nil, garden.Who{}, err
	}
	me := userOf(r)
	return db, garden.Who{User: me, Groups: gardenGroupsOf(me)}, nil
}

// gardenQuota checks the space left to the owner of a plant or an entry.
func (s *Server) gardenQuota(db *garden.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = gardenLimits(st) })
		if db.Usage(owner)+add > limit {
			return garden.ErrQuota
		}
		return nil
	}
}

// gardenErr turns the errors of the garden store into API errors.
func gardenErr(err error) error {
	var ve *garden.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Error())
	case errors.Is(err, garden.ErrNotFound):
		return notFound("Not found: it was deleted, or it is not shared with you.")
	case errors.Is(err, garden.ErrReadOnly):
		return forbidden("This plant is shared with you to see only.")
	case errors.Is(err, garden.ErrOwner):
		return forbidden("Only its owner can do this.")
	case errors.Is(err, garden.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This plant was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, garden.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for garden photos on this account: delete some photos, or ask an administrator for more."}
	case errors.Is(err, garden.ErrTooMany):
		return badRequest("Too many plants or journal entries on this account.")
	case errors.Is(err, garden.ErrNotImage):
		return badRequest("This file is not a photo (JPEG, PNG, WebP or GIF).")
	}
	return err
}

// gardenCare is a care of a plant, with its next date.
type gardenCare struct {
	Every   int      `json:"every"`
	Last    string   `json:"last"`
	LastBy  string   `json:"lastBy"`
	Next    string   `json:"next"`
	History []string `json:"history"`
}

// gardenPlant is a plant as the pages see it.
type gardenPlant struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Kind      string            `json:"kind"`
	Place     string            `json:"place"`
	Notes     string            `json:"notes"`
	Water     gardenCare        `json:"water"`
	Feed      gardenCare        `json:"feed"`
	Repot     gardenCare        `json:"repot"`
	NoRemind  bool              `json:"noRemind"`
	Photos    []garden.Photo    `json:"photos"`
	Cover     string            `json:"cover"` // photo id, "" without photo
	Owner     string            `json:"owner"`
	Mine      bool              `json:"mine"`
	Shared    bool              `json:"shared"`
	CanEdit   bool              `json:"canEdit"`
	Share     garden.Share      `json:"share"`
	Due       []garden.CareKind `json:"due"`
	Rev       int               `json:"rev"`
	Updated   time.Time         `json:"updated"`
	UpdatedBy string            `json:"updatedBy"`
}

func gardenCareView(c garden.Care, months bool, now time.Time) gardenCare {
	return gardenCare{Every: c.Every, Last: c.Last, LastBy: c.LastBy, Next: c.Next(months, now), History: nonNil(c.History)}
}

func gardenPlantView(p *garden.Plant, w garden.Who, now time.Time) gardenPlant {
	v := gardenPlant{ID: p.ID, Name: p.Name, Kind: p.Kind, Place: p.Place, Notes: p.Notes,
		Water: gardenCareView(p.Water, false, now), Feed: gardenCareView(p.Feed, false, now), Repot: gardenCareView(p.Repot, true, now),
		NoRemind: p.NoRemind, Photos: nonNil(p.Photos), Owner: p.Owner, Mine: p.Owns(w), Shared: p.Shared(), CanEdit: p.CanEdit(w),
		Due: p.DueCares(now), Rev: p.Rev, Updated: p.Updated, UpdatedBy: p.UpdatedBy}
	if len(p.Photos) > 0 {
		v.Cover = p.Photos[0].ID
	}
	// Who else has it is the owner's business.
	if p.Owns(w) {
		v.Share = p.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// gardenEntry is a journal entry as the pages see it.
type gardenEntry struct {
	ID        string         `json:"id"`
	Date      string         `json:"date"`
	Text      string         `json:"text"`
	Plant     string         `json:"plant"`
	PlantName string         `json:"plantName"`
	Photos    []garden.Photo `json:"photos"`
	Owner     string         `json:"owner"`
	Mine      bool           `json:"mine"`
	CanDelete bool           `json:"canDelete"`
	Share     garden.Share   `json:"share"`
	Updated   time.Time      `json:"updated"`
}

func gardenEntryView(e *garden.Entry, w garden.Who, names map[string]string, owners map[string]string) gardenEntry {
	v := gardenEntry{ID: e.ID, Date: e.Date, Text: e.Text, Plant: e.Plant, PlantName: names[e.Plant], Photos: nonNil(e.Photos),
		Owner: e.Owner, Mine: e.Owner == w.User, CanDelete: e.Owner == w.User || (e.Plant != "" && owners[e.Plant] == w.User), Updated: e.Updated}
	if v.Mine {
		v.Share = e.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// gardenPlantNames maps the plants w sees to their names and owners.
func gardenPlantNames(db *garden.Store, w garden.Who) (names, owners map[string]string) {
	names, owners = map[string]string{}, map[string]string{}
	for _, p := range db.Plants(w) {
		names[p.ID], owners[p.ID] = p.Name, p.Owner
	}
	return
}

// gardenBody limits a JSON body.
func gardenBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, garden.MaxBody)
}

// gardenShare checks a share request: existing accounts and groups.
func (s *Server) gardenShare(r *http.Request) (garden.Share, error) {
	gardenBody(r)
	var req garden.Share
	if err := decode(r, &req); err != nil {
		return req, err
	}
	users, err := s.usersExist(req.Users)
	if err != nil {
		return req, err
	}
	if len(req.Groups) > garden.MaxShare {
		return req, badRequest("too many groups")
	}
	known := gardenGroups()
	for _, g := range req.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
			return req, badRequest("unknown group: " + g)
		}
	}
	return garden.Share{Users: users, Groups: req.Groups, Edit: req.Edit}, nil
}

func gardenShareWho(sh garden.Share) string {
	who := slices.Clone(sh.Users)
	for _, g := range sh.Groups {
		who = append(who, "@"+g)
	}
	return strings.Join(who, ", ")
}

// gardenPhotoRoutes registers the photo routes of plants or entries.
func (s *Server) gardenPhotoRoutes(base string, of garden.Of) {
	// Raw body = the photo.
	s.record("POST "+base+"/{id}/photos", "user")
	s.userRaw("POST "+base+"/{id}/photos", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.gardenCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		owner, err := db.PhotoOwner(who, of, r.PathValue("id"))
		if err != nil {
			writeErr(w, gardenErr(err))
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = gardenLimits(st) })
		if r.ContentLength > max {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("The photo is too large (%d MB at most).", max>>20)})
			return
		}
		ctype, body := gardenSniff(r.Body)
		p, err := db.AddPhoto(who, of, r.PathValue("id"), ctype, body, max, s.gardenQuota(db, owner))
		if err != nil {
			writeErr(w, gardenErr(err))
			return
		}
		writeJSON(w, http.StatusOK, p)
	})

	// ?thumb=1: the small copy (for the lists).
	s.record("GET "+base+"/{id}/photos/{pid}", "user")
	s.userRaw("GET "+base+"/{id}/photos/{pid}", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.gardenCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, p, err := db.OpenPhoto(who, of, r.PathValue("id"), r.PathValue("pid"), r.URL.Query().Get("thumb") == "1")
		if err != nil {
			writeErr(w, gardenErr(err))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		ct := p.Type
		if !garden.PhotoTypes[ct] {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", p.Added, f)
	})

	s.user("DELETE "+base+"/{id}/photos/{pid}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, gardenErr(db.RemovePhoto(w, of, r.PathValue("id"), r.PathValue("pid")))
	})
}

// gardenSniff finds the type of a photo from its first bytes (never from
// what the browser says).
func gardenSniff(r io.Reader) (string, io.Reader) {
	head := make([]byte, 512)
	k, _ := io.ReadFull(r, head)
	ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
	return ctype, io.MultiReader(bytes.NewReader(head[:k]), r)
}

// gardenNow is the clock of the app (a variable for tests).
var gardenNow = time.Now

func (s *Server) gardenRoutes() {
	// The plants the caller sees, the places, the space used and the
	// caller's choices.
	s.user("GET /api/garden", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		now := gardenNow()
		out := []gardenPlant{}
		for _, p := range db.Plants(w) {
			out = append(out, gardenPlantView(&p, w, now))
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = gardenLimits(st) })
		pr := db.GetPrefs(w.User)
		return map[string]any{
			"plants": out, "places": nonNil(db.Places(w)), "today": garden.Today(now),
			"prefs": map[string]any{"veggies": nonNil(pr.Veggies), "noRemind": pr.NoRemind},
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	// Who a plant can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/garden/people", func(r *http.Request) (any, error) {
		if _, _, err := s.gardenCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(gardenGroups())}, nil
	})

	// The caller's choices: the vegetables of their garden, reminders.
	s.user("PUT /api/garden/prefs", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var req struct {
			Veggies  *[]string `json:"veggies"`
			NoRemind *bool     `json:"noRemind"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		pr, err := db.SetPrefs(w.User, req.Veggies, req.NoRemind)
		if err != nil {
			return nil, gardenErr(err)
		}
		return map[string]any{"veggies": nonNil(pr.Veggies), "noRemind": pr.NoRemind}, nil
	})

	s.user("POST /api/garden/plants", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var in garden.PlantInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		now := gardenNow()
		p, err := db.CreatePlant(w, in, now)
		if err != nil {
			return nil, gardenErr(err)
		}
		return gardenPlantView(&p, w, now), nil
	})

	s.user("GET /api/garden/plants/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := db.Plant(w, r.PathValue("id"))
		if err != nil {
			return nil, gardenErr(err)
		}
		return gardenPlantView(&p, w, gardenNow()), nil
	})

	// Saves the changes; rev is the revision they start from (a plant
	// changed meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/garden/plants/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var in struct {
			Rev int `json:"rev"`
			garden.PlantInput
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		now := gardenNow()
		p, err := db.UpdatePlant(w, r.PathValue("id"), in.Rev, in.PlantInput, now)
		if err != nil {
			return nil, gardenErr(err)
		}
		return gardenPlantView(&p, w, now), nil
	})

	s.user("DELETE /api/garden/plants/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := db.Plant(w, r.PathValue("id"))
		if err != nil {
			return nil, gardenErr(err)
		}
		if err := db.DeletePlant(w, p.ID); err != nil {
			return nil, gardenErr(err)
		}
		s.audit(r, "garden", "Deleted the plant "+strconv.Quote(p.Name))
		return nil, nil
	})

	// Records a care done ({"care": "water", "date": ""}: today), or takes
	// back the last one ({"care": "water", "undo": true}).
	s.user("POST /api/garden/plants/{id}/done", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var req struct {
			Care string `json:"care"`
			Date string `json:"date"`
			Undo bool   `json:"undo"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		now := gardenNow()
		var p garden.Plant
		if req.Undo {
			p, err = db.UndoDone(w, r.PathValue("id"), garden.CareKind(req.Care), now)
		} else {
			p, err = db.MarkDone(w, r.PathValue("id"), garden.CareKind(req.Care), req.Date, now)
		}
		if err != nil {
			return nil, gardenErr(err)
		}
		return gardenPlantView(&p, w, now), nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/garden/plants/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		if _, err := db.Plant(w, r.PathValue("id")); err != nil {
			return nil, gardenErr(err)
		}
		sh, err := s.gardenShare(r)
		if err != nil {
			return nil, err
		}
		p, err := db.SharePlant(w, r.PathValue("id"), sh)
		if err != nil {
			return nil, gardenErr(err)
		}
		switch {
		case !p.Shared():
			s.audit(r, "garden", "Plant "+strconv.Quote(p.Name)+" made private")
		case p.Share.Edit:
			s.audit(r, "garden", fmt.Sprintf("Plant %q shared with %s (they look after it too)", p.Name, gardenShareWho(p.Share)))
		default:
			s.audit(r, "garden", fmt.Sprintf("Plant %q shared with %s (to see only)", p.Name, gardenShareWho(p.Share)))
		}
		return gardenPlantView(&p, w, gardenNow()), nil
	})

	s.user("PUT /api/garden/plants/{id}/cover", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		var req struct {
			Photo string `json:"photo"`
		}
		gardenBody(r)
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p, err := db.SetCover(w, r.PathValue("id"), req.Photo)
		if err != nil {
			return nil, gardenErr(err)
		}
		return gardenPlantView(&p, w, gardenNow()), nil
	})

	s.gardenPhotoRoutes("/api/garden/plants", garden.OfPlant)

	// The journal, newest first (?plant=<id>: about that plant).
	s.user("GET /api/garden/journal", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		names, owners := gardenPlantNames(db, w)
		out := []gardenEntry{}
		for _, e := range db.Journal(w, r.URL.Query().Get("plant")) {
			out = append(out, gardenEntryView(&e, w, names, owners))
		}
		return map[string]any{"entries": out}, nil
	})

	s.user("POST /api/garden/journal", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var in garden.EntryInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		e, err := db.CreateEntry(w, in, gardenNow())
		if err != nil {
			return nil, gardenErr(err)
		}
		names, owners := gardenPlantNames(db, w)
		return gardenEntryView(&e, w, names, owners), nil
	})

	s.user("PUT /api/garden/journal/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		gardenBody(r)
		var in garden.EntryInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		e, err := db.UpdateEntry(w, r.PathValue("id"), in, gardenNow())
		if err != nil {
			return nil, gardenErr(err)
		}
		names, owners := gardenPlantNames(db, w)
		return gardenEntryView(&e, w, names, owners), nil
	})

	// Shares an entry about the garden (one about a plant follows the plant).
	s.user("PUT /api/garden/journal/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		if _, err := db.Entry(w, r.PathValue("id")); err != nil {
			return nil, gardenErr(err)
		}
		sh, err := s.gardenShare(r)
		if err != nil {
			return nil, err
		}
		e, err := db.ShareEntry(w, r.PathValue("id"), sh)
		if err != nil {
			return nil, gardenErr(err)
		}
		names, owners := gardenPlantNames(db, w)
		return gardenEntryView(&e, w, names, owners), nil
	})

	s.user("DELETE /api/garden/journal/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.gardenCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, gardenErr(db.DeleteEntry(w, r.PathValue("id")))
	})

	s.gardenPhotoRoutes("/api/garden/journal", garden.OfEntry)

	s.admin("GET /api/garden/settings", func(r *http.Request) (any, error) {
		return s.gardenSettings(), nil
	})

	// Changes the settings: only the fields sent change.
	s.admin("PUT /api/garden/settings", func(r *http.Request) (any, error) {
		var req store.GardenApp
		s.store.Read(func(st *store.State) { req = st.GardenApp })
		gardenBody(r)
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.PhotoMB < 0 || req.PhotoMB > 200 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.GardenApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "garden", "Plants and garden app turned off")
		} else {
			s.audit(r, "garden", "Plants and garden app settings saved")
		}
		return s.gardenSettings(), nil
	})
}

// gardenSettings is the administrator's view of the app.
func (s *Server) gardenSettings() map[string]any {
	var set store.GardenApp
	s.store.Read(func(st *store.State) { set = st.GardenApp })
	plants, entries := 0, 0
	if s.gardenUsed() {
		if db, err := s.gardenDB(); err == nil {
			plants, entries = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = gardenDefaultQuotaMB
	}
	if set.PhotoMB <= 0 {
		set.PhotoMB = gardenDefaultPhotoMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "photoMb": set.PhotoMB, "plants": plants, "entries": entries}
}

/* ---------- Reminders ---------- */

// gardenRemindHour: the reminders of the day leave from this hour on (a NAS
// started later in the day sends them then).
const gardenRemindHour = 9

// gardenLoop sends the reminders of the plants, checked every ten minutes.
func (s *Server) gardenLoop() {
	tick := time.NewTicker(10 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-s.loopStop:
			return
		case <-tick.C:
			s.gardenRemind(time.Now())
		}
	}
}

// gardenRemind sends, once a day, to each account the plants it looks after
// that need care today.
func (s *Server) gardenRemind(now time.Time) []garden.Reminder {
	if now.Hour() < gardenRemindHour || !s.gardenUsed() {
		return nil
	}
	off := false
	var users []string
	s.store.Read(func(st *store.State) {
		off = st.GardenApp.Off
		for _, u := range st.Users {
			if !u.Disabled {
				users = append(users, u.Username)
			}
		}
	})
	if off {
		return nil
	}
	db, err := s.gardenDB()
	if err != nil {
		return nil
	}
	rms := db.Reminders(now, users, gardenGroupsOf)
	for _, rm := range rms {
		s.pushGardenReminder(rm)
	}
	return rms
}

// gardenCareKeys: the server texts of the reminder, per care.
var gardenCareKeys = map[garden.CareKind]string{
	garden.Water: "To water: {0}",
	garden.Feed:  "To feed: {0}",
	garden.Repot: "To repot: {0}",
}

// gardenReminderText is the reminder of rm in lang ("To water: Basil,
// Ficus · To feed: Basil").
func gardenReminderText(lang string, rm garden.Reminder) string {
	var parts []string
	for _, k := range garden.Kinds {
		var names []string
		for _, it := range rm.Items {
			if slices.Contains(it.Cares, k) {
				names = append(names, it.Name)
			}
		}
		if len(names) == 0 {
			continue
		}
		if len(names) > 6 {
			names = append(names[:5], i18n.Key(lang, "{0} more", strconv.Itoa(len(names)-5)))
		}
		parts = append(parts, i18n.Key(lang, gardenCareKeys[k], strings.Join(names, ", ")))
	}
	return strings.Join(parts, " · ")
}

// pushGardenReminder pushes a reminder to every browser and phone of the
// account that receives notifications, in that account's language.
func (s *Server) pushGardenReminder(rm garden.Reminder) {
	var devs []store.MobileDevice
	lang := ""
	s.store.Read(func(st *store.State) {
		lang = st.MessageLang()
		if u := st.User(rm.User); u != nil && !u.Disabled {
			if u.Lang != "" {
				lang = u.Lang
			}
			for _, d := range u.MobileDevices {
				if d.PushURL != "" {
					devs = append(devs, d)
				}
			}
		}
	})
	e := mobileEvent{Time: time.Now(), Level: "info", Subject: i18n.T(lang, "Plants and garden"), Message: gardenReminderText(lang, rm), Kind: "garden", Link: "/garden"}
	for _, d := range devs {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			if err := s.pushDevice(rm.User, d, e); err != nil {
				slog.Info("garden: reminder not pushed", "user", rm.User, "device", d.Name, "err", err)
			}
		}()
	}
}
