package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"strataos/internal/accounts"
	"strataos/internal/directory"
	"strataos/internal/gate"
	"strataos/internal/proxy"
	"strataos/internal/store"
	"strataos/internal/sys"
)

const cookieName = "strata_session"

type session struct {
	User    string    `json:"user"`
	Role    string    `json:"role"`
	Expires time.Time `json:"expires"`
	Created time.Time `json:"created"`
	IP      string    `json:"ip"`
	// Device: a web session opened from the mobile app (mobile_websession.go),
	// which ends with the device and keeps its restrictions.
	Device string `json:"device,omitempty"`
	// MFA: a second factor checked by the identity provider of an OIDC
	// sign-in (oidc_login.go), which the two-factor policy may accept.
	MFA string `json:"mfa,omitempty"`
	// Scopes: what a scoped API token (stt_, h_tokens.go) may reach; nil for
	// cookie and mobile-device sessions, which are unrestricted.
	Scopes []string `json:"scopes,omitempty"`
	// RoleAt is when the role of a directory account was last recomputed from
	// its groups (throttled, see refreshRole).
	RoleAt time.Time `json:"roleAt,omitzero"`
}

// refreshRole keeps the role of a session in step with the account: a role
// changed by an administrator applies at once, and a directory account's role
// is recomputed from its current groups (at most once a minute), so removing
// the account from the directory's admin group ends its admin rights without
// waiting for the session to expire.
func (s *Server) refreshRole(ss *session) {
	var u *store.User
	var dir store.Directory
	s.store.Read(func(st *store.State) {
		u = st.User(ss.User)
		dir = st.Directory
	})
	if u == nil {
		return
	}
	refreshSessionRole(ss, u, dir, time.Now(), func() bool {
		return directory.IsAdmin(dir, accounts.UserGroups(ss.User))
	})
}

// refreshSessionRole is refreshRole's decision, split out for tests. For a
// directory account the group-derived role wins over the stored role: syncing
// from the stored role first made a downgrade oscillate (recomputed "user" on
// one request, stored "admin" restored on the next, indefinitely).
func refreshSessionRole(ss *session, u *store.User, dir store.Directory, now time.Time, isAdmin func() bool) {
	if u.Source != "" && dir.AdminGroup != "" && !dir.JoinedAt.IsZero() {
		if now.Sub(ss.RoleAt) > time.Minute {
			ss.RoleAt = now
			ss.Role = "user"
			if isAdmin() {
				ss.Role = "admin"
			}
		}
		return
	}
	if u.Role != ss.Role {
		ss.Role = u.Role
	}
}

// bearerGate is the two-factor gate of the web sessions (authenticate), applied
// to bearer requests too: an API or device token of an administrator must not
// bypass a required second factor. Returns true when the request may proceed.
func (s *Server) bearerGate(w http.ResponseWriter, r *http.Request, ss *session) bool {
	var setup bool
	s.store.Read(func(st *store.State) {
		u := st.User(ss.User)
		setup = u != nil && !u.Disabled && setupOnly(st, u, time.Now(), ss.MFA)
	})
	if setup && !gate.SetupAllowed(r.Pattern) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": errSetupFirst, "twoFactorSetup": true})
		return false
	}
	return true
}

// sessions are keyed by the SHA-256 of the cookie token and persisted to disk
// (0600), so restarting or upgrading the daemon does not log everybody out and
// a leaked sessions file does not reveal usable tokens.
type sessions struct {
	mu   sync.Mutex
	m    map[string]*session
	path string
	// onDrop follows dropUser (the app sessions of single sign-on end too).
	onDrop func(user string)
}

func newSessions(path string) *sessions {
	s := &sessions{m: map[string]*session{}, path: path}
	if err := sys.LoadJSON(path, &s.m); err != nil || s.m == nil {
		s.m = map[string]*session{}
	}
	s.mu.Lock()
	s.pruneLocked()
	s.mu.Unlock()
	return s
}

