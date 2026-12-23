package api

import (
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"

	"strataos/internal/emergency"
	"strataos/internal/i18n"
	"strataos/internal/store"
)

// The emergency vault (internal/emergency): each account writes down what
// its family would need if something happened to it, and chooses trusted
// people. A trusted person asks for access; it opens by itself after the
// waiting delay the owner gave them unless the owner refuses meanwhile
// (told at once on their phones and by e-mail). Threat model:
//   - only accounts the owner trusted can ask, nobody else (administrators
//     included) can read a vault through the API; another account's vault
//     answers "not found" in the same words whether it exists or not;
//   - the owner adds a trusted person, shortens nothing silently, and
//     opens an access at once only after typing their password (a stolen
//     session cannot quietly hand the vault over);
//   - one request at a time per person, a day of rest after a refusal or
//     a withdrawal, an access lasts 30 days and the owner can close it;
//   - every step and every view is in the owner's journal, and the main
//     steps in the NAS log (without the content);
//   - vaults are encrypted at rest (emergency/seal.go), go into the
//     configuration backup only in its passphrase-encrypted part, and
//     never hold passwords (refused, pointed to the password vault);
//   - documents are files of the NAS read with the owner's rights of the
//     moment, regular files only, sent as downloads (never run as pages).

// appsOff lists the built-in apps turned off by an administrator (ids of the
// interface), for GET /api/ui.
func appsOff(st *store.State) []string {
	out := []string{}
	if st.EmergencyApp.Off {
		out = append(out, "emergency")
	}
	return out
}

// emergencyStores: the vaults of each data folder, opened once (a package
// value rather than a Server field: tests make many servers).
var emergencyStores sync.Map // data dir → *emergencyHolder

type emergencyHolder struct {
	once sync.Once
	db   *emergency.Store
	err  error
}

func (s *Server) emergencyDB() (*emergency.Store, error) {
	v, _ := emergencyStores.LoadOrStore(s.dataDir, &emergencyHolder{})
	h := v.(*emergencyHolder)
	h.once.Do(func() { h.db, h.err = emergency.Open(filepath.Join(s.dataDir, "emergency")) })
	return h.db, h.err
}

// emergencyNow is the clock of the vaults (tests move it).
var emergencyNow = time.Now

var errEmergencyOff = &Error{Status: http.StatusForbidden, Msg: "The emergency vault is turned off by the administrator."}

// emergencyCtx checks that the app is on and returns the vaults.
func (s *Server) emergencyCtx() (*emergency.Store, error) {
	off := false
	s.store.Read(func(st *store.State) { off = st.EmergencyApp.Off })
	if off {
		return nil, errEmergencyOff
	}
	return s.emergencyDB()
}

// errNoVault is the one answer for a vault one may not see, whether it
// exists or not.
var errNoVault = notFound("No emergency vault shared with you under this name.")

func emergencyErr(err error) error {
	var ve *emergency.ValidationError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ve):
		return badRequest(ve.Msg)
	case errors.Is(err, emergency.ErrPassword):
		return badRequest("Do not write passwords or PIN codes here: keep them in the Passwords app, the emergency vault can only say where they are.")
	case errors.Is(err, emergency.ErrNotTrusted):
		return errNoVault
	case errors.Is(err, emergency.ErrNotFound):
		return notFound("not found")
	case errors.Is(err, emergency.ErrNotOpen):
		return &Error{Status: http.StatusForbidden, Msg: "Your access to this emergency vault is not open."}
	case errors.Is(err, emergency.ErrPending):
		return &Error{Status: http.StatusConflict, Msg: "You already asked: the access opens at the end of the waiting delay."}
	case errors.Is(err, emergency.ErrCooldown):
		return &Error{Status: http.StatusTooManyRequests, Msg: "Your last request was refused or withdrawn less than a day ago: try again tomorrow."}
	case errors.Is(err, emergency.ErrState):
		return &Error{Status: http.StatusConflict, Msg: "This request is no longer waiting."}
	}
	return err
}

// displayName is the full name of an account, or its name.
func displayName(st *store.State, user string) string {
	if u := st.User(user); u != nil && u.FullName != "" {
		return u.FullName
	}
	return user
}

type emPerson struct {
	User string `json:"user"`
	Name string `json:"name"`
}

