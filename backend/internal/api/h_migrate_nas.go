package api

// Migration wizard for Synology DSM and TrueNAS: import the users and the
// shared folders from a CSV export. Parse is a dry run (preview with
// warnings); apply validates every row against the current state and runs
// the creations in a job, so the admin sees each row's result.

import (
	"context"
	"fmt"
	"net/http"
	"os/user"
	"strings"
	"time"

	"strataos/internal/accounts"
	"strataos/internal/jobs"
	"strataos/internal/migrate"
	"strataos/internal/shares"
	"strataos/internal/storage"
	"strataos/internal/store"
)

const nasCSVMax = 4 << 20 // 4 MiB of CSV is plenty for users/shares lists

// pathOnVolumeFn is the volume check of the share save path, replaceable in
// tests (no real mount in a unit test).
var pathOnVolumeFn = func(s *Server, p string) bool { return s.pathOnVolume(p) }

// nasPlanRow is one CSV row and what the import would do with it.
type nasPlanRow struct {
	Row    any    `json:"row"` // migrate.NASUser or migrate.NASShare (password masked)
	Action string `json:"action"`
	Note   string `json:"note,omitempty"`
}

// nasPlan is the dry-run answer and the summary of an apply.
type nasPlan struct {
	Kind     string       `json:"kind"`
	Rows     []nasPlanRow `json:"rows"`
	Warnings []string     `json:"warnings,omitempty"`
	Created  int          `json:"created"`
	Skipped  int          `json:"skipped"`
	Errors   int          `json:"errors"`
}

// validateNASUsers checks every row against the current state. It returns the
// plan; rows with action "create" are safe to apply.
func (s *Server) validateNASUsers(rows []migrate.NASUser) *nasPlan {
	p := &nasPlan{Kind: "users", Rows: []nasPlanRow{}}
	for _, u := range rows {
		row := nasPlanRow{Row: u}
		if u.Password != "" {
			masked := u
			masked.Password = "********"
			row.Row = masked
		}
		switch {
		case u.Username == "":
			row.Action, row.Note = "error", "empty user name"
		default:
			if err := accounts.ValidName(u.Username); err != nil {
				row.Action, row.Note = "error", err.Error()
			} else if s.storeUser(u.Username) || accounts.LinuxUserExists(u.Username) {
				row.Action, row.Note = "skip", "already exists"
			} else if u.Password == "" {
				row.Action, row.Note = "create", "no password in the CSV: a random one will be set (reset it after the import)"
			} else if err := s.passwordAllowed(u.Username, u.Password); err != nil {
				row.Action, row.Note = "error", "password: "+err.Error()
			} else {
				row.Action = "create"
			}
		}
		for _, g := range u.Groups {
			if err := accounts.ValidMemberGroup(g); err != nil {
				row.Action, row.Note = "error", "group "+g+": "+err.Error()
				break
			}
			if _, err := user.LookupGroup(g); err != nil {
				row.Note = strings.TrimSpace(row.Note + "; group " + g + " will be created")
			}
		}
		p.Rows = append(p.Rows, row)
		switch row.Action {
		case "create":
			p.Created++
		case "skip":
			p.Skipped++
		default:
			p.Errors++
		}
	}
	return p
}

func (s *Server) storeUser(name string) bool {
	var exists bool
	s.store.Read(func(st *store.State) { exists = st.User(name) != nil })
	return exists
}

// nasDefaultVolume returns the first mounted volume (or ZFS pool), where
// the imported shares go when the administrator did not choose one ("" when
// the NAS has none yet). A variable for tests.
var nasDefaultVolume = func(s *Server) string {
	var vols []string
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			vols = append(vols, v.MountPoint)
		}
	})
	for _, v := range vols {
		if storage.IsMountpoint(v) {
			return v
		}
	}
	if pools, _ := storage.ListZPools(false); len(pools) > 0 {
		return storage.MountRoot + "/" + pools[0].Name
	}
	return ""
}

