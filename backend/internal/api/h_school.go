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
	"strataos/internal/agenda"
	"strataos/internal/davcal"
	"strataos/internal/i18n"
	"strataos/internal/school"
	"strataos/internal/store"
)

// The School app: each child's timetable, homework (with a "done" tick)
// and school events and trips (internal/school). A child's profile belongs
// to the parent who added it, private or shared with chosen accounts and
// groups; the child's own account, when linked, sees it in a simple view
// and ticks its homework. Every route checks access: another account's
// child answers "not found". The events are copied into the Agenda app, in
// one calendar per child seen by the same people (and on their phones over
// CalDAV); the copy is rewritten by the app after each change.

var schoolStores sync.Map // data dir → *schoolHolder

type schoolHolder struct {
	once sync.Once
	db   *school.Store
	err  error
}

func (s *Server) schoolDir() string { return filepath.Join(s.dataDir, "school") }

func (s *Server) schoolDB() (*school.Store, error) {
	v, _ := schoolStores.LoadOrStore(s.dataDir, &schoolHolder{})
	h := v.(*schoolHolder)
	h.once.Do(func() { h.db, h.err = school.Open(s.schoolDir()) })
	return h.db, h.err
}

// schoolGroupsOf returns the groups of an account (a variable for tests).
var schoolGroupsOf = accounts.AllGroupNames

// schoolGroups lists the groups a child can be shared with (variable for tests).
var schoolGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

// schoolCtx checks that the app is on and returns the store and the caller.
func (s *Server) schoolCtx(r *http.Request) (*school.Store, school.Who, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.SchoolApp.Off })
	if off {
		return nil, school.Who{}, &Error{Status: http.StatusForbidden, Msg: "The School app is turned off by the administrator."}
	}
	db, err := s.schoolDB()
	if err != nil {
		return nil, school.Who{}, err
	}
	me := userOf(r)
	return db, school.Who{User: me, Groups: schoolGroupsOf(me)}, nil
}

func schoolErr(err error) error {
	var ve *school.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, school.ErrNotFound), errors.Is(err, school.ErrItem):
		return notFound(err.Error())
	case errors.Is(err, school.ErrReadOnly), errors.Is(err, school.ErrOwner):
		return &Error{Status: http.StatusForbidden, Msg: err.Error()}
	case errors.Is(err, school.ErrConflict):
		return &Error{Status: http.StatusConflict, Msg: "This profile was changed meanwhile (on another device or by someone else). Close it and open it again to see the changes."}
	case errors.Is(err, school.ErrTooMany):
		return badRequest(err.Error())
	}
	return err
}

// childView is a child as the page shows it.
type childView struct {
	school.Child
	Mine    bool `json:"mine"`
	CanEdit bool `json:"canEdit"`
	CanTick bool `json:"canTick"`
	// IsMe: the caller is the child (the simple view).
	IsMe bool `json:"isMe"`
	// InAgenda: its events are in the Agenda app.
	InAgenda bool `json:"inAgenda"`
}

func viewChild(c school.Child, w school.Who) childView {
	v := childView{Child: c, Mine: c.Owns(w), CanEdit: c.CanEdit(w), CanTick: c.CanTick(w), IsMe: c.IsChild(w)}
	v.InAgenda = !c.NoAgenda && c.Calendar != ""
	// Who else sees it is the owner's business.
	if !v.Mine {
		v.Share = school.Share{}
	}
	v.Share.Users, v.Share.Groups = nonNil(v.Share.Users), nonNil(v.Share.Groups)
	return v
}

func schoolBody(r *http.Request) { r.Body = http.MaxBytesReader(nil, r.Body, 64<<10) }

// schoolUserGone forgets the children of a deleted account.
func (s *Server) schoolUserGone(name string) {
	if _, err := os.Stat(s.schoolDir()); err != nil {
		return
	}
	db, err := s.schoolDB()
	if err != nil {
		return
	}
	for _, c := range db.ForgetUser(name) {
		s.schoolDropCalendar(c.Calendar)
	}
	for _, c := range db.All() {
		s.schoolCalendarMembers(c)
	}
}

/* ---------- Agenda feed ---------- */

