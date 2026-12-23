package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/library"
	"strataos/internal/loans"
	"strataos/internal/store"
)

// The Home library app: the family's books, comics, board games, films,
// music and video games (internal/library), where each is kept, its cover,
// and who has it at the moment, through a loan of the Loans app. A book is
// added by scanning its barcode with the phone (the browser reads it, or
// the NAS reads it on a photo) and its details looked up on Open Library.
// An item is private to the account that added it or shared with people or
// groups; every route checks that the caller may see (or change) it, and
// another account's private item answers "not found".

// libraryStores: the library of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var libraryStores sync.Map // data dir → *libraryHolder

type libraryHolder struct {
	once sync.Once
	db   *library.Store
	err  error
}

func (s *Server) libraryDir() string { return filepath.Join(s.dataDir, "library") }

func (s *Server) libraryDB() (*library.Store, error) {
	v, _ := libraryStores.LoadOrStore(s.dataDir, &libraryHolder{})
	h := v.(*libraryHolder)
	h.once.Do(func() { h.db, h.err = library.Open(s.libraryDir()) })
	return h.db, h.err
}

// libraryLookup asks Open Library (one per process: its limits are the
// NAS's, whatever the server).
var libraryLookup = library.NewLookup()

// libraryGroupsOf returns the groups of an account (a variable for tests).
var libraryGroupsOf = accounts.AllGroupNames

// libraryGroups lists the groups items can be shared with (variable for tests).
var libraryGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// libraryLendMu: one lending at a time (an item is not lent twice).
var libraryLendMu sync.Mutex

// libraryUserGone forgets the items of a deleted account.
func (s *Server) libraryUserGone(name string) {
	if _, err := os.Stat(s.libraryDir()); err != nil {
		return
	}
	if db, err := s.libraryDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	libraryDefaultQuotaMB = 512
	libraryDefaultFileMB  = 25
)

func libraryLimits(st *store.State) (quota, file int64) {
	q, f := st.LibraryApp.QuotaMB, st.LibraryApp.FileMB
	if q <= 0 {
		q = libraryDefaultQuotaMB
	}
	if f <= 0 {
		f = libraryDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// libraryCtx checks that the app is on and returns the store and the caller.
func (s *Server) libraryCtx(r *http.Request) (*library.Store, library.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.LibraryApp.Off })
	if off {
		return nil, library.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Home library app is turned off by the administrator."}
	}
	db, err := s.libraryDB()
	if err != nil {
		return nil, library.Who{}, err
	}
	me := userOf(r)
	return db, library.Who{User: me, Groups: libraryGroupsOf(me)}, nil
}

// libraryLoans returns the loans store when the Loans app is on (nil off).
func (s *Server) libraryLoans() *loans.Store {
	off := false
	s.store.Read(func(st *store.State) { off = st.LoansApp.Off })
	if off {
		return nil
	}
	if _, err := os.Stat(s.loansDir()); err != nil {
		return nil // never used: nothing lent
	}
	db, err := s.loansDB()
	if err != nil {
		return nil
	}
	return db
}

// libraryQuota checks the space left to the owner of an item.
func (s *Server) libraryQuota(db *library.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = libraryLimits(st) })
		if db.Usage(owner)+add > limit {
			return library.ErrQuota
		}
		return nil
	}
}

// libraryErr turns the errors of the library into API errors.
func libraryErr(err error) error {
	var ve *library.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, library.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, library.ErrReadOnly), errors.Is(err, library.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, library.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This item was changed meanwhile (on another device or by someone else). Close it and open it again to see the changes."}
	case errors.Is(err, library.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for covers on this account: delete some covers, or ask an administrator for more."}
	case errors.Is(err, library.ErrLookupBusy):
		return &Error{Status: http.StatusTooManyRequests, Msg: err.Error()}
	case errors.Is(err, library.ErrLookupFailed):
		return &Error{Status: http.StatusBadGateway, Msg: err.Error()}
	case errors.Is(err, library.ErrTooMany), errors.Is(err, library.ErrNoBarcode), errors.Is(err, loans.ErrPhotoFormat):
		return badRequest(err.Error())
	}
	return loansErr(err)
}

