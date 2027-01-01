package api

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"os/user"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/console"
	"strataos/internal/gate"
	"strataos/internal/store"
	"strataos/internal/sys"
	"strataos/internal/system"
)

// newNASDefaults: the protections a new NAS starts with (an upgraded NAS
// keeps its own settings): updates installed automatically in the
// maintenance window (3 AM, after a restore point): StrataOS, the Debian
// security updates and the other system updates (the recommended switch of
// the Updates page; containers and restarts stay off); and address
// blocking (5 failed sign-ins in 10 minutes block an address for an hour,
// never the local network).
func newNASDefaults(st *store.State) {
	if !st.Updates.Enabled() && st.Updates.Hour == 0 && len(st.Updates.Days) == 0 {
		st.Updates.Hour = 3
	}
	st.Updates.Strata = store.UpdateInstall
	st.Updates.Security = store.UpdateInstall
	st.Updates.System = store.UpdateInstall
	g := &st.Guard.Config
	if !g.Enabled && g.MaxFailures == 0 {
		g.NeverLAN = true
	}
	g.Enabled = true
	g.Defaults()
	// Common passwords ("password1", "azertyuiop"…) are refused from the
	// start (an upgraded NAS keeps its rules: nothing new is refused there).
	st.Settings.PasswordPolicy.NoCommon = true
	// The starter set of StrataOS's apps; the others wait in the App Center.
	newNASApps(st)
}

func (s *Server) setupNeeded() bool {
	var needed bool
	s.store.Read(func(st *store.State) { needed = len(st.Users) == 0 })
	return needed
}

// setupOf is where the first-run wizard stands, for an administrator while
// it is not finished (nil otherwise).
func setupOf(st *store.State, role string) *store.SetupState {
	if role != "admin" || st.Setup == nil || st.Setup.Done {
		return nil
	}
	x := *st.Setup
	return &x
}

// setupFor is setupOf under the store's lock.
func (s *Server) setupFor(role string) (x *store.SetupState) {
	s.store.Read(func(st *store.State) { x = setupOf(st, role) })
	return x
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, value string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: value, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: cookieSecure(r), MaxAge: int(ttl.Seconds()),
	})
	// A browser that signs in gets a long-lived random device id, so the
	// next sign-ins are recognized whatever its version (new-device alerts).
	if value != "" && ttl > 0 {
		if _, err := r.Cookie(deviceCookie); err != nil {
			http.SetCookie(w, &http.Cookie{Name: deviceCookie, Value: newLinkID(), Path: "/", HttpOnly: true,
				SameSite: http.SameSiteStrictMode, Secure: cookieSecure(r), MaxAge: 400 * 24 * 3600})
		}
	}
}

// deviceCookie holds a browser's random device id (no other meaning).
const deviceCookie = "strata_device"

func (s *Server) sessionTTL() time.Duration {
	h := 12
	s.store.Read(func(st *store.State) {
		if st.Settings.SessionHours > 0 {
			h = st.Settings.SessionHours
		}
	})
	return time.Duration(h) * time.Hour
}

// maxAuthBody bounds the unauthenticated setup and login bodies (the other JSON
// routes go through wrap, which allows 4 MiB to authenticated users only).
const maxAuthBody = 64 << 10

type meResp struct {
	Username  string `json:"username"`
	FullName  string `json:"fullName"`
	Role      string `json:"role"`
	TwoFactor bool   `json:"twoFactor"`
	Lang      string `json:"lang,omitempty"` // interface language last reported (PUT /api/me/lang)
	// TwoFactorPrompt: the setup step of administrators (h_access.go).
	TwoFactorPrompt *gate.Prompt `json:"twoFactorPrompt,omitempty"`
	// NoPassword: an account created by an identity provider, which may set
	// a first password (for SMB, apps) without the current one.
	NoPassword bool `json:"noPassword,omitempty"`
	// Setup: where the first-run wizard stands, for an administrator while
	// it is not finished (the interface reopens it at that step, or offers
	// to finish it when postponed).
	Setup *store.SetupState `json:"setup,omitempty"`
	// UI: interface level and the advanced features in use (h_uilevel.go),
	// so the first screen is built without waiting for GET /api/ui.
	UI *uiInfo `json:"ui,omitempty"`
	// PasswordChange: the password must be changed before anything else
	// ("required" by an administrator, or "expired"); PasswordExpires: when
	// it expires, once the warning period has begun (passpolicy.go).
	PasswordChange  string     `json:"passwordChange,omitempty"`
	PasswordExpires *time.Time `json:"passwordExpires,omitempty"`
}

