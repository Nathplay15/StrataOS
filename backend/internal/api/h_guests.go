package api

// "Babysitter and guests" (internal/guests): each account keeps a house book
// (guest Wi-Fi, house instructions, emergency contacts), possibly shared with
// people or groups who may change it and give passes. A guest pass shows the
// sections chosen, until it expires or is revoked, at /g/<token> without a
// NAS account: GET /api/g/{token} is the only thing a pass opens. Visitors
// are rate limited per address, unknown tokens are counted against the
// address (and fed to the intrusion guard), and every opening is recorded on
// the pass and in the log.

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/gate"
	"strataos/internal/guests"
	"strataos/internal/store"
)

var (
	// Per visitor address: openings of a guest page.
	guestReads = &gate.RateLimiter{Burst: 30, Every: 2 * time.Second}
	// Per visitor address: tokens that match no pass (10, then one a
	// minute). A pass token has 192 random bits: this only keeps a scanner
	// from hammering the NAS.
	guestMisses = &gate.RateLimiter{Burst: 10, Every: time.Minute}
	// An opening is recorded once per address and pass every 30 minutes,
	// which also bounds the state writes a visitor can cause.
	guestSeen struct {
		sync.Mutex
		m map[string]time.Time
	}
)

var errPassGone = &Error{Status: http.StatusGone, Msg: "This guest pass has expired or was removed."}

// guestsGroupsOf returns the groups of an account (a variable for tests).
var guestsGroupsOf = accounts.AllGroupNames

// guestsGroups lists the groups a house book can be shared with (variable for tests).
var guestsGroups = func() []string {
	gl, _ := accounts.ListGroups()
	out := []string{}
	for _, g := range gl {
		out = append(out, g.Name)
	}
	return out
}

func guestsMaxDays(st *store.State) int {
	if d := st.GuestsApp.MaxDays; d > 0 {
		return d
	}
	return guests.DefaultMaxDays
}

// guestCtx checks that the app is on for the caller; write: the caller wants
// to change a book or give a pass (refused to users when only administrators
// may).
func (s *Server) guestCtx(r *http.Request, write bool) (string, []string, error) {
	var off, adminsOnly bool
	s.store.Read(func(st *store.State) { off, adminsOnly = st.GuestsApp.Off, st.GuestsApp.AdminsOnly })
	if off {
		return "", nil, forbidden("The guest passes app is turned off by the administrator.")
	}
	if write && adminsOnly && !isAdmin(r) {
		return "", nil, forbidden("Only administrators can give guest passes on this NAS.")
	}
	me := userOf(r)
	return me, guestsGroupsOf(me), nil
}

func findHome(st *store.State, owner string) *guests.Home {
	for _, h := range st.GuestsApp.Homes {
		if h.Owner == owner {
			return h
		}
	}
	return nil
}

