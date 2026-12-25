package api

// Invitation links (Users and groups › Add › Invite, internal/invites). An
// administrator makes a link valid N days and N uses, with groups and a
// quota chosen in advance; the link is shown once (QR code too) and only
// its hash is kept. The person who opens /invite/<token> picks a login name
// and a password (the password rules apply) and the account is created at
// once, or waits in the applications list until an administrator approves
// or refuses it (the administrators are notified). GET and POST
// /api/invite/{token} are the only things a token opens: the page learns
// the NAS name, whether approval is needed and the password rules, nothing
// else. Visitors are rate limited per address, unknown tokens are counted
// against the address and fed to the address blocking.

import (
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/gate"
	"strataos/internal/invites"
	"strataos/internal/storage"
	"strataos/internal/store"
)

var (
	// Per visitor address: openings of an invitation page.
	inviteReads = &gate.RateLimiter{Burst: 30, Every: 2 * time.Second}
	// Per visitor address: tokens that match no invitation (10, then one
	// a minute). A token has 256 random bits: this only slows a scanner.
	inviteMisses = &gate.RateLimiter{Burst: 10, Every: time.Minute}
	// Per visitor address: accounts asked for (5, then one every 2 minutes).
	inviteSubmits = &gate.RateLimiter{Burst: 5, Every: 2 * time.Minute}
	// inviteMu serializes what creates accounts from invitations (a use is
	// reserved, a name checked, the system account made).
	inviteMu sync.Mutex
)

// Test hooks: the tests never create real system accounts.
var (
	inviteCreateSystem = accounts.CreateStrict
	inviteDeleteSystem = func(name string) error { return accounts.Delete(name, true) }
	inviteLinuxExists  = accounts.LinuxUserExists
	inviteSetQuotas    = func(s *Server, name string, gb float64) {
		if gb <= 0 {
			return
		}
		for _, t := range s.quotaTargets() {
			if t.Supported && t.Enabled {
				if err := storage.SetUserQuota(t, name, int64(gb*(1<<30))); err != nil {
					slog.Warn("invitation quota", "user", name, "target", t.Name, "err", err)
				}
			}
		}
	}
	inviteApplied = func(s *Server) {
		go func() { _ = s.applyShares() }()
		go s.applyFileServices()
		go s.applyMailLogged()
	}
)

var errInviteGone = &Error{Status: http.StatusGone, Msg: "This invitation link is no longer valid: ask for a new one."}

// pendingName reports a login name already asked for in an application.
func pendingName(st *store.State, name string) bool {
	return slices.ContainsFunc(st.Applications, func(a *invites.Application) bool { return a.Username == name })
}

// pruneInvites forgets the invitations stale for a week and the
// applications nobody answered in invites.ApplicationDays.
func pruneInvites(st *store.State, now time.Time) {
	st.Invites = slices.DeleteFunc(st.Invites, func(v *invites.Invite) bool { return v.Stale(now) })
	st.Applications = slices.DeleteFunc(st.Applications, func(a *invites.Application) bool {
		return now.Sub(a.At) > invites.ApplicationDays*24*time.Hour
	})
}

type inviteView struct {
	invites.Invite
	TokenHash string `json:"tokenHash,omitempty"` // never sent
	State     string `json:"state"`
}

type applicationView struct {
	invites.Application
	Sealed string `json:"sealed,omitempty"` // never sent
	Note   string `json:"note,omitempty"`   // of the invitation
}

// inviteGroupsOK checks the groups an invitation gives: groups made in
// the interface (or "users"), never a privileged one nor Docker.
func inviteGroupsOK(groups []string) error {
	for _, g := range groups {
		if accounts.SensitiveGroup(g) {
			return badRequest("group " + g + " cannot be given through an invitation")
		}
		if err := accounts.ValidMemberGroup(g); err != nil {
			return badErr(err)
		}
	}
	return nil
}

// inviteGroupsCheck: a variable for tests (the groups do not exist there).
var inviteGroupsCheck = inviteGroupsOK

