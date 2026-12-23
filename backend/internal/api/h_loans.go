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
	"strataos/internal/i18n"
	"strataos/internal/loans"
	"strataos/internal/store"
)

// The Loans app: what the family lent or borrowed (internal/loans), with
// whom, since when, the date it should come back with a reminder, a photo
// and the history of the returned ones. A loan is private to the account
// that recorded it or shared with people or groups; every route checks that
// the caller may see (or change) it, another account's private loan answers
// "not found". A pass every hour reminds the people of a loan when its date
// comes close and when it is a week late.

// loansStores: the loans of each data folder, opened once (a package value
// rather than a Server field: tests make many servers).
var loansStores sync.Map // data dir → *loansHolder

type loansHolder struct {
	once sync.Once
	db   *loans.Store
	err  error
}

func (s *Server) loansDir() string { return filepath.Join(s.dataDir, "loans") }

func (s *Server) loansDB() (*loans.Store, error) {
	v, _ := loansStores.LoadOrStore(s.dataDir, &loansHolder{})
	h := v.(*loansHolder)
	h.once.Do(func() { h.db, h.err = loans.Open(s.loansDir()) })
	return h.db, h.err
}

// loansGroupsOf returns the groups of an account (a variable for tests).
var loansGroupsOf = accounts.AllGroupNames

// loansGroups lists the groups loans can be shared with (variable for tests).
var loansGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// loansUserGone forgets the loans of a deleted account.
func (s *Server) loansUserGone(name string) {
	if _, err := os.Stat(s.loansDir()); err != nil {
		return
	}
	if db, err := s.loansDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	loansDefaultQuotaMB = 256
	loansDefaultFileMB  = 25
)

func loansLimits(st *store.State) (quota, file int64) {
	q, f := st.LoansApp.QuotaMB, st.LoansApp.FileMB
	if q <= 0 {
		q = loansDefaultQuotaMB
	}
	if f <= 0 {
		f = loansDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// loansCtx checks that the app is on and returns the store and the caller.
func (s *Server) loansCtx(r *http.Request) (*loans.Store, loans.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.LoansApp.Off })
	if off {
		return nil, loans.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Loans app is turned off by the administrator."}
	}
	db, err := s.loansDB()
	if err != nil {
		return nil, loans.Who{}, err
	}
	me := userOf(r)
	return db, loans.Who{User: me, Groups: loansGroupsOf(me)}, nil
}

// loansQuota checks the space left to the owner of a loan.
func (s *Server) loansQuota(db *loans.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = loansLimits(st) })
		if db.Usage(owner)+add > limit {
			return loans.ErrQuota
		}
		return nil
	}
}

// loansErr turns the errors of the loans store into API errors.
func loansErr(err error) error {
	var ve *loans.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, loans.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, loans.ErrReadOnly), errors.Is(err, loans.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, loans.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This loan was changed meanwhile (on another device or by someone else). Close it and open it again to see the changes."}
	case errors.Is(err, loans.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for loan photos on this account: delete some photos, or ask an administrator for more."}
	case errors.Is(err, loans.ErrTooMany), errors.Is(err, loans.ErrPhotoFormat):
		return badRequest(err.Error())
	}
	return err
}