type emTrusted struct {
	emPerson
	DelayHours int       `json:"delayHours"`
	Added      time.Time `json:"added"`
}

type emRequest struct {
	emergency.Request
	Name string `json:"name"`
}

type emEvent struct {
	emergency.Event
	Name string `json:"name"`
}

type emShared struct {
	emPerson
	DelayHours int                `json:"delayHours"`
	Request    *emergency.Request `json:"request"`
}

type emChannels struct {
	// Push: a paired phone or an installed web app with notifications.
	Push bool `json:"push"`
	// Email: an address on the account and a mail server on the NAS.
	Email bool `json:"email"`
}

type emLimits struct {
	MinDelayHours     int `json:"minDelayHours"`
	MaxDelayHours     int `json:"maxDelayHours"`
	DefaultDelayHours int `json:"defaultDelayHours"`
	OpenDays          int `json:"openDays"`
}

type emMine struct {
	Entries  []emergency.Entry `json:"entries"`
	Trusted  []emTrusted       `json:"trusted"`
	Requests []emRequest       `json:"requests"`
	Journal  []emEvent         `json:"journal"`
}

type emOverview struct {
	Vault    emMine     `json:"vault"`
	Shared   []emShared `json:"shared"`
	Channels emChannels `json:"channels"`
	Limits   emLimits   `json:"limits"`
}

// emContent is a vault as a trusted person reads it: its entries only.
type emContent struct {
	emPerson
	Until   time.Time         `json:"until"`
	Entries []emergency.Entry `json:"entries"`
}

func channelsOf(st *store.State, user string) emChannels {
	var c emChannels
	if u := st.User(user); u != nil {
		c.Push = slices.ContainsFunc(u.MobileDevices, func(d store.MobileDevice) bool { return d.PushURL != "" })
		c.Email = u.Email != "" && st.Settings.SMTPHost != ""
	}
	return c
}

func (s *Server) emergencyOverview(db *emergency.Store, me string, now time.Time) emOverview {
	v := db.Get(me, now)
	out := emOverview{
		Vault: emMine{Entries: nonNil(v.Entries), Trusted: []emTrusted{}, Requests: []emRequest{}, Journal: []emEvent{}},
		Limits: emLimits{MinDelayHours: int(emergency.MinDelay.Hours()), MaxDelayHours: int(emergency.MaxDelay.Hours()),
			DefaultDelayHours: int(emergency.DefaultDelay.Hours()), OpenDays: int(emergency.OpenFor.Hours() / 24)},
	}
	shared := db.SharedWith(me, now)
	s.store.Read(func(st *store.State) {
		for _, t := range v.Trusted {
			out.Vault.Trusted = append(out.Vault.Trusted, emTrusted{emPerson{t.User, displayName(st, t.User)}, t.DelayHours, t.Added})
		}
		for i := len(v.Requests) - 1; i >= 0; i-- {
			out.Vault.Requests = append(out.Vault.Requests, emRequest{v.Requests[i], displayName(st, v.Requests[i].By)})
		}
		for i := len(v.Journal) - 1; i >= 0; i-- {
			e := v.Journal[i]
			name := ""
			if e.By != "" {
				name = displayName(st, e.By)
			}
			out.Vault.Journal = append(out.Vault.Journal, emEvent{e, name})
		}
		out.Shared = []emShared{}
		for _, sh := range shared {
			// A vault whose owner is gone or disabled is not offered.
			if u := st.User(sh.Owner); u == nil || u.Disabled {
				continue
			}
			out.Shared = append(out.Shared, emShared{emPerson{sh.Owner, displayName(st, sh.Owner)}, sh.DelayHours, sh.Request})
		}
		out.Channels = channelsOf(st, me)
	})
	return out
}

// emergencyTarget checks that owner can read the file of a document now
// (their shares and ACLs) and returns it.
func (s *Server) emergencyTarget(owner, p string) (target, error) {
	admin := false
	s.store.Read(func(st *store.State) {
		if u := st.User(owner); u != nil {
			admin = u.Role == "admin"
		}
	})
	gone := notFound("The file of this document is no longer there, or its owner can no longer open it.")
	t, err := s.locateFor(owner, admin, p)
	if err != nil || !t.acc.read || t.acc.ancestor || !s.aclAllowFor(owner, admin)(t.abs) {
		return target{}, gone
	}
	rt, err := t.open()
	if err != nil {
		return target{}, gone
	}
	defer rt.Close()
	fi, err := rt.Lstat(t.rel)
	if err != nil || !fi.Mode().IsRegular() {
		return target{}, gone
	}
	return t, nil
}

