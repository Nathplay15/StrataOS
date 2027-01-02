package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/agenda"
	"strataos/internal/davcal"
	"strataos/internal/i18n"
	"strataos/internal/school"
	"strataos/internal/store"
	"strataos/internal/system"
)

// Agenda & Contacts: the web app over the CalDAV/CardDAV storage
// (package davcal). Each account has its own calendar ("personal": the
// CalDAV collection "default") and address book; the other calendars (the
// family one, made on first use, and those the accounts create and share
// with people or a group) live under <dataDir>/agenda/calendars/<id>/ and
// are served to phones as more collections of each account that sees them.
// Everyone who sees a calendar may add and change its events; its owner (or
// an administrator, for the family calendar) renames, shares and deletes it.

const (
	agendaPersonal  = "personal"
	agendaBirthdays = "birthdays"
	// maxAgendaCalendars bounds the calendars one account creates.
	maxAgendaCalendars = 50
	// maxAgendaImport bounds the objects of one imported file.
	maxAgendaImport = 5000
)

// agendaGroups are the groups of an account (a variable for the tests).
var agendaGroups = accounts.UserGroups

// agendaLoc is the zone of the NAS: floating times, all-day events,
// reminders. Without a known zone name, times are written in UTC.
var agendaLoc = func() *time.Location {
	if tz := system.CurrentTimezone(); tz != "" {
		if l, err := time.LoadLocation(tz); err == nil {
			return l
		}
	}
	return time.UTC
}

var agendaColorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s *Server) agendaDir() string { return filepath.Join(s.dataDir, "agenda") }

func (s *Server) agendaCalDir(id string) string {
	return filepath.Join(s.agendaDir(), "calendars", id)
}

// davHandler is the storage of calendars and contacts, shared by CalDAV,
// CardDAV and the web app (locks are per folder, in davcal).
func (s *Server) davHandler() *davcal.Handler {
	lang := "en"
	s.store.Read(func(st *store.State) { lang = st.MessageLang() })
	return &davcal.Handler{Dir: filepath.Join(s.dataDir, "dav"), Calendars: s.agendaDAVCalendars, PersonalName: i18n.T(lang, "Personal")}
}

// agendaName is the shown name of a calendar.
func agendaName(c *store.AgendaCalendar, lang string) string {
	if c.Name == "" && c.ID == store.AgendaFamilyID {
		return i18n.T(lang, "Family")
	}
	return c.Name
}

// agendaDAVCalendars lists, for CalDAV, the calendars an account sees
// besides its own.
func (s *Server) agendaDAVCalendars(user string) []davcal.Calendar {
	s.agendaEnsureFamily()
	groups := agendaGroups(user)
	var out []davcal.Calendar
	s.store.Read(func(st *store.State) {
		lang := st.MessageLang()
		for _, c := range st.Agenda.Calendars {
			if c.Reaches(user, groups) {
				out = append(out, davcal.Calendar{ID: c.ID, Name: agendaName(c, lang), Color: c.Color, Dir: s.agendaCalDir(c.ID), ReadOnly: c.AppOnly && c.Owner != user})
			}
		}
	})
	return out
}

// agendaEnsureFamily makes the family calendar the first time it is needed.
func (s *Server) agendaEnsureFamily() {
	have := false
	s.store.Read(func(st *store.State) { have = st.AgendaCalendar(store.AgendaFamilyID) != nil })
	if have {
		return
	}
	_ = s.store.Update(func(st *store.State) error {
		if st.AgendaCalendar(store.AgendaFamilyID) == nil {
			st.Agenda.Calendars = append([]*store.AgendaCalendar{{ID: store.AgendaFamilyID, Color: "#f59e0b", Everyone: true, Created: time.Now()}}, st.Agenda.Calendars...)
		}
		return nil
	})
}

// agendaView is a calendar as the app lists it.
type agendaView struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	// Kind: personal (the account's own), family, shared (by someone
	// else, Owner), mine (created by this account).
	Kind     string   `json:"kind"`
	Owner    string   `json:"owner,omitempty"`
	Everyone bool     `json:"everyone,omitempty"`
	Users    []string `json:"users,omitempty"`
	Groups   []string `json:"groups,omitempty"`
	Manage   bool     `json:"manage"`
	Muted    bool     `json:"muted,omitempty"`
}

