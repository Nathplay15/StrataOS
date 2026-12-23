package api

// Family profiles on the TV menu (0.19.1): "who is watching?" when the
// menu starts, an avatar, an apps row and a "continue watching" per
// person, kids profiles limited to the films and series certified for
// their age and to the apps chosen for them, an optional PIN on adult
// profiles and an optional daily screen time. The profile in use is held
// by the server (one TV per NAS), so the limits do not depend on the page:
// the library, the positions and the apps row the kiosk reads follow it.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"strataos/internal/cinema"
	"strataos/internal/flatpak"
	"strataos/internal/hdmi"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/tvapps"
)

const (
	maxTVProfiles = 12
	// tvPINTries wrong PINs in a row lock the PIN for tvPINLock.
	tvPINTries = 5
	tvPINLock  = 5 * time.Minute
	// tvSaverSignOut: after the screen saver has run this long, the menu
	// asks "who is watching?" again.
	tvSaverSignOut = 30 * time.Minute
	// tvWarnBefore: the screen time left announced on the TV.
	tvWarnBefore = 5 * time.Minute
)

// tvAvatars and tvColors are the pictures and colours of the avatars (the
// menu draws them).
var (
	tvAvatars = []string{"cat", "dog", "rabbit", "bird", "fish", "turtle", "rocket", "star", "sun", "moon", "flower", "ghost", "crown", "gamepad", "music", "heart"}
	tvColors  = []string{"blue", "green", "orange", "pink", "purple", "red", "teal", "yellow"}
	tvPINRe   = regexp.MustCompile(`^[0-9]{4}$`)
)

// tvUsage is the screen time a profile used on one day.
type tvUsage struct {
	Day     string `json:"day"` // 2006-01-02, local time
	Seconds int    `json:"seconds"`
}

// tvSession is the profile in use on the TV and the screen time of the day.
type tvSession struct {
	mu        sync.Mutex
	active    string
	usage     map[string]tvUsage
	loaded    bool
	last      time.Time
	warned    string // profile+day already warned of the end of its time
	fails     int
	lockUntil time.Time
}

var tvSess = &tvSession{}

func (s *Server) tvUsagePath() string { return filepath.Join(s.dataDir, "tv-usage.json") }

// loadLocked reads the screen time saved before a restart (once).
func (t *tvSession) loadLocked(path string) {
	if t.loaded {
		return
	}
	t.loaded = true
	t.usage = map[string]tvUsage{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &t.usage)
	}
}

func (t *tvSession) saveLocked(path string) {
	if b, err := json.Marshal(t.usage); err == nil {
		_ = sys.WriteFileAtomic(path, b, 0o600)
	}
}

// usedLocked is the screen time a profile used today.
func (t *tvSession) usedLocked(id string, now time.Time) time.Duration {
	u := t.usage[id]
	if u.Day != now.Format(time.DateOnly) {
		return 0
	}
	return time.Duration(u.Seconds) * time.Second
}

// tvLeft is the screen time a profile has left today (-1: no limit).
func tvLeft(p *store.TVProfile, used time.Duration) time.Duration {
	if p.DailyMinutes <= 0 {
		return -1
	}
	return max(0, time.Duration(p.DailyMinutes)*time.Minute-used)
}

// tvActiveProfile is the profile in use on the TV (nil: none, or no
// profiles at all).
func (s *Server) tvActiveProfile() *store.TVProfile {
	tvSess.mu.Lock()
	id := tvSess.active
	tvSess.mu.Unlock()
	if id == "" {
		return nil
	}
	var p *store.TVProfile
	s.store.Read(func(st *store.State) {
		if q := st.TVProfile(id); q != nil {
			c := *q
			c.Apps = slices.Clone(q.Apps)
			p = &c
		}
	})
	return p
}

// isKiosk: the request comes from the TV menu (kiosk session).
func isKiosk(r *http.Request) bool {
	ss := sessionFrom(r.Context())
	return ss != nil && hasScope(ss.Scopes, hdmiKioskScope)
}

