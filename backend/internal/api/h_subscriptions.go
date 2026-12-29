package api

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/i18n"
	"strataos/internal/store"
	"strataos/internal/subscriptions"
)

// The "Subscriptions" app: the subscriptions of a family (streaming, phone,
// internet, insurance…) with their price, how often they are paid, the next
// renewal and the end of the commitment, and what they cost per month and
// per year (internal/subscriptions), kept in <data dir>/subscriptions. It
// only tracks: nothing is paid or cancelled from the NAS. Each subscription
// is private or shared with people or groups; every route checks that the
// caller may see (or change) it, and another account's private one answers
// "not found". A pass every hour reminds the owner before a renewal and
// before the end of a commitment.

// subsStores: the subscriptions of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var subsStores sync.Map // data dir → *subsHolder

type subsHolder struct {
	once sync.Once
	db   *subscriptions.Store
	err  error
}

func (s *Server) subsDir() string { return filepath.Join(s.dataDir, "subscriptions") }

func (s *Server) subsDB() (*subscriptions.Store, error) {
	v, _ := subsStores.LoadOrStore(s.dataDir, &subsHolder{})
	h := v.(*subsHolder)
	h.once.Do(func() { h.db, h.err = subscriptions.Open(s.subsDir()) })
	return h.db, h.err
}

// subsGroupsOf returns the groups of an account (a variable for tests).
var subsGroupsOf = accounts.AllGroupNames

// subsGroups lists the groups subscriptions can be shared with (variable
// for tests).
var subsGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// subsUserGone forgets the subscriptions of a deleted account.
func (s *Server) subsUserGone(name string) {
	if _, err := os.Stat(s.subsDir()); err != nil {
		return
	}
	if db, err := s.subsDB(); err == nil {
		db.ForgetUser(name)
	}
}

// subsCtx checks that the app is on and returns the store and the caller.
func (s *Server) subsCtx(r *http.Request) (*subscriptions.Store, subscriptions.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.SubscriptionsApp.Off })
	if off {
		return nil, subscriptions.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Subscriptions app is turned off by the administrator."}
	}
	db, err := s.subsDB()
	if err != nil {
		return nil, subscriptions.Who{}, err
	}
	me := userOf(r)
	return db, subscriptions.Who{User: me, Groups: subsGroupsOf(me)}, nil
}

