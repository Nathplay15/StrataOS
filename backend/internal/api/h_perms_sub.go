package api

// Rights inside a folder (0.24): applying a folder's rights to its
// subfolders and files (Merge / Overwrite / None), the same rights seen by
// the web interface and WebDAV as by SMB and SFTP, and the permission
// viewer of Users and groups.
//
// The model is the POSIX ACL of every file and folder (shares.Prepare sets
// the share root, acl.ApplyTree the rest). SMB (smbd acts as the user),
// SFTP and FTP (the user's own process) get them from the kernel. The web
// interface and WebDAV read the shares as root, so locateRights narrows the
// share right with aclNarrow: an entry naming the person or one of their
// groups (or the person owning the item) on a folder below the share root
// decides like the kernel would.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"strataos/internal/accounts"
	"strataos/internal/acl"
	"strataos/internal/crypt"
	"strataos/internal/jobs"
	"strataos/internal/storage"
	"strataos/internal/store"
	"strataos/internal/sys"
)

// ---- the account's ids, for the ACL checks of the web interface ----

type aclIdent struct {
	uid  uint32
	gids []uint32
	ok   bool
	at   time.Time
}

var aclIdents sync.Map // account -> aclIdent

const aclIdentTTL = 30 * time.Second

// aclIdentity returns the uid and every gid of an account (cached a few
// seconds: it is asked on every file request). ok is false for an account
// the system does not know (no POSIX identity: the share right alone
// applies, as nothing on disk can name it).
func aclIdentity(me string) (uint32, []uint32, bool) {
	if v, ok := aclIdents.Load(me); ok {
		if id := v.(aclIdent); time.Since(id.at) < aclIdentTTL {
			return id.uid, id.gids, id.ok
		}
	}
	id := aclIdent{at: time.Now()}
	var gidStrs []string
	if u, err := user.Lookup(me); err == nil {
		if n, err := strconv.ParseUint(u.Uid, 10, 32); err == nil {
			id.uid, id.ok = uint32(n), true
			gidStrs, _ = u.GroupIds()
			gidStrs = append(gidStrs, u.Gid)
		}
	} else if !strings.HasPrefix(me, "-") && me != "" {
		// Directory accounts (winbind, sssd): NSS through id(1).
		if uid, gid, err := accounts.LookupIDs(me); err == nil {
			id.uid, id.ok = uint32(uid), true
			gidStrs = append(gidStrs, strconv.Itoa(gid))
			if out, err := sys.Run("id", "-G", "--", me); err == nil {
				gidStrs = append(gidStrs, strings.Fields(out)...)
			}
		}
	}
	for _, g := range gidStrs {
		if n, err := strconv.ParseUint(g, 10, 32); err == nil {
			id.gids = append(id.gids, uint32(n))
		}
	}
	aclIdents.Store(me, id)
	return id.uid, id.gids, id.ok
}

// pathACL reads the access ACL of p without following a final symlink
// (from its mode when it has none or the volume keeps none).
func pathACL(p string, st *unix.Stat_t) acl.XACL {
	buf := make([]byte, 2048)
	n, err := unix.Lgetxattr(p, acl.XattrAccess, buf)
	if err == nil {
		if a, err := acl.DecodeXattr(buf[:n]); err == nil {
			return a
		}
	}
	return acl.FromMode(st.Mode)
}

// aclNarrow is what the POSIX ACLs below the share root leave of a share
// right, for rel (relative to root): read is false when a folder on the way
// cannot be crossed or the item itself cannot be read, write is false when
// its folder or the item itself cannot be written. Only entries that decide
// on their own count (acl.Decide: the owner, a named person or group): the
// permission screens always write named entries, and the share root is the
// share right itself. A symlink on the way stops the check (physicalGrant
// judges where it leads).
func aclNarrow(root, rel string, uid uint32, gids []uint32) (read, write bool) {
	read, write = true, true
	parts := strings.Split(filepath.ToSlash(rel), "/")
	var clean []string
	for _, p := range parts {
		if p != "" && p != "." {
			clean = append(clean, p)
		}
	}
	cur := root
	for i, p := range clean {
		cur = filepath.Join(cur, p)
		var st unix.Stat_t
		if err := unix.Lstat(cur, &st); err != nil {
			return // not there (yet): its folder decided
		}
		typ := st.Mode & unix.S_IFMT
		if typ == unix.S_IFLNK {
			return
		}
		perm, decided := acl.Decide(pathACL(cur, &st), st.Uid, uid, gids, st.Gid)
		last := i == len(clean)-1
		if !last {
			if decided && perm&acl.PermX == 0 {
				return false, false
			}
			if decided && i == len(clean)-2 && perm&acl.PermW == 0 {
				write = false // the folder holding the item
			}
			continue
		}
		if !decided {
			return
		}
		need := acl.PermR
		if typ == unix.S_IFDIR {
			need |= acl.PermX
		}
		if perm&need != need {
			return false, false
		}
		if perm&acl.PermW == 0 {
			write = false
		}
	}
	return
}