// kioskProfile is the profile the TV menu acts as, for the kiosk's
// requests only (nil: another caller, or no profile in use).
func (s *Server) kioskProfile(r *http.Request) *store.TVProfile {
	if !isKiosk(r) {
		return nil
	}
	return s.tvActiveProfile()
}

// tvKidsAllowed: a kids profile sees the videos certified for its age or
// younger, never the ones without a certification.
func tvKidsAllowed(it cinema.Item, p *store.TVProfile) bool {
	return p == nil || !p.Kids || (it.Rated && it.Age <= p.MaxAge)
}

// tvProfileView is a profile as the TV menu shows it.
type tvProfileView struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
	Color  string `json:"color"`
	Kids   bool   `json:"kids"`
	PIN    bool   `json:"pin"`
	// MinutesLeft: screen time left today (-1: no limit); TimeUp: none left.
	MinutesLeft int  `json:"minutesLeft"`
	TimeUp      bool `json:"timeUp"`
}

// tvProfileAdmin adds what the settings show.
type tvProfileAdmin struct {
	tvProfileView
	MaxAge       int      `json:"maxAge"`
	AllApps      bool     `json:"allApps"`
	Apps         []string `json:"apps"`
	DailyMinutes int      `json:"dailyMinutes"`
	UsedMinutes  int      `json:"usedMinutes"`
}

func (s *Server) tvProfileViews(now time.Time) ([]tvProfileAdmin, string) {
	var list []store.TVProfile
	s.store.Read(func(st *store.State) { list = slices.Clone(st.TVProfiles.List) })
	tvSess.mu.Lock()
	defer tvSess.mu.Unlock()
	tvSess.loadLocked(s.tvUsagePath())
	out := []tvProfileAdmin{}
	for _, p := range list {
		used := tvSess.usedLocked(p.ID, now)
		left := tvLeft(&p, used)
		v := tvProfileAdmin{
			tvProfileView: tvProfileView{ID: p.ID, Name: p.Name, Avatar: p.Avatar, Color: p.Color, Kids: p.Kids, PIN: p.PINHash != "", MinutesLeft: -1},
			MaxAge:        p.MaxAge, AllApps: p.AllApps, Apps: slices.Clone(p.Apps), DailyMinutes: p.DailyMinutes,
			UsedMinutes: int(used / time.Minute),
		}
		if v.Apps == nil {
			v.Apps = []string{}
		}
		if left >= 0 {
			v.MinutesLeft = int((left + time.Minute - 1) / time.Minute)
			v.TimeUp = left == 0
		}
		out = append(out, v)
	}
	active := tvSess.active
	if !slices.ContainsFunc(out, func(v tvProfileAdmin) bool { return v.ID == active }) {
		active = ""
	}
	return out, active
}

// tvProfileTick counts the screen time of the profile in use while the TV
// shows something (not the screen saver), warns before the end, and ends
// it when the day's time is used up. It also asks "who is watching?"
// again after a long screen saver.
func (s *Server) tvProfileTick(now time.Time) {
	var p *store.TVProfile
	var count int
	s.store.Read(func(st *store.State) { count = len(st.TVProfiles.List) })
	hub := hdmiRemoteHub
	hub.mu.Lock()
	kiosks, state, since := hub.kiosks, hub.state, hub.since
	hub.mu.Unlock()

	tvSess.mu.Lock()
	tvSess.loadLocked(s.tvUsagePath())
	elapsed := now.Sub(tvSess.last)
	if tvSess.last.IsZero() || elapsed < 0 || elapsed > time.Minute {
		elapsed = 0 // first tick, clock change or a pause: nothing counted
	}
	tvSess.last = now
	id := tvSess.active
	tvSess.mu.Unlock()
	if id == "" || count == 0 {
		return
	}
	if kiosks > 0 && state == "saver" && now.Sub(since) >= tvSaverSignOut {
		s.tvSignOut("")
		return
	}
	if p = s.tvActiveProfile(); p == nil {
		s.tvSignOut("")
		return
	}
	if kiosks == 0 || state == "saver" || state == "" {
		return
	}
	tvSess.mu.Lock()
	day := now.Format(time.DateOnly)
	u := tvSess.usage[p.ID]
	if u.Day != day {
		u = tvUsage{Day: day}
	}
	u.Seconds += int(elapsed / time.Second)
	tvSess.usage[p.ID] = u
	// Keep only today's counts.
	for k, v := range tvSess.usage {
		if v.Day != day {
			delete(tvSess.usage, k)
		}
	}
	tvSess.saveLocked(s.tvUsagePath())
	left := tvLeft(p, time.Duration(u.Seconds)*time.Second)
	warn := false
	if left > 0 && left <= tvWarnBefore && tvSess.warned != p.ID+day {
		tvSess.warned, warn = p.ID+day, true
	}
	tvSess.mu.Unlock()
	switch {
	case left == 0:
		s.tvSignOut(p.Name)
	case warn:
		hub.broadcastJSON(map[string]any{"timeLeft": int((left + time.Minute - 1) / time.Minute)})
	}
}