// loanView is a loan as the page shows it.
type loanView struct {
	ID         string      `json:"id"`
	Dir        string      `json:"dir"`
	What       string      `json:"what"`
	Kind       string      `json:"kind"`
	Person     string      `json:"person"`
	Since      string      `json:"since"`
	Due        string      `json:"due"`
	RemindDays int         `json:"remindDays"`
	Notes      string      `json:"notes"`
	Returned   string      `json:"returned"`
	ReturnNote string      `json:"returnNote"`
	Owner      string      `json:"owner"`
	Mine       bool        `json:"mine"`
	Shared     bool        `json:"shared"`
	CanEdit    bool        `json:"canEdit"`
	Share      loans.Share `json:"share"`
	// Photo: a version of the photo for the address ("" none).
	Photo string `json:"photo"`
	// DaysLeft: days before the date it should come back (negative: late;
	// null: no date or returned).
	DaysLeft  *int      `json:"daysLeft"`
	Rev       int       `json:"rev"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

func viewLoan(l *loans.Loan, w loans.Who, now time.Time) loanView {
	v := loanView{
		ID: l.ID, Dir: l.Dir, What: l.What, Kind: l.Kind, Person: l.Person, Since: l.Since, Due: l.Due, RemindDays: l.RemindDays,
		Notes: l.Notes, Returned: l.Returned, ReturnNote: l.ReturnNote, Owner: l.Owner, Mine: l.Owns(w), Shared: l.Shared(),
		CanEdit: l.CanEdit(w), Rev: l.Rev, Created: l.Created, Updated: l.Updated, UpdatedBy: l.UpdatedBy,
	}
	if !l.Photo.IsZero() {
		v.Photo = strconv.FormatInt(l.Photo.UnixMilli(), 36)
	}
	if d, ok := l.DaysLeft(now); ok {
		v.DaysLeft = &d
	}
	// Who else sees it is the owner's business.
	if v.Mine {
		v.Share = l.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// loanInput is the body of POST and PUT /api/loans….
type loanInput struct {
	loans.Input
	Rev int `json:"rev"`
}

// loansBody limits a JSON body.
func loansBody(r *http.Request) { r.Body = http.MaxBytesReader(nil, r.Body, 64<<10) }

func (s *Server) loansRoutes() {
	s.user("GET /api/loans", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		q := r.URL.Query().Get("q")
		now := time.Now()
		out := []loanView{}
		for _, l := range db.List(w) {
			if q == "" || l.Matches(q) {
				out = append(out, viewLoan(&l, w, now))
			}
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = loansLimits(st) })
		return map[string]any{
			"loans": out, "people": db.People(w), "today": now.Format(time.DateOnly),
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/loans", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		loansBody(r)
		var in loanInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		l, err := db.Create(w, in.Input)
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	s.user("GET /api/loans/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		l, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	// Saves the form; rev is the revision it started from (a loan changed
	// meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/loans/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		loansBody(r)
		var in loanInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		l, err := db.Update(w, r.PathValue("id"), in.Rev, in.Input)
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	s.user("DELETE /api/loans/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		l, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, loansErr(err)
		}
		if err := db.Delete(w, l.ID); err != nil {
			return nil, loansErr(err)
		}
		s.audit(r, "loans", "Deleted the loan "+strconv.Quote(l.What))
		return nil, nil
	})

	// Back home: the day it came back ("" today) and a word on its state.
	s.user("POST /api/loans/{id}/return", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		loansBody(r)
		var req struct {
			Date string `json:"date"`
			Note string `json:"note"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		l, err := db.Return(w, r.PathValue("id"), req.Date, req.Note)
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	// Marked returned by mistake: back in the current loans.
	s.user("POST /api/loans/{id}/reopen", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		l, err := db.Reopen(w, r.PathValue("id"))
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/loans/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		loansBody(r)
		var req loans.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, loansErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > loans.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := loansGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		l, err := db.SetShare(w, r.PathValue("id"), loans.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, loansErr(err)
		}
		who := slices.Clone(l.Share.Users)
		for _, g := range l.Share.Groups {
			who = append(who, "@"+g)
		}
		mode := "read only"
		if l.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "loans", "Loan "+strconv.Quote(l.What)+" made private")
		} else {
			s.audit(r, "loans", fmt.Sprintf("Loan %q shared with %s (%s)", l.What, strings.Join(who, ", "), mode))
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	// Who a loan can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/loans/people", func(r *http.Request) (any, error) {
		if _, _, err := s.loansCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(loansGroups())}, nil
	})

	// Raw body = the picture (re-encoded here: JPEG, shrunk, no metadata).
	s.record("POST /api/loans/{id}/photo", "user")
	s.userRaw("POST /api/loans/{id}/photo", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.loansCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		l, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, loansErr(err))
			return
		}
		if !l.CanEdit(who) {
			writeErr(w, loansErr(loans.ErrReadOnly))
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = loansLimits(st) })
		tooBig := &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)}
		if r.ContentLength > max {
			writeErr(w, tooBig)
			return
		}
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, http.MaxBytesReader(w, r.Body, max)); err != nil {
			writeErr(w, tooBig)
			return
		}
		if buf.Len() == 0 {
			writeErr(w, badRequest("the file is empty"))
			return
		}
		photo, thumb, err := loans.MakePhoto(buf.Bytes())
		if err != nil {
			writeErr(w, loansErr(err))
			return
		}
		l, err = db.SetPhoto(who, l.ID, photo, thumb, s.loansQuota(db, l.Owner))
		if err != nil {
			writeErr(w, loansErr(err))
			return
		}
		writeJSON(w, http.StatusOK, viewLoan(&l, who, time.Now()))
	})

	s.user("DELETE /api/loans/{id}/photo", func(r *http.Request) (any, error) {
		db, w, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		l, err := db.RemovePhoto(w, r.PathValue("id"))
		if err != nil {
			return nil, loansErr(err)
		}
		return viewLoan(&l, w, time.Now()), nil
	})

	// The photo (?thumb=1: its small copy). Always a JPEG made by the server.
	s.record("GET /api/loans/{id}/photo", "user")
	s.userRaw("GET /api/loans/{id}/photo", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.loansCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		b, at, err := db.Photo(who, r.PathValue("id"), r.URL.Query().Get("thumb") != "")
		if err != nil {
			writeErr(w, loansErr(err))
			return
		}
		h := w.Header()
		h.Set("Content-Type", "image/jpeg")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
		h.Set("Cache-Control", "private, max-age=86400")
		http.ServeContent(w, r, "", at, bytes.NewReader(b))
	})

	s.admin("GET /api/loans/settings", func(r *http.Request) (any, error) {
		return s.loansSettings(), nil
	})

	s.admin("PUT /api/loans/settings", func(r *http.Request) (any, error) {
		var req store.LoansApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 200 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.LoansApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "loans", "Loans app turned off")
		} else {
			s.audit(r, "loans", "Loans app settings saved")
		}
		return s.loansSettings(), nil
	})
}