// narrowByACL applies aclNarrow to a located share path of a regular
// account.
func narrowByACL(me, root, rel string, write *bool) error {
	if rel == "." || rel == "" {
		return nil // the share root: the share right itself
	}
	uid, gids, ok := aclIdentity(me)
	if !ok {
		return nil
	}
	r, w := aclNarrow(root, rel, uid, gids)
	if !r {
		return &Error{Status: http.StatusForbidden, Msg: "access denied"}
	}
	if !w {
		*write = false
	}
	return nil
}

// ---- applying a folder's rights inside it ----

// aclApplies tracks the folders being applied, so two jobs never walk
// overlapping trees at once.
var aclApplies = struct {
	sync.Mutex
	running map[string]bool
}{running: map[string]bool{}}

func aclApplyBusy(abs string) bool {
	for p := range aclApplies.running {
		if p == abs || strings.HasPrefix(abs, p+"/") || strings.HasPrefix(p, abs+"/") {
			return true
		}
	}
	return false
}

// errApplyBusy: another apply covers the folder.
var errApplyBusy = &Error{Status: http.StatusConflict, Msg: "rights are already being applied in this folder"}

// aclApplyFree answers 409 while another apply covers abs.
func aclApplyFree(abs string) error {
	aclApplies.Lock()
	defer aclApplies.Unlock()
	if aclApplyBusy(filepath.Clean(abs)) {
		return errApplyBusy
	}
	return nil
}

// aclApplyTarget checks a folder whose rights an administrator applies
// inside: a real folder (no symlink on the way) inside a shared folder,
// unlocked. It returns the share holding it.
func (s *Server) aclApplyTarget(abs string) (*store.Share, error) {
	abs = filepath.Clean("/" + abs)
	sh := s.shareOf(abs)
	if sh == nil {
		return nil, badRequest("rights can only be applied inside a shared folder")
	}
	if sh.Encrypted && !crypt.Mounted(sh.Path) {
		return nil, &Error{Status: http.StatusConflict, Msg: "this encrypted folder is locked"}
	}
	if real, err := filepath.EvalSymlinks(abs); err != nil || real != abs {
		return nil, badRequest("not a folder")
	}
	var st unix.Stat_t
	if err := unix.Lstat(abs, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return nil, badRequest("not a folder")
	}
	return sh, nil
}

// needApplyConfirm: Overwrite on a whole shared folder replaces every right
// set inside it: the password is asked again.
func needApplyConfirm(mode, abs string, sh *store.Share) bool {
	return mode == acl.ModeOverwrite && filepath.Clean(abs) == sh.Path
}

// aclApplySkip leaves alone what has rights of its own: the shared folders
// nested inside (their own rights), the recycle bins (one per person) and
// the previous-versions folder.
func (s *Server) aclApplySkip(root string) func(rel string, dir bool) bool {
	var nested []string
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if strings.HasPrefix(sh.Path, root+"/") {
				nested = append(nested, sh.Path)
			}
		}
	})
	return func(rel string, dir bool) bool {
		if !dir {
			return false
		}
		switch path.Base(rel) {
		case ".recycle", storage.VersionsDirName:
			return true
		}
		abs := filepath.Join(root, filepath.FromSlash(rel))
		for _, n := range nested {
			if abs == n {
				return true
			}
		}
		return false
	}
}