// subsErr turns the errors of the store into API errors.
func subsErr(err error) error {
	var ve *subscriptions.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, subscriptions.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, subscriptions.ErrReadOnly), errors.Is(err, subscriptions.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, subscriptions.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This subscription was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, subscriptions.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// subView is a subscription as the pages see it.
type subView struct {
	ID            string              `json:"id"`
	Name          string              `json:"name"`
	Category      string              `json:"category"`
	Price         int64               `json:"price"`
	Currency      string              `json:"currency"`
	Period        string              `json:"period"`
	Renewal       string              `json:"renewal"`
	CommitmentEnd string              `json:"commitmentEnd"`
	Ends          string              `json:"ends"`
	RemindDays    int                 `json:"remindDays"`
	PaidWith      string              `json:"paidWith"`
	URL           string              `json:"url"`
	Notes         string              `json:"notes"`
	Owner         string              `json:"owner"`
	Mine          bool                `json:"mine"`
	Shared        bool                `json:"shared"`
	CanEdit       bool                `json:"canEdit"`
	Share         subscriptions.Share `json:"share"`
	// Monthly and Yearly: what it costs, in cents.
	Monthly int64 `json:"monthly"`
	Yearly  int64 `json:"yearly"`
	// Active: not cancelled, or cancelled but not over yet.
	Active bool `json:"active"`
	// NextRenewal ("" none) and the days until it (null none).
	NextRenewal   string `json:"nextRenewal"`
	DaysToRenewal *int   `json:"daysToRenewal"`
	// CommitmentDays: days left of the commitment (null none, negative
	// once over).
	CommitmentDays *int      `json:"commitmentDays"`
	Rev            int       `json:"rev"`
	Updated        time.Time `json:"updated"`
	UpdatedBy      string    `json:"updatedBy"`
}

func viewSub(x *subscriptions.Sub, w subscriptions.Who, today time.Time) subView {
	v := subView{
		ID: x.ID, Name: x.Name, Category: x.Category, Price: x.Price, Currency: x.Currency, Period: x.Period, Renewal: x.Renewal,
		CommitmentEnd: x.CommitmentEnd, Ends: x.Ends, RemindDays: x.RemindDays, PaidWith: x.PaidWith, URL: x.URL, Notes: x.Notes,
		Owner: x.Owner, Mine: x.Owns(w), Shared: x.Shared(), CanEdit: x.CanEdit(w),
		Monthly: x.Monthly(), Yearly: x.Yearly(), Active: x.Active(today), NextRenewal: x.NextRenewal(today),
		Rev: x.Rev, Updated: x.Updated, UpdatedBy: x.UpdatedBy,
	}
	if v.Currency == "" {
		v.Currency = "EUR"
	}
	if d, ok := subscriptions.DaysTo(v.NextRenewal, today); ok {
		v.DaysToRenewal = &d
	}
	if d, ok := subscriptions.DaysTo(x.CommitmentEnd, today); ok {
		v.CommitmentDays = &d
	}
	// Who else sees it is the owner's business.
	if x.Owns(w) {
		v.Share = x.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// subsBody limits a JSON body.
func subsBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
}

func (s *Server) subscriptionsRoutes() {
	s.user("GET /api/subscriptions", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		list := db.List(w)
		out := []subView{}
		for _, x := range list {
			out = append(out, viewSub(&x, w, now))
		}
		return map[string]any{"items": out, "totals": subscriptions.Totals(list, now)}, nil
	})

	s.user("POST /api/subscriptions", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		subsBody(r)
		var in subscriptions.Input
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		x, err := db.Create(w, in)
		if err != nil {
			return nil, subsErr(err)
		}
		return viewSub(&x, w, time.Now()), nil
	})

	// Who a subscription can be shared with: the accounts (but the caller)
	// and the groups.
	s.user("GET /api/subscriptions/people", func(r *http.Request) (any, error) {
		if _, _, err := s.subsCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(subsGroups())}, nil
	})

	s.user("GET /api/subscriptions/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		x, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, subsErr(err)
		}
		return viewSub(&x, w, time.Now()), nil
	})

	// Saves the editor's changes; rev is the revision it started from (one
	// changed meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/subscriptions/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		subsBody(r)
		var in struct {
			subscriptions.Input
			Rev int `json:"rev"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		x, err := db.Update(w, r.PathValue("id"), in.Rev, in.Input)
		if err != nil {
			return nil, subsErr(err)
		}
		return viewSub(&x, w, time.Now()), nil
	})

	s.user("DELETE /api/subscriptions/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		x, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, subsErr(err)
		}
		if err := db.Delete(w, x.ID); err != nil {
			return nil, subsErr(err)
		}
		s.audit(r, "subscriptions", "Deleted the subscription "+strconv.Quote(x.Name))
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/subscriptions/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.subsCtx(r)
		if err != nil {
			return nil, err
		}
		subsBody(r)
		var req subscriptions.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, subsErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > subscriptions.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := subsGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		x, err := db.SetShare(w, r.PathValue("id"), subscriptions.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, subsErr(err)
		}
		who := slices.Clone(x.Share.Users)
		for _, g := range x.Share.Groups {
			who = append(who, "@"+g)
		}
		mode := "read only"
		if x.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "subscriptions", "Subscription "+strconv.Quote(x.Name)+" made private")
		} else {
			s.audit(r, "subscriptions", fmt.Sprintf("Subscription %q shared with %s (%s)", x.Name, strings.Join(who, ", "), mode))
		}
		return viewSub(&x, w, time.Now()), nil
	})

	// The list as a spreadsheet (?lang= of the interface: a download link).
	s.record("GET /api/subscriptions/export.csv", "user")
	s.userRaw("GET /api/subscriptions/export.csv", func(w http.ResponseWriter, r *http.Request) {
		lang := s.reqLang(r)
		if l := r.URL.Query().Get("lang"); i18n.Valid(l) {
			lang = l
		}
		db, who, err := s.subsCtx(r)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		list := db.List(who)
		now := time.Now()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		h.Set("Content-Type", "text/csv; charset=utf-8")
		h.Set("Content-Disposition", "attachment; filename=\"subscriptions-"+now.Format(time.DateOnly)+".csv\"")
		if err := subscriptions.WriteCSV(w, list, now, func(t string) string { return i18n.T(lang, t) }); err != nil {
			s.store.Log("warning", "subscriptions", who.User, "Subscriptions export failed: "+err.Error())
		}
	})

	s.admin("GET /api/subscriptions/settings", func(r *http.Request) (any, error) {
		return s.subsSettings(), nil
	})

	s.admin("PUT /api/subscriptions/settings", func(r *http.Request) (any, error) {
		var req store.SubscriptionsApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.SubscriptionsApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "subscriptions", "Subscriptions app turned off")
		} else {
			s.audit(r, "subscriptions", "Subscriptions app turned on")
		}
		return s.subsSettings(), nil
	})
}

// subsSettings is the administrator's view of the app.
func (s *Server) subsSettings() map[string]any {
	var set store.SubscriptionsApp
	s.store.Read(func(st *store.State) { set = st.SubscriptionsApp })
	count := 0
	if _, err := os.Stat(s.subsDir()); err == nil {
		if db, err := s.subsDB(); err == nil {
			count = db.Count()
		}
	}
	return map[string]any{"off": set.Off, "count": count}
}

// subsLoop reminds the owners of the renewals and ends of commitment to
// come (each once, at the delay it asks for).
func (s *Server) subsLoop() {
	time.Sleep(5 * time.Minute)
	for {
		s.subsRemind(time.Now())
		time.Sleep(time.Hour)
	}
}

// The reminder texts (server text keys: each reader sees them in their
// language): {0} the name, {1} the day, {2} the days left, {3} the price.
const (
	subsRenewKey  = "{0} renews on {1} ({2} days left) for {3}. If you no longer use it, cancel it before then."
	subsCommitKey = "The commitment of {0} ends on {1} ({2} days left). You can then cancel it or ask for a better price."
)

func (s *Server) subsRemind(now time.Time) int {
	if !s.appInstalled("subscriptions") {
		return 0 // uninstalled: its background work stops (h_appstore.go)
	}
	off := false
	s.store.Read(func(st *store.State) { off = st.SubscriptionsApp.Off })
	if off {
		return 0
	}
	if _, err := os.Stat(s.subsDir()); err != nil {
		return 0 // never used
	}
	db, err := s.subsDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, r := range db.Due(now) {
		s.subsNotify(r)
		db.MarkReminded(r)
		n++
	}
	return n
}

// subsNotify tells the owner of a subscription: administrators through the
// NAS notification channels, other users by email when they have an
// address and the NAS can send mail.
func (s *Server) subsNotify(r subscriptions.Reminder) {
	var u store.User
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) {
		if x := st.User(r.Sub.Owner); x != nil {
			u = *x
		}
		set, lang = st.Settings, st.MessageLang()
	})
	subject, key := "Subscription renews soon", subsRenewKey
	if r.Kind == subscriptions.RemindCommit {
		subject, key = "Subscription commitment ends soon", subsCommitKey
	}
	days := strconv.Itoa(r.Days)
	if u.Role == "admin" {
		// The administrators' notifications are written in the NAS's message
		// language: the date and the price follow it (1 234,50 € in French).
		s.notifyKey("info", subject, key, r.Sub.Name, subscriptions.FormatDate(r.Day, lang), days, subscriptions.FormatMoney(r.Sub.Price, r.Sub.Currency, lang))
		return
	}
	if u.Email == "" || set.SMTPHost == "" {
		return
	}
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	s.bg.Go(func() {
		msg := i18n.Key(lang, key, r.Sub.Name, subscriptions.FormatDate(r.Day, lang), days, subscriptions.FormatMoney(r.Sub.Price, r.Sub.Currency, lang))
		if err := mailTo(set, u.Email, i18n.T(lang, subject), msg); err != nil {
			s.store.Log("warning", "subscriptions", r.Sub.Owner, "Subscription reminder not sent: "+err.Error())
		}
	})
}
