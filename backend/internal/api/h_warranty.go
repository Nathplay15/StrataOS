package api

import (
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
	"strataos/internal/i18n"
	"strataos/internal/store"
	"strataos/internal/warranty"
)

// The "Warranties and invoices" app: the home inventory of a family
// (internal/warranty), kept in <data dir>/warranty. Each item is private or
// shared with people or groups; every route checks that the caller may see
// (or change) the item, and another account's private item answers "not
// found". A daily pass reminds the owner before a warranty ends, and the
// list can be exported for the insurance (PDF with photos and values, or a
// spreadsheet).

// warrantyStores: the inventory of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var warrantyStores sync.Map // data dir → *warrantyHolder

type warrantyHolder struct {
	once sync.Once
	db   *warranty.Store
	err  error
}

func (s *Server) warrantyDir() string { return filepath.Join(s.dataDir, "warranty") }

func (s *Server) warrantyDB() (*warranty.Store, error) {
	v, _ := warrantyStores.LoadOrStore(s.dataDir, &warrantyHolder{})
	h := v.(*warrantyHolder)
	h.once.Do(func() { h.db, h.err = warranty.Open(s.warrantyDir()) })
	return h.db, h.err
}

// warrantyGroupsOf returns the groups of an account (a variable for tests).
var warrantyGroupsOf = accounts.AllGroupNames

// warrantyGroups lists the groups items can be shared with (variable for tests).
var warrantyGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// warrantyUserGone forgets the items of a deleted account.
func (s *Server) warrantyUserGone(name string) {
	if _, err := os.Stat(s.warrantyDir()); err != nil {
		return
	}
	if db, err := s.warrantyDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	warrantyDefaultQuotaMB = 2048
	warrantyDefaultFileMB  = 50
)

func warrantyLimits(st *store.State) (quota, file int64) {
	q, f := st.WarrantyApp.QuotaMB, st.WarrantyApp.FileMB
	if q <= 0 {
		q = warrantyDefaultQuotaMB
	}
	if f <= 0 {
		f = warrantyDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// warrantyCtx checks that the app is on and returns the store and the caller.
func (s *Server) warrantyCtx(r *http.Request) (*warranty.Store, warranty.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.WarrantyApp.Off })
	if off {
		return nil, warranty.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Warranties and invoices app is turned off by the administrator."}
	}
	db, err := s.warrantyDB()
	if err != nil {
		return nil, warranty.Who{}, err
	}
	me := userOf(r)
	return db, warranty.Who{User: me, Groups: warrantyGroupsOf(me)}, nil
}

// warrantyQuota checks the space left to the owner of an item.
func (s *Server) warrantyQuota(db *warranty.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = warrantyLimits(st) })
		if db.Usage(owner)+add > limit {
			return warranty.ErrQuota
		}
		return nil
	}
}

