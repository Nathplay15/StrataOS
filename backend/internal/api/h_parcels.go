package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/i18n"
	"strataos/internal/parcels"
	"strataos/internal/store"
)

// The Parcels app ("Suivi des colis"): tracking numbers with their carrier,
// status and events (internal/parcels), private or shared read only with
// people or groups, kept in <data dir>/parcels.
//
// Every route checks that the caller may read the parcel (another account's
// private parcel answers "not found"); only its owner changes it. The NAS
// fetches the status only from carriers with a public tracking service that
// needs no account (parcels.Carriers), gently: one request at a time per
// carrier, longer waits after failures, a pause when the carrier asks for
// one. An administrator can turn the app off, or keep it and stop every
// request to the carriers (statuses set by hand only).

// parcelStores: the parcels of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var parcelStores sync.Map // data dir → *parcelHolder

type parcelHolder struct {
	once sync.Once
	db   *parcels.Store
	err  error
}

func (s *Server) parcelsDir() string { return filepath.Join(s.dataDir, "parcels") }

func (s *Server) parcelsDB() (*parcels.Store, error) {
	v, _ := parcelStores.LoadOrStore(s.dataDir, &parcelHolder{})
	h := v.(*parcelHolder)
	h.once.Do(func() { h.db, h.err = parcels.Open(s.parcelsDir()) })
	return h.db, h.err
}

// parcelPacer spaces the requests to the carriers (one for the process).
var parcelPacer = parcels.NewPacer()

// parcelsGroupsOf returns the groups of an account (a variable for tests).
var parcelsGroupsOf = accounts.AllGroupNames

// parcelsGroups lists the groups parcels can be shared with (a variable for tests).
var parcelsGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// parcelsUserGone forgets the parcels of a deleted account.
func (s *Server) parcelsUserGone(name string) {
	if _, err := os.Stat(s.parcelsDir()); err != nil {
		return
	}
	if db, err := s.parcelsDB(); err == nil {
		db.ForgetUser(name)
	}
}

func (s *Server) parcelsSettingsNow() store.ParcelsApp {
	var set store.ParcelsApp
	s.store.Read(func(st *store.State) { set = st.ParcelsApp })
	return set
}

// parcelsCtx checks that the app is on and returns the store and the caller.
func (s *Server) parcelsCtx(r *http.Request) (*parcels.Store, parcels.Who, error) {
	if s.parcelsSettingsNow().Off {
		return nil, parcels.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Parcels app is turned off by the administrator."}
	}
	db, err := s.parcelsDB()
	if err != nil {
		return nil, parcels.Who{}, err
	}
	me := userOf(r)
	return db, parcels.Who{User: me, Groups: parcelsGroupsOf(me)}, nil
}

// parcelsErr turns the errors of the parcels store into API errors.
func parcelsErr(err error) error {
	var ve *parcels.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, parcels.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, parcels.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, parcels.ErrTooMany):
		return badRequest("Too many parcels on this account.")
	case errors.Is(err, parcels.ErrDuplicate):
		return &Error{Status: http.StatusConflict, Msg: "This parcel is already followed."}
	}
	return err
}

func parcelsBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
}

// parcelView is a parcel for the caller.
type parcelView struct {
	ID          string          `json:"id"`
	Owner       string          `json:"owner"`
	Mine        bool            `json:"mine"`
	Number      string          `json:"number"`
	Carrier     string          `json:"carrier"`
	CarrierName string          `json:"carrierName"`
	Label       string          `json:"label"`
	Link        string          `json:"link"` // tracking page ("" when none)
	Status      parcels.Status  `json:"status"`
	Manual      bool            `json:"manual"`
	Note        string          `json:"note"`
	Events      []parcels.Event `json:"events"`
	// Auto: the NAS checks this parcel by itself.
	Auto bool `json:"auto"`
	// LastCheck, NextCheck, CheckError: the automatic checks.
	LastCheck  *time.Time     `json:"lastCheck,omitempty"`
	NextCheck  *time.Time     `json:"nextCheck,omitempty"`
	CheckError string         `json:"checkError,omitempty"`
	CanRefresh bool           `json:"canRefresh"`
	Archived   bool           `json:"archived"`
	Shared     bool           `json:"shared"`
	Share      *parcels.Share `json:"share,omitempty"` // the owner only
	Created    time.Time      `json:"created"`
	Updated    time.Time      `json:"updated"`
	Delivered  *time.Time     `json:"delivered,omitempty"`
}