func (s *Server) agendaViews(r *http.Request) []agendaView {
	me, admin := userOf(r), isAdmin(r)
	groups := agendaGroups(me)
	lang := s.reqLang(r)
	out := []agendaView{{ID: agendaPersonal, Name: i18n.T(lang, "Personal"), Color: "#3b82f6", Kind: "personal", Manage: false}}
	s.store.Read(func(st *store.State) {
		for _, c := range st.Agenda.Calendars {
			if !c.Reaches(me, groups) {
				continue
			}
			v := agendaView{ID: c.ID, Name: agendaName(c, lang), Color: c.Color, Owner: c.Owner, Muted: slices.Contains(c.Muted, me)}
			switch {
			case c.ID == store.AgendaFamilyID:
				v.Kind, v.Manage = "family", admin
			case c.Owner == me:
				v.Kind, v.Manage = "mine", true
			default:
				v.Kind = "shared"
			}
			if v.Manage {
				v.Everyone, v.Users, v.Groups = c.Everyone, slices.Clone(c.Users), slices.Clone(c.Groups)
			}
			if v.Color == "" {
				v.Color = "#10b981"
			}
			out = append(out, v)
		}
	})
	return out
}

// agendaCal is a calendar the caller reaches: its storage and meta.
type agendaCal struct {
	id   string
	name string
	coll davcal.Coll
	meta *store.AgendaCalendar // nil: the personal calendar
	// readOnly: kept by its owner's School app, not the caller's to write.
	readOnly bool
}

// errAgendaReadOnly refuses a change to a calendar the School app keeps.
var errAgendaReadOnly = &Error{Status: http.StatusForbidden, Msg: school.ErrReadOnly.Error()}

// writable refuses a change to a read-only calendar.
func (c agendaCal) writable() error {
	if c.readOnly {
		return errAgendaReadOnly
	}
	return nil
}

// agendaCalendar resolves a calendar id for the caller; another account's
// calendar it does not see is "not found", like one that does not exist.
func (s *Server) agendaCalendar(r *http.Request, id string) (agendaCal, error) {
	me := userOf(r)
	h := s.davHandler()
	if id == agendaPersonal {
		return agendaCal{id: id, name: i18n.T(s.reqLang(r), "Personal"), coll: h.UserCalendar(me)}, nil
	}
	if !davcal.ValidCalendarID(id) {
		return agendaCal{}, notFound("calendar not found")
	}
	if id == store.AgendaFamilyID {
		s.agendaEnsureFamily()
	}
	groups := agendaGroups(me)
	var c *store.AgendaCalendar
	lang := s.reqLang(r)
	s.store.Read(func(st *store.State) {
		if x := st.AgendaCalendar(id); x != nil && x.Reaches(me, groups) {
			cp := *x
			c = &cp
		}
	})
	if c == nil {
		return agendaCal{}, notFound("calendar not found")
	}
	return agendaCal{id: id, name: agendaName(c, lang), coll: davcal.Coll{Dir: s.agendaCalDir(id), Ext: ".ics"}, meta: c, readOnly: c.AppOnly && c.Owner != me}, nil
}

