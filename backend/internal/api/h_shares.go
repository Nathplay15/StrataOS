package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"strataos/internal/crypt"
	"strataos/internal/shares"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// shareNameRe: letters of any language ("Vidéos", "Fotos de família"),
// digits, spaces, _ - and .; the client checks the same rule (lib/shares.ts).
var shareNameRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} _\-.]{0,62}$`)

const shareNameRule = "Invalid name: up to 63 letters, digits, spaces, dots, - or _, starting with a letter or a digit (global, homes and printers are reserved)."

var reservedShares = map[string]bool{"global": true, "homes": true, "printers": true, "print$": true, "ipc$": true}

// applyShares regenerates Samba and NFS configuration; errors are logged.
// migrateCipherDirs renames the encrypted folders of the shares created
// before the collision-free name encoding (only when the old folder is there and
// the new one is not), so that "a/b" and "a__b" can no longer share one.
func (s *Server) migrateCipherDirs() {
	s.migrateCipherDirsWith(storage.MountOf, func(name, old, newd string) error {
		return s.store.Update(func(st *store.State) error {
			sh := st.Share(name)
			if sh == nil || sh.CipherDir != old {
				return errors.New("share changed during cipher folder migration")
			}
			sh.CipherDir = newd
			return nil
		})
	})
}

// migrateCipherDirsWith is migrateCipherDirs with the volume lookup and the
// store update injected, so tests can run it on a temporary volume and
// simulate a store failure.
func (s *Server) migrateCipherDirsWith(mountOf func(string) string, update func(name, old, newd string) error) {
	type mig struct{ name, old, new string }
	var todo []mig
	s.store.Read(func(st *store.State) {
		// A real legacy collision ("a/b" and "a__b" on one volume) leaves
		// two shares referencing the same old folder. Renaming it for one
		// would steal the other's data: refuse and let the admin resolve
		// the conflict by hand.
		refs := map[string][]string{}
		for _, sh := range st.Shares {
			if sh.Encrypted && sh.CipherDir != "" {
				refs[sh.CipherDir] = append(refs[sh.CipherDir], sh.Name)
			}
		}
		for _, sh := range st.Shares {
			if !sh.Encrypted || sh.CipherDir == "" {
				continue
			}
			vol := mountOf(sh.Path)
			newd, err := crypt.CipherDir(vol, sh.Path)
			if err != nil || newd == sh.CipherDir {
				continue
			}
			old, err := crypt.LegacyCipherDir(vol, sh.Path)
			if err != nil || old == "" || old != sh.CipherDir {
				continue
			}
			if others := refs[old]; len(others) > 1 {
				slog.Warn("cipher folder migration skipped: the old folder is shared by several shares, resolve the collision manually",
					"share", sh.Name, "dir", old, "shares", strings.Join(others, ", "))
				continue
			}
			if others := refs[newd]; len(others) > 0 {
				slog.Warn("cipher folder migration skipped: the new folder is already used by another share",
					"share", sh.Name, "dir", newd, "shares", strings.Join(others, ", "))
				continue
			}
			if crypt.Mounted(sh.Path) {
				// Unlocked: gocryptfs holds the old folder open. The
				// migration runs again on a later applyShares once locked.
				continue
			}
			if _, err := os.Lstat(filepath.Join(old, "gocryptfs.conf")); err != nil {
				continue
			}
			if _, err := os.Lstat(filepath.Join(newd, "gocryptfs.conf")); err == nil {
				continue
			}
			todo = append(todo, mig{sh.Name, old, newd})
		}
	})
	for _, m := range todo {
		if err := os.Rename(m.old, m.new); err != nil {
			slog.Warn("cipher folder migration", "share", m.name, "err", err)
			continue
		}
		err := update(m.name, m.old, m.new)
		if err != nil {
			// Roll the folder back so the store keeps pointing at real
			// data and a later applyShares can retry the migration.
			if rbErr := os.Rename(m.new, m.old); rbErr != nil {
				slog.Error("cipher folder migration: store update failed and rollback failed, the encrypted data is at the new path but the share still points at the old one",
					"share", m.name, "old", m.old, "new", m.new, "err", err, "rollbackErr", rbErr)
			} else {
				slog.Warn("cipher folder migration rolled back", "share", m.name, "err", err)
			}
			continue
		}
		slog.Info("encrypted folder renamed to the collision-free encoding", "share", m.name, "dir", m.new)
	}
}

func (s *Server) applyShares() error {
	var err error
	passive := s.haPassive()
	if !passive {
		// A passive HA secondary must not rename encrypted folders or
		// update its local store: the primary owns the shares.
		s.migrateCipherDirs()
	}
	s.store.Read(func(st *store.State) {
		if passive {
			// High availability: the other NAS holds the shared address and
			// serves the shares; publish none here (the data is replicated).
			cp := *st
			cp.Shares = nil
			err = shares.Apply(&cp)
			return
		}
		if off := sharesOffline(st); len(off) > 0 {
			// Shares of a USB disk unplugged or being ejected (h_eject.go).
			cp := *st
			cp.Shares = slices.DeleteFunc(slices.Clone(st.Shares), func(sh *store.Share) bool { return off[sh.Name] })
			err = shares.Apply(&cp)
			return
		}
		err = shares.Apply(st)
	})
	s.s3Changed() // bucket rights follow the share permissions
	var skipped shares.SkippedError
	if errors.As(err, &skipped) {
		// The configuration was applied without these shares: report, don't fail.
		slog.Warn("apply shares", "skipped", err)
		s.store.Log("warning", "shares", "", "Shares not published: "+err.Error())
		return nil
	}
	if err != nil {
		slog.Error("apply shares", "err", err)
		s.store.Log("error", "shares", "", "Applying the share configuration failed: "+err.Error())
	}
	return err
}

// reprepareShare re-applies the POSIX permissions of a share after its
// read-only state changed (freeze, unfreeze, quota): applyShares only
// rewrites the Samba/NFS configuration, so without this the guest "other"
// entry would stay writable until the next restart. When the share just
// became read-only the existing tree is stripped of other-write too.
func (s *Server) reprepareShare(name string) {
	var sh *store.Share
	s.store.Read(func(st *store.State) {
		if p := st.Share(name); p != nil {
			cp := *p
			sh = &cp
		}
	})
	if sh == nil || !s.pathOnVolume(sh.Path) {
		return
	}
	if sh.Encrypted && !crypt.Mounted(sh.Path) {
		return // locked: leave the mount point alone
	}
	// Log the stored name, stripped of line breaks: the caller-supplied
	// name is untrusted and must not forge log entries.
	share := strings.ReplaceAll(strings.ReplaceAll(sh.Name, "\r", ""), "\n", "")
	if err := shares.Prepare(sh); err != nil {
		slog.Warn("re-prepare share", "share", share, "err", err)
		return
	}
	if sh.ReadOnly() {
		if err := shares.RemoveOtherWrite(sh.Path); err != nil {
			slog.Warn("strip other-write from read-only share", "share", share, "err", err)
		}
	}
}

var (
	localNameRe = regexp.MustCompile(`^@?[a-z_][a-z0-9_-]{0,31}$`)
	// DOMAIN\user or @DOMAIN\group (Active Directory names may contain spaces).
	domainNameRe = regexp.MustCompile(`^@?[A-Za-z0-9][A-Za-z0-9._-]{0,14}\\[^\\/:*?"<>|,@\x00-\x1f]{1,64}$`)
)