func tptr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (s *Server) parcelView(p *parcels.Parcel, w parcels.Who, fetch bool) parcelView {
	c, _ := parcels.CarrierByID(p.Carrier)
	auto := fetch && p.Auto()
	now := time.Now()
	v := parcelView{ID: p.ID, Owner: p.Owner, Mine: p.Owns(w), Number: p.Number, Carrier: p.Carrier, CarrierName: c.Name,
		Label: p.Label, Link: p.TrackingLink(), Status: p.Status, Manual: p.Manual, Note: p.Note, Events: p.Events,
		Auto: auto, Archived: p.Archived, Shared: p.Shared(), Created: p.Created, Updated: p.Updated, Delivered: tptr(p.DeliveredAt)}
	if v.Events == nil {
		v.Events = []parcels.Event{}
	}
	if auto {
		v.LastCheck, v.CheckError = tptr(p.Check.Last), p.Check.Err
		if !p.Status.Done() && !p.Archived && now.Sub(p.Created) < parcels.StopAfter {
			v.NextCheck = tptr(p.Check.Next)
		}
		v.CanRefresh = v.Mine && p.CanRefresh(now)
	}
	if v.Mine {
		sh := p.Share
		v.Share = &sh
	}
	return v
}

// parcelsCheckShare checks the people and groups a parcel is shared with: a
// name that does not exist refuses the whole share.
func (s *Server) parcelsCheckShare(sh parcels.Share) (parcels.Share, error) {
	users, err := s.usersExist(sh.Users)
	if err != nil {
		return parcels.Share{}, err
	}
	groups := parcelsGroups()
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) {
			return parcels.Share{}, badRequest("unknown group: " + g)
		}
	}
	return parcels.Share{Users: users, Groups: sh.Groups}, nil
}

// parcelInput is what the editor sends.
type parcelInput struct {
	parcels.Input
	Share    *parcels.Share `json:"share"`
	Archived bool           `json:"archived"`
}

// parcelsLang is the language of the carriers' labels: French when the NAS
// speaks French, English otherwise.
func (s *Server) parcelsLang() string {
	lang := "en"
	s.store.Read(func(st *store.State) { lang = st.MessageLang() })
	if lang == "fr" {
		return "fr"
	}
	return "en"
}

// parcelsCheck asks the carrier about one parcel now (pacing included) and
// records the answer; it tells the people of the parcel when it changed in
// a way worth a notification.
func (s *Server) parcelsCheck(ctx context.Context, db *parcels.Store, p parcels.Parcel) {
	f := parcels.Fetchers[p.Carrier]
	if f == nil {
		return
	}
	now := time.Now()
	var res parcels.Result
	var err error
	if until, paused := parcelPacer.Paused(p.Carrier, now); paused {
		err = &parcels.RateLimitError{After: until.Sub(now)}
	} else {
		if d := parcelPacer.Wait(p.Carrier, now); d > 0 {
			select {
			case <-time.After(d):
			case <-ctx.Done():
				return
			}
		}
		res, err = f(ctx, p.Number, s.parcelsLang())
		var rl *parcels.RateLimitError
		if errors.As(err, &rl) {
			parcelPacer.Pause(p.Carrier, rl.After, time.Now())
		}
	}
	c, _ := db.Apply(p.ID, p.Number, p.Carrier, res, err, time.Now())
	if c.Notify() {
		s.parcelsNotify(c.Parcel)
	}
}

// parcelsPoll checks the parcels due now (at most limit of them); it
// returns how many were checked.
func (s *Server) parcelsPoll(ctx context.Context, now time.Time, limit int) int {
	if !s.appInstalled("parcels") {
		return 0 // uninstalled: its background work stops (h_appstore.go)
	}
	set := s.parcelsSettingsNow()
	if set.Off || set.NoFetch {
		return 0
	}
	if _, err := os.Stat(s.parcelsDir()); err != nil {
		return 0 // never used
	}
	db, err := s.parcelsDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, p := range db.Due(now) {
		if n >= limit || ctx.Err() != nil {
			break
		}
		if _, paused := parcelPacer.Paused(p.Carrier, now); paused {
			continue
		}
		s.parcelsCheck(ctx, db, p)
		n++
	}
	return n
}

// parcelsLoop checks the parcels due, every few minutes, a few at a time.
func (s *Server) parcelsLoop() {
	select {
	case <-time.After(3 * time.Minute):
	case <-s.loopStop:
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-s.loopStop
		cancel()
	}()
	for {
		s.parcelsPoll(ctx, time.Now(), 20)
		select {
		case <-time.After(5 * time.Minute):
		case <-s.loopStop:
			return
		}
	}
}