// startACLApply starts the job applying the rights of abs inside it.
func (s *Server) startACLApply(by, abs, mode string) (jobs.Snapshot, error) {
	abs = filepath.Clean(abs)
	aclApplies.Lock()
	if aclApplyBusy(abs) {
		aclApplies.Unlock()
		return jobs.Snapshot{}, errApplyBusy
	}
	aclApplies.running[abs] = true
	aclApplies.Unlock()
	skip := s.aclApplySkip(abs)
	name := filepath.Base(abs)
	title := "Applying the rights inside " + name
	return s.jobs.Start("acl", title, by, func(ctx context.Context, j *jobs.Job) error {
		defer func() {
			aclApplies.Lock()
			delete(aclApplies.running, abs)
			aclApplies.Unlock()
		}()
		if mode == acl.ModeOverwrite {
			j.Logf("Overwrite: subfolders and files get exactly the rights of %s", abs)
		} else {
			j.Logf("Merge: the rights of %s are added inside, other rights are kept", abs)
		}
		last := time.Time{}
		res, err := acl.ApplyTree(ctx, abs, acl.TreeOptions{
			Mode: mode,
			Skip: skip,
			Progress: func(done, total int) {
				if total > 0 {
					j.SetProgress(float64(done) * 100 / float64(total))
				}
				if time.Since(last) > 10*time.Second {
					last = time.Now()
					j.Logf("%d items checked", done)
				}
			},
		})
		j.Logf("%d items changed, %d already right, %d left alone (links, nested shared folders, recycle bins)", res.Changed, res.Unchanged, res.Skipped)
		for _, e := range res.Errors {
			j.Logf("Not changed: %s", e)
		}
		if err != nil {
			if errors.Is(err, acl.ErrNoACLSupport) {
				return errors.New("this volume does not keep access rights per person (POSIX ACLs are off)")
			}
			return err
		}
		if res.Failed > 0 {
			return fmt.Errorf("%d items could not be changed (see the log)", res.Failed)
		}
		return nil
	}), nil
}

// ---- the permission viewer ----

// effRight is the right of one account on one shared folder, with where it
// comes from: via is "" (own right), "@group", "guest" or "" with perm ""
// (nothing given).
type effRight struct {
	Share    string `json:"share,omitempty"`
	User     string `json:"user,omitempty"`
	FullName string `json:"fullName,omitempty"`
	Perm     string `json:"perm"` // rw | ro | none | ""
	Via      string `json:"via,omitempty"`
	Own      bool   `json:"own,omitempty"`
	Capped   bool   `json:"capped,omitempty"` // read-only folder (quota reached or trap file)
	Admin    bool   `json:"admin,omitempty"`
}

// effectiveRight is sharePerm with its source: the account's own right
// first; else an explicit "none" of one of its groups wins, else the best
// right of its groups; else guest access. A full or frozen folder caps
// read and write to read-only.
func effectiveRight(sh *store.Share, me string, groups []string) (perm, via string, own, capped bool) {
	if p := sh.Permissions[me]; p != "" {
		perm, own = p, true
	} else {
		sorted := append([]string(nil), groups...)
		sort.Strings(sorted)
		for _, g := range sorted {
			switch sh.Permissions["@"+g] {
			case "none":
				perm, via = "none", "@"+g
			case "rw":
				if perm != "none" && perm != "rw" {
					perm, via = "rw", "@"+g
				}
			case "ro":
				if perm == "" {
					perm, via = "ro", "@"+g
				}
			}
			if perm == "none" {
				break
			}
		}
		if perm == "" && sh.Guest {
			perm, via = "rw", "guest"
		}
	}
	if perm == "rw" && sh.ReadOnly() {
		perm, capped = "ro", true
	}
	return
}

// viewerGroups are the groups an account's share rights go through, as
// shareGrants sees them: its supplementary groups and "All StrataOS users".
func viewerGroups(name string) []string {
	g := accounts.UserGroups(name)
	if inBaseGroup(name) {
		g = append(g, accounts.BaseGroup)
	}
	return g
}

