package api

import (
	"context"
	"crypto/subtle"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"strataos/internal/agenda"
	"strataos/internal/dashboard"
	"strataos/internal/davcal"
	"strataos/internal/lists"
	"strataos/internal/photos"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/weather"
)

// The family dashboard (0.19.1): one screen for the TV of the living room
// or a tablet on the kitchen wall with today's agenda, the weather, the
// shopping list and the tasks of the day, a slideshow of the family albums
// and whether the NAS is fine. It owns no data: every part is read from
// its app with the rights of the account the screen acts as (the TV's
// account for the TV menu, the account that made the link for a wall
// tablet), so it never shows more than that account may open. A kids
// profile of the TV sees fewer parts (by default not the state of the NAS).
//
// Wall tablets: an account makes a link (/wall#stwall_…) after typing its
// password again. The token only opens the two read routes of the
// dashboard, as a plain user (never an administrator), and is revoked from
// the dashboard's page or when the account is deleted.

// wallScope marks the session of a wall tablet.
const wallScope = "dashboard-wall"

// wallPaths are the only routes a wall tablet may call (GET).
var wallPaths = []string{"/api/tv/dashboard", "/api/tv/dashboard/photo"}

func (s *Server) dashboardSettings() store.DashboardApp {
	var d store.DashboardApp
	s.store.Read(func(st *store.State) {
		d = st.DashboardApp
		d.Hidden = slices.Clone(d.Hidden)
		d.KidsHidden = slices.Clone(d.KidsHidden)
		d.Screens = nil
	})
	return d
}

// dashboardOn refuses the app's routes while it is off.
func (s *Server) dashboardOn() error {
	if s.dashboardSettings().Off {
		return &Error{Status: http.StatusForbidden, Msg: "the family dashboard is turned off by an administrator"}
	}
	return nil
}

// isWall: the request comes from a wall tablet.
func isWall(r *http.Request) bool {
	ss := sessionFrom(r.Context())
	return ss != nil && slices.Contains(ss.Scopes, wallScope)
}

// dashboardKids tells whether the screen is used by a child: on the TV, a
// kids profile, or no profile chosen yet while the TV has profiles (the
// smallest dashboard until someone says who is watching).
func (s *Server) dashboardKids(r *http.Request) bool {
	if !isKiosk(r) {
		return false
	}
	var profiles int
	s.store.Read(func(st *store.State) { profiles = len(st.TVProfiles.List) })
	if profiles == 0 {
		return false
	}
	p := s.kioskProfile(r)
	return p == nil || p.Kids
}

// dashboardShown lists the parts the caller's screen shows.
func (s *Server) dashboardShown(r *http.Request) ([]string, bool) {
	d := s.dashboardSettings()
	kids := s.dashboardKids(r)
	return dashboard.Shown(d.Hidden, d.KidsHidden, d.KidsSet, kids), kids
}

// ---- Wall tablets ----

// wallAuth authenticates a wall tablet (bearer stwall_…, see bearerAuth).
func (s *Server) wallAuth(w http.ResponseWriter, r *http.Request, next http.Handler, adminOnly bool, tok, ip string) {
	ss, known := s.wallSession(tok, ip)
	if !known {
		s.guardFail(ip, "wall screen", "")
		writeErr(w, errUnauthorized)
		return
	}
	// A known link whose app is off or whose account is disabled: refused
	// without counting as a guessing attempt (the tablet keeps asking).
	if ss == nil {
		writeErr(w, &Error{Status: http.StatusForbidden, Msg: "the family dashboard is turned off by an administrator"})
		return
	}
	if adminOnly || (r.Method != http.MethodGet && r.Method != http.MethodHead) || !slices.Contains(wallPaths, r.URL.Path) {
		writeErr(w, &Error{Status: http.StatusForbidden, Msg: "a wall screen only shows the family dashboard"})
		return
	}
	next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, ss)))
}