// nasVolume checks the volume chosen for the import (a mounted volume or
// dataset under /srv/strata), or picks the default one.
func (s *Server) nasVolume(v string) (string, error) {
	if v == "" {
		if v = nasDefaultVolume(s); v == "" {
			return "", badRequest("there is no storage volume yet: create one in Storage before importing shared folders")
		}
		return v, nil
	}
	clean, err := shares.ValidatePath(v)
	if err != nil || !strings.HasPrefix(clean, storage.MountRoot+"/") || !pathOnVolumeFn(s, clean) {
		return "", badRequest("choose a mounted volume for the shared folders")
	}
	return clean, nil
}

// validateNASShares checks every row: name, path (a DSM/TrueNAS path is
// mapped to <volume>/<name>), conflicts and ACL (unknown users/groups are
// dropped with a note). volume is the folder (a mounted volume) the shares
// whose path means nothing here are created in.
func (s *Server) validateNASShares(rows []migrate.NASShare, volume string) *nasPlan {
	p := &nasPlan{Kind: "shares", Rows: []nasPlanRow{}}
	for _, sh := range rows {
		row := nasPlanRow{Row: sh}
		v := sh // the row may be adjusted (path mapped, ACL filtered)
		switch {
		case sh.Name == "":
			row.Action, row.Note = "error", "empty share name"
		default:
			switch {
			case !shareNameRe.MatchString(sh.Name):
				row.Action, row.Note = "error", shareNameRule
			case reservedShares[strings.ToLower(sh.Name)]:
				row.Action, row.Note = "error", "reserved name"
			default:
				v.Path = sh.Path
				if v.Path == "" {
					v.Path = volume + "/" + sh.Name
				} else if clean, err := shares.ValidatePath(v.Path); err != nil || !strings.HasPrefix(clean, "/srv/strata/") {
					// A DSM/TrueNAS path (/volume1/..., /mnt/pool/...) means
					// nothing here: the share is created in the chosen volume
					// with its name (before 0.18.7: directly under
					// /srv/strata, outside every volume, so always refused).
					v.Path = volume + "/" + sh.Name
					row.Note = "path " + sh.Path + " is not on this NAS: mapped to " + v.Path
				} else {
					v.Path = clean
				}
				if _, err := shares.ValidatePath(v.Path); err != nil {
					row.Action, row.Note = "error", err.Error()
					break
				}
				if !pathOnVolumeFn(s, v.Path) {
					row.Action, row.Note = "error", "the path is not inside a mounted volume"
					break
				}
				var conflict error
				s.store.Read(func(st *store.State) { conflict = shareSaveConflict(st, "", v.Name, true) })
				if conflict != nil {
					row.Action, row.Note = "skip", "a share with this name already exists"
					break
				}
				// ACL: keep only well-formed, existing users/groups and valid
				// rights. The name format is checked exactly like saveShare
				// (validPerms), because these names are written into smb.conf.
				acl := map[string]string{}
				for who, perm := range sh.ACL {
					if perm != "rw" && perm != "ro" && perm != "none" {
						row.Note += "; right " + perm + " for " + who + " not understood"
						continue
					}
					if !localNameRe.MatchString(who) && !domainNameRe.MatchString(who) {
						row.Note += "; right for " + who + " has an invalid name, dropped"
						continue
					}
					if strings.HasPrefix(who, "@") {
						if _, err := user.LookupGroup(strings.TrimPrefix(who, "@")); err != nil {
							row.Note += "; group " + who + " does not exist, dropped"
							continue
						}
					} else if !s.storeUser(who) && !accounts.LinuxUserExists(who) {
						row.Note += "; user " + who + " does not exist, dropped"
						continue
					}
					acl[who] = perm
				}
				if len(acl) == 0 && len(sh.ACL) > 0 {
					row.Note += "; no valid right left"
				}
				if len(acl) == 0 {
					row.Note += "; no permissions: only administrators will have access"
				}
				v.ACL = acl
				row.Row = v
				row.Action = "create"
			}
		}
		row.Note = strings.TrimSpace(strings.TrimPrefix(row.Note, "; "))
		p.Rows = append(p.Rows, row)
		switch row.Action {
		case "create":
			p.Created++
		case "skip":
			p.Skipped++
		default:
			p.Errors++
		}
	}
	return p
}