func (s *Server) inviteRoutes() {
	s.admin("GET /api/accounts/invites", func(r *http.Request) (any, error) {
		now := time.Now()
		out := struct {
			Invites      []inviteView      `json:"invites"`
			Applications []applicationView `json:"applications"`
		}{[]inviteView{}, []applicationView{}}
		s.store.Read(func(st *store.State) {
			for i := len(st.Invites) - 1; i >= 0; i-- {
				v := st.Invites[i]
				if v.Stale(now) {
					continue
				}
				x := inviteView{Invite: *v, State: v.State(now)}
				x.Groups = nonNil(slices.Clone(v.Groups))
				out.Invites = append(out.Invites, x)
			}
			for _, a := range st.Applications {
				x := applicationView{Application: *a}
				x.Groups = nonNil(slices.Clone(a.Groups))
				if i := slices.IndexFunc(st.Invites, func(v *invites.Invite) bool { return v.ID == a.InviteID }); i >= 0 {
					x.Note = st.Invites[i].Note
				}
				out.Applications = append(out.Applications, x)
			}
		})
		return out, nil
	})

	s.admin("POST /api/accounts/invites", func(r *http.Request) (any, error) {
		var req struct {
			invites.Request
			Password string `json:"password"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if fromDevice(r) {
			// A lost phone must not be able to let strangers in.
			return nil, errDeviceDenied
		}
		me := userOf(r)
		// A link lets people make accounts: the administrator confirms it.
		if !s.confirmIdentity(r, me, req.Password) {
			return nil, badRequest("password incorrect")
		}
		now := time.Now()
		v, err := invites.Make(req.Request, me, now)
		if err != nil {
			return nil, badErr(err)
		}
		if err := inviteGroupsCheck(v.Groups); err != nil {
			return nil, err
		}
		token, hash, err := invites.NewToken()
		if err != nil {
			return nil, err
		}
		v.TokenHash = hash
		err = s.store.Update(func(st *store.State) error {
			pruneInvites(st, now)
			n := 0
			for _, x := range st.Invites {
				if x.State(now) == invites.Active {
					n++
				}
			}
			if n >= invites.MaxActive {
				return badRequest(fmt.Sprintf("%d invitation links at most can be valid at once: revoke one first", invites.MaxActive))
			}
			st.Invites = append(st.Invites, v)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "users", fmt.Sprintf("Invitation link made (%d uses, until %s)", v.MaxUses, v.Expires.Format("2006-01-02")))
		x := inviteView{Invite: *v, State: invites.Active}
		x.Groups = nonNil(x.Groups)
		// The token is shown this once: only its hash is kept.
		return map[string]any{"invite": x, "token": token}, nil
	})

	s.admin("DELETE /api/accounts/invites/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		me := userOf(r)
		err := s.store.Update(func(st *store.State) error {
			i := slices.IndexFunc(st.Invites, func(v *invites.Invite) bool { return v.ID == id })
			if i < 0 {
				return notFound("invitation not found")
			}
			if st.Invites[i].Revoked.IsZero() {
				st.Invites[i].Revoked, st.Invites[i].RevokedBy = time.Now().UTC(), me
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "users", "Invitation link revoked")
		return nil, nil
	})

	s.admin("POST /api/accounts/applications/{id}/approve", func(r *http.Request) (any, error) {
		if fromDevice(r) {
			return nil, errDeviceDenied
		}
		inviteMu.Lock()
		defer inviteMu.Unlock()
		id := r.PathValue("id")
		var a invites.Application
		s.store.Read(func(st *store.State) {
			if i := slices.IndexFunc(st.Applications, func(x *invites.Application) bool { return x.ID == id }); i >= 0 {
				a = *st.Applications[i]
			}
		})
		if a.ID == "" {
			return nil, notFound("application not found")
		}
		pw, err := invites.Open(a.ID, a.Sealed)
		if err != nil {
			return nil, badErr(err)
		}
		var taken bool
		s.store.Read(func(st *store.State) { taken = st.User(a.Username) != nil })
		if taken || inviteLinuxExists(a.Username) {
			return nil, badRequest("this login name is already used: refuse the application and ask for another name")
		}
		if err := s.inviteAccount(a.Username, a.FullName, a.Email, pw, a.Groups, a.QuotaGB); err != nil {
			return nil, err
		}
		s.dropApplication(a.ID)
		s.audit(r, "users", "Account "+a.Username+" approved (invitation)")
		return nil, nil
	})

	s.admin("DELETE /api/accounts/applications/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		var name string
		s.store.Read(func(st *store.State) {
			if i := slices.IndexFunc(st.Applications, func(x *invites.Application) bool { return x.ID == id }); i >= 0 {
				name = st.Applications[i].Username
			}
		})
		if name == "" {
			return nil, notFound("application not found")
		}
		s.dropApplication(id)
		s.audit(r, "users", "Account request of "+name+" refused (invitation)")
		return nil, nil
	})

	// ---- The invited person's side (no account) ----
	s.record("GET /api/invite/{token}", "public")
	s.mux.Handle("GET /api/invite/{token}", s.wrap(s.inviteOpen))
	s.record("POST /api/invite/{token}", "public")
	s.mux.Handle("POST /api/invite/{token}", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxAuthBody)
		s.wrap(s.inviteApply).ServeHTTP(w, r)
	}))
}

func (s *Server) dropApplication(id string) {
	_ = s.store.Update(func(st *store.State) error {
		st.Applications = slices.DeleteFunc(st.Applications, func(x *invites.Application) bool { return x.ID == id })
		return nil
	})
}

// inviteFind returns the usable invitation of the request's token, with
// the rate limits of a visitor.
func (s *Server) inviteFind(r *http.Request) (invites.Invite, error) {
	ip := clientIP(r)
	if !inviteReads.Allow(ip, 1) {
		return invites.Invite{}, errLinkRate
	}
	tok := r.PathValue("token")
	now := time.Now()
	var v invites.Invite
	var found bool
	s.store.Read(func(st *store.State) {
		if p := invites.Find(st.Invites, tok); p != nil {
			v, found = *p, true
		}
	})
	if !found {
		if !inviteMisses.Allow(ip, 1) {
			s.guardFail(ip, "invitation", "")
			return v, errLinkRate
		}
		return v, errInviteGone
	}
	if v.State(now) != invites.Active {
		return v, errInviteGone
	}
	return v, nil
}

func (s *Server) inviteOpen(r *http.Request) (any, error) {
	v, err := s.inviteFind(r)
	if err != nil {
		return nil, err
	}
	host, _ := hostname()
	return map[string]any{"hostname": host, "approval": v.Approval, "expires": v.Expires, "policy": viewPolicy(s.passPolicy())}, nil
}

func (s *Server) inviteApply(r *http.Request) (any, error) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		FullName string `json:"fullName"`
		Email    string `json:"email"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	v, err := s.inviteFind(r)
	if err != nil {
		return nil, err
	}
	ip := clientIP(r)
	if !inviteSubmits.Allow(ip, 1) {
		return nil, errLinkRate
	}
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	if err := accounts.ValidName(req.Username); err != nil {
		return nil, badErr(err)
	}
	fullName, email, err := invites.CleanApplicant(req.FullName, req.Email)
	if err != nil {
		return nil, badErr(err)
	}
	if err := s.passwordAllowed(req.Username, req.Password); err != nil {
		return nil, err
	}
	inviteMu.Lock()
	defer inviteMu.Unlock()
	if inviteLinuxExists(req.Username) {
		return nil, badRequest("this login name is already used: choose another one")
	}
	// Reserve a use of the link and the name, atomically.
	now := time.Now()
	var app *invites.Application
	err = s.store.Update(func(st *store.State) error {
		pruneInvites(st, now)
		p := invites.Find(st.Invites, r.PathValue("token"))
		if p == nil || p.State(now) != invites.Active {
			return errInviteGone
		}
		if st.User(req.Username) != nil || pendingName(st, req.Username) {
			return badRequest("this login name is already used: choose another one")
		}
		if p.Approval && len(st.Applications) >= invites.MaxApplications {
			return &Error{Status: http.StatusTooManyRequests, Msg: "too many requests are waiting: try again later"}
		}
		p.Uses++
		if p.Approval {
			app = &invites.Application{ID: invites.NewID(), InviteID: p.ID, Username: req.Username, FullName: fullName, Email: email,
				At: now.UTC().Truncate(time.Second), IP: ip, Groups: slices.Clone(p.Groups), QuotaGB: p.QuotaGB}
			sealed, err := invites.Seal(app.ID, req.Password)
			if err != nil {
				p.Uses--
				return err
			}
			app.Sealed = sealed
			st.Applications = append(st.Applications, app)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if app != nil {
		s.store.Log("info", "users", req.Username, "Account requested through an invitation link from "+ip)
		s.notify("info", "New account request", fmt.Sprintf("%s asks for an account through an invitation link: approve or refuse it in Users and groups.", req.Username))
		return map[string]string{"status": "pending"}, nil
	}
	if err := s.inviteAccount(req.Username, fullName, email, req.Password, v.Groups, v.QuotaGB); err != nil {
		// The use goes back to the link.
		_ = s.store.Update(func(st *store.State) error {
			if i := slices.IndexFunc(st.Invites, func(x *invites.Invite) bool { return x.ID == v.ID }); i >= 0 && st.Invites[i].Uses > 0 {
				st.Invites[i].Uses--
			}
			return nil
		})
		slog.Warn("invitation account", "user", req.Username, "err", err)
		return nil, &Error{Status: http.StatusInternalServerError, Msg: "the account could not be created: ask the person who invited you"}
	}
	s.store.Log("info", "users", req.Username, "Account created through an invitation link from "+ip)
	s.notify("info", "New account", fmt.Sprintf("Account %s was created through an invitation link.", req.Username))
	return map[string]string{"status": "created"}, nil
}

// inviteAccount makes a plain account (no SSH, no Docker, role user) with
// the groups and the quota of an invitation; a failure leaves nothing.
func (s *Server) inviteAccount(name, fullName, email, password string, groups []string, quotaGB float64) error {
	// Groups removed since the invitation was made are left out.
	var keep []string
	for _, g := range groups {
		if inviteGroupsCheck([]string{g}) == nil {
			keep = append(keep, g)
		}
	}
	if err := inviteCreateSystem(name, fullName, password, keep, false); err != nil {
		return err
	}
	if err := s.addAccount(&store.User{Username: name, FullName: fullName, Email: email, Role: "user"}, password); err != nil {
		_ = inviteDeleteSystem(name)
		return err
	}
	inviteSetQuotas(s, name, quotaGB)
	inviteApplied(s)
	return nil
}
