package api

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"strataos/internal/agenda"
	"strataos/internal/davcal"
	"strataos/internal/i18n"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// Reminders of the agenda: every minute, the reminders due since the last
// pass are pushed to the devices of the accounts that see the event (web
// app with notifications allowed, Android app). Those of a shared calendar
// go to everyone who sees it, except who muted that calendar. Each is sent
// once (agenda/reminders.json), and none older than agendaRemindLate.

const (
	agendaRemindLate = 15 * time.Minute
	// agendaRemindAhead: the longest reminder the form offers (a week) and a day.
	agendaRemindAhead = 8 * 24 * time.Hour
)

type agendaDue struct {
	At       time.Time // when to remind
	Calendar string
	Name     string
	Occ      agenda.Occurrence
	Minutes  int
}

func (d agendaDue) key() string {
	return d.Calendar + "|" + d.Name + "|" + strconv.FormatInt(d.Occ.At.Unix(), 10) + "|" + strconv.Itoa(d.Minutes)
}

// agendaTriggers lists the reminders of a calendar's occurrences starting in
// [from, from+agendaRemindAhead), cached while its folder and the hour do
// not change.
var agendaTrig = struct {
	sync.Mutex
	m map[string]agendaTrigCache
}{m: map[string]agendaTrigCache{}}

type agendaTrigCache struct {
	stamp string
	hour  int64
	due   []agendaDue
}

func agendaTriggers(id string, c davcal.Coll, now time.Time, loc *time.Location) []agendaDue {
	stamp, hour := c.Stamp(), now.Truncate(time.Hour).Unix()
	agendaTrig.Lock()
	tc, ok := agendaTrig.m[c.Dir]
	agendaTrig.Unlock()
	if ok && tc.stamp == stamp && tc.hour == hour {
		return tc.due
	}
	from := time.Unix(hour, 0).Add(-agendaRemindLate - time.Hour)
	occ, _ := agendaOccurrences(id, c, from, from.Add(agendaRemindAhead+2*time.Hour), loc)
	var due []agendaDue
	for _, o := range occ {
		for _, m := range o.Reminders {
			due = append(due, agendaDue{At: o.At.Add(-time.Duration(m) * time.Minute), Calendar: id, Name: o.ID, Occ: o, Minutes: m})
		}
	}
	agendaTrig.Lock()
	if len(agendaTrig.m) > 2000 {
		agendaTrig.m = map[string]agendaTrigCache{}
	}
	agendaTrig.m[c.Dir] = agendaTrigCache{stamp: stamp, hour: hour, due: due}
	agendaTrig.Unlock()
	return due
}

// agendaWhen says when an occurrence starts, from now, in lang.
func agendaWhen(lang string, o agenda.Occurrence, now time.Time, loc *time.Location) string {
	at := o.At.In(loc)
	n := now.In(loc)
	d0 := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	d1 := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, loc)
	days := int((d1.Sub(d0) + 12*time.Hour) / (24 * time.Hour))
	hm := at.Format("15:04")
	switch {
	case o.AllDay && days <= 0:
		return i18n.T(lang, "Today")
	case o.AllDay && days == 1:
		return i18n.T(lang, "Tomorrow")
	case o.AllDay:
		return i18n.Key(lang, "In {0} days", strconv.Itoa(days))
	case days <= 0:
		return i18n.Key(lang, "Today at {0}", hm)
	case days == 1:
		return i18n.Key(lang, "Tomorrow at {0}", hm)
	default:
		return i18n.Key(lang, "In {0} days at {1}", strconv.Itoa(days), hm)
	}
}

type agendaSent struct {
	Last time.Time            `json:"last"`
	Sent map[string]time.Time `json:"sent"`
}

func (s *Server) agendaSentPath() string { return filepath.Join(s.agendaDir(), "reminders.json") }