func (s *Server) emergencyRoutes() {
	s.user("GET /api/emergency", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		s.emergencyTell(db.Tick(emergencyNow()))
		return s.emergencyOverview(db, userOf(r), emergencyNow()), nil
	})

	// Accounts that can be trusted (not the caller, not disabled).
	s.user("GET /api/emergency/people", func(r *http.Request) (any, error) {
		if _, err := s.emergencyCtx(); err != nil {
			return nil, err
		}
		me := userOf(r)
		out := []emPerson{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if u.Username != me && !u.Disabled {
					out = append(out, emPerson{u.Username, displayName(st, u.Username)})
				}
			}
		})
		sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
		return out, nil
	})

	putEntry := func(r *http.Request, id string) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		var e emergency.Entry
		if err := decode(r, &e); err != nil {
			return nil, err
		}
		e.ID = id
		me := userOf(r)
		if e.Kind == emergency.KindDocument {
			if err := e.Valid(); err != nil {
				return nil, emergencyErr(err)
			}
			if _, err := s.emergencyTarget(me, e.Path); err != nil {
				return nil, badRequest("You cannot open this file: choose one of your files.")
			}
		}
		out, err := db.PutEntry(me, e, emergencyNow())
		return out, emergencyErr(err)
	}
	s.user("POST /api/emergency/entries", func(r *http.Request) (any, error) { return putEntry(r, "") })
	s.user("PUT /api/emergency/entries/{id}", func(r *http.Request) (any, error) {
		if r.PathValue("id") == "" {
			return nil, notFound("not found")
		}
		return putEntry(r, r.PathValue("id"))
	})
	s.user("DELETE /api/emergency/entries/{id}", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		return nil, emergencyErr(db.DeleteEntry(userOf(r), r.PathValue("id"), emergencyNow()))
	})

	// Trusting someone (or changing their delay) needs the password: a
	// session left open must not hand the vault over.
	s.user("PUT /api/emergency/trusted/{user}", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		var req struct {
			DelayHours int    `json:"delayHours"`
			Password   string `json:"password"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		me, who := userOf(r), r.PathValue("user")
		ok := false
		s.store.Read(func(st *store.State) {
			u := st.User(who)
			ok = u != nil && !u.Disabled && who != me
		})
		if !ok {
			return nil, badRequest("Choose an account of the NAS other than yours.")
		}
		if err := s.requireConfirm(r, req.Password); err != nil {
			return nil, err
		}
		if err := db.SetTrusted(me, who, req.DelayHours, emergencyNow()); err != nil {
			return nil, emergencyErr(err)
		}
		s.audit(r, "emergency", "Emergency vault: "+who+" trusted (waiting delay: "+strconv.Itoa(req.DelayHours)+" h)")
		return nil, nil
	})
	s.user("DELETE /api/emergency/trusted/{user}", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		who := r.PathValue("user")
		n, err := db.RemoveTrusted(userOf(r), who, emergencyNow())
		if err != nil {
			return nil, emergencyErr(err)
		}
		s.audit(r, "emergency", "Emergency vault: "+who+" no longer trusted")
		s.emergencyTell(n)
		return nil, nil
	})

	// The owner on a request: refuse it while it waits, close an open
	// access, or open it at once (password).
	s.user("POST /api/emergency/requests/{id}/deny", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		n, err := db.Deny(userOf(r), r.PathValue("id"), emergencyNow())
		if err != nil {
			return nil, emergencyErr(err)
		}
		for _, x := range n {
			if x.What == emergency.Denied {
				s.audit(r, "emergency", "Emergency vault: request of "+x.By+" refused")
			} else {
				s.audit(r, "emergency", "Emergency vault: access of "+x.By+" closed by the owner")
			}
		}
		s.emergencyTell(n)
		return nil, nil
	})
	s.user("POST /api/emergency/requests/{id}/approve", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		var req struct {
			Password string `json:"password"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		v := db.Get(userOf(r), emergencyNow())
		if x := v.Request(r.PathValue("id")); x == nil || x.State != emergency.StateWaiting {
			return nil, emergencyErr(emergency.ErrState)
		}
		if err := s.requireConfirm(r, req.Password); err != nil {
			return nil, err
		}
		n, err := db.Approve(userOf(r), r.PathValue("id"), emergencyNow())
		if err != nil {
			return nil, emergencyErr(err)
		}
		for _, x := range n {
			s.audit(r, "emergency", "Emergency vault: access of "+x.By+" opened by the owner")
		}
		s.emergencyTell(n)
		return nil, nil
	})

	// The trusted person's side.
	s.user("POST /api/emergency/shared/{owner}/request", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		var req struct {
			Reason string `json:"reason"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		owner, me := r.PathValue("owner"), userOf(r)
		if !s.emergencyOwnerOK(owner) {
			return nil, errNoVault
		}
		x, n, err := db.Ask(owner, me, req.Reason, emergencyNow())
		if err != nil {
			return nil, emergencyErr(err)
		}
		s.audit(r, "emergency", "Emergency vault: "+me+" asked for access to the vault of "+owner)
		s.emergencyTell(n)
		return x, nil
	})
	s.user("POST /api/emergency/shared/{owner}/withdraw", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		owner, me := r.PathValue("owner"), userOf(r)
		n, err := db.Withdraw(owner, me, emergencyNow())
		if errors.Is(err, emergency.ErrNotFound) {
			if v := db.Get(owner, emergencyNow()); v.TrustedOf(me) == nil {
				err = emergency.ErrNotTrusted
			}
		}
		if err != nil {
			return nil, emergencyErr(err)
		}
		s.audit(r, "emergency", "Emergency vault: "+me+" withdrew the request for the vault of "+owner)
		s.emergencyTell(n)
		return nil, nil
	})
	s.user("GET /api/emergency/shared/{owner}", func(r *http.Request) (any, error) {
		db, err := s.emergencyCtx()
		if err != nil {
			return nil, err
		}
		owner, me := r.PathValue("owner"), userOf(r)
		if owner == me || !s.emergencyOwnerOK(owner) {
			return nil, errNoVault
		}
		v, n, err := db.Read(owner, me, emergencyNow())
		if err != nil {
			return nil, emergencyErr(err)
		}
		s.emergencyTell(n)
		out := emContent{Entries: nonNil(v.Entries)}
		for i := range out.Entries {
			out.Entries[i].Path = "" // where the owner keeps a file is not theirs to see
		}
		if x := v.OpenFor(me, emergencyNow()); x != nil {
			out.Until = x.Until
		}
		s.store.Read(func(st *store.State) { out.emPerson = emPerson{owner, displayName(st, owner)} })
		return out, nil
	})
	// A document: the owner's own, or for a trusted person whose access is
	// open. Downloads are journaled.
	s.userRaw("GET /api/emergency/files/{owner}/{id}", func(w http.ResponseWriter, r *http.Request) {
		db, err := s.emergencyCtx()
		if err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		owner, me := r.PathValue("owner"), userOf(r)
		if owner != me && !s.emergencyOwnerOK(owner) {
			writeErrLang(w, errNoVault, s.reqLang(r))
			return
		}
		e, err := db.File(owner, me, r.PathValue("id"), emergencyNow())
		if err != nil {
			writeErrLang(w, emergencyErr(err), s.reqLang(r))
			return
		}
		t, err := s.emergencyTarget(owner, e.Path)
		if err != nil {
			writeErrLang(w, err, s.reqLang(r))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		s.serveTarget(w, r, t, nil, nil)
	})

	s.admin("GET /api/emergency/settings", func(r *http.Request) (any, error) {
		return s.emergencySettings(), nil
	})
	s.admin("PUT /api/emergency/settings", func(r *http.Request) (any, error) {
		var req struct {
			Off bool `json:"off"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error { st.EmergencyApp.Off = req.Off; return nil }); err != nil {
			return nil, err
		}
		if req.Off {
			s.audit(r, "emergency", "Emergency vault app turned off")
		} else {
			s.audit(r, "emergency", "Emergency vault app turned on")
		}
		return s.emergencySettings(), nil
	})
}