// Notification texts (server text keys: each reader gets them in their language).
const (
	parcelsSubject    = "Parcel tracking"
	parcelsKeyDone    = "{0} has been delivered."
	parcelsKeyPickup  = "{0} is waiting for you at the pickup point."
	parcelsKeyProblem = "{0}: the carrier reports a problem with the delivery."
)

// parcelsName is how a notification names a parcel.
func parcelsName(p *parcels.Parcel) string {
	if p.Label != "" {
		return p.Label
	}
	return p.Number
}

// parcelsPeople are the accounts told about a parcel: its owner and the
// people and groups it is shared with.
func (s *Server) parcelsPeople(p *parcels.Parcel) []store.User {
	var out []store.User
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Disabled {
				continue
			}
			w := parcels.Who{User: u.Username}
			if u.Username != p.Owner && !slices.Contains(p.Share.Users, u.Username) && len(p.Share.Groups) > 0 {
				w.Groups = parcelsGroupsOf(u.Username)
			}
			if p.CanRead(w) {
				out = append(out, *u)
			}
		}
	})
	return out
}

// parcelsSendTo tells one account (a variable for tests).
var parcelsSendTo = func(s *Server, u store.User, key string, args []string) { s.parcelsSend(u, key, args) }

func (s *Server) parcelsNotify(p parcels.Parcel) {
	key := parcelsKeyDone
	switch p.Status {
	case parcels.Pickup:
		key = parcelsKeyPickup
	case parcels.Problem:
		key = parcelsKeyProblem
	}
	for _, u := range s.parcelsPeople(&p) {
		parcelsSendTo(s, u, key, []string{parcelsName(&p)})
	}
}

// parcelsSend tells one account: a push to its phones, and an email when it
// has an address and the NAS can send mail.
func (s *Server) parcelsSend(u store.User, key string, args []string) {
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) { set, lang = st.Settings, st.MessageLang() })
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	subject, msg := i18n.T(lang, parcelsSubject), i18n.Key(lang, key, args...)
	now := time.Now()
	e := mobileEvent{ID: 2_200_000_000_000 + now.UnixMilli()%1_000_000_000_000, Time: now, Level: "info", Subject: subject, Message: msg, Kind: "system", Action: "open", Link: "/parcels"}
	for _, d := range u.MobileDevices {
		if d.PushURL == "" {
			continue
		}
		s.bg.Go(func() {
			if err := s.pushDevice(u.Username, d, e); err != nil {
				slog.Debug("parcel notification", "user", u.Username, "device", d.Name, "err", err)
			}
		})
	}
	if u.Email != "" && set.SMTPHost != "" {
		s.bg.Go(func() {
			if err := mailTo(set, u.Email, subject, msg); err != nil {
				s.store.Log("warning", "parcels", u.Username, "Parcel notification not sent: "+err.Error())
			}
		})
	}
}

// parcelCarrier is a carrier as the page lists it.
type parcelCarrier struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Auto bool   `json:"auto"`
}

func parcelCarriers(fetch bool) []parcelCarrier {
	out := []parcelCarrier{}
	for _, c := range parcels.Carriers {
		out = append(out, parcelCarrier{ID: c.ID, Name: c.Name, Auto: fetch && c.Auto})
	}
	return out
}