// createNASUser creates one account (system + StrataOS). It re-checks the
// existence now: the plan was validated when the request arrived, and the
// account may have been created in between. Returns false when skipped.
func (s *Server) createNASUser(logf func(string, ...any), u migrate.NASUser) (bool, error) {
	if s.storeUser(u.Username) || accounts.LinuxUserExists(u.Username) {
		logf("%s: skipped", u.Username)
		return false, nil
	}
	pass := u.Password
	if pass == "" {
		pass = randHex(16) // 32 hex chars, meets the password policy
	}
	if err := accounts.Create(u.Username, u.FullName, pass, u.Groups, false); err != nil {
		logf("%s: %v", u.Username, err)
		return false, fmt.Errorf("user %s: %w", u.Username, err)
	}
	hash, err := hashPassword(pass)
	if err != nil {
		return false, fmt.Errorf("user %s: %w", u.Username, err)
	}
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: u.Username, FullName: u.FullName, Email: u.Email, Role: "user", PasswordHash: hash, Disabled: u.Disabled, CreatedAt: time.Now(), PasswordChanged: time.Now()})
		return nil
	})
	if u.Disabled {
		logf("user %s created (disabled)", u.Username)
	} else {
		logf("user %s created", u.Username)
	}
	return true, nil
}

// applyNASUsers creates the accounts (system + StrataOS) in the job.
func (s *Server) applyNASUsers(j *jobs.Job, rows []migrate.NASUser) error {
	// Groups first, so useradd can add the users to them.
	for _, u := range rows {
		for _, g := range u.Groups {
			if _, err := user.LookupGroup(g); err != nil {
				if err := accounts.CreateGroup(g); err != nil {
					j.Logf("group %s: %v", g, err)
					return fmt.Errorf("group %s: %w", g, err)
				}
				j.Logf("group %s created", g)
			}
		}
	}
	for _, u := range rows {
		if _, err := s.createNASUser(j.Logf, u); err != nil {
			return err
		}
	}
	return s.applyFileServices()
}

// createNASShare creates one share (folder + store entry). The conflict is
// re-checked now (it may have been created since the plan was validated), and
// the rights get the same format check as the share save path (these names
// are written into smb.conf). Returns false when skipped.
func (s *Server) createNASShare(logf func(string, ...any), sh migrate.NASShare) (bool, error) {
	var conflict error
	s.store.Read(func(st *store.State) { conflict = shareSaveConflict(st, "", sh.Name, true) })
	if conflict != nil {
		logf("%s: skipped", sh.Name)
		return false, nil
	}
	st := store.Share{
		Name:        sh.Name,
		Path:        sh.Path,
		Description: sh.Description,
		SMB:         true,
		Browseable:  true,
		RecycleBin:  true,
		Permissions: sh.ACL,
	}
	if st.Permissions == nil {
		st.Permissions = map[string]string{}
	}
	if err := validPerms(st.Permissions); err != nil {
		logf("share %s: %v", sh.Name, err)
		return false, nil
	}
	if err := shares.Prepare(&st); err != nil {
		logf("share %s: %v", sh.Name, err)
		return false, fmt.Errorf("share %s: %w", sh.Name, err)
	}
	_ = s.store.Update(func(s2 *store.State) error {
		s2.Shares = append(s2.Shares, &st)
		return nil
	})
	logf("share %s created at %s", sh.Name, sh.Path)
	return true, nil
}

// applyNASShares creates the folders and stores the shares, then publishes.
func (s *Server) applyNASShares(j *jobs.Job, rows []migrate.NASShare) error {
	for _, sh := range rows {
		if _, err := s.createNASShare(j.Logf, sh); err != nil {
			return err
		}
	}
	return s.applyShares()
}