// schoolLabels are the words of the copies in the Agenda (NAS language).
func schoolLabels(lang string) school.Labels {
	return school.Labels{
		Bring: i18n.T(lang, "To bring"), Slip: i18n.T(lang, "Permission slip to sign"), Signed: i18n.T(lang, "Permission slip signed"),
		Category: map[string]string{"trip": i18n.T(lang, "School trip"), "meeting": i18n.T(lang, "Parents' meeting"), "exam": i18n.T(lang, "School test"), "holiday": i18n.T(lang, "Holidays")},
	}
}

// schoolDropCalendar removes a child's calendar from the Agenda (its files
// kept aside 30 days, like a calendar deleted in the Agenda).
func (s *Server) schoolDropCalendar(id string) {
	if id == "" || !davcal.ValidCalendarID(id) || id == store.AgendaFamilyID {
		return
	}
	found := false
	_ = s.store.Update(func(st *store.State) error {
		if i := slices.IndexFunc(st.Agenda.Calendars, func(c *store.AgendaCalendar) bool { return c.ID == id }); i >= 0 {
			st.Agenda.Calendars = slices.Delete(st.Agenda.Calendars, i, i+1)
			found = true
		}
		return nil
	})
	if !found {
		return
	}
	trash := filepath.Join(s.agendaDir(), "deleted")
	_ = os.MkdirAll(trash, 0o700)
	_ = os.Rename(s.agendaCalDir(id), filepath.Join(trash, id+"-"+time.Now().Format("20060102-150405")))
}

// schoolCalendarMembers gives a child's calendar the readers of the child.
func (s *Server) schoolCalendarMembers(c school.Child) {
	if c.Calendar == "" {
		return
	}
	users, groups := c.Readers()
	_ = s.store.Update(func(st *store.State) error {
		if x := st.AgendaCalendar(c.Calendar); x != nil && x.Owner == c.Owner {
			x.Users, x.Groups, x.Everyone, x.AppOnly = users, groups, false, true
		}
		return nil
	})
}

// schoolSyncAgenda brings the child's Agenda calendar in line with its
// events: made when missing, seen by the child's readers, one object per
// event (rewritten only when it differs), the copies of deleted events
// removed. The Agenda turned off leaves everything as it is.
func (s *Server) schoolSyncAgenda(db *school.Store, c school.Child) {
	var agendaOff bool
	var lang string
	s.store.Read(func(st *store.State) { agendaOff, lang = st.Agenda.Off, st.MessageLang() })
	if agendaOff {
		return
	}
	if c.NoAgenda {
		if c.Calendar != "" {
			s.schoolDropCalendar(c.Calendar)
			db.SetCalendar(c.ID, "")
		}
		return
	}
	users, groups := c.Readers()
	name := i18n.T(lang, "School") + " · " + c.Name
	color := c.Color
	if color == "" {
		color = "#8b5cf6"
	}
	cal := c.Calendar
	err := s.store.Update(func(st *store.State) error {
		if x := st.AgendaCalendar(cal); cal != "" && x != nil && x.Owner == c.Owner {
			x.Users, x.Groups, x.Everyone, x.AppOnly = users, groups, false, true
			return nil
		}
		cal = newAgendaID()
		st.Agenda.Calendars = append(st.Agenda.Calendars, &store.AgendaCalendar{ID: cal, Name: name, Color: color, Owner: c.Owner, Users: users, Groups: groups, AppOnly: true, Created: time.Now()})
		return nil
	})
	if err != nil {
		return
	}
	if cal != c.Calendar {
		db.SetCalendar(c.ID, cal)
	}
	dir := s.agendaCalDir(cal)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	coll := davcal.Coll{Dir: dir, Ext: ".ics"}
	objs, _ := coll.List()
	have := map[string]davcal.Object{}
	for _, o := range objs {
		if strings.HasPrefix(o.Name, school.AgendaPrefix) {
			have[o.Name] = o
		}
	}
	loc, labels, now := agendaLoc(), schoolLabels(lang), time.Now()
	for _, e := range c.Events {
		obj := school.AgendaObject(e.ID)
		want := e.AgendaEvent(c.Name, labels, loc)
		old, ok := have[obj]
		delete(have, obj)
		var data []byte
		if ok {
			if cur, err := agenda.Parse(old.Data, loc); err == nil && schoolSameEvent(cur, want, loc) {
				continue
			}
			data, err = agenda.Apply(old.Data, want, loc, now)
			if err != nil {
				data, err = agenda.Apply(nil, want, loc, now) // unreadable copy: a fresh one
			}
		} else {
			data, err = agenda.Apply(nil, want, loc, now)
		}
		if err != nil {
			continue
		}
		_, _ = coll.Put(obj, data, "", "")
	}
	for obj := range have {
		_ = coll.Delete(obj, "")
	}
}