// Test hooks for the first-run setup: the tests never create real system
// accounts.
var (
	linuxUserExists = accounts.LinuxUserExists
	setPassword     = accounts.SetPassword
	setupCreate     = accounts.CreateStrict
	setupDelete     = func(name string) error { return accounts.Delete(name, true) }
	setupGrantSudo  = func(name string) error {
		// The first administrator also gets sudo: on systems installed from
		// the StrataOS ISO, root has no password and this account is the
		// console/SSH way in. (sudo is a reserved group that StrataOS never
		// lets users pick.)
		if _, err := user.LookupGroup("sudo"); err != nil {
			return nil
		}
		_, err := sys.Run("usermod", "-a", "-G", "sudo", "--", name)
		return err
	}
	setupGrantDocker = func(s *Server, name string) error { return s.addToDockerGroup(name) }
)

func (s *Server) authRoutes() {
	s.public("GET /api/setup", func(r *http.Request) (any, error) {
		host, _ := hostname()
		res := map[string]any{"needed": s.setupNeeded(), "hostname": host, "version": s.version}
		// The sign-in page's own background (h_loginbg.go), by version.
		if v := s.loginBackgroundVersion(); v != 0 {
			res["loginBackground"] = v
		}
		// The language chosen in the installer: the first setup starts in it.
		if res["needed"] == true {
			if l := console.InstallLang(); l != "" {
				res["lang"] = l
			}
		}
		return res, nil
	})

	// First-run wizard: creates the initial administrator. The setup is
	// reserved atomically BEFORE any system change (State.SetupClaim), so
	// two concurrent first setups cannot both create a system account: the
	// loser gets 409 here and changes nothing. A pre-existing Linux account
	// of the same name is refused (no adoption, no password reset), and any
	// failure after the reservation rolls the account back completely.
	s.mux.Handle("POST /api/setup", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
		ip := clientIP(r)
		if !s.limiter.attempt(limitKey("setup", ip, "")) {
			writeErr(w, &Error{Status: http.StatusTooManyRequests, Msg: "too many failed attempts, try again in a few minutes"})
			return
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			FullName string `json:"fullName"`
			Hostname string `json:"hostname"`
			Timezone string `json:"timezone"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		if !s.setupNeeded() {
			writeErr(w, &Error{Status: http.StatusConflict, Msg: "setup already completed"})
			return
		}
		if err := accounts.ValidName(req.Username); err != nil {
			writeErr(w, badErr(err))
			return
		}
		if err := s.passwordAllowed(req.Username, req.Password); err != nil {
			writeErr(w, err)
			return
		}
		claimID := make([]byte, 16)
		if _, err := rand.Read(claimID); err != nil {
			writeErr(w, err)
			return
		}
		claim := hex.EncodeToString(claimID)
		// Atomic reservation of the setup, before touching the system.
		err := s.store.Update(func(st *store.State) error {
			if len(st.Users) > 0 {
				return &Error{Status: http.StatusConflict, Msg: "setup already completed"}
			}
			if st.SetupClaim.Live(time.Now()) {
				return &Error{Status: http.StatusConflict, Msg: "setup already in progress"}
			}
			if linuxUserExists(req.Username) {
				return &Error{Status: http.StatusConflict, Msg: "this name is already used by a system account"}
			}
			st.SetupClaim = &store.SetupClaim{ID: claim, At: time.Now(), By: ip}
			return nil
		})
		if err != nil {
			writeErr(w, err)
			return
		}
		// From here on, every failure rolls the system account back and
		// clears the reservation: no half-created account can remain.
		rollback := func(cause error) {
			_ = setupDelete(req.Username)
			_ = s.store.Update(func(st *store.State) error {
				if st.SetupClaim != nil && st.SetupClaim.ID == claim {
					st.SetupClaim = nil
				}
				return nil
			})
			slog.Warn("setup rolled back", "user", req.Username, "err", cause)
		}
		if err := setupCreate(req.Username, req.FullName, req.Password, nil, true); err != nil {
			rollback(err)
			writeErr(w, err)
			return
		}
		if err := setupGrantSudo(req.Username); err != nil {
			slog.Warn("add first admin to sudo", "err", err)
		}
		_ = setupGrantDocker(s, req.Username)
		hash, err := hashPassword(req.Password)
		if err != nil {
			rollback(err)
			writeErr(w, err)
			return
		}
		err = s.store.Update(func(st *store.State) error {
			if len(st.Users) > 0 {
				return &Error{Status: http.StatusConflict, Msg: "setup already completed"}
			}
			if st.SetupClaim == nil || st.SetupClaim.ID != claim {
				// Our reservation expired and another setup took over:
				// completing now would race it (and clear its claim).
				return &Error{Status: http.StatusConflict, Msg: "setup already in progress"}
			}
			st.Users = append(st.Users, &store.User{Username: req.Username, FullName: req.FullName, Role: "admin", PasswordHash: hash, SSH: true, CreatedAt: time.Now(), PasswordChanged: time.Now()})
			// The wizard goes on with the storage: a reload or a closed tab
			// reopens it there (GET /api/me).
			st.Setup = &store.SetupState{Step: store.SetupStepStorage, Updated: time.Now()}
			// A new NAS starts in simple mode (an upgraded one has no
			// record: advanced, nothing hidden).
			st.UI.Level = store.UILevelSimple
			// …with the getting-started list on the Overview (h_start.go).
			st.UI.Start = "show"
			// …and without the experimental features (h_experimental.go).
			st.UI.ExperimentalChecked = true
			st.SetupClaim = nil
			newNASDefaults(st)
			return nil
		})
		if err != nil {
			rollback(err)
			writeErr(w, err)
			return
		}
		if req.Hostname != "" {
			_ = system.SetHostname(req.Hostname)
		}
		if req.Timezone != "" {
			_ = system.SetTimezone(req.Timezone)
		}
		s.store.Log("info", "system", req.Username, "Initial setup completed")
		s.applyShares()
		// Address blocking, on by default (newNASDefaults).
		go func() {
			select {
			case guardWake <- struct{}{}:
			default:
			}
			if err := s.applyGuard(); err != nil {
				slog.Warn("address blocking", "err", err)
			}
		}()
		ttl := s.sessionTTL()
		s.setCookie(w, r, s.sessions.create(req.Username, "admin", clientIP(r), ttl), ttl)
		ui := s.uiInfo(true)
		writeJSON(w, http.StatusOK, meResp{Username: req.Username, FullName: req.FullName, Role: "admin", Setup: &store.SetupState{Step: store.SetupStepStorage}, UI: &ui})
	}))

	// The wizard's progress after the account: the next step, the volume it
	// created, finished or postponed ("Set up later"), or resumed from the
	// Overview (postponed false).
	s.admin("PUT /api/setup/progress", func(r *http.Request) (any, error) {
		var req struct {
			Step       *int    `json:"step"`
			VolumePath *string `json:"volumePath"`
			Done       *bool   `json:"done"`
			Postponed  *bool   `json:"postponed"`
			// StorageJob: only "" (forget a failed storage job).
			StorageJob *string `json:"storageJob"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Step != nil && (*req.Step < store.SetupStepStorage || *req.Step > store.SetupStepSummary) {
			return nil, badRequest("invalid setup step")
		}
		if req.StorageJob != nil && *req.StorageJob != "" {
			return nil, badRequest("invalid storage job")
		}
		if req.VolumePath != nil && *req.VolumePath != "" {
			p := filepath.Clean(*req.VolumePath)
			if !strings.HasPrefix(p, "/srv/strata/") || p != *req.VolumePath {
				return nil, badRequest("invalid volume path")
			}
		}
		var out store.SetupState
		err := s.store.Update(func(st *store.State) error {
			if st.Setup == nil {
				// Set up before the wizard kept its place: done.
				st.Setup = &store.SetupState{Step: store.SetupStepSummary, Done: true}
			}
			x := st.Setup
			if req.Step != nil {
				x.Step = *req.Step
			}
			if req.VolumePath != nil {
				x.VolumePath = *req.VolumePath
			}
			if req.Postponed != nil {
				x.Postponed = *req.Postponed
			}
			if req.StorageJob != nil {
				x.StorageJob = ""
			}
			if req.Done != nil {
				x.Done = *req.Done
				if x.Done {
					x.Postponed = false
				}
			}
			x.Updated = time.Now()
			out = *x
			return nil
		})
		if err != nil {
			return nil, err
		}
		if req.Postponed != nil && *req.Postponed {
			s.audit(r, "system", "Initial setup postponed")
		}
		return out, nil
	})

	s.mux.Handle("POST /api/login", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
		ip := clientIP(r)
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
			Remember bool   `json:"remember"`
			Code     string `json:"code"`
		}
		if err := decode(r, &req); err != nil {
			writeErr(w, err)
			return
		}
		req.Username = strings.ToLower(strings.TrimSpace(req.Username))
		if !s.limiter.attempt(limitKey("login", ip, req.Username)) {
			writeErr(w, &Error{Status: http.StatusTooManyRequests, Msg: "too many failed attempts, try again in a few minutes"})
			return
		}
		var u store.User
		var found bool
		s.store.Read(func(st *store.State) {
			if p := st.User(req.Username); p != nil {
				u, found = *p, true
			}
		})
		if (!found || u.Source != "") && !u.Disabled {
			// Directory account (Active Directory / LDAP).
			if du, ok := s.directoryLogin(r.Context(), req.Username, req.Password); ok {
				u, found = du, true
			} else {
				found = false
			}
		} else if found && !u.Disabled && !checkPassword(u.PasswordHash, req.Password) {
			found = false
		}
		if !found || u.Disabled {
			if !found {
				// Constant-ish time to avoid user enumeration.
				checkPassword(dummyHash(), req.Password)
			}
			s.recordLogin(r, req.Username, false, "password")
			s.store.Log("warning", "auth", req.Username, "Failed login from "+ip)
			s.guardFail(ip, "web", req.Username)
			writeErr(w, &Error{Status: http.StatusUnauthorized, Msg: errBadLogin.Error()})
			return
		}
		var passkeyOnly bool
		s.store.Read(func(st *store.State) {
			if x := st.User(u.Username); x != nil {
				passkeyOnly = passkeyOnlyBlocked(st, x, time.Now())
			}
		})
		if passkeyOnly {
			// Password right, but the policy wants the passkey (h_access.go).
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "two-factor authentication is required for administrators: sign in with your passkey", "passkeyRequired": true})
			return
		}
		if hasSecondFactor(&u) {
			// A code sent with the password (older clients, scripts) is still
			// checked here; otherwise the second step is asked for.
			if strings.TrimSpace(req.Code) == "" {
				s.askSecondFactor(w, r, u, req.Remember, "", "")
				return
			}
			if !s.checkSecondFactor(u.Username, req.Code) {
				s.recordLogin(r, u.Username, false, "twofactor")
				s.store.Log("warning", "auth", u.Username, "Wrong two-factor code from "+ip)
				s.guardFail(ip, "web", u.Username)
				writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "wrong two-factor code", "twoFactor": true, "methods": s.methodsOf(r, u)})
				return
			}
		}
		s.startSession(w, r, u, req.Remember, "", "Signed in from ", "password")
	}))

	s.userRaw("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(cookieName); err == nil {
			s.sessions.delete(c.Value)
			s.ssoEndSession(c.Value)
		}
		s.setCookie(w, r, "", -time.Second)
		// The offline copy of the interface goes with the session.
		w.Header().Set("Clear-Site-Data", `"cache"`)
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	})

	s.user("GET /api/me", func(r *http.Request) (any, error) {
		var m meResp
		s.store.Read(func(st *store.State) {
			if u := st.User(userOf(r)); u != nil {
				m = meResp{Username: u.Username, FullName: u.FullName, Role: u.Role, TwoFactor: hasSecondFactor(u), Lang: u.Lang, NoPassword: u.PasswordHash == "" && u.Source == ""}
				m.Setup = setupOf(st, u.Role)
			}
		})
		if m.Username != "" {
			s.passwordStatus(&m)
			m.TwoFactorPrompt = s.twoFactorPrompt(m.Username, true, sessionFrom(r.Context()).MFA)
			ui := s.uiInfo(m.Role == "admin")
			m.UI = &ui
		}
		return m, nil
	})

	s.user("POST /api/me/password", func(r *http.Request) (any, error) {
		var req struct {
			Current string `json:"current"`
			New     string `json:"new"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		name := userOf(r)
		var hash, source string
		s.store.Read(func(st *store.State) {
			if u := st.User(name); u != nil {
				hash, source = u.PasswordHash, u.Source
			}
		})
		if source != "" {
			return nil, badRequest("this account's password is managed by the directory")
		}
		if hash == "" {
			// Created by an identity provider without a password: a first one
			// may be set from a fresh session.
			if !s.confirmIdentity(r, name, "") {
				return nil, badRequest("sign in again to set a password")
			}
		} else if !checkPassword(hash, req.Current) {
			return nil, badRequest("current password is incorrect")
		}
		if err := s.changePassword(name, req.New); err != nil {
			return nil, err
		}
		// A password change ends the account's other sessions (a stolen
		// session must not survive it); only the current one stays.
		if c, cerr := r.Cookie(cookieName); cerr == nil {
			s.sessions.dropOtherUser(name, key(c.Value))
		}
		s.audit(r, "auth", "Changed own password")
		return nil, nil
	})

	// My activity: the audit events of this account only, newest first. What
	// administrators did elsewhere stays in the admin audit view.
	s.user("GET /api/me/activity", func(r *http.Request) (any, error) {
		me := userOf(r)
		var ev []store.Event
		s.store.Read(func(st *store.State) {
			for i := len(st.Events) - 1; i >= 0; i-- {
				if st.Events[i].User == me {
					ev = append(ev, st.Events[i])
				}
			}
		})
		limit := qInt(r, "limit", 500)
		if limit < 1 {
			limit = 1
		}
		if limit > 2000 {
			limit = 2000
		}
		if len(ev) > limit {
			ev = ev[:limit]
		}
		return ev, nil
	})
}

func (s *Server) changePassword(name, pw string) error {
	if err := s.passwordAllowed(name, pw); err != nil {
		return err
	}
	// After a system restore point, accounts created later exist in StrataOS
	// but not in the system: setting the password recreates them.
	if !linuxUserExists(name) {
		var u store.User
		s.store.Read(func(st *store.State) {
			if x := st.User(name); x != nil {
				u = *x
			}
		})
		if u.Username != "" && u.Source == "" {
			if err := accounts.Create(name, u.FullName, pw, nil, u.SSH); err != nil {
				return err
			}
			s.store.Log("info", "users", name, "System account recreated")
		}
	}
	if err := setPassword(name, pw); err != nil {
		return err
	}
	h, err := hashPassword(pw)
	if err != nil {
		return err
	}
	return s.store.Update(func(st *store.State) error {
		if u := st.User(name); u != nil {
			// Changing (not first setting) a password revokes the other
			// credentials of the account: API tokens, S3 keys and paired
			// devices must not survive a password reset after a compromise.
			if u.PasswordHash != "" {
				u.APITokens, u.S3Keys, u.MobileDevices = nil, nil, nil
			}
			u.PasswordHash = h
			// A new password starts a new validity period and answers a
			// change asked for (PUT /api/users may ask again just after).
			u.PasswordChanged = time.Now()
			u.MustChangePassword = false
		}
		return nil
	})
}