// wallSession returns the session a wall-tablet token acts as. known
// false: malformed, unknown or revoked; a nil session with known true: the
// app is off, or the account is disabled or gone.
func (s *Server) wallSession(tok, ip string) (ss *session, known bool) {
	if !dashboard.WellFormed(tok) {
		return nil, false
	}
	hash := dashboard.HashToken(tok)
	var stale bool
	s.store.Read(func(st *store.State) {
		for _, sc := range st.DashboardApp.Screens {
			if subtle.ConstantTimeCompare([]byte(sc.TokenHash), []byte(hash)) != 1 {
				continue
			}
			known = true
			u := st.User(sc.Owner)
			if st.DashboardApp.Off || u == nil || u.Disabled {
				return
			}
			ss = &session{User: u.Username, Role: "user", Created: sc.Created, Expires: time.Now().Add(time.Hour), IP: ip, Scopes: []string{wallScope}}
			stale = time.Since(sc.LastUsed) > time.Minute || sc.LastIP != ip
			return
		}
	})
	if ss != nil && stale {
		_ = s.store.Update(func(st *store.State) error {
			for i := range st.DashboardApp.Screens {
				if sc := &st.DashboardApp.Screens[i]; sc.TokenHash == hash {
					sc.LastUsed, sc.LastIP = time.Now(), ip
				}
			}
			return nil
		})
	}
	return ss, known
}

// dashboardUserGone forgets the wall tablets of a deleted account (a new
// account with the same name must not inherit them).
func (s *Server) dashboardUserGone(name string) {
	_ = s.store.Update(func(st *store.State) error {
		st.DashboardApp.Screens = slices.DeleteFunc(st.DashboardApp.Screens, func(sc store.DashboardScreen) bool { return sc.Owner == name })
		return nil
	})
}

type wallScreenView struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Prefix   string    `json:"prefix"`
	Created  time.Time `json:"created"`
	LastUsed time.Time `json:"lastUsed,omitzero"`
	LastIP   string    `json:"lastIp,omitempty"`
}

func wallView(sc store.DashboardScreen) wallScreenView {
	return wallScreenView{ID: sc.ID, Name: sc.Name, Prefix: sc.Prefix, Created: sc.Created, LastUsed: sc.LastUsed, LastIP: sc.LastIP}
}

// ---- What the screen shows ----

// dashboardStatus is the state of the NAS in one word (ok, warning,
// error), as a plain user's overview sees it, kept two minutes: the
// details stay in the administration (a TV is seen by everyone).
var dashboardStatus struct {
	sync.Mutex
	at    time.Time
	level string
}

func (s *Server) dashboardStatusLevel() string {
	dashboardStatus.Lock()
	defer dashboardStatus.Unlock()
	if dashboardStatus.level != "" && time.Since(dashboardStatus.at) < 2*time.Minute {
		return dashboardStatus.level
	}
	raids, _ := storage.ListRaid()
	pools, _ := storage.ListZPools(false)
	vols := s.volumeSummaries(raids, pools)
	alerts := s.markKnown(s.alerts(raids, pools, vols))
	dashboardStatus.level = s.homeStatus(alerts, vols, false).Level
	dashboardStatus.at = time.Now()
	return dashboardStatus.level
}

// dashboardEvents: the agenda of the account from now to MaxDays ahead,
// its contacts' birthdays included (nil: the Agenda app is off).
func (s *Server) dashboardEvents(r *http.Request, now time.Time) []dashboard.Event {
	if s.agendaOn() != nil {
		return nil
	}
	loc := agendaLoc()
	n := now.In(loc)
	from := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, loc)
	to := from.AddDate(0, 0, dashboard.MaxDays)
	var occ []agenda.Occurrence
	for _, c := range s.agendaReachable(r) {
		if o, err := agendaOccurrences(c.id, c.coll, from, to, loc); err == nil {
			occ = append(occ, o...)
		}
	}
	occ = append(occ, dashboardBirthdays(s.davHandler().UserContacts(userOf(r)), from, to, loc)...)
	return dashboard.Events(occ, now, loc)
}

