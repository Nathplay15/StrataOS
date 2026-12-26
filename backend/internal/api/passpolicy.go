package api

// Password policy (Control Panel › Users and groups › Advanced,
// internal/passpolicy). The rules apply wherever a password is set: account
// creation (web, apps, CSV import, invitation links), a reset by an
// administrator, a change by the person, the first-run setup, console
// recovery and the migration from another NAS; the Linux and Samba
// passwords follow (accounts.SetPassword), so a refused password reaches
// neither. A password in use is never invalidated by a rule; with an expiry,
// or when an administrator asks for it, the web sessions of the account can
// do nothing but change it (authenticate, passwordChangePaths), and no new
// app or computer can be paired until it is changed (POST /api/mobile/pair,
// with the password or a pairing code). Devices paired before, API tokens and
// the file protocols (SMB, SFTP, FTP, WebDAV) keep working with what they
// have until the change.

import (
	"net/http"
	"time"

	"strataos/internal/passpolicy"
	"strataos/internal/store"
)

func (s *Server) passPolicy() (p passpolicy.Policy) {
	s.store.Read(func(st *store.State) { p = st.Settings.PasswordPolicy })
	return p
}

// passwordAllowed checks a new password for account name against the policy.
func (s *Server) passwordAllowed(name, pw string) error {
	if err := passpolicy.Check(s.passPolicy(), name, pw); err != nil {
		return badErr(err)
	}
	return nil
}

// Reasons a web session must change its password first.
const (
	pwChangeRequired = "required" // asked by an administrator (new account, reset)
	pwChangeExpired  = "expired"
)

// passwordDue tells whether the account must change its password before
// anything else ("" = no). Directory accounts and accounts without a
// password (identity provider) are never asked.
func passwordDue(st *store.State, u *store.User, now time.Time) string {
	if u == nil || u.Source != "" || u.PasswordHash == "" {
		return ""
	}
	if u.MustChangePassword {
		return pwChangeRequired
	}
	if state, _ := passpolicy.State(st.Settings.PasswordPolicy, u.PasswordChanged, now); state == "expired" {
		return pwChangeExpired
	}
	return ""
}

// passwordChangePaths are the requests a web session that must change its
// password may still make.
var passwordChangePaths = map[string]bool{
	"GET /api/me":              true,
	"POST /api/me/password":    true,
	"PUT /api/me/lang":         true,
	"GET /api/password-policy": true,
	"POST /api/logout":         true,
}

const errPasswordFirst = "your password must be changed before you go on"

// errPasswordChangeApp refuses a new app or computer (POST /api/mobile/pair)
// while the password must be changed: the apps cannot change it, and the old
// password must not open a new durable way in.
const errPasswordChangeApp = "Your password must be changed: sign in on the web interface first"

// pairingPasswordDue is passwordDue for the account name ("" = no change due
// or no such account).
func (s *Server) pairingPasswordDue(name string) (due string) {
	now := time.Now()
	s.store.Read(func(st *store.State) { due = passwordDue(st, st.User(name), now) })
	return due
}

// passwordStatus fills the password part of GET /api/me and of a sign-in
// answer: a change to make now, or the expiry when it is near.
func (s *Server) passwordStatus(m *meResp) {
	now := time.Now()
	s.store.Read(func(st *store.State) {
		u := st.User(m.Username)
		if u == nil {
			return
		}
		m.PasswordChange = passwordDue(st, u, now)
		if m.PasswordChange == "" && u.Source == "" && u.PasswordHash != "" {
			if state, end := passpolicy.State(st.Settings.PasswordPolicy, u.PasswordChanged, now); state == "soon" {
				m.PasswordExpires = &end
			}
		}
	})
}

// policyView is what any signed-in person (and an invitation page) sees of
// the rules, for the hints next to a password field.
type policyView struct {
	MinLength  int  `json:"minLength"`
	Mixed      bool `json:"mixed"`
	NoName     bool `json:"noName"`
	NoCommon   bool `json:"noCommon"`
	ExpiryDays int  `json:"expiryDays"`
}

func viewPolicy(p passpolicy.Policy) policyView {
	return policyView{MinLength: p.Min(), Mixed: p.Mixed, NoName: p.NoName, NoCommon: p.NoCommon, ExpiryDays: p.ExpiryDays}
}

func (s *Server) passPolicyRoutes() {
	s.user("GET /api/password-policy", func(r *http.Request) (any, error) {
		return viewPolicy(s.passPolicy()), nil
	})

	s.admin("GET /api/accounts/password-policy", func(r *http.Request) (any, error) {
		p := s.passPolicy()
		return map[string]any{"policy": p, "warnDays": p.Warn(), "minLength": p.Min()}, nil
	})

	s.admin("PUT /api/accounts/password-policy", func(r *http.Request) (any, error) {
		var req passpolicy.Policy
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if fromDevice(r) {
			// A phone cannot loosen (or tighten) the rules of every account.
			return nil, errDeviceDenied
		}
		err := s.store.Update(func(st *store.State) error {
			if err := passpolicy.Normalize(&req, st.Settings.PasswordPolicy, time.Now()); err != nil {
				return badErr(err)
			}
			st.Settings.PasswordPolicy = req
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "users", "Password rules changed")
		return map[string]any{"policy": req, "warnDays": req.Warn(), "minLength": req.Min()}, nil
	})
}