func token() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func key(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func (s *sessions) pruneLocked() {
	for k, v := range s.m {
		if time.Now().After(v.Expires) {
			delete(s.m, k)
		}
	}
}

func (s *sessions) saveLocked() {
	if s.path == "" {
		return
	}
	data, err := json.Marshal(s.m)
	if err == nil {
		err = sys.WriteFileAtomic(s.path, data, 0o600)
	}
	if err != nil {
		slog.Warn("save sessions", "err", err)
	}
}

func (s *sessions) create(user, role, ip string, ttl time.Duration) string {
	return s.add(&session{User: user, Role: role, Expires: time.Now().Add(ttl), Created: time.Now(), IP: ip})
}

func (s *sessions) add(ss *session) string {
	t := token()
	s.mu.Lock()
	s.pruneLocked()
	s.m[key(t)] = ss
	s.saveLocked()
	s.mu.Unlock()
	return t
}

func (s *sessions) get(t string) *session {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss, ok := s.m[key(t)]
	if !ok {
		return nil
	}
	if time.Now().After(ss.Expires) {
		delete(s.m, key(t))
		s.saveLocked()
		return nil
	}
	// A copy, never the shared record: refreshRole mutates Role/RoleAt on
	// the returned session while parallel requests read theirs, and
	// saveLocked marshals the map under the lock (data race otherwise).
	cp := *ss
	cp.Scopes = append([]string(nil), ss.Scopes...)
	return &cp
}

func (s *sessions) delete(t string) {
	s.mu.Lock()
	delete(s.m, key(t))
	s.saveLocked()
	s.mu.Unlock()
}

// dropUser invalidates every session of a user (password change, deletion, role change).
func (s *sessions) dropUser(user string) {
	s.mu.Lock()
	for k, v := range s.m {
		if v.User == user {
			delete(s.m, k)
		}
	}
	s.saveLocked()
	s.mu.Unlock()
	if s.onDrop != nil {
		s.onDrop(user)
	}
}

// sessionView is a live session as the interface shows it. ID is the SHA-256
// of the cookie token: it identifies the session without usable value.
type sessionView struct {
	ID      string    `json:"id"`
	User    string    `json:"user"`
	Role    string    `json:"role,omitempty"`
	Created time.Time `json:"created"`
	Expires time.Time `json:"expires"`
	IP      string    `json:"ip"`
	Device  string    `json:"device,omitempty"`
	MFA     string    `json:"mfa,omitempty"`
	Current bool      `json:"current"`
}

// list returns the live sessions, newest first; current marks the session
// the request was made with (empty current when the token is unknown).
func (s *sessions) list(current string) []sessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	out := []sessionView{}
	for k, v := range s.m {
		out = append(out, sessionView{ID: k, User: v.User, Role: v.Role, Created: v.Created, Expires: v.Expires, IP: v.IP, Device: v.Device, MFA: v.MFA, Current: k == current})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// dropOtherUser ends every web session of user except except (the SHA-256 of
// its token); it returns how many were ended. The single sign-on app sessions
// of the user end too (a password change must end them like a full drop).
func (s *sessions) dropOtherUser(user, except string) int {
	s.mu.Lock()
	n := 0
	for k, v := range s.m {
		if v.User == user && k != except {
			delete(s.m, k)
			n++
		}
	}
	if n > 0 {
		s.saveLocked()
	}
	s.mu.Unlock()
	// SSO app sessions end even when no other web session was open: a
	// password change from the only web session must still cut them.
	if s.onDrop != nil {
		s.onDrop(user)
	}
	return n
}

// dropOne ends the session identified by its SHA-256 (see list).
func (s *sessions) dropOne(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.m[id]; !ok {
		return false
	}
	delete(s.m, id)
	s.saveLocked()
	return true
}

// dropDevice ends the web sessions opened from a mobile device.
func (s *sessions) dropDevice(user, device string) {
	s.mu.Lock()
	for k, v := range s.m {
		if v.User == user && v.Device == device {
			delete(s.m, k)
		}
	}
	s.saveLocked()
	s.mu.Unlock()
}

// limiter blocks a key after too many failed attempts. Keys are scoped
// by purpose and, where the account is known, by account: a success on
// one account or endpoint must never clear another account's failures
// from the same address (a shared NAT would otherwise let any user
// reset the admin guessing counter at will).
type limiter struct {
	mu   sync.Mutex
	hits map[string][]time.Time
}

const (
	limiterWindow = 10 * time.Minute
	limiterMax    = 8
)

// recentLocked returns the attempts of key inside the window, dropping older ones.
func (l *limiter) recentLocked(key string, now time.Time) []time.Time {
	var recent []time.Time
	for _, t := range l.hits[key] {
		if now.Sub(t) < limiterWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(l.hits, key)
	} else {
		l.hits[key] = recent
	}
	return recent
}

// attempt records a login attempt before the (expensive) password check and reports
// whether it may proceed. Counting up front bounds the number of concurrent bcrypt
// checks a single client can trigger; a successful login calls reset.
func limitKey(scope, ip, subject string) string {
	return scope + "\x00" + ip + "\x00" + strings.ToLower(strings.TrimSpace(subject))
}

func (l *limiter) attempt(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.hits) > 10000 { // forget idle clients so the map cannot grow forever
		for k := range l.hits {
			l.recentLocked(k, now)
		}
	}
	if len(l.recentLocked(key, now)) >= limiterMax {
		return false
	}
	l.hits[key] = append(l.hits[key], now)
	return true
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	delete(l.hits, key)
	l.mu.Unlock()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	// Through a tunnel running on the NAS (cloudflared…), the client is in
	// the forwarding headers: otherwise every visitor would look local.
	// A header that is present but refused (private, loopback, garbage)
	// must not fall back to the loopback peer either: the stable marker
	// keeps rate limiting and attribution off the NAS's own identity.
	if f, refused := proxy.ForwardedAddr(host, r.Header); refused {
		return proxy.ForwardedInvalid
	} else if f != "" {
		return f
	}
	return host
}

func hashPassword(p string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(p), 12)
	return string(h), err
}

