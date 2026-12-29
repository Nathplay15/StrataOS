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
	"strataos/internal/healthbook"
	"strataos/internal/i18n"
	"strataos/internal/store"
)

// The "Health record" app: the health records of a family
// (internal/healthbook), kept in <data dir>/healthbook. A record is private
// to the account that made it; its owner names the managers (the other
// parent), the readers and the account of the person explicitly.
// Administrators have no special access: every route checks the caller,
// and a record the caller may not see answers "not found". The audit log
// names the records, never what they hold. A daily pass reminds the
// managers by email before a booster, a check-up, a renewal or an
// appointment (never through the NAS channels, which other administrators
// read).

// healthStores: the records of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var healthStores sync.Map // data dir → *healthHolder

type healthHolder struct {
	once sync.Once
	db   *healthbook.Store
	err  error
}

func (s *Server) healthDir() string { return filepath.Join(s.dataDir, "healthbook") }

func (s *Server) healthDB() (*healthbook.Store, error) {
	v, _ := healthStores.LoadOrStore(s.dataDir, &healthHolder{})
	h := v.(*healthHolder)
	h.once.Do(func() { h.db, h.err = healthbook.Open(s.healthDir()) })
	return h.db, h.err
}

// healthGroupsOf returns the groups of an account (a variable for tests).
var healthGroupsOf = accounts.AllGroupNames

// healthGroups lists the groups a record can be shown to (variable for tests).
var healthGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// healthUserGone handles a deleted account (healthbook.Store.ForgetUser).
func (s *Server) healthUserGone(name string) {
	if _, err := os.Stat(s.healthDir()); err != nil {
		return
	}
	if db, err := s.healthDB(); err == nil {
		db.ForgetUser(name)
	}
}

const (
	healthDefaultQuotaMB = 1024
	healthDefaultFileMB  = 25
)

func healthLimits(st *store.State) (quota, file int64) {
	q, f := st.HealthApp.QuotaMB, st.HealthApp.FileMB
	if q <= 0 {
		q = healthDefaultQuotaMB
	}
	if f <= 0 {
		f = healthDefaultFileMB
	}
	return int64(q) << 20, int64(f) << 20
}

// healthCtx checks that the app is on and returns the store and the caller.
func (s *Server) healthCtx(r *http.Request) (*healthbook.Store, healthbook.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.HealthApp.Off })
	if off {
		return nil, healthbook.Who{}, &Error{Status: http.StatusForbidden, Msg: "The Health record app is turned off by the administrator."}
	}
	db, err := s.healthDB()
	if err != nil {
		return nil, healthbook.Who{}, err
	}
	me := userOf(r)
	return db, healthbook.Who{User: me, Groups: healthGroupsOf(me)}, nil
}

// healthQuota checks the space left to the owner of a record.
func (s *Server) healthQuota(db *healthbook.Store) func(string, int64) error {
	return func(owner string, add int64) error {
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = healthLimits(st) })
		if db.Usage(owner)+add > limit {
			return healthbook.ErrQuota
		}
		return nil
	}
}

// healthErr turns the errors of the store into API errors.
func healthErr(err error) error {
	var ve *healthbook.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, healthbook.ErrNotFound):
		return notFound(err.Error())
	case errors.Is(err, healthbook.ErrReadOnly), errors.Is(err, healthbook.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, healthbook.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This health record was changed meanwhile (on another device or by someone else). Reload it to see the changes."}
	case errors.Is(err, healthbook.ErrQuota):
		return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "No more space for health records on this account: delete scans, or ask an administrator for more."}
	case errors.Is(err, healthbook.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// healthRecord is a record as the pages see it.
type healthRecord struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Birth     string             `json:"birth"`
	Account   string             `json:"account"`
	BloodType string             `json:"bloodType"`
	Doctor    string             `json:"doctor"`
	Notes     string             `json:"notes"`
	Owner     string             `json:"owner"`
	Mine      bool               `json:"mine"`
	Self      bool               `json:"self"`
	CanEdit   bool               `json:"canEdit"`
	Shared    bool               `json:"shared"`
	Access    healthbook.Access  `json:"access"`
	Entries   []healthbook.Entry `json:"entries"`
	Files     []healthbook.File  `json:"files"`
	Rev       int                `json:"rev"`
	Updated   time.Time          `json:"updated"`
	UpdatedBy string             `json:"updatedBy"`
}