func dashboardBirthdays(c davcal.Coll, from, to time.Time, loc *time.Location) []agenda.Occurrence {
	var out []agenda.Occurrence
	cards, _ := agendaObjects(c)
	for _, o := range cards {
		card, err := agenda.DecodeCard(o.Data)
		if err != nil {
			continue
		}
		ct := agenda.ParseContact(card)
		if b, ok := agenda.ParseBirthday(ct.Birthday); ok && ct.Birthday != "" {
			out = append(out, agenda.Birthdays(o.Name, ct.Name, b, from, to, loc)...)
		}
	}
	return out
}

// dashboardLists: the lists shown on the TV that the account has (nil:
// the Lists app is off).
func (s *Server) dashboardLists(me string) ([]dashboard.ShopList, []dashboard.Task) {
	if s.listsOff() {
		return nil, nil
	}
	var shop []dashboard.ShopList
	var tasks []dashboard.Task
	s.lists().Read(func(d *lists.Data) {
		var mine []*lists.List
		for _, l := range d.Lists {
			if l.Access(me, listGroupsOf) {
				mine = append(mine, l)
			}
		}
		shop, tasks = dashboard.FromLists(mine, today())
	})
	return shop, tasks
}

// dashboardAlbums: the family albums the account sees (shared albums: its
// own shared ones and the ones shared with it).
func (s *Server) dashboardAlbums(me string) []store.Album {
	var out []store.Album
	var off bool
	s.store.Read(func(st *store.State) {
		off = st.Photos.FamilyOff
		if off {
			return
		}
		for _, a := range st.Photos.Albums {
			if albumShared(a) {
				out = append(out, cloneAlbum(a))
			}
		}
	})
	if off {
		return nil
	}
	gc := groupCache{}
	return slices.DeleteFunc(out, func(a store.Album) bool {
		var groups []string
		if a.Owner != me {
			groups = gc.of(me)
		}
		return albumRole(&a, me, groups, false) == ""
	})
}

// dashboardPhotos: the newest photos of those albums that are shown to
// their people now (the one who added each can still open it).
func (s *Server) dashboardPhotos(me string) []dashboard.Photo {
	const perAlbum, maxAlbums = 200, 30
	albums := s.dashboardAlbums(me)
	if len(albums) > maxAlbums {
		albums = albums[:maxAlbums]
	}
	var cands []dashboard.Photo
	gc := groupCache{}
	for _, a := range albums {
		allow := s.albumAllow(a, gc)
		n := 0
		// The newest additions are at the end of the album.
		for i := len(a.Items) - 1; i >= 0 && n < perAlbum; i-- {
			p := a.Items[i]
			it, ok := photos.Default.Get(p)
			if !ok || it.Video || !allow(p) {
				continue
			}
			cands = append(cands, dashboard.Photo{Album: a.ID, AlbumName: a.Name, Path: p, Date: it.Date})
			n++
		}
	}
	return dashboard.PickPhotos(cands)
}

type dashboardView struct {
	Sections []string             `json:"sections"`
	Kids     bool                 `json:"kids"`
	Wall     bool                 `json:"wall"`
	User     string               `json:"user"`
	Now      time.Time            `json:"now"`
	Events   []dashboard.Event    `json:"events,omitempty"`
	Weather  *weather.Current     `json:"weather,omitempty"`
	Place    string               `json:"place,omitempty"`
	Clock12  bool                 `json:"clock12,omitempty"`
	Shopping []dashboard.ShopList `json:"shopping,omitempty"`
	Tasks    []dashboard.Task     `json:"tasks,omitempty"`
	Photos   []dashboard.Photo    `json:"photos,omitempty"`
	Status   string               `json:"status,omitempty"`
	// AgendaOff/ListsOff/AlbumsOff: the app the part comes from is off.
	AgendaOff bool `json:"agendaOff,omitempty"`
	ListsOff  bool `json:"listsOff,omitempty"`
	AlbumsOff bool `json:"albumsOff,omitempty"`
}

