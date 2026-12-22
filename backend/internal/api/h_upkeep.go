package api

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/i18n"
	"strataos/internal/store"
	"strataos/internal/upkeep"
)

// The Upkeep app: the maintenance logbook of the house and the cars
// (internal/upkeep), kept in <data dir>/upkeep. An asset is private to its
// owner or shared with people or groups; every route checks that the
// caller may read (or change) it, and another account's private asset
// answers "not found". A pass every hour reminds the people of an asset
// (push to their phones and browsers, and email) when a task comes due.

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.UpkeepApp.Off {
		out = append(out, "upkeep")
	}
	return out
}

// upkeepStores: the logbook of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var upkeepStores sync.Map // data dir → *upkeepHolder

type upkeepHolder struct {
	once sync.Once
	db   *upkeep.Store
	err  error
}

func (s *Server) upkeepDir() string { return filepath.Join(s.dataDir, "upkeep") }

func (s *Server) upkeepDB() (*upkeep.Store, error) {
	v, _ := upkeepStores.LoadOrStore(s.dataDir, &upkeepHolder{})
	h := v.(*upkeepHolder)
	h.once.Do(func() { h.db, h.err = upkeep.Open(s.upkeepDir()) })
	return h.db, h.err
}

// upkeepGroupsOf returns the groups of an account (a variable for tests).
var upkeepGroupsOf = accounts.AllGroupNames

// upkeepGroups lists the groups assets can be shared with (variable for tests).
var upkeepGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// upkeepUserGone forgets the assets of a deleted account.
func (s *Server) upkeepUserGone(name string) {
	if _, err := os.Stat(s.upkeepDir()); err != nil {
		return // never used
	}
	if db, err := s.upkeepDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	upkeepDefaultQuotaMB = 1024
	upkeepDefaultFileMB  = 25
)

var (
	currencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	isoDateRe  = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func upkeepLimits(st *store.State) (quota, file int64) {
	q, f := st.UpkeepApp.QuotaMB, st.UpkeepApp.FileMB
	if q <= 0 {
		q = upkeepDefaultQuotaMB
	}
	if f <= 0 {
		f = upkeepDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

func upkeepCurrency(st *store.State) string {
	if c := st.UpkeepApp.Currency; currencyRe.MatchString(c) {
		return c
	}
	return "EUR"
}

// upkeepCtx checks that the app is on and returns the logbook and the caller.
func (s *Server) upkeepCtx(r *http.Request) (*upkeep.Store, upkeep.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.UpkeepApp.Off })
	if off {
		return nil, upkeep.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Upkeep app is turned off by the administrator."}
	}
	db, err := s.upkeepDB()
	if err != nil {
		return nil, upkeep.Who{}, err
	}
	me := userOf(r)
	return db, upkeep.Who{User: me, Groups: upkeepGroupsOf(me)}, nil
}

// upkeepQuota checks the space left to the owner of an asset.
func (s *Server) upkeepQuota(db *upkeep.Store, owner string) func(int64) error {
	return func(add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = upkeepLimits(st) })
		if db.Usage(owner)+add > limit {
			return upkeep.ErrQuota
		}
		return nil
	}
}