// itemLoan is who has an item at the moment (a loan still out).
type itemLoan struct {
	ID string `json:"id"`
	// Visible: the caller may see the loan (else only that it is out).
	Visible  bool   `json:"visible"`
	Person   string `json:"person,omitempty"`
	Since    string `json:"since,omitempty"`
	Due      string `json:"due,omitempty"`
	DaysLeft *int   `json:"daysLeft,omitempty"`
	// CanReturn: the caller may mark it back.
	CanReturn bool   `json:"canReturn"`
	Owner     string `json:"owner,omitempty"`
}

// itemView is an item as the page shows it.
type itemView struct {
	ID        string        `json:"id"`
	Kind      string        `json:"kind"`
	Title     string        `json:"title"`
	Creators  string        `json:"creators"`
	Publisher string        `json:"publisher"`
	Year      int           `json:"year"`
	Series    string        `json:"series"`
	Volume    string        `json:"volume"`
	Code      string        `json:"code"`
	Shelf     string        `json:"shelf"`
	Notes     string        `json:"notes"`
	Owner     string        `json:"owner"`
	Mine      bool          `json:"mine"`
	Shared    bool          `json:"shared"`
	CanEdit   bool          `json:"canEdit"`
	Share     library.Share `json:"share"`
	// Cover: a version of the cover for the address ("" none).
	Cover string `json:"cover"`
	// Loan: who has it now (null: it is at home).
	Loan      *itemLoan `json:"loan"`
	Rev       int       `json:"rev"`
	Created   time.Time `json:"created"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
	// CoverError: the cover asked for could not be added (the item is saved).
	CoverError string `json:"coverError,omitempty"`
}

// currentLoan returns the loan of an item still out (nil none).
func currentLoan(ldb *loans.Store, it *library.Item) *loans.Loan {
	if ldb == nil || it.LoanID == "" || it.LoanOwner == "" {
		return nil
	}
	l, err := ldb.Get(loans.Who{User: it.LoanOwner}, it.LoanID)
	if err != nil || !l.Out() {
		return nil
	}
	return &l
}

func viewItem(it *library.Item, w library.Who, ldb *loans.Store, now time.Time) itemView {
	v := itemView{
		ID: it.ID, Kind: it.Kind, Title: it.Title, Creators: it.Creators, Publisher: it.Publisher, Year: it.Year,
		Series: it.Series, Volume: it.Volume, Code: it.Code, Shelf: it.Shelf, Notes: it.Notes, Owner: it.Owner,
		Mine: it.Owns(w), Shared: it.Shared(), CanEdit: it.CanEdit(w), Rev: it.Rev, Created: it.Created, Updated: it.Updated, UpdatedBy: it.UpdatedBy,
	}
	if !it.Cover.IsZero() {
		v.Cover = strconv.FormatInt(it.Cover.UnixMilli(), 36)
	}
	if v.Mine {
		v.Share = it.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	if l := currentLoan(ldb, it); l != nil {
		il := &itemLoan{ID: l.ID}
		if l.CanRead(w) {
			il.Visible, il.Person, il.Since, il.Due, il.Owner = true, l.Person, l.Since, l.Due, l.Owner
			if d, ok := l.DaysLeft(now); ok {
				il.DaysLeft = &d
			}
			il.CanReturn = l.CanEdit(w)
		}
		v.Loan = il
	}
	return v
}

// libraryInput is the body of POST and PUT /api/library….
type libraryInput struct {
	library.Input
	Rev int `json:"rev"`
	// CoverID: an Open Library cover to add (from a lookup).
	CoverID int `json:"coverId"`
	// Share: who sees a new item (as the family's other items).
	Share *library.Share `json:"share"`
}

// libraryBody limits a JSON body.
func libraryBody(r *http.Request) { r.Body = http.MaxBytesReader(nil, r.Body, 64<<10) }

// libraryShare checks the accounts and groups of a sharing.
func (s *Server) libraryShare(sh library.Share) (library.Share, error) {
	users, err := s.usersExist(sh.Users)
	if err != nil {
		return sh, err
	}
	if len(sh.Groups) > library.MaxShare {
		return sh, badRequest("too many groups")
	}
	known := libraryGroups()
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
			return sh, badRequest("unknown group: " + g)
		}
	}
	return library.Share{Users: users, Groups: sh.Groups, Edit: sh.Edit}, nil
}

// lookupOn reports whether the administrator lets books be looked up online.
func (s *Server) lookupOn() bool {
	on := true
	s.store.Read(func(st *store.State) { on = !st.LibraryApp.NoLookup })
	return on
}

// libraryCover adds an Open Library cover to an item (the error is said
// to the user, the item stays saved).
func (s *Server) libraryCover(ctx context.Context, db *library.Store, w library.Who, it library.Item, coverID int) (library.Item, string) {
	if coverID <= 0 || !s.lookupOn() {
		return it, ""
	}
	cover, thumb, ok, err := libraryLookup.CoverImages(ctx, w.User, coverID, loans.MakePhoto)
	if err != nil {
		return it, err.Error()
	}
	if !ok {
		return it, ""
	}
	got, err := db.SetCover(w, it.ID, cover, thumb, s.libraryQuota(db, it.Owner))
	if err != nil {
		var e *Error
		if errors.As(libraryErr(err), &e) {
			return it, e.Msg
		}
		return it, err.Error()
	}
	return got, ""
}

// libraryShareAudit records a change of sharing (title "": the whole library).
func (s *Server) libraryShareAudit(r *http.Request, title string, sh library.Share) {
	who := slices.Clone(sh.Users)
	for _, g := range sh.Groups {
		who = append(who, "@"+g)
	}
	mode := "read only"
	if sh.Edit {
		mode = "can edit"
	}
	switch {
	case title == "" && len(who) == 0:
		s.audit(r, "library", "Whole library made private")
	case title == "":
		s.audit(r, "library", fmt.Sprintf("Whole library shared with %s (%s)", strings.Join(who, ", "), mode))
	case len(who) == 0:
		s.audit(r, "library", "Library item "+strconv.Quote(title)+" made private")
	default:
		s.audit(r, "library", fmt.Sprintf("Library item %q shared with %s (%s)", title, strings.Join(who, ", "), mode))
	}
}

func (s *Server) libraryRoutes() {
	s.user("GET /api/library", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		ldb := s.libraryLoans()
		q := r.URL.Query().Get("q")
		now := time.Now()
		out := []itemView{}
		for _, it := range db.List(w) {
			if q == "" || it.Matches(q) {
				out = append(out, viewItem(&it, w, ldb, now))
			}
		}
		var limit int64
		loansOn := false
		s.store.Read(func(st *store.State) { limit, _ = libraryLimits(st); loansOn = !st.LoansApp.Off })
		return map[string]any{
			"items": out, "shelves": db.Shelves(w), "today": now.Format(time.DateOnly),
			"lookup": s.lookupOn(), "loans": loansOn,
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/library", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var in libraryInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		var share library.Share
		if in.Share != nil && len(in.Share.Users)+len(in.Share.Groups) > 0 {
			if share, err = s.libraryShare(*in.Share); err != nil {
				return nil, err
			}
		}
		it, err := db.Create(w, in.Input)
		if err != nil {
			return nil, libraryErr(err)
		}
		if len(share.Users)+len(share.Groups) > 0 {
			if got, err := db.SetShare(w, it.ID, share); err == nil {
				it = got
			}
		}
		it, coverErr := s.libraryCover(r.Context(), db, w, it, in.CoverID)
		v := viewItem(&it, w, nil, time.Now())
		v.CoverError = coverErr
		return v, nil
	})

	// Who an item can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/library/people", func(r *http.Request) (any, error) {
		if _, _, err := s.libraryCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(libraryGroups())}, nil
	})

	// Looks a barcode or an ISBN up: on Open Library for a book (when the
	// administrator allows it), else only checked.
	s.user("GET /api/library/lookup", func(r *http.Request) (any, error) {
		if _, _, err := s.libraryCtx(r); err != nil {
			return nil, err
		}
		code, ok := library.NormalizeCode(r.URL.Query().Get("code"))
		if !ok {
			return nil, badRequest("this barcode or ISBN is not valid: check the digits")
		}
		if !s.lookupOn() {
			return library.Found{Code: code}, nil
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		f, err := libraryLookup.Find(ctx, userOf(r), code)
		if err != nil {
			return nil, libraryErr(err)
		}
		return f, nil
	})

	// A cover found by a lookup, small, re-encoded by the NAS (the browser
	// never loads it from outside).
	s.record("GET /api/library/lookup/cover/{n}", "user")
	s.userRaw("GET /api/library/lookup/cover/{n}", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.libraryCtx(r); err != nil {
			writeErr(w, err)
			return
		}
		if !s.lookupOn() {
			writeErr(w, notFound("no cover"))
			return
		}
		n, err := strconv.Atoi(r.PathValue("n"))
		if err != nil || n <= 0 {
			writeErr(w, notFound("no cover"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		_, thumb, ok, err := libraryLookup.CoverImages(ctx, userOf(r), n, loans.MakePhoto)
		if err != nil {
			writeErr(w, libraryErr(err))
			return
		}
		if !ok {
			writeErr(w, notFound("no cover"))
			return
		}
		libraryImageHeaders(w)
		_, _ = w.Write(thumb)
	})

	// Raw body = a photo of a barcode; the NAS reads it (for the browsers
	// that cannot). The photo is not kept.
	s.record("POST /api/library/scan", "user")
	s.userRaw("POST /api/library/scan", func(w http.ResponseWriter, r *http.Request) {
		if _, _, err := s.libraryCtx(r); err != nil {
			writeErr(w, err)
			return
		}
		b, err := s.libraryUpload(w, r)
		if err != nil {
			writeErr(w, err)
			return
		}
		code, err := library.ReadBarcode(b)
		if err != nil {
			writeErr(w, badRequest(err.Error()))
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"code": code})
	})

	// Shares all the caller's items the same way (a family library).
	s.user("PUT /api/library/share-all", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var req library.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		sh, err := s.libraryShare(req)
		if err != nil {
			return nil, err
		}
		var ids []string
		for _, it := range db.List(w) {
			if it.Owns(w) {
				ids = append(ids, it.ID)
			}
		}
		n, err := db.ShareMany(w, ids, sh)
		if err != nil {
			return nil, libraryErr(err)
		}
		s.libraryShareAudit(r, "", sh)
		return map[string]int{"changed": n}, nil
	})

	s.admin("GET /api/library/settings", func(r *http.Request) (any, error) {
		return s.librarySettings(), nil
	})

	s.admin("PUT /api/library/settings", func(r *http.Request) (any, error) {
		var req struct {
			Off bool `json:"off"`
			// Lookup: books looked up on Open Library (absent: unchanged).
			Lookup  *bool `json:"lookup"`
			QuotaMB int   `json:"quotaMb"`
			FileMB  int   `json:"fileMb"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 200 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error {
			set := store.LibraryApp{Off: req.Off, NoLookup: st.LibraryApp.NoLookup, QuotaMB: req.QuotaMB, FileMB: req.FileMB}
			if req.Lookup != nil {
				set.NoLookup = !*req.Lookup
			}
			st.LibraryApp = set
			return nil
		}); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "library", "Home library app turned off")
		} else {
			s.audit(r, "library", "Home library app settings saved")
		}
		return s.librarySettings(), nil
	})

	s.user("GET /api/library/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, libraryErr(err)
		}
		return viewItem(&it, w, s.libraryLoans(), time.Now()), nil
	})

	// Saves the form; rev is the revision it started from (an item changed
	// meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/library/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var in libraryInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		it, err := db.Update(w, r.PathValue("id"), in.Rev, in.Input)
		if err != nil {
			return nil, libraryErr(err)
		}
		it, coverErr := s.libraryCover(r.Context(), db, w, it, in.CoverID)
		v := viewItem(&it, w, s.libraryLoans(), time.Now())
		v.CoverError = coverErr
		return v, nil
	})

	s.user("DELETE /api/library/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, libraryErr(err)
		}
		if err := db.Delete(w, it.ID); err != nil {
			return nil, libraryErr(err)
		}
		s.audit(r, "library", "Deleted "+strconv.Quote(it.Title)+" from the library")
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/library/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var req library.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, libraryErr(err)
		}
		sh, err := s.libraryShare(req)
		if err != nil {
			return nil, err
		}
		it, err := db.SetShare(w, r.PathValue("id"), sh)
		if err != nil {
			return nil, libraryErr(err)
		}
		s.libraryShareAudit(r, it.Title, it.Share)
		return viewItem(&it, w, s.libraryLoans(), time.Now()), nil
	})

	// Lends an item: a loan of the Loans app ("lent", to someone, with the
	// date it should come back and its reminder), with the item's cover as
	// its photo. With "withSharing", the people who see the item see the
	// loan too (and get its reminders).
	s.user("POST /api/library/{id}/lend", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		ldb, _, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var req struct {
			Person      string `json:"person"`
			Since       string `json:"since"`
			Due         string `json:"due"`
			RemindDays  int    `json:"remindDays"`
			Notes       string `json:"notes"`
			WithSharing bool   `json:"withSharing"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		libraryLendMu.Lock()
		defer libraryLendMu.Unlock()
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, libraryErr(err)
		}
		if !it.CanEdit(w) {
			return nil, libraryErr(library.ErrReadOnly)
		}
		if currentLoan(ldb, &it) != nil {
			return nil, &Error{Status: http.StatusConflict, Msg: "It is already lent: mark it as back first."}
		}
		l, err := ldb.Create(w, loans.Input{
			Dir: loans.Lent, What: library.Truncate(it.Title, loans.MaxWhat), Kind: library.LoanKind(it.Kind),
			Person: req.Person, Since: req.Since, Due: req.Due, RemindDays: req.RemindDays, Notes: req.Notes,
		})
		if err != nil {
			return nil, loansErr(err)
		}
		if req.WithSharing && it.Shared() {
			sh := loans.Share{Users: slices.Clone(it.Share.Users), Groups: slices.Clone(it.Share.Groups)}
			if it.Owner != w.User {
				sh.Users = append(sh.Users, it.Owner)
			}
			if got, err := ldb.SetShare(w, l.ID, sh); err == nil {
				l = got
			}
		}
		if !it.Cover.IsZero() {
			cover, _, err1 := db.Cover(w, it.ID, false)
			thumb, _, err2 := db.Cover(w, it.ID, true)
			if err1 == nil && err2 == nil {
				_, _ = ldb.SetPhoto(w, l.ID, cover, thumb, s.loansQuota(ldb, l.Owner))
			}
		}
		it, err = db.SetLoan(w, it.ID, l.ID, l.Owner)
		if err != nil {
			return nil, libraryErr(err)
		}
		return viewItem(&it, w, ldb, time.Now()), nil
	})

	// It is back: the loan goes to the history of the Loans app.
	s.user("POST /api/library/{id}/back", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		ldb, lw, err := s.loansCtx(r)
		if err != nil {
			return nil, err
		}
		libraryBody(r)
		var req struct {
			Date string `json:"date"`
			Note string `json:"note"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, libraryErr(err)
		}
		l := currentLoan(ldb, &it)
		if l == nil {
			return nil, &Error{Status: http.StatusConflict, Msg: "It is not lent at the moment."}
		}
		if _, err := ldb.Return(lw, l.ID, req.Date, req.Note); err != nil {
			if errors.Is(err, loans.ErrNotFound) {
				return nil, &Error{Status: http.StatusForbidden, Msg: "Only the person who lent it (or who the loan is shared with) can mark it as back."}
			}
			return nil, loansErr(err)
		}
		return viewItem(&it, w, ldb, time.Now()), nil
	})

	// Raw body = the picture (re-encoded here: JPEG, shrunk, no metadata).
	s.record("POST /api/library/{id}/cover", "user")
	s.userRaw("POST /api/library/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.libraryCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		it, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, libraryErr(err))
			return
		}
		if !it.CanEdit(who) {
			writeErr(w, libraryErr(library.ErrReadOnly))
			return
		}
		b, err := s.libraryUpload(w, r)
		if err != nil {
			writeErr(w, err)
			return
		}
		cover, thumb, err := loans.MakePhoto(b)
		if err != nil {
			writeErr(w, libraryErr(err))
			return
		}
		it, err = db.SetCover(who, it.ID, cover, thumb, s.libraryQuota(db, it.Owner))
		if err != nil {
			writeErr(w, libraryErr(err))
			return
		}
		writeJSON(w, http.StatusOK, viewItem(&it, who, s.libraryLoans(), time.Now()))
	})

	s.user("DELETE /api/library/{id}/cover", func(r *http.Request) (any, error) {
		db, w, err := s.libraryCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.RemoveCover(w, r.PathValue("id"))
		if err != nil {
			return nil, libraryErr(err)
		}
		return viewItem(&it, w, s.libraryLoans(), time.Now()), nil
	})

	// The cover (?thumb=1: its small copy). Always a JPEG made by the server.
	s.record("GET /api/library/{id}/cover", "user")
	s.userRaw("GET /api/library/{id}/cover", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.libraryCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		b, at, err := db.Cover(who, r.PathValue("id"), r.URL.Query().Get("thumb") != "")
		if err != nil {
			writeErr(w, libraryErr(err))
			return
		}
		libraryImageHeaders(w)
		http.ServeContent(w, r, "", at, bytes.NewReader(b))
	})
}