func viewHealth(rec *healthbook.Record, w healthbook.Who) healthRecord {
	v := healthRecord{
		ID: rec.ID, Name: rec.Name, Birth: rec.Birth, Account: rec.Account, BloodType: rec.BloodType, Doctor: rec.Doctor, Notes: rec.Notes,
		Owner: rec.Owner, Mine: rec.Owns(w), Self: rec.Account == w.User, CanEdit: rec.Manages(w), Shared: rec.Shared(),
		Entries: nonNil(rec.Entries), Files: nonNil(rec.Files), Rev: rec.Rev, Updated: rec.Updated, UpdatedBy: rec.UpdatedBy,
	}
	for i := range v.Entries {
		v.Entries[i].Reminded = ""
	}
	// Who else sees it: the owner and the managers keep it up to date and
	// may know; readers only see the owner.
	if rec.Manages(w) {
		v.Access = rec.Access
	}
	v.Access.Managers, v.Access.Readers, v.Access.Groups = nonNil(v.Access.Managers), nonNil(v.Access.Readers), nonNil(v.Access.Groups)
	return v
}

// healthBody limits a JSON body.
func healthBody(r *http.Request) {
	r.Body = http.MaxBytesReader(nil, r.Body, 64<<10)
}

// healthShown are the files a browser may show (pictures, never SVG: it
// can hold scripts; PDF); any other is downloaded.
var healthShown = map[string]bool{"image/png": true, "image/jpeg": true, "image/gif": true, "image/webp": true, "application/pdf": true}

// healthAccount checks the account a record is about ("" none).
func (s *Server) healthAccount(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	l, err := s.usersExist([]string{name})
	if err != nil {
		return "", err
	}
	return l[0], nil
}