func checkPassword(hash, p string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(p)) == nil
}

type ctxKey struct{}

func sessionFrom(ctx context.Context) *session {
	s, _ := ctx.Value(ctxKey{}).(*session)
	return s
}

func userOf(r *http.Request) string {
	if s := sessionFrom(r.Context()); s != nil {
		return s.User
	}
	return ""
}

// isAdmin reports whether the caller acts as an administrator: an
// administrator's session, or an administrator's API token with the admin
// scope (a read-only or MCP-only token of an administrator acts as a user).
func isAdmin(r *http.Request) bool {
	s := sessionFrom(r.Context())
	return s != nil && s.Role == "admin" && (s.Scopes == nil || hasScope(s.Scopes, "admin"))
}

var errUnauthorized = &Error{Status: http.StatusUnauthorized, Msg: "authentication required"}
var errForbidden = &Error{Status: http.StatusForbidden, Msg: "administrator rights required"}

// authenticate attaches the session to the request or rejects it.
func (s *Server) authenticate(next http.Handler, adminOnly bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			s.bearerAuth(w, r, next, adminOnly) // mobile app (mobile.go)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil {
			// The kiosk page of the HDMI output: its images and videos
			// carry no Authorization header, so the page also keeps its
			// token in a cookie (loopback only, read-only, see
			// hdmiKioskAuth).
			if kc, kerr := r.Cookie(hdmiKioskCookie); kerr == nil && kc.Value != "" {
				s.hdmiKioskAuth(w, r, next, adminOnly, kc.Value)
				return
			}
		}
		var ss *session
		if err == nil {
			ss = s.sessions.get(c.Value)
		}
		if ss == nil {
			writeErr(w, errUnauthorized)
			return
		}
		// Reject sessions of users disabled or deleted since login, and the
		// web sessions of a mobile device revoked since.
		var ok, setup bool
		var pwDue string
		s.store.Read(func(st *store.State) {
			u := st.User(ss.User)
			ok = u != nil && !u.Disabled && (ss.Device == "" || u.MobileDevice(ss.Device) != nil)
			setup = ok && setupOnly(st, u, time.Now(), ss.MFA)
			if ok && ss.Device == "" {
				// The web session of a paired phone is not asked: the app
				// cannot change its own account's password.
				pwDue = passwordDue(st, u, time.Now())
			}
		})
		if !ok {
			s.sessions.delete(c.Value)
			writeErr(w, errUnauthorized)
			return
		}
		// The role of the session follows the account (demotion at once,
		// directory group change within a minute).
		s.refreshRole(ss)
		if adminOnly && ss.Role != "admin" {
			writeErr(w, errForbidden)
			return
		}
		// Two-factor required (h_access.go): only its setup until done.
		if setup && !gate.SetupAllowed(r.Pattern) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": errSetupFirst, "twoFactorSetup": true})
			return
		}
		// Password to change first (passpolicy.go): only that until done.
		if pwDue != "" && !passwordChangePaths[r.Pattern] {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": errPasswordFirst, "passwordChange": pwDue})
			return
		}
		if s.ransomWriteBlocked(r, ss.User) {
			writeErr(w, &Error{Status: http.StatusForbidden, Msg: "your account is blocked by the ransomware protection: ask an administrator"})
			return
		}
		if ss.Device != "" && deviceDenied(r.URL.Path) && r.URL.Path != "/api/logout" {
			writeErr(w, errDeviceWebDenied)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			writeErr(w, &Error{Status: http.StatusForbidden, Msg: "cross-origin request rejected"})
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, ss)))
	})
}

// sameOriginOnly guards the public forms sent before any session exists
// (first setup, sign-in, recovery): SameSite cookies do not protect them,
// and a form or a no-cors fetch from another site needs no preflight.
func sameOriginOnly(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !sameOrigin(r) {
			writeErr(w, &Error{Status: http.StatusForbidden, Msg: "cross-origin request rejected"})
			return
		}
		h(w, r)
	})
}

// sameOrigin is a CSRF guard on top of SameSite=Strict cookies.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		ref := r.Header.Get("Referer")
		if ref == "" {
			return r.Header.Get("X-Strata") != "" // API clients must send this header
		}
		origin = ref
	}
	origin = strings.TrimPrefix(strings.TrimPrefix(origin, "https://"), "http://")
	if i := strings.Index(origin, "/"); i >= 0 {
		origin = origin[:i]
	}
	return origin == r.Host
}

var errBadLogin = errors.New("invalid username or password")

var dummyHash = sync.OnceValue(func() string {
	h, _ := hashPassword(token())
	return h
})