func (s *Server) permViewRoutes() {
	s.admin("GET /api/permissions/effective", func(r *http.Request) (any, error) {
		q := r.URL.Query()
		who, shareName := strings.TrimSpace(q.Get("user")), strings.TrimSpace(q.Get("share"))
		if (who == "") == (shareName == "") {
			return nil, badRequest("give a user or a shared folder")
		}
		var shs []store.Share
		var users []store.User
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				shs = append(shs, *sh)
			}
			for _, u := range st.Users {
				users = append(users, store.User{Username: u.Username, FullName: u.FullName, Role: u.Role})
			}
		})
		out := []effRight{}
		if who != "" {
			var u *store.User
			for i := range users {
				if users[i].Username == who {
					u = &users[i]
				}
			}
			if u == nil {
				return nil, notFound("user not found")
			}
			groups := viewerGroups(u.Username)
			for i := range shs {
				p, via, own, capped := effectiveRight(&shs[i], u.Username, groups)
				out = append(out, effRight{Share: shs[i].Name, Perm: p, Via: via, Own: own, Capped: capped, Admin: u.Role == "admin"})
			}
			sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Share) < strings.ToLower(out[j].Share) })
			return out, nil
		}
		var sh *store.Share
		for i := range shs {
			if shs[i].Name == shareName {
				sh = &shs[i]
			}
		}
		if sh == nil {
			return nil, notFound("share not found")
		}
		for _, u := range users {
			p, via, own, capped := effectiveRight(sh, u.Username, viewerGroups(u.Username))
			out = append(out, effRight{User: u.Username, FullName: u.FullName, Perm: p, Via: via, Own: own, Capped: capped, Admin: u.Role == "admin"})
		}
		sort.Slice(out, func(i, j int) bool { return out[i].User < out[j].User })
		return out, nil
	})

	s.admin("POST /api/files/acl/apply", func(r *http.Request) (any, error) {
		var req struct {
			Path     string `json:"path"`
			Mode     string `json:"mode"`
			Password string `json:"password"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if req.Mode != acl.ModeMerge && req.Mode != acl.ModeOverwrite {
			return nil, badRequest("choose merge or overwrite")
		}
		abs := filepath.Clean("/" + req.Path)
		sh, err := s.aclApplyTarget(abs)
		if err != nil {
			return nil, err
		}
		if needApplyConfirm(req.Mode, abs, sh) {
			if err := s.requireConfirm(r, req.Password); err != nil {
				return nil, err
			}
		}
		job, err := s.startACLApply(userOf(r), abs, req.Mode)
		if err != nil {
			return nil, err
		}
		s.audit(r, "files", "Rights applied inside "+abs+" ("+req.Mode+")")
		return job, nil
	})
}

// inBaseGroup reports whether an account is really in the group of every
// StrataOS user (the "All StrataOS users" right).
func inBaseGroup(me string) bool {
	_, gids, ok := aclIdentity(me)
	if !ok {
		return false
	}
	g, err := user.LookupGroup(accounts.BaseGroup)
	if err != nil {
		return false
	}
	n, err := strconv.ParseUint(g.Gid, 10, 32)
	if err != nil {
		return false
	}
	return slices.Contains(gids, uint32(n))
}

// shareApply wraps the saving of a shared folder with the apply mode of
// its rights step: the checks first (mode, password for Overwrite, no
// other apply running), then the save, then, when the rights changed (or
// the folder is new), the job applying them inside. The answer is the
// usual one, or {share, job} when a job started.
func (s *Server) shareApply(r *http.Request, mode, password, from string, req store.Share, save func() (any, error)) (any, error) {
	if !acl.ValidMode(mode) {
		return nil, badRequest("choose merge, overwrite or none")
	}
	if mode != acl.ModeMerge && mode != acl.ModeOverwrite {
		return save()
	}
	if mode == acl.ModeOverwrite {
		if err := s.requireConfirm(r, password); err != nil {
			return nil, err
		}
	}
	var before *store.Share
	if from != "" {
		s.store.Read(func(st *store.State) {
			if e := st.Share(from); e != nil {
				c := *e
				before = &c
			}
		})
	}
	if before != nil {
		if err := aclApplyFree(before.Path); err != nil {
			return nil, err
		}
	}
	res, err := save()
	if err != nil {
		return res, err
	}
	var after *store.Share
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = from
	}
	s.store.Read(func(st *store.State) {
		if e := st.Share(name); e != nil {
			c := *e
			after = &c
		}
	})
	if after == nil || !rightsChanged(before, after) {
		return res, nil
	}
	if before == nil && emptyDir(after.Path) {
		return res, nil // a new, empty folder: nothing inside to change
	}
	if after.Encrypted && !crypt.Mounted(after.Path) {
		return res, nil
	}
	job, err := s.startACLApply(userOf(r), after.Path, mode)
	if err != nil {
		// The folder is saved; only the apply inside could not start.
		return res, err
	}
	s.audit(r, "shares", "Rights applied inside "+after.Path+" ("+mode+")")
	share := res
	if m, ok := res.(map[string]any); ok {
		m["job"] = job
		return m, nil
	}
	return map[string]any{"share": share, "job": job}, nil
}

// rightsChanged: a new folder, other rights, guest access turned on or
// off, or a moved folder.
func rightsChanged(before, after *store.Share) bool {
	if before == nil {
		return true
	}
	if before.Guest != after.Guest || before.Path != after.Path || len(before.Permissions) != len(after.Permissions) {
		return true
	}
	for k, v := range before.Permissions {
		if after.Permissions[k] != v {
			return true
		}
	}
	return false
}

// emptyDir reports whether p is a folder with nothing in it.
func emptyDir(p string) bool {
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	names, _ := f.Readdirnames(1)
	return len(names) == 0
}