// loansSettings is the administrator's view of the app.
func (s *Server) loansSettings() map[string]any {
	var set store.LoansApp
	s.store.Read(func(st *store.State) { set = st.LoansApp })
	count := 0
	if _, err := os.Stat(s.loansDir()); err == nil {
		if db, err := s.loansDB(); err == nil {
			count = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = loansDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = loansDefaultFileMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count}
}

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.LoansApp.Off {
		out = append(out, "loans")
	}
	if st.LibraryApp.Off {
		out = append(out, "library")
	}
	return out
}

/* ---------- Reminders ---------- */

// loansLoop reminds the people of a loan when its date comes close and
// when it is a week late (each reminder once), in the daytime.
func (s *Server) loansLoop() {
	select {
	case <-time.After(6 * time.Minute):
	case <-s.loopStop:
		return
	}
	for {
		if h := time.Now().Hour(); h >= 9 && h < 20 {
			s.loansRemind(time.Now(), s.loansSend)
		}
		select {
		case <-time.After(time.Hour):
		case <-s.loopStop:
			return
		}
	}
}

// Reminder texts (server text keys: each reader gets them in their language).
const (
	loansSubject       = "Loan reminder"
	loansKeyLent       = "{0} lent to {1} should come back on {2}."
	loansKeyLentLate   = "{0} lent to {1} is late: it should have come back on {2}."
	loansKeyBorrow     = "{0} borrowed from {1} should be given back on {2}."
	loansKeyBorrowLate = "{0} borrowed from {1} is late: it should have been given back on {2}."
)

// loansMessage is the text of a reminder: a key and its arguments.
func loansMessage(rm loans.Reminder) (string, []string) {
	l := rm.Loan
	key := loansKeyLent
	switch {
	case l.Dir == loans.Borrowed && rm.Late():
		key = loansKeyBorrowLate
	case l.Dir == loans.Borrowed:
		key = loansKeyBorrow
	case rm.Late():
		key = loansKeyLentLate
	}
	return key, []string{l.What, l.Person, l.Due}
}

// loansPeople are the accounts told about a loan: its owner and the people
// and groups it is shared with.
func (s *Server) loansPeople(l *loans.Loan) []store.User {
	var out []store.User
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Disabled {
				continue
			}
			w := loans.Who{User: u.Username}
			if u.Username != l.Owner && !slices.Contains(l.Share.Users, u.Username) && len(l.Share.Groups) > 0 {
				w.Groups = loansGroupsOf(u.Username)
			}
			if l.CanRead(w) {
				out = append(out, *u)
			}
		}
	})
	return out
}

// loansRemind sends the reminders due at now; it returns how many loans
// were reminded.
func (s *Server) loansRemind(now time.Time, send func(u store.User, key string, args []string)) int {
	off := false
	s.store.Read(func(st *store.State) { off = st.LoansApp.Off })
	if off {
		return 0
	}
	if _, err := os.Stat(s.loansDir()); err != nil {
		return 0 // never used
	}
	db, err := s.loansDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, rm := range db.Reminders(now) {
		key, args := loansMessage(rm)
		for _, u := range s.loansPeople(&rm.Loan) {
			send(u, key, args)
		}
		db.MarkReminded(rm.Loan.ID, rm.Key)
		n++
	}
	return n
}

// loansSend tells one account: a push to its phones, and an email when it
// has an address and the NAS can send mail.
func (s *Server) loansSend(u store.User, key string, args []string) {
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) { set, lang = st.Settings, st.MessageLang() })
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	if len(args) > 2 {
		args = slices.Clone(args)
		args[2] = loansDate(args[2], lang)
	}
	subject, msg := i18n.T(lang, loansSubject), i18n.Key(lang, key, args...)
	now := time.Now()
	e := mobileEvent{ID: 2_100_000_000_000 + now.UnixMilli()%1_000_000_000_000, Time: now, Level: "info", Subject: subject, Message: msg, Kind: "system", Action: "open", Link: "/loans"}
	for _, d := range u.MobileDevices {
		if d.PushURL == "" {
			continue
		}
		s.bg.Go(func() {
			if err := s.pushDevice(u.Username, d, e); err != nil {
				slog.Debug("loan reminder", "user", u.Username, "device", d.Name, "err", err)
			}
		})
	}
	if u.Email != "" && set.SMTPHost != "" {
		s.bg.Go(func() {
			if err := mailTo(set, u.Email, subject, msg); err != nil {
				s.store.Log("warning", "loans", u.Username, "Loan reminder not sent: "+err.Error())
			}
		})
	}
}

// loansDate writes a date the way the reader's language does.
func loansDate(d, lang string) string {
	t, err := time.Parse(time.DateOnly, d)
	if err != nil {
		return d
	}
	switch lang {
	case "fr", "es", "it", "pt":
		return t.Format("02/01/2006")
	case "de":
		return t.Format("02.01.2006")
	case "nl":
		return t.Format("02-01-2006")
	}
	return d
}