// tvSignOut ends the profile in use: the menu asks "who is watching?"
// again. timeUp: the name of a profile whose screen time is over (the app
// on the TV closes, the menu says why).
func (s *Server) tvSignOut(timeUp string) {
	tvSess.mu.Lock()
	was := tvSess.active
	tvSess.active = ""
	tvSess.mu.Unlock()
	if was == "" {
		return
	}
	if timeUp != "" {
		if tvAppShown() {
			_, _ = hdmi.Send(hdmi.Request{Op: "home"})
		}
		hdmiRemoteHub.broadcastJSON(map[string]any{"profile": "", "timeUp": timeUp})
		return
	}
	hdmiRemoteHub.broadcastJSON(map[string]any{"profile": ""})
}

func (s *Server) tvProfilesLoop() {
	for {
		s.tvProfileTick(time.Now())
		time.Sleep(20 * time.Second)
	}
}

// tvProfileReq is a profile as the settings send it.
type tvProfileReq struct {
	Name         string   `json:"name"`
	Avatar       string   `json:"avatar"`
	Color        string   `json:"color"`
	Kids         bool     `json:"kids"`
	MaxAge       int      `json:"maxAge"`
	PIN          *string  `json:"pin"` // nil: unchanged, "": none
	AllApps      bool     `json:"allApps"`
	Apps         []string `json:"apps"`
	DailyMinutes int      `json:"dailyMinutes"`
}

// apply checks a request and writes it into p (a new or an existing one).
func (s *Server) tvProfileApply(req tvProfileReq, p *store.TVProfile) error {
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 32 || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 }) {
		return badRequest("the profile name must have 1 to 32 characters")
	}
	if !slices.Contains(tvAvatars, req.Avatar) {
		req.Avatar = tvAvatars[0]
	}
	if !slices.Contains(tvColors, req.Color) {
		req.Color = tvColors[0]
	}
	if req.Kids && (req.MaxAge < 0 || req.MaxAge > 17) {
		return badRequest("the age of a kids profile must be between 0 and 17")
	}
	if req.DailyMinutes < 0 || req.DailyMinutes > 1440 {
		return badRequest("the daily screen time must be between 0 and 1440 minutes")
	}
	if len(req.Apps) > maxRow {
		return badRequest("too many apps")
	}
	apps := []string{}
	cat := s.tvCatalog().Current()
	for _, id := range req.Apps {
		if slices.Contains(apps, id) {
			continue
		}
		if !cat.ValidRowID(id) {
			return badRequest("unknown app")
		}
		if f := tvapps.FlatpakApp(id); req.Kids && f != "" && !flatpak.KidsOK(f) {
			return badRequest("this app is not suitable for a kids profile")
		}
		apps = append(apps, id)
	}
	p.Name, p.Avatar, p.Color, p.Kids = name, req.Avatar, req.Color, req.Kids
	p.MaxAge = 0
	if req.Kids {
		p.MaxAge = req.MaxAge
	}
	p.AllApps, p.Apps = req.AllApps && !req.Kids, apps
	if p.AllApps {
		p.Apps = nil
	}
	p.DailyMinutes = req.DailyMinutes
	switch {
	case req.Kids:
		p.PINHash = "" // a child opens its own profile
	case req.PIN == nil:
	case *req.PIN == "":
		p.PINHash = ""
	case !tvPINRe.MatchString(*req.PIN):
		return badRequest("the PIN must have 4 digits")
	default:
		h, err := bcrypt.GenerateFromPassword([]byte(*req.PIN), 10)
		if err != nil {
			return err
		}
		p.PINHash = string(h)
	}
	return nil
}