// agendaReachable lists the calendars of the caller with their storage.
func (s *Server) agendaReachable(r *http.Request) []agendaCal {
	var out []agendaCal
	for _, v := range s.agendaViews(r) {
		if c, err := s.agendaCalendar(r, v.ID); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// agendaErr turns a storage error into an answer.
func agendaErr(err error) error {
	if code := davcal.Status(err); code != 0 {
		switch {
		case errors.Is(err, davcal.ErrChanged) || errors.Is(err, davcal.ErrMissing) || errors.Is(err, davcal.ErrExists):
			return &Error{Status: http.StatusConflict, Msg: "it was changed meanwhile, maybe on a phone: reload and try again", Err: err}
		case errors.Is(err, davcal.ErrTooMany):
			return &Error{Status: http.StatusInsufficientStorage, Msg: "too many items in this calendar or address book", Err: err}
		case errors.Is(err, davcal.ErrTooLarge):
			return &Error{Status: http.StatusRequestEntityTooLarge, Msg: "too large", Err: err}
		case code == http.StatusNotFound:
			return &Error{Status: http.StatusNotFound, Msg: "not found", Err: err}
		}
		return &Error{Status: code, Msg: "the calendar could not be saved", Err: err}
	}
	switch {
	case errors.Is(err, agenda.ErrTitle), errors.Is(err, agenda.ErrTimes), errors.Is(err, agenda.ErrOrder), errors.Is(err, agenda.ErrRepeat),
		errors.Is(err, agenda.ErrRemind), errors.Is(err, agenda.ErrName), errors.Is(err, agenda.ErrBirthday), errors.Is(err, agenda.ErrTooMuch):
		return badRequest(err.Error())
	}
	return err
}

// agendaOn refuses the app's routes while it is off.
func (s *Server) agendaOn() error {
	off := false
	s.store.Read(func(st *store.State) { off = st.Agenda.Off })
	if off {
		return &Error{Status: http.StatusForbidden, Msg: "the Agenda app is turned off by an administrator"}
	}
	return nil
}

// agendaUser registers a route of the app (refused while it is off).
func (s *Server) agendaUser(pattern string, h handler) {
	s.user(pattern, func(r *http.Request) (any, error) {
		if err := s.agendaOn(); err != nil {
			return nil, err
		}
		return h(r)
	})
}

type agendaShare struct {
	Name     string   `json:"name"`
	Color    string   `json:"color"`
	Everyone bool     `json:"everyone"`
	Users    []string `json:"users"`
	Groups   []string `json:"groups"`
}

// check validates a calendar's settings; groups are those the caller may
// name (its own, or every group for an administrator).
func (s *Server) agendaCheckShare(r *http.Request, sh *agendaShare, family bool) error {
	sh.Name = cleanLabel(sh.Name, 60)
	if sh.Name == "" && !family {
		return badRequest("the calendar needs a name")
	}
	if sh.Color != "" && !agendaColorRe.MatchString(sh.Color) {
		return badRequest("invalid color")
	}
	me := userOf(r)
	users, err := s.usersExist(sh.Users)
	if err != nil {
		return err
	}
	sh.Users = slices.DeleteFunc(users, func(u string) bool { return u == me })
	if len(sh.Groups) > 20 {
		return badRequest("too many groups")
	}
	allowed := agendaGroups(me)
	if isAdmin(r) {
		allowed = nil
		if gs, err := accounts.ListGroups(); err == nil {
			for _, g := range gs {
				allowed = append(allowed, g.Name)
			}
		}
	}
	var groups []string
	for _, g := range sh.Groups {
		if g = strings.TrimSpace(g); g == "" || slices.Contains(groups, g) {
			continue
		}
		if !slices.Contains(allowed, g) {
			return badRequest("unknown group: " + g)
		}
		groups = append(groups, g)
	}
	sh.Groups = groups
	return nil
}

func newAgendaID() string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return "c-" + hex.EncodeToString(b)
}

func (s *Server) agendaRoutes() {
	// The app: on or off, CalDAV on or off, the zone, the calendars.
	s.user("GET /api/agenda", func(r *http.Request) (any, error) {
		var off, dav bool
		s.store.Read(func(st *store.State) { off, dav = st.Agenda.Off, st.Files.CalDAV })
		if off {
			return map[string]any{"enabled": false, "calDAV": dav, "calendars": []agendaView{}}, nil
		}
		s.agendaEnsureFamily()
		return map[string]any{"enabled": true, "calDAV": dav, "timezone": agendaLoc().String(), "calendars": s.agendaViews(r)}, nil
	})

	s.admin("PUT /api/agenda/settings", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.Agenda.Off = !req.Enabled; return nil }); err != nil {
			return nil, err
		}
		if req.Enabled {
			s.audit(r, "agenda", "Agenda app turned on")
		} else {
			s.audit(r, "agenda", "Agenda app turned off")
		}
		return map[string]bool{"enabled": req.Enabled}, nil
	})

	// Accounts and groups a calendar can be shared with.
	s.agendaUser("GET /api/agenda/people", func(r *http.Request) (any, error) {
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
		groups := agendaGroups(me)
		if isAdmin(r) {
			groups = nil
			if gs, err := accounts.ListGroups(); err == nil {
				for _, g := range gs {
					groups = append(groups, g.Name)
				}
			}
		}
		return map[string]any{"users": users, "groups": nonNil(groups)}, nil
	})

	s.agendaUser("POST /api/agenda/calendars", func(r *http.Request) (any, error) {
		var req agendaShare
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.agendaCheckShare(r, &req, false); err != nil {
			return nil, err
		}
		me := userOf(r)
		c := &store.AgendaCalendar{ID: newAgendaID(), Name: req.Name, Color: req.Color, Owner: me, Everyone: req.Everyone, Users: req.Users, Groups: req.Groups, Created: time.Now()}
		err := s.store.Update(func(st *store.State) error {
			n := 0
			for _, x := range st.Agenda.Calendars {
				if x.Owner == me {
					n++
				}
			}
			if n >= maxAgendaCalendars {
				return badRequest("too many calendars")
			}
			st.Agenda.Calendars = append(st.Agenda.Calendars, c)
			return nil
		})
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(s.agendaCalDir(c.ID), 0o700); err != nil {
			return nil, err
		}
		return map[string]string{"id": c.ID}, nil
	})

	// manageable returns the calendar if the caller manages it.
	manageable := func(r *http.Request, id string) error {
		me := userOf(r)
		var err error = notFound("calendar not found")
		s.store.Read(func(st *store.State) {
			c := st.AgendaCalendar(id)
			switch {
			case c == nil || !c.Reaches(me, agendaGroups(me)) && !(c.ID == store.AgendaFamilyID && isAdmin(r)):
			case c.ID == store.AgendaFamilyID && isAdmin(r), c.ID != store.AgendaFamilyID && c.Owner == me:
				err = nil
			default:
				err = forbidden("only the owner of this calendar can change it")
			}
		})
		return err
	}

	s.agendaUser("PUT /api/agenda/calendars/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if err := manageable(r, id); err != nil {
			return nil, err
		}
		var req agendaShare
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.agendaCheckShare(r, &req, id == store.AgendaFamilyID); err != nil {
			return nil, err
		}
		return nil, s.store.Update(func(st *store.State) error {
			c := st.AgendaCalendar(id)
			if c == nil {
				return notFound("calendar not found")
			}
			c.Name, c.Color, c.Everyone, c.Users, c.Groups = req.Name, req.Color, req.Everyone, req.Users, req.Groups
			return nil
		})
	})

	// Reminders of a calendar for the caller only.
	s.agendaUser("PUT /api/agenda/calendars/{id}/mute", func(r *http.Request) (any, error) {
		c, err := s.agendaCalendar(r, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if c.meta == nil {
			return nil, badRequest("the reminders of your own calendar are set on each event")
		}
		var req struct {
			Muted bool `json:"muted"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me := userOf(r)
		return nil, s.store.Update(func(st *store.State) error {
			x := st.AgendaCalendar(c.id)
			if x == nil {
				return notFound("calendar not found")
			}
			x.Muted = slices.DeleteFunc(x.Muted, func(u string) bool { return u == me })
			if req.Muted {
				x.Muted = append(x.Muted, me)
			}
			return nil
		})
	})

	// Deleting a calendar keeps its events aside 30 days (agenda/deleted).
	s.agendaUser("DELETE /api/agenda/calendars/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if id == store.AgendaFamilyID {
			return nil, badRequest("the family calendar cannot be deleted; it can be renamed or shared with fewer people")
		}
		if err := manageable(r, id); err != nil {
			return nil, err
		}
		var name string
		err := s.store.Update(func(st *store.State) error {
			i := slices.IndexFunc(st.Agenda.Calendars, func(c *store.AgendaCalendar) bool { return c.ID == id })
			if i < 0 {
				return notFound("calendar not found")
			}
			name = st.Agenda.Calendars[i].Name
			st.Agenda.Calendars = slices.Delete(st.Agenda.Calendars, i, i+1)
			return nil
		})
		if err != nil {
			return nil, err
		}
		trash := filepath.Join(s.agendaDir(), "deleted")
		_ = os.MkdirAll(trash, 0o700)
		_ = os.Rename(s.agendaCalDir(id), filepath.Join(trash, id+"-"+time.Now().Format("20060102-150405")))
		s.audit(r, "agenda", "Calendar deleted: "+name)
		return nil, nil
	})

	s.agendaEventRoutes()
	s.agendaContactRoutes()
	s.agendaSyncRoutes()
}

// agendaPurgeDeleted removes the calendars deleted more than 30 days ago.
func (s *Server) agendaPurgeDeleted(now time.Time) {
	if !s.appInstalled("agenda") {
		return // uninstalled: its background work stops (h_appstore.go)
	}
	trash := filepath.Join(s.agendaDir(), "deleted")
	ents, _ := os.ReadDir(trash)
	for _, e := range ents {
		if fi, err := e.Info(); err == nil && e.IsDir() && now.Sub(fi.ModTime()) > 30*24*time.Hour {
			_ = os.RemoveAll(filepath.Join(trash, e.Name()))
		}
	}
}
