package api

import (
	"log/slog"
	"path/filepath"
	"strconv"
	"time"

	"strataos/internal/ftsearch"
	"strataos/internal/i18n"
	"strataos/internal/papers"
	"strataos/internal/store"
)

// The background work of "My papers": the text of new papers (one at a
// time, sandboxed, at the lowest priority) and the reminders before an end
// of validity or a payment.

// papersWake starts the text reader without waiting for its next round.
var papersWake = make(chan struct{}, 1)

func (s *Server) papersKick() {
	select {
	case papersWake <- struct{}{}:
	default:
	}
}

// papersRecognize reads a file's text (a variable for tests).
var papersRecognize = ftsearch.RecognizeFile

// papersReadPending reads the text of the papers waiting for it.
func (s *Server) papersReadPending() {
	if !s.appInstalled("papers") {
		return // uninstalled: its background work stops (h_appstore.go)
	}
	if !s.papersUsed() {
		return
	}
	db, err := s.papersDB()
	if err != nil {
		return
	}
	for _, id := range db.Pending() {
		select {
		case <-s.loopStop:
			return
		default:
		}
		path, ok := db.Path(id)
		if !ok {
			continue
		}
		text, err := papersRecognize(path)
		state := papers.OCRDone
		if err != nil {
			state = papers.OCRFailed
			if !ftsearch.OCRAvailable() {
				// A scan without text recognition: nothing to read yet.
				state = papers.OCRNone
			}
			slog.Debug("papers: text not read", "id", id, "err", err)
		}
		if _, err := db.SetText(id, text, state, time.Now()); err != nil {
			slog.Debug("papers: text not saved", "id", id, "err", err)
		}
	}
}

// papersUsed: the app was opened once (its folder is chosen): the loop
// does not create a folder on a data volume for an app nobody uses.
func (s *Server) papersUsed() bool {
	used := false
	s.store.Read(func(st *store.State) { used = st.PapersApp.Dir != "" })
	// Papers stored before the folder was chosen for good (no data volume).
	return used || papersHasData(filepath.Join(s.dataDir, "papers"))
}

// papersRemindText is the reminder of one date, in lang.
func papersRemindText(lang string, r papers.Reminder) (subject, msg string) {
	subject = i18n.T(lang, "My papers")
	days := strconv.Itoa(r.DaysLeft)
	switch {
	case r.Kind == "due" && r.DaysLeft == 0:
		msg = i18n.Key(lang, "To pay or answer today: {0}", r.Title)
	case r.Kind == "due":
		msg = i18n.Key(lang, "To pay or answer within {0} days: {1}", days, r.Title)
	case r.DaysLeft == 0:
		msg = i18n.Key(lang, "Ends today: {0}", r.Title)
	default:
		msg = i18n.Key(lang, "Ends in {0} days: {1}", days, r.Title)
	}
	return subject, msg
}

// papersRemindPass sends the reminders due now; send delivers one to an
// account (push to its devices, email).
func (s *Server) papersRemindPass(now time.Time, send func(user, subject, msg string)) int {
	if !s.appInstalled("papers") {
		return 0 // uninstalled: its background work stops (h_appstore.go)
	}
	off := false
	s.store.Read(func(st *store.State) { off = papersOff(st) })
	if off || !s.papersUsed() {
		return 0
	}
	db, err := s.papersDB()
	if err != nil {
		return 0
	}
	n := 0
	for _, d := range db.All() {
		for _, r := range d.ToSend(now) {
			lang := ""
			gone := false
			s.store.Read(func(st *store.State) {
				u := st.User(d.Owner)
				if u == nil {
					gone = true
					return
				}
				lang = u.Lang
				if lang == "" {
					lang = st.MessageLang()
				}
			})
			if !gone {
				subject, msg := papersRemindText(lang, r)
				send(d.Owner, subject, msg)
				n++
			}
			_ = db.MarkReminded(d.ID, r.Keys())
		}
	}
	return n
}

// papersSend tells an account: push to its devices, and an email when it
// has an address and the NAS can send mail.
func (s *Server) papersSend(user, subject, msg string) {
	var devs []store.MobileDevice
	var email string
	var set store.Settings
	s.store.Read(func(st *store.State) {
		if u := st.User(user); u != nil {
			email = u.Email
			for _, d := range u.MobileDevices {
				if d.PushURL != "" {
					devs = append(devs, d)
				}
			}
		}
		set = st.Settings
	})
	now := time.Now()
	e := mobileEvent{ID: 2_000_000_000_000 + now.UnixMilli()%1_000_000_000_000, Time: now, Level: "info",
		Subject: subject, Message: msg, Kind: "papers", Link: "/papers"}
	for _, d := range devs {
		s.bg.Go(func() {
			if err := s.pushDevice(user, d, e); err != nil {
				slog.Debug("papers reminder", "user", user, "device", d.Name, "err", err)
			}
		})
	}
	if email != "" && set.SMTPHost != "" {
		s.bg.Go(func() {
			if err := mailTo(set, email, subject, msg); err != nil {
				s.store.Log("warning", "papers", user, "Reminder not sent: "+err.Error())
			}
		})
	}
}

// papersLoop reads the text of new papers as they come, and sends the
// reminders once an hour from 9 o'clock (not in the night).
func (s *Server) papersLoop() {
	select {
	case <-time.After(45 * time.Second):
	case <-s.loopStop:
		return
	}
	lastRemind := time.Time{}
	for {
		off := false
		s.store.Read(func(st *store.State) { off = papersOff(st) })
		if !off {
			s.papersReadPending()
			if now := time.Now(); now.Hour() >= 9 && now.Sub(lastRemind) >= time.Hour {
				lastRemind = now
				s.papersRemindPass(now, s.papersSend)
			}
		}
		select {
		case <-papersWake:
		case <-time.After(15 * time.Minute):
		case <-s.loopStop:
			return
		}
	}
}