// tvRowFor is the apps row a profile sees: the row of the TV (without the
// apps hidden for the account), or its own apps, in its own order.
func (s *Server) tvRowFor(installed map[string]string, acct string, p *store.TVProfile) []store.HDMIApp {
	row := s.tvRow(installed)
	if p == nil || p.AllApps {
		if acct == "" {
			return row
		}
		return slices.DeleteFunc(slices.Clone(row), func(e store.HDMIApp) bool { return slices.Contains(e.Hidden, acct) })
	}
	out := []store.HDMIApp{}
	for _, id := range p.Apps {
		i := slices.IndexFunc(row, func(e store.HDMIApp) bool { return e.ID == id })
		if i >= 0 {
			e := row[i]
			e.Hidden = nil
			out = append(out, e)
		} else {
			out = append(out, store.HDMIApp{ID: id})
		}
	}
	return out
}

// tvProfileRowEdit changes the own apps row of an adult profile from the
// TV's store.
func (s *Server) tvProfileRowEdit(p *store.TVProfile, op, id string) error {
	if !s.tvCatalog().Current().ValidRowID(id) && op == "add" {
		return badRequest("unknown app")
	}
	return s.store.Update(func(st *store.State) error {
		q := st.TVProfile(p.ID)
		if q == nil {
			return notFound("profile not found")
		}
		apps := slices.Clone(q.Apps)
		i := slices.Index(apps, id)
		switch op {
		case "add":
			if i < 0 {
				if len(apps) >= maxRow {
					return badRequest("the apps row is full")
				}
				apps = append(apps, id)
			}
		case "remove":
			if i >= 0 {
				apps = slices.Delete(apps, i, i+1)
			}
		case "left", "right":
			j := i - 1
			if op == "right" {
				j = i + 1
			}
			if i >= 0 && j >= 0 && j < len(apps) {
				apps[i], apps[j] = apps[j], apps[i]
			}
		default:
			return badRequest("invalid change")
		}
		q.Apps = apps
		return nil
	})
}