// libraryImageHeaders: a JPEG made by the NAS, never sniffed nor run.
func libraryImageHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Type", "image/jpeg")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "private, max-age=86400")
}

// libraryUpload reads a picture sent as the raw body (size-limited).
func (s *Server) libraryUpload(w http.ResponseWriter, r *http.Request) ([]byte, error) {
	var max int64
	s.store.Read(func(st *store.State) { _, max = libraryLimits(st) })
	tooBig := &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)}
	if r.ContentLength > max {
		return nil, tooBig
	}
	var buf bytes.Buffer
	if _, err := io.Copy(&buf, http.MaxBytesReader(w, r.Body, max)); err != nil {
		return nil, tooBig
	}
	if buf.Len() == 0 {
		return nil, badRequest("the file is empty")
	}
	return buf.Bytes(), nil
}

// librarySettings is the administrator's view of the app.
func (s *Server) librarySettings() map[string]any {
	var set store.LibraryApp
	s.store.Read(func(st *store.State) { set = st.LibraryApp })
	count := 0
	if _, err := os.Stat(s.libraryDir()); err == nil {
		if db, err := s.libraryDB(); err == nil {
			count = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = libraryDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = libraryDefaultFileMB
	}
	return map[string]any{"off": set.Off, "lookup": !set.NoLookup, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count}
}