func validPerms(p map[string]string) error {
	for who, perm := range p {
		if perm != "rw" && perm != "ro" && perm != "none" {
			return badRequest("invalid permission for " + who)
		}
		if !localNameRe.MatchString(who) && !domainNameRe.MatchString(who) {
			return badRequest("invalid user or group " + who)
		}
	}
	return nil
}

func (s *Server) shareRoutes() {
	s.user("GET /api/shares", func(r *http.Request) (any, error) {
		var out []store.Share
		admin := isAdmin(r)
		me := userOf(r)
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				if admin || sh.Guest || sh.Permissions[me] == "rw" || sh.Permissions[me] == "ro" {
					out = append(out, *sh)
				}
			}
		})
		for i := range out {
			out[i].Locked = out[i].Encrypted && !crypt.Mounted(out[i].Path)
			if !admin {
				out[i].CipherDir = ""
			}
		}
		if out == nil {
			out = []store.Share{}
		}
		return out, nil
	})

	save := func(r *http.Request, create bool) (any, error) {
		var body struct {
			store.Share
			Passphrase string `json:"passphrase"`
			// Apply, ApplyPassword: what the rights do inside the folder
			// (h_perms_sub.go, shareApply).
			Apply         string `json:"apply"`
			ApplyPassword string `json:"applyPassword"`
		}
		if err := decode(r, &body); err != nil {
			return nil, err
		}
		from := ""
		if !create {
			from = r.PathValue("name")
		}
		return s.shareApply(r, body.Apply, body.ApplyPassword, from, body.Share, func() (any, error) {
			return s.saveShare(r, body.Share, body.Passphrase, create, from)
		})
	}
	s.admin("POST /api/shares", func(r *http.Request) (any, error) { return save(r, true) })
	s.admin("PUT /api/shares/{name}", func(r *http.Request) (any, error) { return save(r, false) })

	s.admin("DELETE /api/shares/{name}", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		var media mediaChange
		err := s.store.Update(func(st *store.State) error {
			sh := st.Share(name)
			if sh == nil {
				return notFound("share not found")
			}
			if sh.Encrypted {
				_ = crypt.Lock(sh.Path) // the encrypted data is kept in its hidden folder
			}
			st.Shares = slices.DeleteFunc(st.Shares, func(x *store.Share) bool { return x.Name == name })
			media.dlna, media.music = st.Media.FollowShare(name, "")
			st.MusicApp.FollowShare(name, "")
			media.deleted = name
			return nil
		})
		if err != nil {
			return nil, err
		}
		s.audit(r, "shares", "Deleted share "+name+" (files kept)")
		err = s.applyShares()
		s.mediaFollowShares(media, userOf(r))
		return nil, err
	})

	// Encrypted shares: unlock with the passphrase or the recovery key, lock.
	s.admin("POST /api/shares/{name}/unlock", func(r *http.Request) (any, error) {
		var req struct {
			Passphrase  string `json:"passphrase"`
			RecoveryKey string `json:"recoveryKey"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		var sh store.Share
		s.store.Read(func(st *store.State) {
			if p := st.Share(r.PathValue("name")); p != nil {
				sh = *p
			}
		})
		if !sh.Encrypted {
			return nil, notFound("encrypted share not found")
		}
		ip := clientIP(r)
		if !s.limiter.attempt(limitKey("share-unlock", ip, sh.Name)) {
			return nil, &Error{Status: http.StatusTooManyRequests, Msg: "too many attempts, try again later"}
		}
		secret, recovery := req.Passphrase, false
		if req.RecoveryKey != "" {
			secret, recovery = req.RecoveryKey, true
		}
		if err := crypt.Unlock(sh.CipherDir, sh.Path, secret, recovery); err != nil {
			s.audit(r, "shares", "Failed to unlock encrypted share "+sh.Name)
			return nil, badErr(err)
		}
		s.limiter.reset(limitKey("share-unlock", ip, sh.Name))
		s.audit(r, "shares", "Unlocked encrypted share "+sh.Name)
		return nil, s.applyShares()
	})
	s.admin("POST /api/shares/{name}/lock", func(r *http.Request) (any, error) {
		var sh store.Share
		s.store.Read(func(st *store.State) {
			if p := st.Share(r.PathValue("name")); p != nil {
				sh = *p
			}
		})
		if !sh.Encrypted {
			return nil, notFound("encrypted share not found")
		}
		// Close the network sessions on the share, then unmount the clear view.
		_, _ = sys.Run("smbcontrol", "smbd", "close-share", sh.Name)
		if err := crypt.Lock(sh.Path); err != nil {
			return nil, badErr(err)
		}
		s.audit(r, "shares", "Locked encrypted share "+sh.Name)
		return nil, s.applyShares()
	})

	s.admin("GET /api/shares/sessions", func(r *http.Request) (any, error) { return shares.SMBSessions(), nil })
}

// shareConflict checks that a new share name is free, or that an updated share exists.
func shareConflict(st *store.State, name string, create bool) error {
	if !create {
		if st.Share(name) == nil {
			return notFound("share not found")
		}
		return nil
	}
	for _, sh := range st.Shares {
		if strings.EqualFold(sh.Name, name) {
			return badRequest("a share with this name already exists")
		}
	}
	return nil
}

// cipherConflict refuses two encrypted shares whose encrypted folders would
// be the same (the name encoding is injective, but a folder made by an older
// version or by hand may collide).
func cipherConflict(st *store.State, except string, dataPath string) error {
	if dataPath == "" {
		return nil
	}
	for _, sh := range st.Shares {
		if sh.Name == except || !sh.Encrypted {
			continue
		}
		if sh.DataPath() == dataPath {
			return badRequest("the encrypted folder of this share is already used by " + sh.Name)
		}
	}
	return nil
}

// shareSaveConflict checks a save: a new name must be free; an updated share
// (from) must exist, and a new name for it must be free.
func shareSaveConflict(st *store.State, from, name string, create bool) error {
	if create {
		return shareConflict(st, name, true)
	}
	if err := shareConflict(st, from, false); err != nil {
		return err
	}
	for _, sh := range st.Shares {
		if sh.Name != from && strings.EqualFold(sh.Name, name) {
			return badRequest("a share with this name already exists")
		}
	}
	return nil
}

// pathOnVolume reports whether p is inside a mounted volume or ZFS dataset.
func (s *Server) pathOnVolume(p string) bool {
	var ok bool
	s.store.Read(func(st *store.State) {
		for _, v := range st.Volumes {
			if (p == v.MountPoint || strings.HasPrefix(p, v.MountPoint+"/")) && storage.IsMountpoint(v.MountPoint) {
				ok = true
			}
		}
	})
	if ok {
		return true
	}
	if pools, _ := storage.ListZPools(false); pools != nil {
		for _, pl := range pools {
			mp := storage.MountRoot + "/" + pl.Name
			if p == mp || strings.HasPrefix(p, mp+"/") {
				return true
			}
		}
	}
	return false
}

// reapplySharePermissions re-runs share preparation at startup so permission fixes
// shipped by an upgrade reach existing shares. Shares whose volume is not mounted
// are skipped: creating their folder would write to the system disk instead.
func (s *Server) reapplySharePermissions() {
	var list []store.Share
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			list = append(list, *sh)
		}
	})
	for _, sh := range list {
		if !s.pathOnVolume(sh.Path) {
			continue
		}
		if err := shares.Prepare(&sh); err != nil {
			s.store.Log("warning", "shares", "", "Share "+sh.Name+": "+err.Error())
		}
	}
}

// lockedShareIn returns the name of a locked encrypted share holding one of
// the paths ("" when none).
func (s *Server) lockedShareIn(paths []string) string {
	var enc []store.Share
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.Encrypted {
				enc = append(enc, *sh)
			}
		}
	})
	for _, sh := range enc {
		for _, p := range paths {
			p = filepath.Clean(p)
			if (p == sh.Path || strings.HasPrefix(p, sh.Path+"/") || strings.HasPrefix(sh.Path, p+"/")) && !crypt.Mounted(sh.Path) {
				return sh.Name
			}
		}
	}
	return ""
}

// lockedSharesNotice reminds, after a start, which encrypted shares wait for
// their passphrase (they are not published until then).
func (s *Server) lockedSharesNotice() {
	time.Sleep(30 * time.Second)
	var names []string
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.Encrypted && !crypt.Mounted(sh.Path) {
				names = append(names, sh.Name)
			}
		}
	})
	if len(names) > 0 {
		msg := "Encrypted folders to unlock: " + strings.Join(names, ", ")
		s.store.Log("warning", "shares", "", msg)
		s.notify("warning", "Encrypted folders locked", msg)
	}
}

// saveShare creates a share (create) or updates the share named from, with
// every check of the shares page (POST /api/shares, PUT /api/shares/{name},
// and the private folder of a computer's backup).
func (s *Server) saveShare(r *http.Request, req store.Share, passphrase string, create bool, from string) (any, error) {
	req.Locked = false
	req.Name = strings.TrimSpace(req.Name)
	// An update may rename the share: from is its current name.
	if !create && req.Name == "" {
		req.Name = from
	}
	if !shareNameRe.MatchString(req.Name) || reservedShares[strings.ToLower(req.Name)] {
		return nil, badRequest(shareNameRule)
	}
	p, err := shares.ValidatePath(req.Path)
	if err != nil {
		return nil, badErr(err)
	}
	req.Path = p
	if !s.pathOnVolume(p) {
		return nil, badRequest("the share path must be inside a mounted volume")
	}
	if req.Permissions == nil {
		req.Permissions = map[string]string{}
	}
	if req.QuotaGB < 0 || req.QuotaGB > 1e6 {
		return nil, badRequest("invalid quota")
	}
	req.QuotaFull, req.Used, req.Frozen = false, 0, false
	if err := validPerms(req.Permissions); err != nil {
		return nil, err
	}
	if err := shares.ValidateNFS(req.NFSClients, req.NFSOptions); err != nil {
		return nil, badErr(err)
	}
	// Prepare (which refuses symlinked paths) must succeed before the share is
	// stored: a share saved despite an error would be published to Samba/NFS by
	// the next applyShares.
	var conflict error
	var existing store.Share
	s.store.Read(func(st *store.State) {
		conflict = shareSaveConflict(st, from, req.Name, create)
		if e := st.Share(from); e != nil {
			existing = *e
		}
	})
	if conflict != nil {
		return nil, conflict
	}
	if !create {
		// Encryption is chosen when the share is created.
		req.Encrypted, req.CipherDir = existing.Encrypted, existing.CipherDir
		if req.Encrypted && req.Path != existing.Path {
			return nil, badRequest("the folder of an encrypted share cannot be moved")
		}
	}
	if req.Encrypted && req.NFS {
		return nil, badRequest("encrypted shares cannot be exported over NFS")
	}
	recovery := ""
	if create && req.Encrypted {
		if !crypt.Installed() {
			return nil, badRequest("gocryptfs is not installed")
		}
		if ents, err := os.ReadDir(req.Path); err == nil && len(ents) > 0 {
			return nil, badRequest("an encrypted share needs a new or empty folder")
		}
		vol := storage.MountOf(req.Path)
		cipher, err := crypt.CipherDir(vol, req.Path)
		if err != nil {
			return nil, badErr(err)
		}
		// The cipher folder must be one entry of the volume's hidden
		// folder, never a path the request can steer elsewhere.
		cipherRoot := filepath.Join(vol, crypt.Dir)
		conf := filepath.Join(cipher, "gocryptfs.conf")
		if vol == "" || filepath.Dir(cipher) != cipherRoot || !strings.HasPrefix(conf, cipherRoot+"/") {
			return nil, badRequest("the share must be inside a volume")
		}
		s.store.Read(func(st *store.State) {
			if err == nil {
				err = cipherConflict(st, "", cipher)
			}
		})
		if err != nil {
			return nil, err
		}
		if _, err := os.Lstat(conf); err == nil {
			return nil, badRequest("an encrypted folder already exists at " + cipher + ": it may hold the data of a deleted share; move or delete that folder first if you do not need it")
		}
		if recovery, err = crypt.Init(cipher, passphrase); err != nil {
			return nil, badErr(err)
		}
		if err := crypt.Unlock(cipher, req.Path, passphrase, false); err != nil {
			_ = os.RemoveAll(cipher)
			return nil, err
		}
		req.CipherDir = cipher
	}
	if req.Encrypted && !crypt.Mounted(req.Path) && !create {
		// Locked: settings are saved, the folder is left alone.
	} else if err := shares.Prepare(&req); err != nil {
		if create && req.Encrypted {
			_ = crypt.Lock(req.Path)
			_ = os.RemoveAll(req.CipherDir)
		}
		return nil, badErr(err)
	}
	var media mediaChange
	err = s.store.Update(func(st *store.State) error {
		if err := shareSaveConflict(st, from, req.Name, create); err != nil {
			return err
		}
		existing := st.Share(from)
		if create {
			req.CreatedAt = time.Now()
			c := req
			st.Shares = append(st.Shares, &c)
			return nil
		}
		req.CreatedAt = existing.CreatedAt
		// Measured by StrataOS, not by the form.
		req.Used, req.UsedAt, req.Frozen = existing.Used, existing.UsedAt, existing.Frozen
		req.QuotaFull = existing.QuotaFull && req.QuotaBlock && req.QuotaGB > 0 && float64(existing.Used) >= req.QuotaGB*1e9
		// The media servers read the share by name and use its path.
		if from != req.Name {
			media.dlna, media.music = st.Media.FollowShare(from, req.Name)
			st.MusicApp.FollowShare(from, req.Name)
		} else if existing.Path != req.Path {
			media.dlna, media.music = st.Media.UsesShare(from)
		}
		*existing = req
		return nil
	})
	if err != nil {
		return nil, err
	}
	if from != "" && from != req.Name {
		// Clients connected to the old name lose it with the new configuration.
		_, _ = sys.Run("smbcontrol", "smbd", "close-share", from)
	}
	if err := s.applyShares(); err != nil {
		return nil, err
	}
	s.mediaFollowShares(media, userOf(r))
	if req.QuotaGB > 0 || req.QuotaFull {
		go s.checkShareQuotas()
	}
	switch {
	case create:
		s.audit(r, "shares", "Created share "+req.Name)
	case from != req.Name:
		s.audit(r, "shares", "Renamed share "+from+" to "+req.Name)
	default:
		s.audit(r, "shares", "Updated share "+req.Name)
	}
	if recovery != "" {
		return map[string]any{"share": req, "recoveryKey": recovery}, nil
	}
	return req, nil
}