func findPass(st *store.State, id string) *guests.Pass {
	for _, p := range st.GuestsApp.Passes {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// hotspotWiFi is the NAS's access point as a guest network (nil when off).
func hotspotWiFi(st *store.State) *guests.WiFi {
	n := st.Network
	if n == nil || n.AP == nil || !n.AP.Enabled || n.AP.SSID == "" {
		return nil
	}
	return &guests.WiFi{Mode: guests.WiFiHotspot, SSID: n.AP.SSID, Password: n.AP.PSK, Security: "WPA", Hidden: n.AP.Hidden}
}

// homeWiFi is the network a book shows: its manual one, or the hotspot when
// the owner is (still) an administrator.
func homeWiFi(st *store.State, h *guests.Home) *guests.WiFi {
	switch h.WiFi.Mode {
	case guests.WiFiManual:
		w := h.WiFi
		return &w
	case guests.WiFiHotspot:
		if u := st.User(h.Owner); u != nil && u.Role == "admin" {
			return hotspotWiFi(st)
		}
	}
	return nil
}

type homeView struct {
	guests.Home
	Mine    bool `json:"mine"`
	Created bool `json:"created"`
	// HotspotOff: the book gives the hotspot but it is not on now.
	HotspotOff bool `json:"hotspotOff"`
}

func viewHome(st *store.State, h guests.Home, me string, created bool) homeView {
	h.Contacts = nonNil(h.Contacts)
	h.Users, h.Groups = nonNil(h.Users), nonNil(h.Groups)
	v := homeView{Home: h, Mine: h.Owner == me, Created: created}
	if h.WiFi.Mode == guests.WiFiHotspot && homeWiFi(st, &h) == nil {
		v.HotspotOff = true
	}
	return v
}

type passView struct {
	guests.Pass
	State     string `json:"state"`
	HomeTitle string `json:"homeTitle"`
	// Manage: the caller may change the pass and see its address.
	Manage bool `json:"manage"`
	// WiFiCode: the network of an active pass, to show before its page (a
	// phone must be on the home network to open it).
	WiFiCode *passWiFi `json:"wifiCode,omitempty"`
}

type passWiFi struct {
	SSID string `json:"ssid"`
	QR   string `json:"qr"`
	// Isolated: the guest hotspot of the NAS, from which the NAS, so the
	// page of the pass, cannot be reached.
	Isolated bool `json:"isolated"`
}

func viewPass(st *store.State, p guests.Pass, manage bool, now time.Time) passView {
	v := passView{Pass: p, State: p.State(now), Manage: manage}
	v.Visits = nonNil(slices.Clone(p.Visits))
	if !manage {
		v.Token = ""
	}
	if h := findHome(st, p.Home); h != nil {
		v.HomeTitle = h.Title
		if w := homeWiFi(st, h); manage && p.WiFi && v.State == "active" && w != nil {
			v.WiFiCode = &passWiFi{SSID: w.SSID, QR: guests.WiFiQR(*w), Isolated: h.WiFi.Mode == guests.WiFiHotspot && st.Network.AP.Guest}
		}
	}
	return v
}

// editableHome returns the book of owner if the caller may change it: their
// own (created empty on first use) or one shared with them.
func editableHome(st *store.State, owner, me string, groups []string) (*guests.Home, bool) {
	if h := findHome(st, owner); h != nil {
		return h, h.CanEdit(me, groups)
	}
	if owner == me && st.User(me) != nil {
		return &guests.Home{Owner: me, Contacts: []guests.Contact{}}, true
	}
	return nil, false
}

// guestsUserGone forgets the book and passes of a deleted account, and the
// account in the books shared with it.
func (s *Server) guestsUserGone(name string) {
	_ = s.store.Update(func(st *store.State) error {
		g := &st.GuestsApp
		g.Homes = slices.DeleteFunc(g.Homes, func(h *guests.Home) bool { return h.Owner == name })
		g.Passes = slices.DeleteFunc(g.Passes, func(p *guests.Pass) bool { return p.Home == name })
		for _, h := range g.Homes {
			h.Users = slices.DeleteFunc(h.Users, func(u string) bool { return u == name })
		}
		return nil
	})
}

func (s *Server) guestsRoutes() {
	// The books the caller may change, their passes and what the page needs.
	// ?all=1 (administrators): every pass of the NAS, without the addresses
	// of the passes of other people's books.
	s.user("GET /api/guests", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, false)
		if err != nil {
			return nil, err
		}
		admin := isAdmin(r)
		all := admin && r.URL.Query().Get("all") == "1"
		// A read-only API token must not learn the pass addresses (each is
		// a key to the book it shows).
		ss := sessionFrom(r.Context())
		readOnlyTok := ss != nil && ss.Scopes != nil && !hasScope(ss.Scopes, "write")
		now := time.Now()
		out := map[string]any{}
		s.store.Read(func(st *store.State) {
			homes := []homeView{}
			mine := false
			for _, h := range st.GuestsApp.Homes {
				if h.CanEdit(me, groups) {
					homes = append(homes, viewHome(st, *h, me, true))
					mine = mine || h.Owner == me
				}
			}
			if !mine {
				homes = append(homes, viewHome(st, guests.Home{Owner: me}, me, false))
			}
			slices.SortFunc(homes, func(a, b homeView) int {
				if a.Mine != b.Mine {
					if a.Mine {
						return -1
					}
					return 1
				}
				return strings.Compare(a.Owner, b.Owner)
			})
			passes := []passView{}
			for _, p := range st.GuestsApp.Passes {
				h := findHome(st, p.Home)
				manage := h != nil && h.CanEdit(me, groups)
				if manage || all {
					v := viewPass(st, *p, manage, now)
					if readOnlyTok {
						v.Token, v.WiFiCode = "", nil
					}
					passes = append(passes, v)
				}
			}
			slices.SortFunc(passes, func(a, b passView) int { return b.Created.Compare(a.Created) })
			out["homes"], out["passes"] = homes, passes
			out["maxDays"] = guestsMaxDays(st)
			out["canGive"] = !st.GuestsApp.AdminsOnly || admin
			if admin {
				hs := map[string]any{"available": false}
				if st.Network != nil && st.Network.AP != nil && st.Network.AP.SSID != "" {
					ap := st.Network.AP
					hs = map[string]any{"available": true, "on": ap.Enabled, "ssid": ap.SSID, "guest": ap.Guest}
				}
				out["hotspot"] = hs
			}
		})
		return out, nil
	})

	// Who a book can be shared with: the accounts (but the caller) and the groups.
	s.user("GET /api/guests/people", func(r *http.Request) (any, error) {
		me, _, err := s.guestCtx(r, false)
		if err != nil {
			return nil, err
		}
		users := []string{}
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				if u.Username != me && !u.Disabled {
					users = append(users, u.Username)
				}
			}
		})
		slices.Sort(users)
		return map[string][]string{"users": users, "groups": nonNil(guestsGroups())}, nil
	})

	// Saves a house book (the caller's own, or one shared with them; only
	// the owner changes who it is shared with).
	s.user("PUT /api/guests/homes/{owner}", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, true)
		if err != nil {
			return nil, err
		}
		var req guests.Home
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		owner := r.PathValue("owner")
		users, err := s.usersExist(req.Users)
		if err != nil {
			return nil, err
		}
		known := guestsGroups()
		for _, g := range req.Groups {
			if g = strings.TrimSpace(g); g != "" && !slices.Contains(known, g) {
				return nil, badRequest("unknown group: " + g)
			}
		}
		admin := isAdmin(r)
		var view homeView
		err = s.store.Update(func(st *store.State) error {
			h, ok := editableHome(st, owner, me, groups)
			if !ok {
				return notFound("house book not found")
			}
			next := req
			next.Owner, next.Users = h.Owner, users
			if h.Owner != me {
				next.Users, next.Groups = h.Users, h.Groups
			}
			// The hotspot is given only by an administrator, in an
			// administrator's book; a book that already gives it keeps it
			// when someone else saves it.
			ownerAdmin := false
			if u := st.User(h.Owner); u != nil {
				ownerAdmin = u.Role == "admin"
			}
			allowed := ownerAdmin && (admin || h.WiFi.Mode == guests.WiFiHotspot)
			if err := guests.Normalize(&next, allowed); err != nil {
				return err
			}
			next.Updated = time.Now().UTC()
			if cur := findHome(st, h.Owner); cur != nil {
				*cur = next
			} else {
				st.GuestsApp.Homes = append(st.GuestsApp.Homes, &next)
			}
			view = viewHome(st, next, me, true)
			return nil
		})
		if err != nil {
			return nil, guestsErr(err)
		}
		if owner == me {
			s.audit(r, "guests", "House book for guests saved")
		} else {
			s.audit(r, "guests", "House book for guests of "+owner+" saved")
		}
		return view, nil
	})

	// Gives a pass for a book.
	s.user("POST /api/guests/passes", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, true)
		if err != nil {
			return nil, err
		}
		var req struct {
			Home string `json:"home"`
			guests.PassInput
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Home == "" {
			req.Home = me
		}
		now := time.Now()
		var view passView
		err = s.store.Update(func(st *store.State) error {
			h := findHome(st, req.Home)
			if h == nil || !h.CanEdit(me, groups) {
				if req.Home == me {
					return badRequest("Fill in the house book first.")
				}
				return notFound("house book not found")
			}
			if err := guests.CheckPass(&req.PassInput, now, guestsMaxDays(st)); err != nil {
				return err
			}
			st.GuestsApp.Passes = guests.Prune(st.GuestsApp.Passes, now)
			if guests.ActiveCount(st.GuestsApp.Passes, h.Owner, now) >= guests.MaxActive {
				return badRequest("Too many guest passes in use: revoke the ones no longer needed.")
			}
			p := &guests.Pass{ID: guests.NewID(), Token: guests.NewToken(), Home: h.Owner, Name: req.Name, Note: req.Note,
				WiFi: req.WiFi, Instructions: req.Instructions, Contacts: req.Contacts,
				Created: now.UTC().Truncate(time.Second), CreatedBy: me, Expires: req.Expires}
			st.GuestsApp.Passes = append(st.GuestsApp.Passes, p)
			view = viewPass(st, *p, true, now)
			return nil
		})
		if err != nil {
			return nil, guestsErr(err)
		}
		s.audit(r, "guests", fmt.Sprintf("Guest pass %q given until %s", view.Name, view.Expires.Format(time.RFC3339)))
		return view, nil
	})

	// Changes a pass: name, message, sections, end (not a revoked one).
	s.user("PUT /api/guests/passes/{id}", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, true)
		if err != nil {
			return nil, err
		}
		var req guests.PassInput
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		now := time.Now()
		var view passView
		err = s.store.Update(func(st *store.State) error {
			p := findPass(st, r.PathValue("id"))
			if p == nil {
				return notFound("guest pass not found")
			}
			if h := findHome(st, p.Home); h == nil || !h.CanEdit(me, groups) {
				return notFound("guest pass not found")
			}
			if p.State(now) == guests.Revoked {
				return badRequest("This pass was revoked: give a new one.")
			}
			if err := guests.CheckPass(&req, now, guestsMaxDays(st)); err != nil {
				return err
			}
			p.Name, p.Note, p.WiFi, p.Instructions, p.Contacts, p.Expires = req.Name, req.Note, req.WiFi, req.Instructions, req.Contacts, req.Expires
			view = viewPass(st, *p, true, now)
			return nil
		})
		if err != nil {
			return nil, guestsErr(err)
		}
		s.audit(r, "guests", fmt.Sprintf("Guest pass %q changed, valid until %s", view.Name, view.Expires.Format(time.RFC3339)))
		return view, nil
	})

	// Revokes a pass at once (it stays listed with its openings). An
	// administrator may revoke any pass of the NAS.
	s.user("DELETE /api/guests/passes/{id}", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, false)
		if err != nil {
			return nil, err
		}
		admin := isAdmin(r)
		now := time.Now()
		name := ""
		err = s.store.Update(func(st *store.State) error {
			p := findPass(st, r.PathValue("id"))
			if p == nil {
				return notFound("guest pass not found")
			}
			if h := findHome(st, p.Home); !admin && (h == nil || !h.CanEdit(me, groups)) {
				return notFound("guest pass not found")
			}
			if p.State(now) != guests.Revoked {
				p.Revoked, p.RevokedBy = now.UTC().Truncate(time.Second), me
			}
			name = p.Name
			return nil
		})
		if err != nil {
			return nil, guestsErr(err)
		}
		s.audit(r, "guests", fmt.Sprintf("Guest pass %q revoked", name))
		return nil, nil
	})

	// Revokes every active pass of a book.
	s.user("POST /api/guests/homes/{owner}/revoke", func(r *http.Request) (any, error) {
		me, groups, err := s.guestCtx(r, false)
		if err != nil {
			return nil, err
		}
		admin := isAdmin(r)
		owner := r.PathValue("owner")
		now := time.Now()
		n := 0
		err = s.store.Update(func(st *store.State) error {
			if h := findHome(st, owner); !admin && (h == nil || !h.CanEdit(me, groups)) {
				return notFound("house book not found")
			}
			for _, p := range st.GuestsApp.Passes {
				if p.Home == owner && p.State(now) == guests.Active {
					p.Revoked, p.RevokedBy = now.UTC().Truncate(time.Second), me
					n++
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if n > 0 {
			s.audit(r, "guests", fmt.Sprintf("%d guest passes of %s revoked", n, owner))
		}
		return map[string]int{"revoked": n}, nil
	})

	s.admin("GET /api/guests/settings", func(r *http.Request) (any, error) {
		return s.guestsSettings(), nil
	})

	// Changes the settings: only the fields sent change. Turning the app
	// off stops every pass at once (they work again when it is back on,
	// until their end).
	s.admin("PUT /api/guests/settings", func(r *http.Request) (any, error) {
		var req struct {
			Off        *bool `json:"off"`
			MaxDays    *int  `json:"maxDays"`
			AdminsOnly *bool `json:"adminsOnly"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.MaxDays != nil && (*req.MaxDays < 1 || *req.MaxDays > guests.LimitMaxDays) {
			return nil, badRequest("invalid value")
		}
		off := false
		if err := s.store.Update(func(st *store.State) error {
			g := &st.GuestsApp
			if req.Off != nil {
				g.Off = *req.Off
			}
			if req.MaxDays != nil {
				g.MaxDays = *req.MaxDays
			}
			if req.AdminsOnly != nil {
				g.AdminsOnly = *req.AdminsOnly
			}
			off = g.Off
			return nil
		}); err != nil {
			return nil, err
		}
		if off {
			s.audit(r, "guests", "Guest passes app turned off")
		} else {
			s.audit(r, "guests", "Guest passes app settings saved")
		}
		return s.guestsSettings(), nil
	})

	// ---- Guest side (no account) ----
	s.record("GET /api/g/{token}", "public")
	s.mux.Handle("GET /api/g/{token}", s.wrap(s.guestOpen))
}

// guestOpen answers a guest page: only what its pass shows.
func (s *Server) guestOpen(r *http.Request) (any, error) {
	ip := clientIP(r)
	if !guestReads.Allow(ip, 1) {
		return nil, errLinkRate
	}
	tok := r.PathValue("token")
	now := time.Now()
	var view guests.GuestView
	var pass guests.Pass
	found, ok := false, false
	s.store.Read(func(st *store.State) {
		if !guests.ValidToken(tok) {
			return
		}
		var p *guests.Pass
		for _, x := range st.GuestsApp.Passes {
			// Every pass is compared (in constant time), not only up to
			// the first match.
			if guests.SameToken(x.Token, tok) {
				p = x
			}
		}
		if p == nil {
			return
		}
		found = true
		h := findHome(st, p.Home)
		u := st.User(p.Home)
		if st.GuestsApp.Off || h == nil || u == nil || u.Disabled || p.State(now) != guests.Active {
			return
		}
		ok, pass = true, *p
		view = guests.View(p, h, homeWiFi(st, h))
	})
	if !found {
		if !guestMisses.Allow(ip, 1) {
			s.guardFail(ip, "guest pass", "")
			return nil, errLinkRate
		}
		return nil, errPassGone
	}
	if !ok {
		return nil, errPassGone
	}
	if guestFirstSeen(pass.ID, ip, now) {
		_ = s.store.Update(func(st *store.State) error {
			if p := findPass(st, pass.ID); p != nil {
				p.AddVisit(guests.Visit{Time: now.UTC().Truncate(time.Second), IP: ip})
			}
			s.store.LogLocked(st, "info", "guests", pass.Home, fmt.Sprintf("Guest pass %q opened from %s", pass.Name, ip))
			return nil
		})
	}
	view.Contacts = nonNil(view.Contacts)
	return view, nil
}

// guestFirstSeen reports whether this opening is recorded (once per address
// and pass every 30 minutes).
func guestFirstSeen(id, ip string, now time.Time) bool {
	guestSeen.Lock()
	defer guestSeen.Unlock()
	if guestSeen.m == nil || len(guestSeen.m) > 50000 {
		guestSeen.m = map[string]time.Time{}
	}
	k := id + "|" + ip
	if t, ok := guestSeen.m[k]; ok && now.Sub(t) < 30*time.Minute {
		return false
	}
	guestSeen.m[k] = now
	return true
}

// guestsSettings is the administrator's view of the app.
func (s *Server) guestsSettings() map[string]any {
	out := map[string]any{}
	now := time.Now()
	s.store.Read(func(st *store.State) {
		g := st.GuestsApp
		active := 0
		for _, p := range g.Passes {
			if p.State(now) == guests.Active {
				active++
			}
		}
		out = map[string]any{"off": g.Off, "maxDays": guestsMaxDays(st), "adminsOnly": g.AdminsOnly, "count": active, "homes": len(g.Homes)}
	})
	return out
}

// guestsErr turns validation errors into API errors.
func guestsErr(err error) error {
	if ve, ok := err.(*guests.ValidationError); ok {
		return badRequest(ve.Msg)
	}
	return err
}