func (s *Server) dashboardData(r *http.Request) dashboardView {
	me := userOf(r)
	shown, kids := s.dashboardShown(r)
	now := time.Now()
	v := dashboardView{Sections: shown, Kids: kids, Wall: isWall(r), User: me, Now: now}
	saver := s.hdmiSettings().Saver
	v.Clock12 = saver.Clock12
	for _, part := range shown {
		switch part {
		case dashboard.Agenda:
			v.Events = s.dashboardEvents(r, now)
			v.AgendaOff = v.Events == nil
		case dashboard.Weather:
			if !saver.WeatherOff && weather.ValidCoords(saver.Lat, saver.Lon) {
				ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
				v.Weather = tvWeather.Get(ctx, saver.WeatherURL, saver.Lat, saver.Lon, saver.Fahrenheit)
				cancel()
				if v.Weather != nil {
					v.Place = saver.Place
				}
			}
		case dashboard.Lists:
			v.Shopping, v.Tasks = s.dashboardLists(me)
			v.ListsOff = v.Shopping == nil
		case dashboard.Photos:
			if s.familyOff() {
				v.AlbumsOff = true
			} else {
				v.Photos = s.dashboardPhotos(me)
			}
		case dashboard.Status:
			v.Status = s.dashboardStatusLevel()
		}
	}
	return v
}

// dashboardPhoto serves a photo of the slideshow (large thumbnail) when the
// caller's screen shows the photos and the photo is shown in a family
// album the caller sees.
func (s *Server) dashboardPhoto(w http.ResponseWriter, r *http.Request) {
	if err := s.dashboardOn(); err != nil {
		writeErr(w, err)
		return
	}
	if shown, _ := s.dashboardShown(r); !slices.Contains(shown, dashboard.Photos) || s.familyOff() {
		writeErr(w, notFound("photo not found"))
		return
	}
	a, _, err := s.albumFor(r, r.URL.Query().Get("album"))
	if err != nil || !albumShared(&a) {
		writeErr(w, notFound("photo not found"))
		return
	}
	p := filepath.Clean(r.URL.Query().Get("path"))
	if !s.albumAllow(a, groupCache{})(p) {
		writeErr(w, notFound("photo not found"))
		return
	}
	it, ok := photos.Default.Get(p)
	if !ok || it.Video {
		writeErr(w, notFound("photo not found"))
		return
	}
	thumb, err := photos.Thumb(r.Context(), it, "l")
	if err != nil {
		writeErr(w, &Error{Status: http.StatusUnprocessableEntity, Msg: err.Error()})
		return
	}
	f, err := os.Open(thumb)
	if err != nil {
		writeErr(w, notFound("thumbnail unavailable"))
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "photo.jpg", time.Unix(it.Mtime, 0), f)
}

// ---- Routes ----

type dashboardSettingsView struct {
	Off        bool     `json:"off"`
	Hidden     []string `json:"hidden"`
	KidsHidden []string `json:"kidsHidden"`
	Sections   []string `json:"sections"`
}