func (s *Server) tvProfilesRoutes() {
	// The profiles as the TV menu shows them ("who is watching?").
	s.user("GET /api/tv/profiles", func(r *http.Request) (any, error) {
		if !isKiosk(r) && !isAdmin(r) {
			return nil, forbidden("only the TV menu reads its profiles")
		}
		list, active := s.tvProfileViews(time.Now())
		out := make([]tvProfileView, 0, len(list))
		for _, v := range list {
			out = append(out, v.tvProfileView)
		}
		return map[string]any{"profiles": out, "active": active}, nil
	})
	// The TV menu opens a profile (with its PIN), or leaves it (id "").
	s.user("POST /api/tv/profile", func(r *http.Request) (any, error) {
		if !isKiosk(r) && !isAdmin(r) {
			return nil, forbidden("only the TV menu chooses its profile")
		}
		var req struct {
			ID  string `json:"id"`
			PIN string `json:"pin"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.ID == "" {
			s.tvSignOut("")
			return map[string]any{"active": ""}, nil
		}
		var p *store.TVProfile
		s.store.Read(func(st *store.State) {
			if q := st.TVProfile(req.ID); q != nil {
				c := *q
				p = &c
			}
		})
		if p == nil {
			return nil, notFound("profile not found")
		}
		now := time.Now()
		tvSess.mu.Lock()
		defer tvSess.mu.Unlock()
		tvSess.loadLocked(s.tvUsagePath())
		if p.PINHash != "" {
			if now.Before(tvSess.lockUntil) {
				return nil, &Error{Status: http.StatusTooManyRequests, Msg: "too many wrong PINs: try again in a few minutes"}
			}
			if bcrypt.CompareHashAndPassword([]byte(p.PINHash), []byte(req.PIN)) != nil {
				tvSess.fails++
				if tvSess.fails >= tvPINTries {
					tvSess.fails, tvSess.lockUntil = 0, now.Add(tvPINLock)
					s.store.Log("warning", "system", "", "TV: too many wrong PINs for profile "+p.Name)
				}
				return nil, forbidden("wrong PIN")
			}
			tvSess.fails = 0
		}
		if tvLeft(p, tvSess.usedLocked(p.ID, now)) == 0 {
			return nil, &Error{Status: http.StatusConflict, Msg: "no screen time left today for this profile"}
		}
		tvSess.active = p.ID
		return map[string]any{"active": p.ID}, nil
	})
	// A picture of a camera alert, for the TV's notification (h_tv_alerts.go).
	s.userRaw("GET /api/tv/alerts/{id}", s.tvAlertPicture)
	s.record("GET /api/tv/alerts/{id}", "user")

	// ---- Settings ----
	s.admin("GET /api/system/hdmi/profiles", func(r *http.Request) (any, error) {
		list, active := s.tvProfileViews(time.Now())
		return map[string]any{"profiles": list, "active": active, "avatars": tvAvatars, "colors": tvColors}, nil
	})
	s.admin("POST /api/system/hdmi/profiles", func(r *http.Request) (any, error) {
		var req tvProfileReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		p := store.TVProfile{ID: newLinkID()[:12]}
		if err := s.tvProfileApply(req, &p); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			if len(st.TVProfiles.List) >= maxTVProfiles {
				return badRequest("too many profiles")
			}
			st.TVProfiles.List = append(st.TVProfiles.List, p)
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "system", "TV profile created: "+p.Name)
		tvProfilesChanged()
		return map[string]any{"id": p.ID}, nil
	})
	s.admin("PUT /api/system/hdmi/profiles/{id}", func(r *http.Request) (any, error) {
		var req tvProfileReq
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		var cur store.TVProfile
		found := false
		s.store.Read(func(st *store.State) {
			if q := st.TVProfile(id); q != nil {
				cur, found = *q, true
			}
		})
		if !found {
			return nil, notFound("profile not found")
		}
		if err := s.tvProfileApply(req, &cur); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			q := st.TVProfile(id)
			if q == nil {
				return notFound("profile not found")
			}
			*q = cur
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "system", "TV profile changed: "+cur.Name)
		tvProfilesChanged()
		return map[string]any{"id": id}, nil
	})
	s.admin("DELETE /api/system/hdmi/profiles/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		name := ""
		if err := s.store.Update(func(st *store.State) error {
			if q := st.TVProfile(id); q != nil {
				name = q.Name
			}
			st.TVProfiles.List = slices.DeleteFunc(st.TVProfiles.List, func(p store.TVProfile) bool { return p.ID == id })
			delete(st.TVProfiles.Positions, id)
			if len(st.TVProfiles.Positions) == 0 {
				st.TVProfiles.Positions = nil
			}
			return nil
		}); err != nil {
			return nil, err
		}
		tvSess.mu.Lock()
		active := tvSess.active == id
		delete(tvSess.usage, id)
		tvSess.mu.Unlock()
		if active {
			s.tvSignOut("")
		}
		if name != "" {
			s.audit(r, "system", "TV profile deleted: "+name)
		}
		tvProfilesChanged()
		return nil, nil
	})
	// More screen time today: the count of the day starts again.
	s.admin("POST /api/system/hdmi/profiles/{id}/reset-time", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		name := ""
		s.store.Read(func(st *store.State) {
			if q := st.TVProfile(id); q != nil {
				name = q.Name
			}
		})
		if name == "" {
			return nil, notFound("profile not found")
		}
		tvSess.mu.Lock()
		tvSess.loadLocked(s.tvUsagePath())
		delete(tvSess.usage, id)
		tvSess.warned = ""
		tvSess.saveLocked(s.tvUsagePath())
		tvSess.mu.Unlock()
		s.audit(r, "system", "TV profile screen time reset: "+name)
		tvProfilesChanged()
		return nil, nil
	})
}

// tvProfilesChanged tells the TV menu to read its profiles again.
func tvProfilesChanged() { hdmiRemoteHub.broadcastJSON(map[string]any{"profiles": "changed"}) }