// upkeepErr turns the errors of the logbook into API errors.
func upkeepErr(err error) error {
	var ve *upkeep.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, upkeep.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, upkeep.ErrReadOnly), errors.Is(err, upkeep.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, upkeep.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for the logbook on this account: delete old invoices, or ask an administrator for more."}
	case errors.Is(err, upkeep.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// mileage is the last known mileage of a vehicle.
type mileage struct {
	Km   int    `json:"km"`
	Date string `json:"date"`
}

// assetSummary is an asset in the list.
type assetSummary struct {
	ID       string       `json:"id"`
	Kind     string       `json:"kind"`
	Name     string       `json:"name"`
	Model    string       `json:"model"`
	Year     int          `json:"year"`
	Plate    string       `json:"plate"`
	Owner    string       `json:"owner"`
	Mine     bool         `json:"mine"`
	Shared   bool         `json:"shared"`
	CanEdit  bool         `json:"canEdit"`
	Mileage  *mileage     `json:"mileage"`
	Next     *upkeep.Due  `json:"next"`
	Late     int          `json:"late"`
	Soon     int          `json:"soon"`
	Costs    upkeep.Costs `json:"costs"`
	Entries  int          `json:"entries"`
	Updated  time.Time    `json:"updated"`
	LastDone string       `json:"lastDone"`
}

// taskView is a task with when it is next due.
type taskView struct {
	upkeep.Task
	Due upkeep.Due `json:"due"`
}

// assetView is a whole asset.
type assetView struct {
	assetSummary
	Since     string              `json:"since"`
	Notes     string              `json:"notes"`
	Share     upkeep.Share        `json:"share"`
	Events    []upkeep.Event      `json:"events"`
	Tasks     []taskView          `json:"tasks"`
	Readings  []upkeep.Reading    `json:"readings"`
	Files     []upkeep.Attachment `json:"files"`
	KmPerYear int                 `json:"kmPerYear"`
	Created   time.Time           `json:"created"`
	UpdatedBy string              `json:"updatedBy"`
}

func summarizeAsset(a *upkeep.Asset, w upkeep.Who, now time.Time) assetSummary {
	v := assetSummary{
		ID: a.ID, Kind: a.Kind, Name: a.Name, Model: a.Model, Year: a.Year, Plate: a.Plate, Owner: a.Owner,
		Mine: a.Owns(w), Shared: a.Shared(), CanEdit: a.CanEdit(w), Costs: a.CostsOf(now), Entries: len(a.Events), Updated: a.Updated,
	}
	if upkeep.Vehicle(a.Kind) {
		if km, d := a.Mileage(); d != "" {
			v.Mileage = &mileage{Km: km, Date: d}
		}
	}
	if len(a.Events) > 0 {
		v.LastDone = a.Events[0].Date
	}
	due := a.DueAll(now)
	for i, d := range due {
		switch d.Status {
		case upkeep.StatusOverdue:
			v.Late++
		case upkeep.StatusSoon:
			v.Soon++
		}
		if v.Next == nil && d.Status != upkeep.StatusUnknown {
			v.Next = &due[i]
		}
	}
	return v
}

func viewAsset(a *upkeep.Asset, w upkeep.Who, now time.Time) assetView {
	v := assetView{
		assetSummary: summarizeAsset(a, w, now), Since: a.Since, Notes: a.Notes, Events: nonNil(a.Events),
		Readings: nonNil(a.Readings), Files: nonNil(a.Files), KmPerYear: a.KmPerYear(), Created: a.Created, UpdatedBy: a.UpdatedBy,
		Tasks: []taskView{},
	}
	for i := range a.Tasks {
		v.Tasks = append(v.Tasks, taskView{Task: a.Tasks[i], Due: a.DueOf(&a.Tasks[i], now)})
	}
	slices.SortStableFunc(v.Tasks, func(x, y taskView) int { return upkeep.CompareDue(x.Due, y.Due) })
	// Who else has it is the owner's business.
	if a.Owns(w) {
		v.Share = a.Share
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

// upkeepBody limits a JSON body.
func upkeepBody(r *http.Request) { r.Body = http.MaxBytesReader(nil, r.Body, 64<<10) }

// upkeepFileTypes are the files shown in the browser (never HTML or SVG:
// they can hold scripts); the others are downloaded.
var upkeepFileTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "application/pdf": true}

// upkeepDueItem is a task coming up, for the "Coming up" list.
type upkeepDueItem struct {
	upkeep.Due
	Asset string `json:"asset"`
	Name  string `json:"name"`
	Kind  string `json:"kind"`
}

func (s *Server) upkeepRoutes() {
	s.user("GET /api/upkeep", func(r *http.Request) (any, error) {
		db, w, err := s.upkeepCtx(r)
		if err != nil {
			return nil, err
		}
		now := time.Now()
		list := db.List(w)
		out := []assetSummary{}
		due := []upkeepDueItem{}
		var year int64
		for i := range list {
			a := &list[i]
			sum := summarizeAsset(a, w, now)
			out = append(out, sum)
			year += sum.Costs.ThisYear
			for _, d := range a.DueAll(now) {
				// Coming up: late, within the reminder delay, or in the next 60 days.
				if d.Status == upkeep.StatusOverdue || d.Status == upkeep.StatusSoon || (d.Days != nil && *d.Days <= 60) {
					due = append(due, upkeepDueItem{Due: d, Asset: a.ID, Name: a.Name, Kind: a.Kind})
				}
			}
		}
		slices.SortStableFunc(due, func(x, y upkeepDueItem) int { return upkeep.CompareDue(x.Due, y.Due) })
		var limit int64
		var cur string
		s.store.Read(func(st *store.State) { limit, _ = upkeepLimits(st); cur = upkeepCurrency(st) })
		return map[string]any{
			"assets": out, "due": due, "currency": cur, "spentThisYear": year,
			"space": map[string]int64{"used": db.Usage(w.User), "limit": limit},
		}, nil
	})

	s.user("POST /api/upkeep/assets", func(r *http.Request) (any, error) {
		db, w, err := s.upkeepCtx(r)
		if err != nil {
			return nil, err
		}
		upkeepBody(r)
		var in upkeep.AssetInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		a, err := db.Create(w, in, s.upkeepQuota(db, w.User))
		if err != nil {
			return nil, upkeepErr(err)
		}
		return viewAsset(&a, w, time.Now()), nil
	})

	s.user("GET /api/upkeep/assets/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.upkeepCtx(r)
		if err != nil {
			return nil, err
		}
		a, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, upkeepErr(err)
		}
		return viewAsset(&a, w, time.Now()), nil
	})

	// change runs one change of an asset and answers the asset.
	change := func(pattern string, fn func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error)) {
		s.user(pattern, func(r *http.Request) (any, error) {
			db, w, err := s.upkeepCtx(r)
			if err != nil {
				return nil, err
			}
			upkeepBody(r)
			a, err := fn(db, w, r)
			if err != nil {
				return nil, upkeepErr(err)
			}
			return viewAsset(&a, w, time.Now()), nil
		})
	}

	change("PUT /api/upkeep/assets/{id}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.AssetInput
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		return db.Update(w, r.PathValue("id"), in)
	})

	s.user("DELETE /api/upkeep/assets/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.upkeepCtx(r)
		if err != nil {
			return nil, err
		}
		a, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, upkeepErr(err)
		}
		if err := db.Delete(w, a.ID); err != nil {
			return nil, upkeepErr(err)
		}
		s.audit(r, "upkeep", "Deleted "+strconv.Quote(a.Name)+" from the logbook")
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	s.user("PUT /api/upkeep/assets/{id}/share", func(r *http.Request) (any, error) {
		db, w, err := s.upkeepCtx(r)
		if err != nil {
			return nil, err
		}
		upkeepBody(r)
		var req upkeep.Share
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, upkeepErr(err)
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > upkeep.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := map[string]bool{}
		for _, g := range upkeepGroups() {
			known[g] = true
		}
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !known[g] {
				return nil, badRequest("unknown group: " + g)
			}
		}
		a, err := db.SetShare(w, r.PathValue("id"), upkeep.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return nil, upkeepErr(err)
		}
		who := append(slices.Clone(a.Share.Users), prefixedAt(a.Share.Groups)...)
		mode := "read only"
		if a.Share.Edit {
			mode = "can edit"
		}
		if len(who) == 0 {
			s.audit(r, "upkeep", strconv.Quote(a.Name)+" of the logbook made private")
		} else {
			s.audit(r, "upkeep", fmt.Sprintf("%q of the logbook shared with %s (%s)", a.Name, strings.Join(who, ", "), mode))
		}
		return viewAsset(&a, w, time.Now()), nil
	})

	// Who an asset can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/upkeep/people", func(r *http.Request) (any, error) {
		if _, _, err := s.upkeepCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(upkeepGroups())}, nil
	})

	change("POST /api/upkeep/assets/{id}/events", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.EventInput
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		a, _, err := db.AddEvent(w, r.PathValue("id"), in)
		return a, err
	})
	change("PUT /api/upkeep/assets/{id}/events/{eid}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.EventInput
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		return db.UpdateEvent(w, r.PathValue("id"), r.PathValue("eid"), in)
	})
	change("DELETE /api/upkeep/assets/{id}/events/{eid}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		return db.DeleteEvent(w, r.PathValue("id"), r.PathValue("eid"))
	})
	change("POST /api/upkeep/assets/{id}/tasks", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.TaskInput
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		return db.AddTask(w, r.PathValue("id"), in)
	})
	change("PUT /api/upkeep/assets/{id}/tasks/{tid}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.TaskInput
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		return db.UpdateTask(w, r.PathValue("id"), r.PathValue("tid"), in)
	})
	change("DELETE /api/upkeep/assets/{id}/tasks/{tid}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		return db.DeleteTask(w, r.PathValue("id"), r.PathValue("tid"))
	})
	change("POST /api/upkeep/assets/{id}/readings", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		var in upkeep.Reading
		if err := decode(r, &in); err != nil {
			return upkeep.Asset{}, err
		}
		return db.AddReading(w, r.PathValue("id"), in)
	})
	change("DELETE /api/upkeep/assets/{id}/readings/{date}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		return db.DeleteReading(w, r.PathValue("id"), r.PathValue("date"))
	})
	change("DELETE /api/upkeep/assets/{id}/files/{fid}", func(db *upkeep.Store, w upkeep.Who, r *http.Request) (upkeep.Asset, error) {
		return db.RemoveFile(w, r.PathValue("id"), r.PathValue("fid"))
	})

	// Raw body = the file; ?name= its name, ?event= the entry it belongs to.
	s.record("POST /api/upkeep/assets/{id}/files", "user")
	s.userRaw("POST /api/upkeep/assets/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.upkeepCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		a, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, upkeepErr(err))
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = upkeepLimits(st) })
		if r.ContentLength > max {
			writeErr(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)})
			return
		}
		// The type comes from the content, never from the browser.
		head := make([]byte, 512)
		k, _ := io.ReadFull(r.Body, head)
		ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
		body := io.MultiReader(strings.NewReader(string(head[:k])), r.Body)
		q := r.URL.Query()
		f, err := db.AddFile(who, a.ID, q.Get("event"), q.Get("name"), ctype, body, max, s.upkeepQuota(db, a.Owner))
		if err != nil {
			writeErr(w, upkeepErr(err))
			return
		}
		writeJSON(w, http.StatusOK, f)
	})

	s.record("GET /api/upkeep/assets/{id}/files/{fid}", "user")
	s.userRaw("GET /api/upkeep/assets/{id}/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.upkeepCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		f, a, err := db.OpenFile(who, r.PathValue("id"), r.PathValue("fid"))
		if err != nil {
			writeErr(w, upkeepErr(err))
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, max-age=3600")
		ct, disp := a.Type, "inline"
		if !upkeepFileTypes[ct] {
			ct, disp = "application/octet-stream", "attachment"
		}
		if r.URL.Query().Get("download") != "" {
			disp = "attachment"
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(a.Name))
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", a.Added, f)
	})

	// The history as a spreadsheet (CSV), for a buyer or an insurer.
	s.record("GET /api/upkeep/assets/{id}/export.csv", "user")
	s.userRaw("GET /api/upkeep/assets/{id}/export.csv", func(w http.ResponseWriter, r *http.Request) {
		db, who, err := s.upkeepCtx(r)
		if err != nil {
			writeErr(w, err)
			return
		}
		a, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErr(w, upkeepErr(err))
			return
		}
		lang := r.URL.Query().Get("lang")
		if !i18n.Valid(lang) {
			lang = "en"
		}
		name := upkeep.CleanFileName(strings.NewReplacer("/", "-", ":", "-").Replace(a.Name))
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name+".csv"))
		_ = upkeepCSV(w, &a, lang)
	})

	s.admin("GET /api/upkeep/settings", func(r *http.Request) (any, error) {
		return s.upkeepSettings(), nil
	})

	s.admin("PUT /api/upkeep/settings", func(r *http.Request) (any, error) {
		upkeepBody(r)
		var req store.UpkeepApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Currency = strings.ToUpper(strings.TrimSpace(req.Currency))
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 1024 || (req.Currency != "" && !currencyRe.MatchString(req.Currency)) {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.UpkeepApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "upkeep", "Upkeep app turned off")
		} else {
			s.audit(r, "upkeep", "Upkeep app settings saved")
		}
		return s.upkeepSettings(), nil
	})
}