func (s *Server) parcelsRoutes() {
	// The parcels the caller may read: ?archived=1 the archived ones.
	s.user("GET /api/parcels", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		fetch := !s.parcelsSettingsNow().NoFetch
		arch := r.URL.Query().Get("archived") == "1"
		out := []parcelView{}
		archived := 0
		for _, p := range db.List(w) {
			if p.Archived {
				archived++
			}
			if p.Archived == arch {
				out = append(out, s.parcelView(&p, w, fetch))
			}
		}
		return map[string]any{"parcels": out, "archived": archived, "fetch": fetch, "carriers": parcelCarriers(fetch)}, nil
	})

	// The carrier of a number, as the user pastes it.
	s.user("GET /api/parcels/detect", func(r *http.Request) (any, error) {
		if _, _, err := s.parcelsCtx(r); err != nil {
			return nil, err
		}
		n, ok := parcels.Normalize(r.URL.Query().Get("number"))
		if !ok {
			return map[string]any{"number": n, "valid": false, "carriers": []string{}}, nil
		}
		return map[string]any{"number": n, "valid": true, "carriers": parcels.Detect(n)}, nil
	})

	// The accounts and groups a parcel can be shared with.
	s.user("GET /api/parcels/people", func(r *http.Request) (any, error) {
		if _, _, err := s.parcelsCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(parcelsGroups())}, nil
	})

	s.user("POST /api/parcels", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		parcelsBody(r)
		var in parcelInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := in.Clean(); err != nil {
			return nil, parcelsErr(err)
		}
		var sh parcels.Share
		if in.Share != nil {
			if sh, err = s.parcelsCheckShare(*in.Share); err != nil {
				return nil, err
			}
		}
		p, err := db.Create(w, in.Input, sh, time.Now())
		if err != nil {
			return nil, parcelsErr(err)
		}
		set := s.parcelsSettingsNow()
		if p.Auto() && !set.NoFetch {
			s.bg.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				s.parcelsCheck(ctx, db, p)
			})
		}
		return s.parcelView(&p, w, !set.NoFetch), nil
	})

	s.user("GET /api/parcels/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, parcelsErr(err)
		}
		return s.parcelView(&p, w, !s.parcelsSettingsNow().NoFetch), nil
	})

	// Name, number, carrier, link, archive flag and (when given) sharing.
	s.user("PUT /api/parcels/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		parcelsBody(r)
		var in parcelInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		if err := in.Clean(); err != nil {
			return nil, parcelsErr(err)
		}
		id := r.PathValue("id")
		var sh *parcels.Share
		if in.Share != nil {
			v, err := s.parcelsCheckShare(*in.Share)
			if err != nil {
				return nil, err
			}
			sh = &v
		}
		p, err := db.Update(w, id, in.Input, in.Archived)
		if err != nil {
			return nil, parcelsErr(err)
		}
		if sh != nil {
			if p, err = db.SetShare(w, id, *sh); err != nil {
				return nil, parcelsErr(err)
			}
		}
		return s.parcelView(&p, w, !s.parcelsSettingsNow().NoFetch), nil
	})

	// The status set by hand (carriers the NAS cannot ask, or a correction).
	s.user("PUT /api/parcels/{id}/status", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		parcelsBody(r)
		var req struct {
			Status parcels.Status `json:"status"`
			Note   string         `json:"note"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p, err := db.SetStatus(w, r.PathValue("id"), req.Status, req.Note, time.Now())
		if err != nil {
			return nil, parcelsErr(err)
		}
		return s.parcelView(&p, w, !s.parcelsSettingsNow().NoFetch), nil
	})

	// Ask the carrier now (the owner, at most once every 2 minutes).
	s.user("POST /api/parcels/{id}/refresh", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		p, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, parcelsErr(err)
		}
		if !p.Owns(w) {
			return nil, parcelsErr(parcels.ErrOwner)
		}
		if s.parcelsSettingsNow().NoFetch || !p.Auto() {
			return nil, badRequest("The status of this parcel is not checked automatically.")
		}
		if !p.CanRefresh(time.Now()) {
			return nil, &Error{Status: http.StatusTooManyRequests, Msg: "Checked a moment ago: try again in a few minutes."}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		s.parcelsCheck(ctx, db, p)
		if p, err = db.Get(w, p.ID); err != nil {
			return nil, parcelsErr(err)
		}
		return s.parcelView(&p, w, true), nil
	})

	s.user("DELETE /api/parcels/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.parcelsCtx(r)
		if err != nil {
			return nil, err
		}
		if err := db.Delete(w, r.PathValue("id")); err != nil {
			return nil, parcelsErr(err)
		}
		return map[string]any{"ok": true}, nil
	})

	s.admin("GET /api/parcels/settings", func(r *http.Request) (any, error) {
		return s.parcelsSettings(), nil
	})

	s.admin("PUT /api/parcels/settings", func(r *http.Request) (any, error) {
		var req store.ParcelsApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		old := s.parcelsSettingsNow()
		if err := s.store.Update(func(st *store.State) error { st.ParcelsApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off != old.Off {
			if req.Off {
				s.audit(r, "parcels", "Parcels app turned off")
			} else {
				s.audit(r, "parcels", "Parcels app turned on")
			}
		}
		if req.NoFetch != old.NoFetch {
			if req.NoFetch {
				s.audit(r, "parcels", "Parcel status checks with the carriers stopped")
			} else {
				s.audit(r, "parcels", "Parcel status checks with the carriers allowed")
			}
		}
		return s.parcelsSettings(), nil
	})
}

// parcelsSettings is the administrator's view of the app.
func (s *Server) parcelsSettings() map[string]any {
	set := s.parcelsSettingsNow()
	count := 0
	if _, err := os.Stat(s.parcelsDir()); err == nil {
		if db, err := s.parcelsDB(); err == nil {
			count = db.Count()
		}
	}
	return map[string]any{"off": set.Off, "noFetch": set.NoFetch, "count": count}
}