// schoolSameEvent reports whether the copy in the Agenda already says what
// the school app would write.
func schoolSameEvent(cur, want agenda.Event, loc *time.Location) bool {
	if cur.Title != want.Title || cur.Location != want.Location || cur.Notes != want.Notes || cur.AllDay != want.AllDay || cur.Repeat != nil || !slices.Equal(cur.Reminders, want.Reminders) {
		return false
	}
	if want.AllDay {
		return cur.Start == want.Start && cur.End == want.End
	}
	same := func(a, b string) bool {
		ta, e1 := time.Parse(time.RFC3339, a)
		tb, e2 := time.Parse(time.RFC3339, b)
		return e1 == nil && e2 == nil && ta.Equal(tb)
	}
	return same(cur.Start, want.Start) && same(cur.End, want.End)
}

/* ---------- Routes ---------- */

func (s *Server) schoolRoutes() {
	// The children the caller sees, with everything (a family has few).
	s.user("GET /api/school", func(r *http.Request) (any, error) {
		db, w, err := s.schoolCtx(r)
		if err != nil {
			return nil, err
		}
		out := []childView{}
		for _, c := range db.List(w) {
			out = append(out, viewChild(c, w))
		}
		var agendaOff bool
		s.store.Read(func(st *store.State) { agendaOff = st.Agenda.Off })
		return map[string]any{"children": out, "today": time.Now().Format(time.DateOnly), "agenda": !agendaOff}, nil
	})

	// edit runs a change of a child and sends back the child; agenda: the
	// change touches what the Agenda shows.
	edit := func(pattern string, agendaToo bool, f func(r *http.Request, db *school.Store, w school.Who) (school.Child, error)) {
		s.user(pattern, func(r *http.Request) (any, error) {
			db, w, err := s.schoolCtx(r)
			if err != nil {
				return nil, err
			}
			schoolBody(r)
			c, err := f(r, db, w)
			if err != nil {
				return nil, schoolErr(err)
			}
			if agendaToo {
				s.schoolSyncAgenda(db, c)
				if x, err := db.Get(w, c.ID); err == nil {
					c = x
				}
			}
			return viewChild(c, w), nil
		})
	}

	// checkAccount refuses a linked account that does not exist.
	checkAccount := func(acc string) error {
		if acc = strings.TrimSpace(acc); acc == "" {
			return nil
		}
		_, err := s.usersExist([]string{acc})
		return err
	}

	edit("POST /api/school", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in school.ChildInput
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		if err := checkAccount(in.Account); err != nil {
			return school.Child{}, err
		}
		c, err := db.Create(w, in)
		if err == nil {
			s.audit(r, "school", "Child added to the School app: "+strconv.Quote(c.Name))
		}
		return c, err
	})

	s.user("GET /api/school/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.schoolCtx(r)
		if err != nil {
			return nil, err
		}
		c, err := db.Get(w, r.PathValue("id"))
		if err != nil {
			return nil, schoolErr(err)
		}
		return viewChild(c, w), nil
	})

	edit("PUT /api/school/{id}", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in struct {
			school.ChildInput
			Rev int `json:"rev"`
		}
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		if err := checkAccount(in.Account); err != nil {
			return school.Child{}, err
		}
		return db.Update(w, r.PathValue("id"), in.Rev, in.ChildInput)
	})

	s.user("DELETE /api/school/{id}", func(r *http.Request) (any, error) {
		db, w, err := s.schoolCtx(r)
		if err != nil {
			return nil, err
		}
		c, err := db.Delete(w, r.PathValue("id"))
		if err != nil {
			return nil, schoolErr(err)
		}
		s.schoolDropCalendar(c.Calendar)
		s.audit(r, "school", "Child removed from the School app: "+strconv.Quote(c.Name))
		return nil, nil
	})

	// Shares with accounts and groups (replaces the list; empty: private).
	edit("PUT /api/school/{id}/share", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var req school.Share
		if err := decode(r, &req); err != nil {
			return school.Child{}, err
		}
		if _, err := db.Get(w, r.PathValue("id")); err != nil {
			return school.Child{}, err
		}
		users, err := s.usersExist(req.Users)
		if err != nil {
			return school.Child{}, err
		}
		if len(req.Groups) > school.MaxShare {
			return school.Child{}, badRequest("too many groups")
		}
		known := schoolGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return school.Child{}, badRequest("unknown group: " + g)
			}
		}
		c, err := db.SetShare(w, r.PathValue("id"), school.Share{Users: users, Groups: req.Groups, Edit: req.Edit})
		if err != nil {
			return c, err
		}
		who := slices.Clone(c.Share.Users)
		for _, g := range c.Share.Groups {
			who = append(who, "@"+g)
		}
		if len(who) == 0 {
			s.audit(r, "school", "School profile of "+strconv.Quote(c.Name)+" made private")
		} else {
			mode := "read only"
			if c.Share.Edit {
				mode = "can edit"
			}
			s.audit(r, "school", fmt.Sprintf("School profile of %q shared with %s (%s)", c.Name, strings.Join(who, ", "), mode))
		}
		return c, nil
	})

	edit("PUT /api/school/{id}/timetable", false, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var req struct {
			Slots []school.Slot `json:"slots"`
		}
		if err := decode(r, &req); err != nil {
			return school.Child{}, err
		}
		return db.SetTimetable(w, r.PathValue("id"), req.Slots)
	})

	edit("POST /api/school/{id}/homework", false, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in school.HomeworkInput
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		c, _, err := db.AddHomework(w, r.PathValue("id"), in)
		return c, err
	})

	edit("PUT /api/school/{id}/homework/{hid}", false, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in school.HomeworkInput
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		return db.UpdateHomework(w, r.PathValue("id"), r.PathValue("hid"), in)
	})

	// The tick: the child's account may too.
	edit("PUT /api/school/{id}/homework/{hid}/done", false, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var req struct {
			Done bool `json:"done"`
		}
		if err := decode(r, &req); err != nil {
			return school.Child{}, err
		}
		return db.Tick(w, r.PathValue("id"), r.PathValue("hid"), req.Done)
	})

	edit("DELETE /api/school/{id}/homework/{hid}", false, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		return db.DeleteHomework(w, r.PathValue("id"), r.PathValue("hid"))
	})

	edit("POST /api/school/{id}/events", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in school.EventInput
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		c, _, err := db.AddEvent(w, r.PathValue("id"), in)
		return c, err
	})

	edit("PUT /api/school/{id}/events/{eid}", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		var in school.EventInput
		if err := decode(r, &in); err != nil {
			return school.Child{}, err
		}
		return db.UpdateEvent(w, r.PathValue("id"), r.PathValue("eid"), in)
	})

	edit("DELETE /api/school/{id}/events/{eid}", true, func(r *http.Request, db *school.Store, w school.Who) (school.Child, error) {
		return db.DeleteEvent(w, r.PathValue("id"), r.PathValue("eid"))
	})

	// Who a child can be shared with or linked to: the accounts (but the
	// caller) and the groups.
	s.user("GET /api/school/people", func(r *http.Request) (any, error) {
		if _, _, err := s.schoolCtx(r); err != nil {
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
		return map[string][]string{"users": users, "groups": nonNil(schoolGroups())}, nil
	})

	s.admin("GET /api/school/settings", func(r *http.Request) (any, error) {
		return s.schoolSettings(), nil
	})

	s.admin("PUT /api/school/settings", func(r *http.Request) (any, error) {
		var req store.SchoolApp
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.SchoolApp = req; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "school", "School app turned off")
		} else {
			s.audit(r, "school", "School app turned on")
		}
		return s.schoolSettings(), nil
	})
}

// schoolSettings is the administrator's view of the app.
func (s *Server) schoolSettings() map[string]any {
	var set store.SchoolApp
	s.store.Read(func(st *store.State) { set = st.SchoolApp })
	count := 0
	if _, err := os.Stat(s.schoolDir()); err == nil {
		if db, err := s.schoolDB(); err == nil {
			count = db.Count()
		}
	}
	return map[string]any{"off": set.Off, "count": count}
}