func prefixedAt(in []string) []string {
	out := make([]string, len(in))
	for i, x := range in {
		out[i] = "@" + x
	}
	return out
}

// upkeepSettings is the administrator's view of the app.
func (s *Server) upkeepSettings() map[string]any {
	var set store.UpkeepApp
	var cur string
	s.store.Read(func(st *store.State) { set = st.UpkeepApp; cur = upkeepCurrency(st) })
	count := 0
	if _, err := os.Stat(s.upkeepDir()); err == nil {
		if db, err := s.upkeepDB(); err == nil {
			count = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = upkeepDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = upkeepDefaultFileMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "currency": cur, "count": count}
}

// upkeepCSV writes the history of an asset as CSV (headers in lang).
func upkeepCSV(w io.Writer, a *upkeep.Asset, lang string) error {
	cw := csv.NewWriter(w)
	tasks := map[string]string{}
	for _, t := range a.Tasks {
		tasks[t.ID] = t.Title
	}
	files := map[string][]string{}
	for _, f := range a.Files {
		if f.Event != "" {
			files[f.Event] = append(files[f.Event], f.Name)
		}
	}
	h := []string{"Date", "Work done", "Task", "Cost", "Mileage (km)", "Done by", "Notes", "Invoices"}
	for i := range h {
		h[i] = i18n.T(lang, h[i])
	}
	if err := cw.Write(h); err != nil {
		return err
	}
	for _, e := range a.Events {
		cost, km := "", ""
		if e.Cost > 0 {
			cost = fmt.Sprintf("%d.%02d", e.Cost/100, e.Cost%100)
		}
		if e.Km > 0 {
			km = strconv.Itoa(e.Km)
		}
		if err := cw.Write([]string{e.Date, csvSafe(e.Title), csvSafe(tasks[e.Task]), cost, km, csvSafe(e.Provider), csvSafe(e.Notes), csvSafe(strings.Join(files[e.ID], ", "))}); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// csvSafe keeps a spreadsheet from reading a cell as a formula.
func csvSafe(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

/* ---------- Reminders ---------- */

// upkeepLoop reminds the people of an asset when a task comes due (once
// per occurrence), in the daytime.
func (s *Server) upkeepLoop() {
	select {
	case <-time.After(5 * time.Minute):
	case <-s.loopStop:
		return
	}
	for {
		if h := time.Now().Hour(); h >= 9 && h < 20 {
			s.upkeepRemind(time.Now(), s.upkeepSend)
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
	upkeepSubject   = "Upkeep reminder"
	upkeepKeyDate   = "{0}: {1} is due on {2}."
	upkeepKeyLate   = "{0}: {1} is late (it was due on {2})."
	upkeepKeyKm     = "{0}: {1} is due at {2} km ({3} km left)."
	upkeepKeyKmLate = "{0}: {1} is late (it was due at {2} km)."
)

// upkeepMessage is the reminder of a task: a key and its arguments.
func upkeepMessage(a *upkeep.Asset, d upkeep.Due) (string, []string) {
	kmFirst := d.KmLeft != nil && (d.Date == "" || (d.KmDate != "" && d.KmDate < d.Date) || *d.KmLeft <= upkeep.DefaultRemindKm)
	switch {
	case kmFirst && *d.KmLeft <= 0:
		return upkeepKeyKmLate, []string{a.Name, d.Title, strconv.Itoa(d.Km)}
	case kmFirst:
		return upkeepKeyKm, []string{a.Name, d.Title, strconv.Itoa(d.Km), strconv.Itoa(*d.KmLeft)}
	case d.Status == upkeep.StatusOverdue:
		return upkeepKeyLate, []string{a.Name, d.Title, d.Date}
	}
	date := d.Date
	if date == "" {
		date = d.KmDate
	}
	return upkeepKeyDate, []string{a.Name, d.Title, date}
}

// upkeepPeople are the accounts told about an asset: its owner and the
// people and groups it is shared with.
func (s *Server) upkeepPeople(a *upkeep.Asset) []store.User {
	var out []store.User
	s.store.Read(func(st *store.State) {
		for _, u := range st.Users {
			if u.Disabled {
				continue
			}
			w := upkeep.Who{User: u.Username}
			if u.Username != a.Owner && !slices.Contains(a.Share.Users, u.Username) && len(a.Share.Groups) > 0 {
				w.Groups = upkeepGroupsOf(u.Username)
			}
			if a.CanRead(w) {
				out = append(out, *u)
			}
		}
	})
	return out
}

// upkeepRemind sends the reminders due now; returns how many tasks.
func (s *Server) upkeepRemind(now time.Time, send func(u store.User, key string, args []string)) int {
	off := false
	s.store.Read(func(st *store.State) { off = st.UpkeepApp.Off })
	if off {
		return 0
	}
	if _, err := os.Stat(s.upkeepDir()); err != nil {
		return 0 // never used
	}
	db, err := s.upkeepDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, rm := range db.Reminders(now) {
		key, args := upkeepMessage(&rm.Asset, rm.Due)
		for _, u := range s.upkeepPeople(&rm.Asset) {
			send(u, key, args)
		}
		db.MarkReminded(rm.Asset.ID, rm.Due.Task, rm.Due.Key())
		n++
	}
	return n
}

// upkeepSend tells one account: a push to its phones and browsers, and an
// email when it has an address and the NAS can send mail.
func (s *Server) upkeepSend(u store.User, key string, args []string) {
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) { set, lang = st.Settings, st.MessageLang() })
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	if len(args) > 2 && isoDateRe.MatchString(args[2]) {
		args = slices.Clone(args)
		args[2] = upkeepDate(args[2], lang)
	}
	subject, msg := i18n.T(lang, upkeepSubject), i18n.Key(lang, key, args...)
	now := time.Now()
	e := mobileEvent{ID: 2_000_000_000_000 + now.UnixMilli()%1_000_000_000_000, Time: now, Level: "info", Subject: subject, Message: msg, Kind: "system", Action: "open", Link: "/upkeep"}
	for _, d := range u.MobileDevices {
		if d.PushURL == "" {
			continue
		}
		s.bg.Go(func() {
			if err := s.pushDevice(u.Username, d, e); err != nil {
				slog.Debug("upkeep reminder", "user", u.Username, "device", d.Name, "err", err)
			}
		})
	}
	if u.Email != "" && set.SMTPHost != "" {
		s.bg.Go(func() {
			if err := mailTo(set, u.Email, subject, msg); err != nil {
				s.store.Log("warning", "upkeep", u.Username, "Upkeep reminder not sent: "+err.Error())
			}
		})
	}
}

// upkeepDate writes a date the way the reader's language does.
func upkeepDate(d, lang string) string {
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