func (s *Server) healthbookRoutes() {
	s.user("GET /api/healthbook", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		out := []healthRecord{}
		for _, rec := range db.List(w) {
			out = append(out, viewHealth(&rec, w))
		}
		var limit int64
		s.store.Read(func(st *store.State) { limit, _ = healthLimits(st) })
		return map[string]any{"records": out, "space": map[string]int64{"used": db.Usage(w.User), "limit": limit}}, nil
	})

	// A new record; account: the NAS account of the person ("" none, the
	// caller's own name for their own record). Linking another account
	// shows the record to that person: they are told on the page.
	s.user("POST /api/healthbook", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var in struct {
			healthbook.RecordInput
			Account string `json:"account"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		acc, err := s.healthAccount(in.Account)
		if err != nil {
			return nil, err
		}
		rec, err := db.Create(w, acc, in.RecordInput)
		if err != nil {
			return nil, healthErr(err)
		}
		return viewHealth(&rec, w), nil
	})

	// Who a record can be shown to: the accounts (but the caller) and the groups.
	s.user("GET /api/healthbook/people", func(r *http.Request) (any, error) {
		if _, _, err := s.healthCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(healthGroups())}, nil
	})

	s.user("GET /api/healthbook/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		rec, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, healthErr(err)
		}
		return viewHealth(&rec, w), nil
	})

	s.user("PUT /api/healthbook/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var in struct {
			healthbook.RecordInput
			Rev int `json:"rev"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		rec, err := db.Update(w, r.PathValue("id"), in.Rev, in.RecordInput)
		if err != nil {
			return nil, healthErr(err)
		}
		return viewHealth(&rec, w), nil
	})

	s.user("DELETE /api/healthbook/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		rec, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, healthErr(err)
		}
		if err := db.Delete(w, rec.ID); err != nil {
			return nil, healthErr(err)
		}
		s.audit(r, "health", "Deleted the health record of "+strconv.Quote(rec.Name))
		return nil, nil
	})

	// Who sees the record (owner only): managers, readers, groups, and the
	// account of the person. Replaces the lists; all empty: private.
	s.user("PUT /api/healthbook/{id}/access", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var req struct {
			healthbook.Access
			Account string `json:"account"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, healthErr(err)
		}
		managers, err := s.usersExist(req.Managers)
		if err != nil {
			return nil, err
		}
		readers, err := s.usersExist(req.Readers)
		if err != nil {
			return nil, err
		}
		acc, err := s.healthAccount(req.Account)
		if err != nil {
			return nil, err
		}
		if len(req.Groups) > healthbook.MaxShare {
			return nil, badRequest("too many groups")
		}
		known := healthGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		rec, err := db.SetAccess(w, r.PathValue("id"), healthbook.Access{Managers: managers, Readers: readers, Groups: req.Groups}, acc)
		if err != nil {
			return nil, healthErr(err)
		}
		// Plain names in the lists: the audit line is a whole server text
		// (translated in the history), a suffix on a name would not be.
		var who []string
		who = append(who, rec.Access.Readers...)
		for _, g := range rec.Access.Groups {
			who = append(who, "@"+g)
		}
		if rec.Account != "" && rec.Account != rec.Owner {
			who = append(who, rec.Account)
		}
		mgrs := rec.Access.Managers
		if len(who) == 0 && len(mgrs) == 0 {
			s.audit(r, "health", "Health record of "+strconv.Quote(rec.Name)+" made private")
		}
		if len(who) > 0 {
			s.audit(r, "health", fmt.Sprintf("Health record of %q shown to %s", rec.Name, strings.Join(who, ", ")))
		}
		if len(mgrs) > 0 {
			s.audit(r, "health", fmt.Sprintf("Health record of %q: managed by %s", rec.Name, strings.Join(mgrs, ", ")))
		}
		return viewHealth(&rec, w), nil
	})

	// Gives the record to another account (owner only): a child grown up
	// takes their own record; keep: the giver stays a manager.
	s.user("POST /api/healthbook/{id}/transfer", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var req struct {
			To   string `json:"to"`
			Keep bool   `json:"keep"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return nil, healthErr(err)
		}
		to, err := s.healthAccount(req.To)
		if err != nil {
			return nil, err
		}
		rec, err := db.Transfer(w, r.PathValue("id"), to, req.Keep)
		if err != nil {
			return nil, healthErr(err)
		}
		s.audit(r, "health", fmt.Sprintf("Health record of %q given to %s", rec.Name, rec.Owner))
		return viewHealth(&rec, w), nil
	})

	s.user("POST /api/healthbook/{id}/entries", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var in healthbook.EntryInput
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		e, err := db.AddEntry(w, r.PathValue("id"), in)
		if err != nil {
			return nil, healthErr(err)
		}
		e.Reminded = ""
		return e, nil
	})

	s.user("PUT /api/healthbook/{id}/entries/{eid}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		healthBody(r)
		var in struct {
			healthbook.EntryInput
			Rev int `json:"rev"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		e, err := db.UpdateEntry(w, r.PathValue("id"), r.PathValue("eid"), in.Rev, in.EntryInput)
		if err != nil {
			return nil, healthErr(err)
		}
		e.Reminded = ""
		return e, nil
	})

	s.user("DELETE /api/healthbook/{id}/entries/{eid}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, healthErr(db.RemoveEntry(w, r.PathValue("id"), r.PathValue("eid")))
	})

	s.user("DELETE /api/healthbook/{id}/files/{fid}", func(r *http.Request) (any, error) {
		db, w, err := s.healthCtx(r)
		if err != nil {
			return nil, err
		}
		return nil, healthErr(db.RemoveFile(w, r.PathValue("id"), r.PathValue("fid")))
	})

	// Raw body = the file (a scan); ?name= its name, ?entry= the entry it
	// belongs to ("" the record).
	s.record("POST /api/healthbook/{id}/files", "user")
	s.userRaw("POST /api/healthbook/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		lang := s.reqLang(r)
		db, who, err := s.healthCtx(r)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		rec, err := db.Get(who, r.PathValue("id"))
		if err != nil {
			writeErrLang(w, healthErr(err), lang)
			return
		}
		if !rec.Manages(who) {
			writeErrLang(w, healthErr(healthbook.ErrReadOnly), lang)
			return
		}
		var max int64
		s.store.Read(func(st *store.State) { _, max = healthLimits(st) })
		if r.ContentLength > max {
			writeErrLang(w, &Error{Status: http.StatusRequestEntityTooLarge, Msg: fmt.Sprintf("the file is too large (%d MB at most)", max>>20)}, lang)
			return
		}
		// The type comes from the content, never from the browser.
		head := make([]byte, 512)
		k, _ := io.ReadFull(r.Body, head)
		ctype, _, _ := strings.Cut(http.DetectContentType(head[:k]), ";")
		body := io.MultiReader(strings.NewReader(string(head[:k])), r.Body)
		f, err := db.AddFile(who, rec.ID, r.URL.Query().Get("entry"), r.URL.Query().Get("name"), ctype, body, max, s.healthQuota(db))
		if err != nil {
			writeErrLang(w, healthErr(err), lang)
			return
		}
		writeJSON(w, http.StatusOK, f)
	})

	// A file of a record (?download=1: saved rather than shown).
	s.record("GET /api/healthbook/{id}/files/{fid}", "user")
	s.userRaw("GET /api/healthbook/{id}/files/{fid}", func(w http.ResponseWriter, r *http.Request) {
		lang := s.reqLang(r)
		db, who, err := s.healthCtx(r)
		if err != nil {
			writeErrLang(w, err, lang)
			return
		}
		f, meta, err := db.OpenFile(who, r.PathValue("id"), r.PathValue("fid"))
		if err != nil {
			writeErrLang(w, healthErr(err), lang)
			return
		}
		defer f.Close()
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; style-src 'unsafe-inline'; sandbox")
		h.Set("Cache-Control", "private, no-store")
		disp, ct := "attachment", "application/octet-stream"
		if healthShown[meta.Type] {
			ct = meta.Type
			if r.URL.Query().Get("download") == "" {
				disp = "inline"
			}
		}
		h.Set("Content-Disposition", disp+"; filename*=UTF-8''"+url.PathEscape(meta.Name))
		h.Set("Content-Type", ct)
		http.ServeContent(w, r, "", meta.Added, f)
	})

	s.admin("GET /api/healthbook/settings", func(r *http.Request) (any, error) {
		return s.healthSettings(), nil
	})

	s.admin("PUT /api/healthbook/settings", func(r *http.Request) (any, error) {
		var req store.HealthApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.QuotaMB < 0 || req.QuotaMB > 1<<20 || req.FileMB < 0 || req.FileMB > 1024 {
			return nil, badRequest("invalid value")
		}
		if err := s.store.Update(func(st *store.State) error { st.HealthApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "health", "Health record app turned off")
		} else {
			s.audit(r, "health", "Health record app settings saved")
		}
		return s.healthSettings(), nil
	})
}

// healthSettings is the administrator's view of the app: the number of
// records, never their names.
func (s *Server) healthSettings() map[string]any {
	var set store.HealthApp
	s.store.Read(func(st *store.State) { set = st.HealthApp })
	count := 0
	if _, err := os.Stat(s.healthDir()); err == nil {
		if db, err := s.healthDB(); err == nil {
			count = db.Count()
		}
	}
	if set.QuotaMB <= 0 {
		set.QuotaMB = healthDefaultQuotaMB
	}
	if set.FileMB <= 0 {
		set.FileMB = healthDefaultFileMB
	}
	return map[string]any{"off": set.Off, "quotaMb": set.QuotaMB, "fileMb": set.FileMB, "count": count}
}

// healthLoop sends the reminders (each entry once per date).
func (s *Server) healthbookLoop() {
	time.Sleep(5 * time.Minute)
	for {
		s.healthbookRemind(time.Now())
		time.Sleep(time.Hour)
	}
}

// Reminder texts (server text keys: each reader gets them in their language).
const (
	healthSubject  = "Health reminder"
	healthKeyAppt  = "Health record of {0}: appointment \"{1}\" on {2}."
	healthKeyOther = "Health record of {0}: \"{1}\" is due on {2} ({3} days left)."
)

// healthRemind sends the reminders that are due; it returns how many
// entries were reminded.
func (s *Server) healthbookRemind(now time.Time) int {
	if !s.appInstalled("health") {
		return 0 // uninstalled: its background work stops (h_appstore.go)
	}
	off := false
	s.store.Read(func(st *store.State) { off = st.HealthApp.Off })
	if off {
		return 0
	}
	if _, err := os.Stat(s.healthDir()); err != nil {
		return 0 // never used
	}
	db, err := s.healthDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, d := range db.Due(now) {
		day := d.Entry.ReminderDate()
		for _, p := range d.People {
			s.healthNotify(p, d, day)
		}
		db.MarkReminded(d.Record, d.Entry.ID, day)
		n++
	}
	return n
}

// healthSend sends one reminder by email (a variable for tests).
var healthSend = mailTo

// healthNotify tells one person by email, when they have an address and
// the NAS can send mail. Health reminders never go to the NAS
// notification channels: other administrators read them.
func (s *Server) healthNotify(user string, d healthbook.Due, day string) {
	var u store.User
	var set store.Settings
	var lang string
	s.store.Read(func(st *store.State) {
		if x := st.User(user); x != nil {
			u = *x
		}
		set, lang = st.Settings, st.MessageLang()
	})
	if u.Username == "" || u.Disabled || u.Email == "" || set.SMTPHost == "" {
		return
	}
	if u.Lang != "" && i18n.Valid(u.Lang) {
		lang = u.Lang
	}
	when := healthFormatDate(day, lang)
	var msg string
	if d.Entry.Kind == healthbook.KindAppointment {
		if d.Entry.Time != "" {
			when += " " + d.Entry.Time
		}
		msg = i18n.Key(lang, healthKeyAppt, d.Name, d.Entry.Title, when)
	} else {
		msg = i18n.Key(lang, healthKeyOther, d.Name, d.Entry.Title, when, strconv.Itoa(d.Days))
	}
	s.bg.Go(func() {
		if err := healthSend(set, u.Email, i18n.T(lang, healthSubject), msg); err != nil {
			s.store.Log("warning", "health", user, "Health reminder not sent: "+err.Error())
		}
	})
}

// healthFormatDate writes a day the way the reader's language does.
func healthFormatDate(day, lang string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	switch lang {
	case "en":
		return t.Format("January 2, 2006")
	case "zh":
		return t.Format("2006-01-02")
	case "de", "nl":
		return t.Format("02.01.2006")
	}
	return t.Format("02/01/2006")
}