func (s *Server) dashboardRoutes() {
	// What the screen shows (TV menu, wall tablet, or a signed-in account).
	s.user("GET /api/tv/dashboard", func(r *http.Request) (any, error) {
		if err := s.dashboardOn(); err != nil {
			return nil, err
		}
		return s.dashboardData(r), nil
	})
	s.userRaw("GET /api/tv/dashboard/photo", s.dashboardPhoto)
	s.record("GET /api/tv/dashboard/photo", "user")

	// The settings: anyone reads them (the page adapts), administrators
	// change them.
	s.user("GET /api/dashboard/settings", func(r *http.Request) (any, error) {
		d := s.dashboardSettings()
		kids := d.KidsHidden
		if !d.KidsSet {
			kids = dashboard.KidsDefault
		}
		return dashboardSettingsView{Off: d.Off, Hidden: dashboard.Clean(d.Hidden), KidsHidden: dashboard.Clean(kids), Sections: dashboard.Sections}, nil
	})
	s.admin("PUT /api/dashboard/settings", func(r *http.Request) (any, error) {
		var in struct {
			Off        *bool     `json:"off"`
			Hidden     *[]string `json:"hidden"`
			KidsHidden *[]string `json:"kidsHidden"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		for _, l := range []*[]string{in.Hidden, in.KidsHidden} {
			if l == nil {
				continue
			}
			if len(*l) > len(dashboard.Sections) {
				return nil, badRequest("unknown part of the dashboard")
			}
			for _, x := range *l {
				if !dashboard.Valid(x) {
					return nil, badRequest("unknown part of the dashboard")
				}
			}
		}
		err := s.store.Update(func(st *store.State) error {
			d := &st.DashboardApp
			if in.Off != nil {
				d.Off = *in.Off
			}
			if in.Hidden != nil {
				d.Hidden = dashboard.Clean(*in.Hidden)
			}
			if in.KidsHidden != nil {
				d.KidsHidden, d.KidsSet = dashboard.Clean(*in.KidsHidden), true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		d := s.dashboardSettings()
		s.audit(r, "dashboard", "Family dashboard settings saved")
		kids := d.KidsHidden
		if !d.KidsSet {
			kids = dashboard.KidsDefault
		}
		return dashboardSettingsView{Off: d.Off, Hidden: dashboard.Clean(d.Hidden), KidsHidden: dashboard.Clean(kids), Sections: dashboard.Sections}, nil
	})

	// The caller's wall tablets.
	s.user("GET /api/dashboard/screens", func(r *http.Request) (any, error) {
		me := userOf(r)
		out := []wallScreenView{}
		s.store.Read(func(st *store.State) {
			for _, sc := range st.DashboardApp.Screens {
				if sc.Owner == me {
					out = append(out, wallView(sc))
				}
			}
		})
		return out, nil
	})
	// A new wall tablet hands out a durable link: the password is asked
	// again, and neither the TV menu nor another tablet may make one.
	s.user("POST /api/dashboard/screens", func(r *http.Request) (any, error) {
		if err := s.dashboardOn(); err != nil {
			return nil, err
		}
		if isKiosk(r) || isWall(r) {
			return nil, forbidden("not allowed from this screen")
		}
		var in struct {
			Name     string `json:"name"`
			Password string `json:"password"`
		}
		if err := decode(r, &in); err != nil {
			return nil, err
		}
		name := dashboard.CleanName(in.Name)
		if name == "" {
			return nil, badRequest("give the screen a name")
		}
		if err := s.requireConfirm(r, in.Password); err != nil {
			return nil, err
		}
		secret, prefix, hash, err := dashboard.NewToken()
		if err != nil {
			return nil, err
		}
		me := userOf(r)
		sc := store.DashboardScreen{ID: token()[:16], Name: name, Owner: me, Prefix: prefix, TokenHash: hash, Created: time.Now()}
		err = s.store.Update(func(st *store.State) error {
			n := 0
			for _, x := range st.DashboardApp.Screens {
				if x.Owner == me {
					n++
				}
			}
			if n >= dashboard.MaxScreens {
				return badRequest("too many wall screens: remove one first")
			}
			st.DashboardApp.Screens = append(st.DashboardApp.Screens, sc)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "security", "Wall screen link created: "+strconv.Quote(name))
		return map[string]any{"token": secret, "screen": wallView(sc)}, nil
	})
	s.user("DELETE /api/dashboard/screens/{id}", func(r *http.Request) (any, error) {
		if isKiosk(r) || isWall(r) {
			return nil, forbidden("not allowed from this screen")
		}
		me, id := userOf(r), r.PathValue("id")
		var name string
		err := s.store.Update(func(st *store.State) error {
			i := slices.IndexFunc(st.DashboardApp.Screens, func(sc store.DashboardScreen) bool { return sc.ID == id && sc.Owner == me })
			if i < 0 {
				return notFound("screen not found")
			}
			name = st.DashboardApp.Screens[i].Name
			st.DashboardApp.Screens = slices.Delete(st.DashboardApp.Screens, i, i+1)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "security", "Wall screen link revoked: "+strconv.Quote(name))
		return map[string]bool{"ok": true}, nil
	})
}

// wallToken reports whether a bearer token is a wall tablet's.
func wallToken(tok string) bool { return strings.HasPrefix(tok, dashboard.TokenPrefix) }