// emergencySettings: the switch, and how many accounts have a vault
// (nothing of their content).
func (s *Server) emergencySettings() map[string]any {
	off := false
	s.store.Read(func(st *store.State) { off = st.EmergencyApp.Off })
	n := 0
	if db, err := s.emergencyDB(); err == nil {
		n = db.Count()
	}
	return map[string]any{"off": off, "vaults": n}
}

// emergencyOwnerOK: the owner of a vault is an account in use.
func (s *Server) emergencyOwnerOK(owner string) bool {
	ok := false
	s.store.Read(func(st *store.State) {
		u := st.User(owner)
		ok = u != nil && !u.Disabled
	})
	return ok
}

// emergencyUserGone forgets the vault of a deleted account and its trust.
func (s *Server) emergencyUserGone(name string) {
	if db, err := s.emergencyDB(); err == nil {
		db.ForgetUser(name, emergencyNow())
	}
}

// emergencyLoop opens the requests whose delay ran out (and tells it)
// every minute.
func (s *Server) emergencyLoop() {
	for {
		select {
		case <-time.After(time.Minute):
		case <-s.loopStop:
			return
		}
		off := false
		s.store.Read(func(st *store.State) { off = st.EmergencyApp.Off })
		if off {
			continue
		}
		db, err := s.emergencyDB()
		if err != nil {
			continue
		}
		n := db.Tick(emergencyNow())
		for _, x := range n {
			if x.To == x.Owner && x.What == "opened" {
				s.store.Log("info", "emergency", "", "Emergency vault: the waiting delay of "+x.By+" ran out, the vault of "+x.Owner+" is open to them")
			}
		}
		s.emergencyTell(n)
	}
}

