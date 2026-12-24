package api

// Backup of Microsoft 365 and Google accounts (internal/saasbackup): the
// connection wizard (sign-in flows kept in memory until the account is
// saved), the runs (with a datastore snapshot or dated versions), the
// restore source "saas:<id>" for the restore wizard, a mailbox folder as an
// mbox download, and putting items back into the account.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/backup"
	"strataos/internal/jobs"
	"strataos/internal/plainerr"
	"strataos/internal/protect"
	"strataos/internal/restore"
	"strataos/internal/saasbackup"
	"strataos/internal/scheduler"
	"strataos/internal/shares"
	"strataos/internal/storage"
	"strataos/internal/store"
)

// saasFlow is a connection in progress.
type saasFlow struct {
	Provider, Mode, ClientID, TenantID, Admin string
	Data                                      []string
	WriteBack                                 bool
	Secrets                                   saasbackup.Secrets
	ServiceEmail                              string
	// device code (Microsoft) / PKCE (Google)
	DeviceCode, Verifier, State string
	Done                        bool
	Email                       string
	Users                       []store.SaaSUser
	Expires                     time.Time
	By                          string
}

var (
	saasFlows   = map[string]*saasFlow{}
	saasFlowsMu sync.Mutex
)

func saasRandom(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func putSaaSFlow(f *saasFlow) string {
	saasFlowsMu.Lock()
	defer saasFlowsMu.Unlock()
	now := time.Now()
	for k, v := range saasFlows {
		if now.After(v.Expires) {
			delete(saasFlows, k)
		}
	}
	id := saasRandom(18)
	saasFlows[id] = f
	return id
}

func getSaaSFlow(id, user string) (*saasFlow, error) {
	saasFlowsMu.Lock()
	defer saasFlowsMu.Unlock()
	f := saasFlows[id]
	if f == nil || time.Now().After(f.Expires) || f.By != user {
		return nil, badRequest("the sign-in expired: start again")
	}
	return f, nil
}

// saasView is an account as the interface sees it (no secrets).
type saasView struct {
	store.SaaSAccount
	NextRun  *time.Time `json:"nextRun"`
	Running  bool       `json:"running"`
	JobID    string     `json:"jobId,omitempty"`
	Versions int        `json:"versions"`
}

func saasClean(a store.SaaSAccount) store.SaaSAccount {
	a.Sealed = ""
	a.Users = slices.Clone(a.Users)
	if a.Users == nil {
		a.Users = []store.SaaSUser{}
	}
	if a.History == nil {
		a.History = []store.ScheduleRun{}
	}
	if a.Data == nil {
		a.Data = []string{}
	}
	return a
}

func validData(data []string) ([]string, error) {
	var out []string
	for _, d := range saasbackup.AllData {
		if slices.Contains(data, d) {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, badRequest("choose what to back up")
	}
	return out, nil
}

// saasConn opens an account, saving rotated refresh tokens.
func (s *Server) saasConn(a store.SaaSAccount) (*saasbackup.Conn, error) {
	c, err := saasbackup.NewConn(a)
	if err != nil {
		return nil, badErr(err)
	}
	c.OnRotate = func(sec saasbackup.Secrets) {
		sealed, err := saasbackup.Seal(a.ID, sec)
		if err != nil {
			return
		}
		_ = s.store.Update(func(st *store.State) error {
			if x := st.SaaSAccount(a.ID); x != nil {
				x.Sealed = sealed
			}
			return nil
		})
	}
	return c, nil
}

// saasRepo is the datastore task of an account (nil without datastore).
func saasRepo(st *store.State, a *store.SaaSAccount) *store.BackupTask {
	if a.Datastore == "" {
		return nil
	}
	ds := st.Datastore(a.Datastore)
	if ds == nil {
		return nil
	}
	keep := a.KeepDays
	if keep <= 0 {
		keep = 30
	}
	t := store.BackupTask{ID: "saas-" + a.ID, Name: a.Name, Kind: "restic", Sources: []string{a.Folder}, KeepLast: 3, KeepDaily: keep, KeepMonthly: 12}
	backup.ApplyDatastore(&t, ds)
	return &t
}

func (s *Server) saasSource(id string) (restore.Source, *store.SaaSAccount) {
	var src restore.Source
	var acc *store.SaaSAccount
	s.store.Read(func(st *store.State) {
		if a := st.SaaSAccount(id); a != nil {
			c := *a
			acc = &c
			src = restore.SaaSSource(c, saasRepo(st, a))
		}
	})
	return src, acc
}

func (s *Server) runSaaS(id, user string, manual bool) (jobs.Snapshot, error) {
	var a store.SaaSAccount
	var repo *store.BackupTask
	found := false
	s.store.Read(func(st *store.State) {
		if x := st.SaaSAccount(id); x != nil {
			a, found = *x, true
			repo = saasRepo(st, x)
		}
	})
	if !found {
		return jobs.Snapshot{}, notFound("account not found")
	}
	if a.Datastore != "" && repo == nil {
		return jobs.Snapshot{}, badRequest("the datastore of this backup no longer exists: choose another one")
	}
	key := "saas-" + id
	if _, busy := running.LoadOrStore(key, true); busy {
		return jobs.Snapshot{}, &Error{Status: http.StatusConflict, Msg: "this backup is already running"}
	}
	if user == "" {
		user = "scheduler"
	}
	return trackJob(key, s.jobs.Start("saas-backup", "Account backup: "+a.Name, user, func(ctx context.Context, j *jobs.Job) error {
		defer running.Delete(key)
		start := time.Now()
		var st saasbackup.Stats
		var err error
		var c *saasbackup.Conn
		if name := s.lockedShareIn([]string{a.Folder}); name != "" {
			err = fmt.Errorf("the encrypted share %s is locked: unlock it before the backup", name)
		} else if c, err = s.saasConn(a); err == nil {
			span := 100.0
			if repo != nil {
				span = 80
			}
			st, err = saasbackup.Run(ctx, c, repo == nil, saasbackup.Progress{Set: func(v float64) { j.SetProgress(v * span / 100) }, Log: j.Logf})
		}
		msg := st.Summary()
		j.Logf("%s", msg)
		for _, e := range st.First {
			j.Logf("%s", e)
		}
		// The copy is snapshotted even after a partial failure: what was
		// copied is worth a version.
		if repo != nil && ctx.Err() == nil && !errors.Is(err, saasbackup.ErrReconnect) && st.Users > 0 {
			j.Logf("Versioned snapshot in the datastore")
			sm, serr := backup.Run(ctx, *repo, backup.Progress{Set: func(v float64) { j.SetProgress(80 + v/5) }, Log: j.Logf})
			if serr != nil {
				err = errors.Join(err, fmt.Errorf("datastore snapshot: %w", serr))
			} else {
				j.Logf("%s", sm)
			}
			s.refreshDatastoreStats(ctx, a.Datastore, j.Logf)
		} else if repo == nil && err == nil {
			keep := a.KeepDays
			if keep <= 0 {
				keep = 30
			}
			if n := saasbackup.PruneVersions(a.Folder, keep, time.Now()); n > 0 {
				j.Logf("%d old version folder(s) removed", n)
			}
		}
		run := store.ScheduleRun{Started: start, Duration: time.Since(start).Seconds(), Status: "success", Message: msg, Manual: manual}
		reconnect := errors.Is(err, saasbackup.ErrReconnect)
		if !stoppedRun(j, &run, err) && err != nil {
			run.Status, run.Message = "failed", err.Error()
			if pe := plainerr.Of(err); pe != nil {
				run.Message, run.Detail = pe.Msg, pe.Detail
			}
			if reconnect {
				s.notify("error", "Account backup needs a new sign-in", a.Name+": "+saasbackup.ErrReconnect.Error())
			} else if !manual {
				s.notify("error", "Account backup failed", a.Name+": "+run.Message)
			}
		}
		if uerr := s.store.Update(func(sta *store.State) error {
			x := sta.SaaSAccount(id)
			if x == nil {
				return nil
			}
			x.History = append([]store.ScheduleRun{run}, x.History...)
			if len(x.History) > store.MaxScheduleHistory {
				x.History = x.History[:store.MaxScheduleHistory]
			}
			if reconnect {
				x.Reconnect = true
			}
			if run.Status == "success" || st.New+st.Changed > 0 {
				x.LastOK = time.Now()
			}
			if c != nil && x.Mode == "org" && x.AllUsers && len(c.A.Users) > 0 {
				x.Users = c.A.Users
			}
			return nil
		}); uerr != nil {
			slog.Error("save account backup history", "err", uerr)
		}
		if run.Status == "failed" {
			return errors.New(run.Message)
		}
		return nil
	})), nil
}

// saasStage makes items of a version readable locally: the copy and its
// versions folders are read in place, a datastore snapshot is extracted
// next to the copy (same volume) and removed by cleanup.
func saasStage(ctx context.Context, src restore.Source, a *store.SaaSAccount, point string, sel []protect.Entry, p restore.Progress) (restore.Locator, func(), error) {
	scratch := ""
	cleanup := func() {
		if scratch != "" {
			_ = os.RemoveAll(scratch)
		}
	}
	if point != "latest" && !strings.HasPrefix(point, "v:") {
		vol := storage.MountOf(a.Folder)
		if vol == "" || vol == "/" {
			vol = filepath.Dir(a.Folder)
		}
		var err error
		if scratch, err = os.MkdirTemp(vol, ".strata-restore-"); err != nil {
			return nil, cleanup, err
		}
	}
	loc, err := src.Stage(ctx, point, sel, scratch, p)
	return loc, cleanup, err
}

// dueSaaS returns the enabled account backups whose schedule matches tick.
func (s *Server) dueSaaS(tick time.Time) []string {
	var due []string
	s.store.Read(func(st *store.State) {
		for _, a := range st.SaaSAccounts {
			if !a.Enabled || a.Cron == "" || a.Reconnect {
				continue
			}
			if c, err := scheduler.ParseCron(a.Cron); err == nil && c.Match(tick) {
				due = append(due, a.ID)
			}
		}
	})
	return due
}

// saasSettings are the fields of an account the owner edits.
type saasSettings struct {
	Name      string           `json:"name"`
	Folder    string           `json:"folder"`
	Datastore string           `json:"datastore"`
	KeepDays  int              `json:"keepDays"`
	Cron      string           `json:"cron"`
	Enabled   bool             `json:"enabled"`
	Users     []store.SaaSUser `json:"users"`
	AllUsers  bool             `json:"allUsers"`
}

func (s *Server) checkSaaSSettings(req *saasSettings, mode, self string) error {
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || len(req.Name) > 80 {
		return badRequest("invalid name")
	}
	p, err := shares.ValidatePath(req.Folder)
	if err != nil || p == storage.MountRoot {
		return badRequest("choose a folder on a volume for the copy")
	}
	req.Folder = p
	if req.Cron != "" {
		if _, err := scheduler.ParseCron(req.Cron); err != nil {
			return badRequest("invalid schedule")
		}
	}
	if req.KeepDays < 0 || req.KeepDays > 3650 {
		return badRequest("invalid number of days")
	}
	if mode == "org" && !req.AllUsers && len(req.Users) == 0 {
		return badRequest("choose the users to back up")
	}
	if mode != "org" {
		req.Users, req.AllUsers = nil, false
	}
	var cerr error
	s.store.Read(func(st *store.State) {
		if req.Datastore != "" && st.Datastore(req.Datastore) == nil {
			cerr = badRequest("datastore not found")
		}
		for _, a := range st.SaaSAccounts {
			if a.ID != self && (a.Folder == p || strings.HasPrefix(p, a.Folder+"/") || strings.HasPrefix(a.Folder, p+"/")) {
				cerr = badRequest("this folder already holds the copy of another account: choose another one")
			}
		}
	})
	return cerr
}

func (s *Server) saasRoutes() {
	s.admin("GET /api/saas", func(r *http.Request) (any, error) {
		out := []saasView{}
		s.store.Read(func(st *store.State) {
			for _, a := range st.SaaSAccounts {
				v := saasView{SaaSAccount: saasClean(*a)}
				if c, err := scheduler.ParseCron(a.Cron); err == nil && a.Enabled && a.Cron != "" {
					if n := c.Next(time.Now()); !n.IsZero() {
						v.NextRun = &n
					}
				}
				_, v.Running = running.Load("saas-" + a.ID)
				if v.Running {
					v.JobID = s.runningJob("saas-" + a.ID)
				}
				if a.Datastore == "" {
					v.Versions = len(saasbackup.Versions(a.Folder))
				}
				out = append(out, v)
			}
		})
		return out, nil
	})

	// The permissions to give the app, for the guide of the wizard.
	s.admin("GET /api/saas/scopes", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		data, _ := validData(strings.Split(q.Get("data"), ","))
		wb := q.Get("writeBack") == "1"
		return map[string]any{
			"microsoftUser": nonNil(saasbackup.Scopes("microsoft", "user", data, wb)),
			"microsoftOrg":  nonNil(saasbackup.OrgScopes("microsoft", data, wb)),
			"googleUser":    nonNil(saasbackup.Scopes("google", "user", data, wb)),
			"googleOrg":     nonNil(saasbackup.OrgScopes("google", data, wb)),
			"redirect":      saasbackup.GoogleRedirect,
		}, nil
	})

	// Start a connection: the answer says what the owner does next.
	s.admin("POST /api/saas/connect", func(r *http.Request) (any, error) {
		var req struct {
			Provider     string   `json:"provider"`
			Mode         string   `json:"mode"`
			ClientID     string   `json:"clientId"`
			TenantID     string   `json:"tenantId"`
			ClientSecret string   `json:"clientSecret"`
			ServiceKey   string   `json:"serviceKey"`
			Admin        string   `json:"admin"`
			Data         []string `json:"data"`
			WriteBack    bool     `json:"writeBack"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		data, err := validData(req.Data)
		if err != nil {
			return nil, err
		}
		f := &saasFlow{Provider: req.Provider, Mode: req.Mode, Data: data, WriteBack: req.WriteBack, Expires: time.Now().Add(20 * time.Minute), By: userOf(r)}
		if f.Mode != "org" {
			f.Mode = "user"
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		clientID := strings.TrimSpace(req.ClientID)
		switch {
		case req.Provider == "microsoft":
			if !saasbackup.ValidClientID(clientID) {
				return nil, badRequest("paste the application (client) id of the app you registered")
			}
			f.ClientID = clientID
			f.TenantID = strings.TrimSpace(req.TenantID)
			if f.TenantID == "" {
				f.TenantID = "common"
			}
			if !saasbackup.ValidTenant(f.TenantID) {
				return nil, badRequest("invalid directory (tenant) id")
			}
			if f.Mode == "org" {
				if f.TenantID == "common" || f.TenantID == "consumers" || f.TenantID == "organizations" {
					return nil, badRequest("give the directory (tenant) id of the organisation")
				}
				f.Secrets.ClientSecret = strings.TrimSpace(req.ClientSecret)
				if f.Secrets.ClientSecret == "" {
					return nil, badRequest("paste the secret (its value) of the app")
				}
				c := &saasbackup.Conn{A: store.SaaSAccount{Provider: "microsoft", Mode: "org", ClientID: f.ClientID, TenantID: f.TenantID, Data: data}, S: f.Secrets}
				users, err := c.Users(ctx)
				if err != nil {
					return nil, badErr(err)
				}
				f.Users, f.Done = users, true
				return map[string]any{"flow": putSaaSFlow(f), "status": "done", "users": nonNil(users)}, nil
			}
			d, err := saasbackup.StartDevice(ctx, f.TenantID, f.ClientID, saasbackup.Scopes("microsoft", "user", data, req.WriteBack))
			if err != nil {
				return nil, badErr(err)
			}
			f.DeviceCode = d.DeviceCode
			f.Expires = time.Now().Add(time.Duration(min(max(d.ExpiresIn, 60), 1800)) * time.Second)
			return map[string]any{"flow": putSaaSFlow(f), "status": "device", "userCode": d.UserCode, "verificationUri": d.VerificationURI, "interval": d.Interval}, nil
		case req.Provider == "google" && f.Mode == "org":
			sa, err := saasbackup.ParseServiceAccount(strings.TrimSpace(req.ServiceKey))
			if err != nil {
				return nil, badErr(err)
			}
			f.Admin = strings.TrimSpace(req.Admin)
			if !strings.Contains(f.Admin, "@") || len(f.Admin) > 200 {
				return nil, badRequest("give the email address of an administrator of the domain")
			}
			f.ServiceEmail, f.ClientID = sa.ClientEmail, sa.ClientID
			f.Secrets.ServiceKey, f.Secrets.ServiceKeyID = sa.PrivateKey, sa.PrivateKeyID
			c := &saasbackup.Conn{A: store.SaaSAccount{Provider: "google", Mode: "org", Admin: f.Admin, ServiceEmail: f.ServiceEmail, Data: data}, S: f.Secrets}
			users, err := c.Users(ctx)
			if err != nil {
				return nil, badErr(err)
			}
			f.Users, f.Done = users, true
			return map[string]any{"flow": putSaaSFlow(f), "status": "done", "users": nonNil(users)}, nil
		case req.Provider == "google":
			if !saasbackup.ValidClientID(clientID) || !strings.HasSuffix(clientID, ".apps.googleusercontent.com") {
				return nil, badRequest("paste the client id of the app (it ends with .apps.googleusercontent.com)")
			}
			f.ClientID = clientID
			f.Secrets.ClientSecret = strings.TrimSpace(req.ClientSecret)
			if f.Secrets.ClientSecret == "" {
				return nil, badRequest("paste the client secret of the app")
			}
			f.Verifier, f.State = saasRandom(48), saasRandom(16)
			return map[string]any{"flow": putSaaSFlow(f), "status": "browser", "authUrl": saasbackup.GoogleAuthURL(f.ClientID, saasbackup.Scopes("google", "user", data, req.WriteBack), f.State, f.Verifier)}, nil
		}
		return nil, badRequest("unknown provider")
	})

	// Microsoft device code: has the owner approved yet?
	s.admin("POST /api/saas/connect/{flow}/poll", func(r *http.Request) (any, error) {
		f, err := getSaaSFlow(r.PathValue("flow"), userOf(r))
		if err != nil {
			return nil, err
		}
		if f.Done {
			return map[string]any{"status": "done", "email": f.Email}, nil
		}
		if f.DeviceCode == "" {
			return nil, badRequest("nothing to wait for")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		tok, err := saasbackup.PollDevice(ctx, f.TenantID, f.ClientID, f.DeviceCode)
		if errors.Is(err, saasbackup.ErrPending) {
			return map[string]any{"status": "pending"}, nil
		}
		if err != nil {
			return nil, badErr(err)
		}
		me, err := saasbackup.MSMe(ctx, tok.AccessToken)
		if err != nil {
			return nil, badErr(err)
		}
		saasFlowsMu.Lock()
		f.Secrets.Refresh, f.Email, f.Done = tok.RefreshToken, me.Email, true
		saasFlowsMu.Unlock()
		return map[string]any{"status": "done", "email": me.Email}, nil
	})

	// Google: the address the browser was sent back to.
	s.admin("POST /api/saas/connect/{flow}/code", func(r *http.Request) (any, error) {
		var req struct {
			URL string `json:"url"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		f, err := getSaaSFlow(r.PathValue("flow"), userOf(r))
		if err != nil {
			return nil, err
		}
		if f.Verifier == "" {
			return nil, badRequest("nothing to wait for")
		}
		code, state, err := saasbackup.ParseGoogleReturn(req.URL)
		if err != nil {
			return nil, badErr(err)
		}
		if state != "" && state != f.State {
			return nil, badRequest("this address belongs to another sign-in: start again")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		tok, err := saasbackup.GoogleExchange(ctx, f.ClientID, f.Secrets.ClientSecret, code, f.Verifier)
		if err != nil {
			return nil, badErr(err)
		}
		missing := saasbackup.MissingScopes(saasbackup.Scopes("google", "user", f.Data, f.WriteBack), tok.Scope)
		saasFlowsMu.Lock()
		f.Secrets.Refresh, f.Email, f.Done, f.Verifier = tok.RefreshToken, saasbackup.JWTEmail(tok.IDToken), true, ""
		saasFlowsMu.Unlock()
		return map[string]any{"status": "done", "email": f.Email, "missing": nonNil(missing)}, nil
	})

	// Save a connected account.
	s.admin("POST /api/saas", func(r *http.Request) (any, error) {
		var req struct {
			saasSettings
			Flow string `json:"flow"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		f, err := getSaaSFlow(req.Flow, userOf(r))
		if err != nil {
			return nil, err
		}
		if !f.Done {
			return nil, badRequest("finish the sign-in first")
		}
		if f.Mode == "user" && f.Email == "" {
			return nil, badRequest("the account's address is unknown: start again")
		}
		if err := s.checkSaaSSettings(&req.saasSettings, f.Mode, ""); err != nil {
			return nil, err
		}
		a := &store.SaaSAccount{ID: shortID(), Name: req.Name, Provider: f.Provider, Mode: f.Mode, ClientID: f.ClientID, TenantID: f.TenantID,
			Admin: f.Admin, ServiceEmail: f.ServiceEmail, Email: f.Email, Users: req.Users, AllUsers: req.AllUsers, Data: f.Data,
			Folder: req.Folder, Datastore: req.Datastore, KeepDays: req.KeepDays, WriteBack: f.WriteBack, Cron: req.Cron, Enabled: req.Enabled,
			CreatedAt: time.Now(), History: []store.ScheduleRun{}}
		if a.Mode == "org" && a.AllUsers {
			a.Users = f.Users
		}
		a.Sealed, err = saasbackup.Seal(a.ID, f.Secrets)
		if err != nil {
			return nil, err
		}
		if err := os.MkdirAll(a.Folder, 0o750); err != nil {
			return nil, badErr(err)
		}
		if err := s.store.Update(func(st *store.State) error {
			st.SaaSAccounts = append(st.SaaSAccounts, a)
			return nil
		}); err != nil {
			return nil, err
		}
		saasFlowsMu.Lock()
		delete(saasFlows, req.Flow)
		saasFlowsMu.Unlock()
		s.audit(r, "backup", "Account backup created: "+a.Name)
		return saasClean(*a), nil
	})

	// Connect an account again (new sign-in, or other data / permissions).
	s.admin("POST /api/saas/{id}/reconnect", func(r *http.Request) (any, error) {
		var req struct {
			Flow string `json:"flow"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		f, err := getSaaSFlow(req.Flow, userOf(r))
		if err != nil {
			return nil, err
		}
		if !f.Done {
			return nil, badRequest("finish the sign-in first")
		}
		id := r.PathValue("id")
		var out store.SaaSAccount
		err = s.store.Update(func(st *store.State) error {
			a := st.SaaSAccount(id)
			if a == nil {
				return notFound("account not found")
			}
			if a.Provider != f.Provider || a.Mode != f.Mode {
				return badRequest("this sign-in is for another kind of account")
			}
			if a.Mode == "user" && !strings.EqualFold(a.Email, f.Email) {
				return badRequest(fmt.Sprintf("you signed in as %s, but this backup is for %s", f.Email, a.Email))
			}
			sealed, err := saasbackup.Seal(a.ID, f.Secrets)
			if err != nil {
				return err
			}
			a.Sealed, a.ClientID, a.TenantID, a.Admin, a.ServiceEmail = sealed, f.ClientID, f.TenantID, f.Admin, f.ServiceEmail
			a.Data, a.WriteBack, a.Reconnect = f.Data, f.WriteBack, false
			out = saasClean(*a)
			return nil
		})
		if err != nil {
			return nil, err
		}
		saasFlowsMu.Lock()
		delete(saasFlows, req.Flow)
		saasFlowsMu.Unlock()
		s.audit(r, "backup", "Account backup connected again: "+out.Name)
		return out, nil
	})

	s.admin("PUT /api/saas/{id}", func(r *http.Request) (any, error) {
		var req saasSettings
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		var mode string
		s.store.Read(func(st *store.State) {
			if a := st.SaaSAccount(id); a != nil {
				mode = a.Mode
			}
		})
		if mode == "" {
			return nil, notFound("account not found")
		}
		if err := s.checkSaaSSettings(&req, mode, id); err != nil {
			return nil, err
		}
		var out store.SaaSAccount
		err := s.store.Update(func(st *store.State) error {
			a := st.SaaSAccount(id)
			if a == nil {
				return notFound("account not found")
			}
			a.Name, a.Folder, a.Datastore, a.KeepDays, a.Cron, a.Enabled = req.Name, req.Folder, req.Datastore, req.KeepDays, req.Cron, req.Enabled
			if a.Mode == "org" {
				a.AllUsers = req.AllUsers
				if !req.AllUsers {
					a.Users = req.Users
				}
			}
			out = saasClean(*a)
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", "Account backup changed: "+out.Name)
		return out, nil
	})

	s.admin("DELETE /api/saas/{id}", func(r *http.Request) (any, error) {
		id := r.PathValue("id")
		if _, busy := running.Load("saas-" + id); busy {
			return nil, &Error{Status: http.StatusConflict, Msg: "this backup is running: stop it first"}
		}
		var name string
		err := s.store.Update(func(st *store.State) error {
			a := st.SaaSAccount(id)
			if a == nil {
				return notFound("account not found")
			}
			name = a.Name
			st.SaaSAccounts = slices.DeleteFunc(st.SaaSAccounts, func(x *store.SaaSAccount) bool { return x.ID == id })
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "backup", "Account backup deleted (the copy is kept): "+name)
		return map[string]bool{"ok": true}, nil
	})

	s.admin("POST /api/saas/{id}/run", func(r *http.Request) (any, error) {
		return s.runSaaS(r.PathValue("id"), userOf(r), true)
	})

	// The users of an organisation, to choose from.
	s.admin("GET /api/saas/{id}/users", func(r *http.Request) (any, error) {
		var a *store.SaaSAccount
		s.store.Read(func(st *store.State) {
			if x := st.SaaSAccount(r.PathValue("id")); x != nil {
				c := *x
				a = &c
			}
		})
		if a == nil {
			return nil, notFound("account not found")
		}
		if a.Mode != "org" {
			return []store.SaaSUser{{ID: "me", Email: a.Email}}, nil
		}
		c, err := s.saasConn(*a)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		users, err := c.Users(ctx)
		if err != nil {
			return nil, badErr(err)
		}
		return nonNil(users), nil
	})

	// A mail folder of a version as one mbox file (Thunderbird, Apple
	// Mail, Outlook through a converter).
	s.adminRaw("GET /api/saas/{id}/mbox", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		src, a := s.saasSource(r.PathValue("id"))
		if src == nil {
			writeErr(w, notFound("account not found"))
			return
		}
		abs, err := cleanAbs(q.Get("path"))
		if err != nil || !strings.HasPrefix(abs, a.Folder+"/") || !strings.Contains(abs, "/Mail") {
			writeErr(w, badRequest("choose a mail folder of the copy"))
			return
		}
		e, err := src.Stat(r.Context(), q.Get("point"), abs)
		if err != nil {
			writeErr(w, notFound("not in this version"))
			return
		}
		loc, cleanup, err := saasStage(r.Context(), src, a, q.Get("point"), []protect.Entry{e}, restore.Progress{Set: func(float64) {}, Log: func(string, ...any) {}})
		defer cleanup()
		if err != nil {
			writeErr(w, badErr(err))
			return
		}
		local, ok := restore.LocalPath(loc, abs)
		if !ok {
			writeErr(w, notFound("not in this version"))
			return
		}
		var files []string
		_ = filepath.WalkDir(local, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type().IsRegular() && strings.HasSuffix(d.Name(), ".eml") {
				files = append(files, p)
			}
			return nil
		})
		slices.Sort(files)
		name := path.Base(abs)
		if strings.HasSuffix(name, ".eml") {
			name = strings.TrimSuffix(name, ".eml")
		}
		w.Header().Set("Content-Type", "application/mbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".mbox"}))
		s.audit(r, "backup", "Downloaded the mailbox "+abs+" ("+q.Get("point")+")")
		for _, f := range files {
			fh, err := os.Open(f)
			if err != nil {
				continue
			}
			at := saasbackup.MailDate(fh)
			_, _ = fh.Seek(0, 0)
			err = saasbackup.WriteMbox(w, fh, at)
			fh.Close()
			if err != nil {
				return
			}
		}
	})

	// Put items of a version back into the account.
	s.admin("POST /api/saas/{id}/putback", func(r *http.Request) (any, error) {
		var req struct {
			Point string   `json:"point"`
			Paths []string `json:"paths"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		src, a := s.saasSource(r.PathValue("id"))
		if src == nil {
			return nil, notFound("account not found")
		}
		if !a.WriteBack {
			return nil, badErr(saasbackup.ErrNoWriteBack)
		}
		if len(req.Paths) == 0 || len(req.Paths) > 1000 {
			return nil, badRequest("choose what to put back")
		}
		// Every path must be in the copy of one user.
		userDir := ""
		var sel []protect.Entry
		var rels []string
		for _, p := range req.Paths {
			abs, err := cleanAbs(p)
			if err != nil {
				return nil, err
			}
			rest, ok := strings.CutPrefix(abs, a.Folder+"/")
			if !ok {
				return nil, badRequest("choose items of the copy")
			}
			dir, rel, _ := strings.Cut(rest, "/")
			if userDir != "" && dir != userDir {
				return nil, badRequest("choose items of one user at a time")
			}
			userDir = dir
			if rel == "" {
				rel = "."
			}
			e, err := src.Stat(r.Context(), req.Point, abs)
			if err != nil {
				return nil, notFound("not in this version")
			}
			sel = append(sel, e)
			rels = append(rels, rel)
		}
		c, err := s.saasConn(*a)
		if err != nil {
			return nil, err
		}
		u, ok := c.UserOfDir(userDir)
		if !ok {
			return nil, badRequest("this user is no longer backed up by this account")
		}
		if rels[0] == "." {
			rels = []string{"Files", "Mail"}
		}
		return s.jobs.Start("saas-putback", "Put back into the account: "+a.Name, userOf(r), func(ctx context.Context, j *jobs.Job) error {
			loc, cleanup, err := saasStage(ctx, src, a, req.Point, sel, restore.Progress{Set: func(v float64) { j.SetProgress(v / 5) }, Log: j.Logf})
			defer cleanup()
			if err != nil {
				return err
			}
			local, ok := restore.LocalPath(loc, path.Join(a.Folder, userDir))
			if !ok {
				return fmt.Errorf("not in this version")
			}
			res, err := saasbackup.PutBack(ctx, c, u, local, rels, saasbackup.Progress{Set: func(v float64) { j.SetProgress(20 + v*0.8) }, Log: j.Logf})
			j.Logf("%d file(s) and %d message(s) put back into %s, folder \"%s\"; %d skipped, %d error(s)", res.Files, res.Messages, u.Email, res.Folder, res.Skipped, res.Errors)
			for _, e := range res.First {
				j.Logf("%s", e)
			}
			s.store.Log("info", "backup", userOf(r), fmt.Sprintf("Put back into %s: %d file(s), %d message(s)", u.Email, res.Files, res.Messages))
			if err != nil {
				return err
			}
			if res.Files+res.Messages == 0 {
				if res.Skipped > 0 {
					return fmt.Errorf("nothing could be put back: only files (and Gmail messages) can go back into the account; download the rest")
				}
				return fmt.Errorf("nothing was put back")
			}
			return nil
		}), nil
	})
}
