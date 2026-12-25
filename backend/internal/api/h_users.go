package api

import (
	"net/http"
	"os"
	"slices"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/passpolicy"
	"strataos/internal/store"
	"strataos/internal/sys"
)

func runCmd(name string, args ...string) (string, error) { return sys.Run(name, args...) }

type userView struct {
	Username  string    `json:"username"`
	FullName  string    `json:"fullName"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Disabled  bool      `json:"disabled"`
	SSH       bool      `json:"ssh"`
	Docker    bool      `json:"docker"`
	Groups    []string  `json:"groups"`
	CreatedAt time.Time `json:"createdAt"`
	TwoFactor bool      `json:"twoFactor"`
	Passkeys  int       `json:"passkeys"`
	Source    string    `json:"source,omitempty"`
	// SecurityKeys and S3Keys counts, OIDC: providers linked (oidc_login.go).
	SecurityKeys int      `json:"securityKeys"`
	S3Keys       int      `json:"s3Keys"`
	OIDC         []string `json:"oidc,omitempty"`
	// MustChange: a new password is asked at the next sign-in;
	// PasswordState: "expired" or "soon" under the expiry rule
	// (passpolicy.go), PasswordExpires: when.
	MustChange      bool       `json:"mustChange,omitempty"`
	PasswordState   string     `json:"passwordState,omitempty"`
	PasswordExpires *time.Time `json:"passwordExpires,omitempty"`
}

// deviceGrantDenied reports whether a mobile-device request would grant a
// system way in the account does not already have: SSH shell, Docker (root
// equivalence) or a sensitive group, whether asked through the dedicated
// flags or smuggled in the groups list. Keeping an existing grant while
// editing another field from the app stays allowed.
func deviceGrantDenied(curSSH, curDocker bool, curGroups []string, ssh, docker bool, groups []string) bool {
	if ssh && !curSSH || docker && !curDocker {
		return true
	}
	for _, g := range groups {
		if accounts.SensitiveGroup(g) && !slices.Contains(curGroups, g) {
			return true
		}
	}
	return false
}

// addAccount records a local account whose system account was just made:
// the password hash, and when it was set.
func (s *Server) addAccount(u *store.User, password string) error {
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	now := time.Now()
	u.PasswordHash, u.CreatedAt, u.PasswordChanged = hash, now, now
	return s.store.Update(func(st *store.State) error {
		if st.User(u.Username) != nil {
			return badRequest("user already exists")
		}
		st.Users = append(st.Users, u)
		return nil
	})
}

func (s *Server) addToDockerGroup(name string) error {
	_, err := sys.Run("usermod", "-a", "-G", "docker", "--", name)
	return err
}

func (s *Server) adminCount(st *store.State) int {
	n := 0
	for _, u := range st.Users {
		if u.Role == "admin" && !u.Disabled {
			n++
		}
	}
	return n
}

func (s *Server) userRoutes() {
	s.admin("GET /api/users", func(r *http.Request) (any, error) {
		var users []store.User
		var policy passpolicy.Policy
		s.store.Read(func(st *store.State) {
			for _, u := range st.Users {
				users = append(users, *u)
			}
			policy = st.Settings.PasswordPolicy
		})
		now := time.Now()
		out := []userView{}
		for _, u := range users {
			groups := accounts.UserGroups(u.Username)
			v := userView{Username: u.Username, FullName: u.FullName, Email: u.Email, Role: u.Role, Disabled: u.Disabled, SSH: u.SSH, CreatedAt: u.CreatedAt, Groups: []string{}, TwoFactor: u.TOTPSecret != "", Passkeys: len(u.Passkeys), Source: u.Source, SecurityKeys: len(u.SecurityKeys), S3Keys: len(u.S3Keys)}
			for _, l := range u.OIDC {
				v.OIDC = append(v.OIDC, l.Provider)
			}
			if u.Source == "" && u.PasswordHash != "" {
				v.MustChange = u.MustChangePassword
				if state, end := passpolicy.State(policy, u.PasswordChanged, now); state != "" {
					v.PasswordState, v.PasswordExpires = state, &end
				}
			}
			for _, g := range groups {
				if g == "docker" {
					v.Docker = true
					continue
				}
				v.Groups = append(v.Groups, g)
			}
			out = append(out, v)
		}
		return out, nil
	})

	s.admin("POST /api/users", func(r *http.Request) (any, error) {
		var req struct {
			Username string   `json:"username"`
			Password string   `json:"password"`
			FullName string   `json:"fullName"`
			Email    string   `json:"email"`
			Role     string   `json:"role"`
			Groups   []string `json:"groups"`
			SSH      bool     `json:"ssh"`
			Docker   bool     `json:"docker"`
			// MustChange: the person chooses another password at the
			// first sign-in (CSV import option, or a password given out).
			MustChange bool `json:"mustChange"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := accounts.ValidName(req.Username); err != nil {
			return nil, badErr(err)
		}
		if err := s.passwordAllowed(req.Username, req.Password); err != nil {
			return nil, err
		}
		if req.Role != "admin" {
			req.Role = "user"
		}
		if req.Role == "admin" && fromDevice(r) {
			return nil, errDeviceAdminDenied
		}
		if fromDevice(r) && deviceGrantDenied(false, false, nil, req.SSH, req.Docker, req.Groups) {
			// A phone (lost or stolen) must not be able to mint a system way
			// in (SSH shell, Docker = root): no SSH or Docker grant from the
			// mobile app.
			return nil, errDeviceDenied
		}
		var exists bool
		s.store.Read(func(st *store.State) { exists = st.User(req.Username) != nil || pendingName(st, req.Username) })
		if exists {
			return nil, badRequest("user already exists")
		}
		if err := accounts.Create(req.Username, req.FullName, req.Password, req.Groups, req.SSH); err != nil {
			return nil, err
		}
		if req.Docker {
			_ = s.addToDockerGroup(req.Username)
		}
		err := s.addAccount(&store.User{Username: req.Username, FullName: req.FullName, Email: req.Email, Role: req.Role, SSH: req.SSH, MustChangePassword: req.MustChange}, req.Password)
		s.audit(r, "users", "Created user "+req.Username)
		go s.applyFileServices()
		go s.applyMailLogged()
		return nil, err
	})

	s.admin("PUT /api/users/{name}", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		var req struct {
			FullName string   `json:"fullName"`
			Email    string   `json:"email"`
			Role     string   `json:"role"`
			Disabled bool     `json:"disabled"`
			Groups   []string `json:"groups"`
			SSH      bool     `json:"ssh"`
			Docker   bool     `json:"docker"`
			Password string   `json:"password"`
			// MustChange: ask (true) or stop asking (false) for a new
			// password at the next sign-in; absent: unchanged.
			MustChange *bool `json:"mustChange"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Role != "admin" {
			req.Role = "user"
		}
		if req.Password != "" {
			// The rules first: a refused password changes nothing else.
			if err := s.passwordAllowed(name, req.Password); err != nil {
				return nil, err
			}
		}
		if req.Password != "" && name == userOf(r) && fromDevice(r) {
			// Like /api/me/password: a phone cannot change its own account's password.
			return nil, errDeviceDenied
		}
		if fromDevice(r) {
			// A phone (lost or stolen) cannot take over an administrator
			// account: no password, role or state change on one, no new one.
			var cur store.User
			s.store.Read(func(st *store.State) {
				if u := st.User(name); u != nil {
					cur = *u
				}
			})
			if cur.Role == "admin" && (req.Password != "" || req.Role != "admin" || req.Disabled != cur.Disabled) || cur.Role != "admin" && req.Role == "admin" {
				return nil, errDeviceAdminDenied
			}
			// Nor mint a system way in on a plain account: no new SSH,
			// Docker or sensitive-group grant from the mobile app (the
			// groups list included). Keeping an existing grant is fine.
			curGroups := accounts.UserGroups(name)
			if deviceGrantDenied(cur.SSH, slices.Contains(curGroups, "docker"), curGroups, req.SSH, req.Docker, req.Groups) {
				return nil, errDeviceDenied
			}
		}
		var prev store.User
		err := s.store.Update(func(st *store.State) error {
			u := st.User(name)
			if u == nil {
				return notFound("user not found")
			}
			prev = *u
			wasAdmin := u.Role == "admin" && !u.Disabled
			willAdmin := req.Role == "admin" && !req.Disabled
			if wasAdmin && !willAdmin && s.adminCount(st) <= 1 {
				return badRequest("at least one active administrator is required")
			}
			if u.Source != "" {
				// Directory account: the Linux identity and password belong to the directory.
				req.SSH, req.Password = false, ""
			}
			u.FullName, u.Email, u.Role, u.Disabled, u.SSH = req.FullName, req.Email, req.Role, req.Disabled, req.SSH
			return nil
		})
		if err != nil {
			return nil, err
		}
		if prev.Disabled != req.Disabled {
			// The VPN devices of the account follow it.
			go s.vpnUserChanged(name)
		}
		if prev.Source != "" {
			if prev.Role != req.Role || req.Disabled {
				s.sessions.dropUser(name)
			}
			s.audit(r, "users", "Updated directory user "+name)
			return nil, nil
		}
		if err := accounts.Update(name, req.FullName, req.SSH); err != nil {
			return nil, err
		}
		groups := slices.DeleteFunc(slices.Clone(req.Groups), func(g string) bool { return g == "docker" })
		if req.Docker {
			groups = append(groups, "docker")
		}
		if err := accounts.SetUserGroups(name, groups); err != nil {
			return nil, badErr(err)
		}
		if prev.Disabled != req.Disabled {
			if err := accounts.SetEnabled(name, !req.Disabled); err != nil {
				return nil, err
			}
		}
		if req.Password != "" {
			if err := s.changePassword(name, req.Password); err != nil {
				return nil, err
			}
		}
		if req.MustChange != nil {
			_ = s.store.Update(func(st *store.State) error {
				if u := st.User(name); u != nil && u.PasswordHash != "" {
					u.MustChangePassword = *req.MustChange
				}
				return nil
			})
		}
		if prev.Role != req.Role || req.Disabled || req.Password != "" {
			s.sessions.dropUser(name)
		}
		s.applyShares()
		s.audit(r, "users", "Updated user "+name)
		go s.applyFileServices()
		go s.applyMailLogged()
		return nil, nil
	})

	s.admin("DELETE /api/users/{name}", func(r *http.Request) (any, error) {
		if err := s.deviceTouchesAdmin(r, r.PathValue("name")); err != nil {
			return nil, err
		}
		name := r.PathValue("name")
		if name == userOf(r) {
			return nil, badRequest("you cannot delete your own account")
		}
		var source string
		err := s.store.Update(func(st *store.State) error {
			u := st.User(name)
			if u == nil {
				return notFound("user not found")
			}
			if u.Role == "admin" && s.adminCount(st) <= 1 {
				return badRequest("at least one administrator is required")
			}
			source = u.Source
			st.Users = slices.DeleteFunc(st.Users, func(x *store.User) bool { return x.Username == name })
			// Out of the family albums: a new account with this name gets nothing of it.
			st.ForgetAlbumUser(name)
			if source == "" {
				for _, sh := range st.Shares {
					delete(sh.Permissions, name)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.sessions.dropUser(name)
		go s.vpnUserGone(name)
		_ = os.Remove(s.wallpaperPath(name))
		s.notesUserGone(name)
		s.listsUserGone(name)
		s.recipesUserGone(name)
		s.budgetUserGone(name)
		s.warrantyUserGone(name)
		s.journalUserGone(name)
		s.papersUserGone(name)
		s.loansUserGone(name)
		s.schoolUserGone(name)
		s.upkeepUserGone(name)
		s.kittyUserGone(name)
		s.emergencyUserGone(name)
		s.guestsUserGone(name)
		s.healthUserGone(name)
		s.parcelsUserGone(name)
		s.gardenUserGone(name)
		s.subsUserGone(name)
		s.chatUserGone(name)
		s.newsUserGone(name)
		s.libraryUserGone(name)
		s.musicUserGone(name)
		s.mealsUserGone(name)
		s.dashboardUserGone(name)
		s.familyTreeUserGone(name)
		s.fileLocks().ForgetUser(name)
		if db, err := s.smartDB(); err == nil {
			_ = db.ForgetOwner(name) // their people and names
		}
		s.petsForgetUser(name) // their pets; out of the others' shares
		if source != "" {
			// Only the StrataOS profile goes away; the directory account stays.
			s.audit(r, "users", "Removed directory user "+name)
			return nil, nil
		}
		if err := accounts.Delete(name, r.URL.Query().Get("removeHome") == "1"); err != nil {
			return nil, err
		}
		s.applyShares()
		s.audit(r, "users", "Deleted user "+name)
		go s.applyFileServices()
		go s.applyMailLogged()
		return nil, nil
	})

	// ---- Groups ----
	s.admin("GET /api/groups", func(r *http.Request) (any, error) { return accounts.ListGroups() })
	s.admin("POST /api/groups", func(r *http.Request) (any, error) {
		var req struct {
			Name    string   `json:"name"`
			Members []string `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := accounts.CreateGroup(req.Name); err != nil {
			return nil, badErr(err)
		}
		if len(req.Members) > 0 {
			if err := accounts.SetGroupMembers(req.Name, req.Members); err != nil {
				return nil, err
			}
		}
		s.audit(r, "users", "Created group "+req.Name)
		return nil, nil
	})
	s.admin("PUT /api/groups/{name}", func(r *http.Request) (any, error) {
		var req struct {
			Members []string `json:"members"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := accounts.SetGroupMembers(r.PathValue("name"), req.Members); err != nil {
			return nil, err
		}
		s.applyShares()
		return nil, nil
	})
	s.admin("DELETE /api/groups/{name}", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		if err := accounts.DeleteGroup(name); err != nil {
			return nil, err
		}
		_ = s.store.Update(func(st *store.State) error {
			for _, sh := range st.Shares {
				delete(sh.Permissions, "@"+name)
			}
			return nil
		})
		s.applyShares()
		s.audit(r, "users", "Deleted group "+name)
		return nil, nil
	})
}