// emergencyMessage is the server text of a notice ({0} the other person,
// {1} a date).
func emergencyMessage(n emergency.Notice) (key string, level string) {
	toOwner := n.To == n.Owner
	switch {
	case n.What == "requested":
		return "{0} asked for access to your emergency vault. If you do nothing, it opens on {1}. If you did not expect it, open the Emergency vault app and refuse it.", "warning"
	case n.What == "withdrawn":
		return "{0} withdrew the request for access to your emergency vault.", "info"
	case n.What == "opened" && toOwner:
		return "{0} can now read your emergency vault (until {1}). You can close this access in the Emergency vault app.", "warning"
	case n.What == "opened":
		return "The emergency vault of {0} is open for you until {1}.", "info"
	case n.What == "approved":
		return "{0} opened their emergency vault for you (until {1}).", "info"
	case n.What == emergency.Denied:
		return "{0} refused your request for access to their emergency vault.", "info"
	case n.What == emergency.Closed:
		return "{0} closed your access to their emergency vault.", "info"
	case n.What == "removed":
		return "{0} took you out of the people trusted with their emergency vault.", "info"
	case n.What == "viewed":
		return "{0} opened your emergency vault for the first time.", "warning"
	}
	return "", ""
}

// emergencyTell sends the notices: to the phones and installed web apps
// of the account told, and by e-mail when it has an address.
func (s *Server) emergencyTell(list []emergency.Notice) {
	for _, n := range list {
		key, level := emergencyMessage(n)
		if key == "" {
			continue
		}
		var u store.User
		var set store.Settings
		var other string
		found := false
		s.store.Read(func(st *store.State) {
			if x := st.User(n.To); x != nil && !x.Disabled {
				u, found = *x, true
				u.MobileDevices = slices.Clone(x.MobileDevices)
			}
			set = st.Settings
			other = n.By
			if n.To == n.By {
				other = n.Owner
			}
			other = displayName(st, other)
		})
		if !found {
			continue
		}
		lang := firstNonEmpty(u.Lang, set.NotifyLang)
		when := n.When.Local().Format("2006-01-02 15:04")
		subject, msg := i18n.T(lang, "Emergency vault"), i18n.Key(lang, key, other, when)
		s.bg.Go(func() {
			for _, d := range u.MobileDevices {
				if d.PushURL == "" {
					continue
				}
				e := mobileEvent{Time: time.Now(), Level: level, Subject: subject, Message: msg, Kind: "emergency", Action: "open", Link: "/emergency"}
				if err := s.pushDevice(u.Username, d, e); err != nil {
					slog.Debug("emergency notification not pushed", "user", u.Username, "err", err)
				}
			}
			if u.Email != "" && set.SMTPHost != "" {
				if err := mailTo(set, u.Email, subject, msg); err != nil {
					s.store.Log("warning", "emergency", u.Username, "Emergency vault notification not sent by e-mail: "+err.Error())
				}
			}
		})
	}
}