// agendaRemindPass sends the reminders due in (last, now]; it returns the
// reminders sent, as "account|key" (tests).
func (s *Server) agendaRemindPass(now time.Time, sent *agendaSent, push func(user string, e mobileEvent)) []string {
	if !s.appInstalled("agenda") {
		return nil // uninstalled: its background work stops (h_appstore.go)
	}
	loc := agendaLoc()
	since := sent.Last
	if since.IsZero() || now.Sub(since) > agendaRemindLate {
		since = now.Add(-agendaRemindLate)
	}
	type target struct {
		user string
		lang string
	}
	var off bool
	var users []target
	var cals []*store.AgendaCalendar
	s.store.Read(func(st *store.State) {
		off = st.Agenda.Off
		for _, u := range st.Users {
			if u.Disabled {
				continue
			}
			has := false
			for _, d := range u.MobileDevices {
				has = has || d.PushURL != ""
			}
			if has {
				lang := u.Lang
				if lang == "" {
					lang = st.MessageLang()
				}
				users = append(users, target{u.Username, lang})
			}
		}
		for _, c := range st.Agenda.Calendars {
			cp := *c
			cals = append(cals, &cp)
		}
	})
	var out []string
	if off || len(users) == 0 {
		sent.Last = now
		return out
	}
	h := s.davHandler()
	shared := map[string][]agendaDue{}
	for _, c := range cals {
		shared[c.ID] = agendaTriggers(c.ID, davcal.Coll{Dir: s.agendaCalDir(c.ID), Ext: ".ics"}, now, loc)
	}
	for _, t := range users {
		due := slices.Clone(agendaTriggers(agendaPersonal, h.UserCalendar(t.user), now, loc))
		groups := agendaGroups(t.user)
		for _, c := range cals {
			if c.Reaches(t.user, groups) && !slices.Contains(c.Muted, t.user) {
				due = append(due, shared[c.ID]...)
			}
		}
		for _, d := range due {
			if !d.At.After(since) || d.At.After(now) {
				continue
			}
			k := t.user + "|" + d.key()
			if _, done := sent.Sent[k]; done {
				continue
			}
			sent.Sent[k] = now
			msg := agendaWhen(t.lang, d.Occ, now, loc)
			if d.Occ.Location != "" {
				msg += " · " + d.Occ.Location
			}
			e := mobileEvent{ID: 1_000_000_000_000 + now.UnixMilli()%1_000_000_000_000 + int64(len(out)), Time: now, Level: "info",
				Subject: d.Occ.Title, Message: msg, Kind: "agenda", Link: "/agenda"}
			push(t.user, e)
			out = append(out, k)
		}
	}
	for k, at := range sent.Sent {
		if now.Sub(at) > agendaRemindAhead+48*time.Hour {
			delete(sent.Sent, k)
		}
	}
	sent.Last = now
	return out
}

// agendaPush sends one reminder to every device of an account with push.
func (s *Server) agendaPush(user string, e mobileEvent) {
	var devs []store.MobileDevice
	s.store.Read(func(st *store.State) {
		if u := st.User(user); u != nil {
			for _, d := range u.MobileDevices {
				if d.PushURL != "" {
					devs = append(devs, d)
				}
			}
		}
	})
	for _, d := range devs {
		s.bg.Add(1)
		go func() {
			defer s.bg.Done()
			if err := s.pushDevice(user, d, e); err != nil {
				slog.Debug("agenda reminder", "user", user, "device", d.Name, "err", err)
			}
		}()
	}
}

// agendaLoop runs the reminders every minute and empties the deleted
// calendars once a day.
func (s *Server) agendaLoop() {
	sent := &agendaSent{Sent: map[string]time.Time{}}
	_ = sys.LoadJSON(s.agendaSentPath(), sent)
	if sent.Sent == nil {
		sent.Sent = map[string]time.Time{}
	}
	lastPurge := time.Time{}
	for {
		select {
		case <-time.After(time.Until(time.Now().Truncate(time.Minute).Add(time.Minute + 2*time.Second))):
		case <-s.loopStop:
			return
		}
		now := time.Now()
		before := len(sent.Sent)
		if n := s.agendaRemindPass(now, sent, s.agendaPush); len(n) > 0 || len(sent.Sent) != before || now.Minute() == 0 {
			if b, err := json.Marshal(sent); err == nil {
				if err := writeAgendaFile(s.agendaSentPath(), b); err != nil {
					slog.Warn("agenda reminders", "err", err)
				}
			}
		}
		if now.Sub(lastPurge) > 24*time.Hour {
			lastPurge = now
			s.agendaPurgeDeleted(now)
		}
	}
}

func writeAgendaFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return sys.WriteFileAtomic(p, b, 0o600)
}