// warrantyErr turns the errors of the store into API errors.
func warrantyErr(err error) error {
	var ve *warranty.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, warranty.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, warranty.ErrReadOnly), errors.Is(err, warranty.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, warranty.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This item was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, warranty.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for the inventory on this account: delete photos or files, or ask an administrator for more."}
	case errors.Is(err, warranty.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// warrantyItem is an item as the pages see it.
type warrantyItem struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Brand       string          `json:"brand"`
	Model       string          `json:"model"`
	Serial      string          `json:"serial"`
	Room        string          `json:"room"`
	Purchased   string          `json:"purchased"`
	Price       int64           `json:"price"`
	Currency    string          `json:"currency"`
	Shop        string          `json:"shop"`
	WarrantyEnd string          `json:"warrantyEnd"`
	RemindDays  int             `json:"remindDays"`
	Notes       string          `json:"notes"`
	Owner       string          `json:"owner"`
	Mine        bool            `json:"mine"`
	Shared      bool            `json:"shared"`
	CanEdit     bool            `json:"canEdit"`
	Share       warranty.Share  `json:"share"`
	Files       []warranty.File `json:"files"`
	// Cover: the first photo (its file id, "" none).
	Cover string `json:"cover"`
	// DaysLeft until the end of the warranty (null without one).
	DaysLeft  *int      `json:"daysLeft"`
	Rev       int       `json:"rev"`
	Updated   time.Time `json:"updated"`
	UpdatedBy string    `json:"updatedBy"`
}

func viewWarranty(it *warranty.Item, w warranty.Who, today time.Time) warrantyItem {
	v := warrantyItem{
		ID: it.ID, Name: it.Name, Brand: it.Brand, Model: it.Model, Serial: it.Serial, Room: it.Room, Purchased: it.Purchased,
		Price: it.Price, Currency: it.Currency, Shop: it.Shop, WarrantyEnd: it.WarrantyEnd, RemindDays: it.RemindDays, Notes: it.Notes,
		Owner: it.Owner, Mine: it.Owns(w), Shared: it.Shared(), CanEdit: it.CanEdit(w), Files: nonNil(it.Files),
		Rev: it.Rev, Updated: it.Updated, UpdatedBy: it.UpdatedBy,
	}
	if d, ok := it.DaysLeft(today); ok {
		v.DaysLeft = &d
	}
	for _, f := range it.Files {
		if f.Kind == warranty.KindPhoto && photoTypes[f.Type] {
			v.Cover = f.ID
			break
		}
	}
	// Who else sees it is the owner's business.
	if it.Owns(w) {
		v.Share = it.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// warrantyBody limits a JSON body.
func warrantyBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
}

// photoTypes are the pictures shown in the pages (never SVG: it can hold
// scripts).
var photoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true}

// warrantySelect returns the items of the caller kept by the filters of an
// export (?q= words, ?room=, ?ids=a,b).
func warrantySelect(db *warranty.Store, w warranty.Who, q url.Values) []warranty.Item {
	items := db.List(w)
	room, words := q.Get("room"), q.Get("q")
	var ids []string
	if v := q.Get("ids"); v != "" {
		ids = strings.Split(v, ",")
	}
	return slices.DeleteFunc(items, func(it warranty.Item) bool {
		return (q.Has("room") && warranty.Fold(it.Room) != warranty.Fold(room)) ||
			!warranty.Matches(&it, words) || (ids != nil && !slices.Contains(ids, it.ID))
	})
}

// warrantyT translates a label of an export; the standard PDF fonts show
// Western European characters only, other languages keep the English.
func warrantyT(lang string, pdf bool) func(string) string {
	return func(s string) string {
		t := i18n.T(lang, s)
		if pdf && !warranty.Encodable(t) {
			return s
		}
		return t
	}
}

func (s *Server) warrantyRoutes() {
	s.user("GET /api/warranty", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		out := []warrantyItem{}
		for _, it := range db.List(w) {
			out = append(out, viewWarranty(&it, w, now))
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = warrantyLimits(st) })
		return map[string]any{
			"items": out, "rooms": db.Rooms(w),
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/warranty", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		warrantyBody(r)
		var in warranty.Input
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		it, err := db.Create(w, in)
		if err != nil {
			return nil, warrantyErr(err)
		}
		return viewWarranty(&it, w, time.Now()), nil
	})

	// Who an item can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/warranty/people", func(r *http.Request) (any, error) {
		if _, _, err := s.warrantyCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(warrantyGroups())}, nil
	})

	s.user("GET /api/warranty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, warrantyErr(err)
		}
		return viewWarranty(&it, w, time.Now()), nil
	})

	// Saves the editor's changes; rev is the revision it started from (an
	// item changed meanwhile answers 409 and is not overwritten).
	s.user("PUT /api/warranty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		warrantyBody(r)
		var in struct {
			warranty.Input
			Rev int `json:"rev"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		it, err := db.Update(w, r.PathValue("id"), in.Rev, in.Input)
		if err != nil {
			return nil, warrantyErr(err)
		}
		return viewWarranty(&it, w, time.Now()), nil
	})

	s.user("DELETE /api/warranty/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		it, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, warrantyErr(err)
		}
		if err := db.Delete(w, it.ID); err != nil {
			return nil, warrantyErr(err)
		}
		s.audit(r, "warranty", "Deleted the item "+strconv.Quote(it.Name)+" of the inventory")
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/warranty/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		warrantyBody(r)
		var req warranty.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, warrantyErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > warranty.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := warrantyGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		it, err := db.SetShare(w, r.PathValue("id"), warranty.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, warrantyErr(err)
		}
		who := slices.Clone(it.Share.Users)
		for _, g := range it.Share.Groups {
			who = append(who, "@"+g)
		}
		mode := "read only"
		if it.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "warranty", "Inventory item "+strconv.Quote(it.Name)+" made private")
		} else {
			s.audit(r, "warranty", fmt.Sprintf("Inventory item %q shared with %s (%s)", it.Name, strings.Join(who, ", "), mode))
		}
		return viewWarranty(&it, w, time.Now()), nil
	})

	s.user("DELETE /api/warranty/{id}/files/{fid}", func(r *http.Request) (any, error) {
		db, w, err := s.warrantyCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, warrantyErr(db.RemoveFile(w, r.PathValue("id"), r.PathValue("fid")))
	})

	// Raw body = the file; ?name= its name, ?kind= photo | invoice | manual | other.
	s.record("POST /api/warranty/{id}/files", "user")
	s.userRaw("POST /api/warranty/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		lang := s.reqLang(r)
		db, who, err := s.warrantyCtx(r)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		it, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErrLang(w, warrantyErr(err), lang)
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = warrantyLimits(st) })
		if r.ContentLength > max {
			writeErrLang(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)}, lang)
			return
		}
		// The type comes from the content, never from the browser.
		head := make([]byte, 512)
		k, _ := io.ReadFull(r.Body, head)
		ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
		kind := r.URL.Query().Get("kind")
		if kind == warranty.KindPhoto && !photoTypes[ctype] {
			writeErrLang(w, badRequest("this file is not a photo (JPEG, PNG, GIF or WebP)"), lang)
			return
		}
		body := io.MultiReader(strings.NewReader(string(head[:k])), r.Body)
		f, err := db.AddFile(who, it.ID, kind, r.URL.Query().Get("name"), ctype, body, max, s.warrantyQuota(db, it.Owner))
		if err != nil {
			writeErrLang(w, warrantyErr(err), lang)
			return
		}
		if kind == warranty.KindPhoto {
			// A small upright copy for the list and the PDF.
			if fh, _, err := db.OpenFile(who, it.ID, f.ID); err == nil {
				src, err := io.ReadAll(fh)
				fh.Close()
				if err == nil {
					if th, err := warranty.MakeThumb(src); err == nil {
						_ = db.SetThumb(it.ID, f.ID, th)
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, f)
	})

	// A file of an item (?thumb=1: the small copy of a photo; ?download=1:
	// saved rather than shown).
	s.record("GET /api/warranty/{id}/files/{fid}", "user")
	s.userRaw("GET /api/warranty/{id}/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		lang := s.reqLang(r)
		db, who, err := s.warrantyCtx(r)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, max-age=3600")
		q := r.URL.Query()
		if q.Get("thumb") != "" {
			b, err := db.Thumb(who, r.PathValue("id"), r.PathValue("fid"))
			if err == nil && b != nil {
				h.Set("Content-Type", "image/jpeg")
				_, _ = w.Write(b)
				return
			}
			if err != nil {
				writeErrLang(w, warrantyErr(err), lang)
				return
			}
			// No small copy (WebP): the photo itself.
		}
		f, meta, err := db.OpenFile(who, r.PathValue("id"), r.PathValue("fid"))
		if err != nil {
			writeErrLang(w, warrantyErr(err), lang)
			return
		}
		defer f.Close()
		disp := "attachment"
		if (photoTypes[meta.Type] || meta.Type == "application/pdf") && q.Get("download") == "" {
			disp = "inline"
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(meta.Name))
		ct := meta.Type
		if !photoTypes[ct] && ct != "application/pdf" {
			ct = "application/octet-stream"
		}
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", meta.Added, f)
	})

	// The list for the insurance: a PDF with the photos and values.
	s.record("GET /api/warranty/export.pdf", "user")
	s.userRaw("GET /api/warranty/export.pdf", func(w http.ResponseWriter, r *http.Request) {
		s.warrantyExport(w, r, true)
	})
	s.record("GET /api/warranty/export.csv", "user")
	s.userRaw("GET /api/warranty/export.csv", func(w http.ResponseWriter, r *http.Request) {
		s.warrantyExport(w, r, false)
	})

	s.admin("GET /api/warranty/settings", func(r *http.Request) (any, error) {
		return s.warrantySettings(), nil
	})

	s.admin("PUT /api/warranty/settings", func(r *http.Request) (any, error) {
		var req store.WarrantyApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 1024 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.WarrantyApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "warranty", "Warranties and invoices app turned off")
		} else {
			s.audit(r, "warranty", "Warranties and invoices app settings saved")
		}
		return s.warrantySettings(), nil
	})
}

func (s *Server) warrantyExport(w http.ResponseWriter, r *http.Request, pdf bool) {
	lang := s.reqLang(r)
	if l := r.URL.Query().Get("lang"); i18n.Valid(l) {
		lang = l // a download link: the language of the interface
	}
	db, who, err := s.warrantyCtx(r)
	if err != nil {
		writeErrLang(w, err, lang)
		return
	}
	items := warrantySelect(db, who, r.URL.Query())
	now := time.Now()
	t := warrantyT(lang, pdf)
	o := warranty.ExportOptions{
		Title: t("Home inventory"), Lang: lang, Today: now, T: t,
		Cover: func(it *warranty.Item) []byte { return db.Cover(who, it) },
	}
	date := warranty.FormatDate(now.Format(time.DateOnly), lang)
	o.Lines = []string{
		strings.NewReplacer("{0}", date, "{1}", who.User).Replace(t("Made on {0} by {1}")),
		strings.NewReplacer("{0}", strconv.Itoa(len(items)), "{1}", warranty.TotalsText(items, lang)).Replace(t("Items: {0} · Total value: {1}")),
	}
	name := "inventory-" + now.Format(time.DateOnly)
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	if pdf {
		h.Set("Content-Type", "application/pdf")
		h.Set("Content-Disposition", "attachment; filename=\""+name+".pdf\"")
		err = warranty.WritePDF(w, items, o)
	} else {
		h.Set("Content-Type", "text/csv; charset=utf-8")
		h.Set("Content-Disposition", "attachment; filename=\""+name+".csv\"")
		err = warranty.WriteCSV(w, items, o)
	}
	if err != nil {
		s.store.Log("warning", "warranty", who.User, "Inventory export failed: "+err.Error())
		return
	}
	s.audit(r, "warranty", fmt.Sprintf("Inventory exported (%d items)", len(items)))
}

// warrantySettings is the administrator's view of the app.
func (s *Server) warrantySettings() map[string]any {
	var set store.WarrantyApp
	s.store.Read(func(st *store.State) { set = st.WarrantyApp })
	count := 0
	if _, err := os.Stat(s.warrantyDir()); err == nil {
		if db, err := s.warrantyDB(); err == nil {
			count = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = warrantyDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = warrantyDefaultFileMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count}
}

// warrantyLoop reminds the owners of the warranties that end soon (each
// item reminded once per end date, at the delay it asks for).
func (s *Server) warrantyLoop() {
	time.Sleep(4 * time.Minute)
	for {
		s.warrantyRemind(time.Now())
		time.Sleep(time.Hour)
	}
}

// warrantyKey is the reminder text (a server text key: each reader sees it
// in their language).
const warrantyKey = "The warranty of {0} ends on {1} ({2} days left). Check that it works well, and keep the invoice at hand."

func (s *Server) warrantyRemind(now time.Time) int {
	off := false
	s.store.Read(func(st *store.State) { off = st.WarrantyApp.Off })
	if off {
		return 0
	}
	if _, err := os.Stat(s.warrantyDir()); err != nil {
		return 0 // never used
	}
	db, err := s.warrantyDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, it := range db.Due(now) {
		days, _ := it.DaysLeft(now)
		s.warrantyNotify(it.Owner, it.Name, it.WarrantyEnd, days)
		db.MarkReminded(it.ID, it.WarrantyEnd)
		n++
	}
	return n
}

// warrantyNotify tells the owner of an item: administrators through the
// NAS notification channels, other users by email when they have an address
// and the NAS can send mail.
func (s *Server) warrantyNotify(owner, name, end string, days int) {
	var u store.User
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) {
		if x := st.User(owner); x != nil {
			u = *x
		}
		set, lang = st.Settings, st.MessageLang()
	})
	const subject = "Warranty ending soon"
	if u.Role == "admin" {
		s.notifyKey("info", subject, warrantyKey, name, end, strconv.Itoa(days))
		return
	}
	if u.Email == "" || set.SMTPHost == "" {
		return
	}
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	s.bg.Go(func() {
		msg := i18n.Key(lang, warrantyKey, name, warranty.FormatDate(end, lang), strconv.Itoa(days))
		if err := mailTo(set, u.Email, i18n.T(lang, subject), msg); err != nil {
			s.store.Log("warning", "warranty", owner, "Warranty reminder not sent: "+err.Error())
		}
	})
}

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.WarrantyApp.Off {
		out = append(out, "warranty")
	}
	return out
}