func (s *Server) migrateNASRoutes() {
	// Parse a CSV export: preview + warnings, nothing is written (dry run).
	s.admin("POST /api/migrate/nas/parse", func(r *http.Request) (any, error) {
		var req struct {
			Kind string `json:"kind"` // users | shares
			CSV  string `json:"csv"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.CSV) > nasCSVMax {
			return nil, badRequest("CSV too large (4 MiB max)")
		}
		switch req.Kind {
		case "users":
			rows, warnings, err := migrate.ParseUsersCSV(strings.NewReader(req.CSV))
			if err != nil {
				return nil, badRequest(err.Error())
			}
			for i := range rows {
				if rows[i].Password != "" {
					rows[i].Password = "********"
				}
			}
			return map[string]any{"kind": "users", "rows": rows, "warnings": warnings}, nil
		case "shares":
			rows, warnings, err := migrate.ParseSharesCSV(strings.NewReader(req.CSV))
			if err != nil {
				return nil, badRequest(err.Error())
			}
			return map[string]any{"kind": "shares", "rows": rows, "warnings": warnings}, nil
		}
		return nil, badRequest("kind must be users or shares")
	})

	// Validate the CSV against the current state (dryRun) or create the rows
	// in a job. The CSV is parsed again here: the parse answer masks the
	// passwords, so the apply always works from the original file and the
	// plaintext never leaves the request. "only" restricts the import to the
	// given user/share names.
	s.admin("POST /api/migrate/nas/apply", func(r *http.Request) (any, error) {
		var req struct {
			Kind   string   `json:"kind"`
			DryRun bool     `json:"dryRun"`
			CSV    string   `json:"csv"`
			Only   []string `json:"only,omitempty"`
			Volume string   `json:"volume,omitempty"` // shares: where they are created
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.CSV) > nasCSVMax {
			return nil, badRequest("CSV too large (4 MiB max)")
		}
		if len(req.Only) > 10000 {
			return nil, badRequest("too many names in only")
		}
		only := map[string]bool{}
		for _, n := range req.Only {
			only[n] = true
		}
		user := userOf(r)
		switch req.Kind {
		case "users":
			rows, warnings, err := migrate.ParseUsersCSV(strings.NewReader(req.CSV))
			if err != nil {
				return nil, badRequest(err.Error())
			}
			if len(only) > 0 {
				kept := rows[:0]
				for _, u := range rows {
					if only[u.Username] {
						kept = append(kept, u)
					}
				}
				rows = kept
			}
			if len(rows) == 0 || len(rows) > 10000 {
				return nil, badRequest("between 1 and 10000 rows")
			}
			plan := s.validateNASUsers(rows)
			plan.Warnings = append(plan.Warnings, warnings...)
			if req.DryRun {
				return plan, nil
			}
			var todo []migrate.NASUser
			for i, pr := range plan.Rows {
				if pr.Action == "create" {
					todo = append(todo, rows[i]) // real password, never the mask
				}
			}
			if len(todo) == 0 {
				return plan, nil
			}
			s.audit(r, "migrate", fmt.Sprintf("DSM/TrueNAS import: %d user(s) requested", len(todo)))
			j := s.jobs.Start("migrate", fmt.Sprintf("Import of %d user(s) (DSM/TrueNAS)", len(todo)), user, func(ctx context.Context, j *jobs.Job) error {
				return s.applyNASUsers(j, todo)
			})
			return map[string]any{"plan": plan, "job": j}, nil
		case "shares":
			rows, warnings, err := migrate.ParseSharesCSV(strings.NewReader(req.CSV))
			if err != nil {
				return nil, badRequest(err.Error())
			}
			if len(only) > 0 {
				kept := rows[:0]
				for _, sh := range rows {
					if only[sh.Name] {
						kept = append(kept, sh)
					}
				}
				rows = kept
			}
			if len(rows) == 0 || len(rows) > 10000 {
				return nil, badRequest("between 1 and 10000 rows")
			}
			volume, err := s.nasVolume(req.Volume)
			if err != nil {
				return nil, err
			}
			plan := s.validateNASShares(rows, volume)
			plan.Warnings = append(plan.Warnings, warnings...)
			if req.DryRun {
				return plan, nil
			}
			var todo []migrate.NASShare
			for _, pr := range plan.Rows {
				if pr.Action == "create" {
					if v, ok := pr.Row.(migrate.NASShare); ok {
						todo = append(todo, v) // mapped path, filtered ACL
					}
				}
			}
			if len(todo) == 0 {
				return plan, nil
			}
			s.audit(r, "migrate", fmt.Sprintf("DSM/TrueNAS import: %d share(s) requested", len(todo)))
			j := s.jobs.Start("migrate", fmt.Sprintf("Import of %d share(s) (DSM/TrueNAS)", len(todo)), user, func(ctx context.Context, j *jobs.Job) error {
				return s.applyNASShares(j, todo)
			})
			return map[string]any{"plan": plan, "job": j}, nil
		}
		return nil, badRequest("kind must be users or shares")
	})
}
