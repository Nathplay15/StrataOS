package api

// POSIX ACLs of a file or folder of a share ("advanced permissions" in the
// properties of the file manager): read with getfacl, replaced with setfacl.
// The path goes through locate (share confinement), then the file is opened
// once through the share's os.Root and getfacl/setfacl are given that
// descriptor (aclOpen), never the path: setfacl can never be pointed outside
// the share, even by a folder swapped for a symlink after the checks. Writing needs write access to the share.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

	"strataos/internal/accounts"
	"strataos/internal/acl"
)

// aclTarget locates p and checks the caller's access to it. The file itself
// is opened by aclOpen.
func (s *Server) aclTarget(r *http.Request, p string, write bool) (target, error) {
	t, err := s.locate(r, p)
	if err != nil {
		return t, err
	}
	if t.acc.ancestor {
		// Above a share (volume root…): its ACL is not the caller's to
		// read or change just because a share lives below it.
		return t, &Error{Status: http.StatusForbidden, Msg: "access denied"}
	}
	if write && !t.acc.write {
		return t, &Error{Status: http.StatusForbidden, Msg: "read-only access to this folder"}
	}
	return t, nil
}

// aclFile is the file or folder whose ACL is read or changed, held open.
type aclFile struct {
	f   *os.File
	uid int
	dir bool
}

// path names the open file for getfacl/setfacl: the magic link of the
// daemon's descriptor, which the kernel resolves to the very inode that was
// opened (never re-walking the share path). A folder of the path swapped
// for a symlink after the checks therefore cannot redirect setfacl, which
// runs as root, outside the share.
func (a aclFile) path() string {
	return fmt.Sprintf("/proc/%d/fd/%d", os.Getpid(), a.f.Fd())
}

func (a aclFile) Close() error { return a.f.Close() }

// aclOpen opens the target through the share's os.Root (every component
// confined to the share) with O_PATH|O_NOFOLLOW: nothing is read, any kind
// of file can be opened, and a symlink at the end is opened as itself, then
// refused (setfacl would follow it). The owner comes from the same
// descriptor, so the ownership check and setfacl see the same file.
func aclOpen(t target) (aclFile, error) {
	rt, err := t.open()
	if err != nil {
		return aclFile{}, err
	}
	defer rt.Close()
	f, err := rt.OpenFile(t.rel, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return aclFile{}, notFound("no such file or folder")
	}
	fi, err := f.Stat()
	if err != nil {
		f.Close()
		return aclFile{}, notFound("no such file or folder")
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		f.Close()
		return aclFile{}, &Error{Status: http.StatusForbidden, Msg: "ACLs cannot be set on a symbolic link"}
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		f.Close()
		return aclFile{}, errors.New("cannot determine the owner of this file")
	}
	return aclFile{f: f, uid: int(st.Uid), dir: fi.IsDir()}, nil
}

func (s *Server) aclRoutes() {
	s.permViewRoutes()
	s.user("GET /api/files/acl", func(r *http.Request) (any, error) {
		p := r.URL.Query().Get("path")
		t, err := s.aclTarget(r, p, false)
		if err != nil {
			return nil, err
		}
		af, err := aclOpen(t)
		if err != nil {
			return nil, err
		}
		defer af.Close()
		if !isAdmin(r) && !s.aclAllow(r)(t.abs) {
			// Closed to the caller by ACL: only its owner may still see
			// (and fix) the entries.
			uid, _, err := accounts.LookupIDs(userOf(r))
			if err != nil || af.uid != uid {
				return nil, &Error{Status: http.StatusForbidden, Msg: "access denied"}
			}
		}
		if !acl.Has() {
			return map[string]any{"available": false, "entries": []acl.Entry{}}, nil
		}
		entries, err := acl.Get(af.path())
		if err != nil {
			return nil, err
		}
		if entries == nil {
			entries = []acl.Entry{}
		}
		return map[string]any{"available": true, "entries": entries}, nil
	})
	s.user("PUT /api/files/acl", func(r *http.Request) (any, error) {
		var req struct {
			Path    string      `json:"path"`
			Entries []acl.Entry `json:"entries"`
			// Apply: what happens inside a folder (merge, overwrite, none);
			// administrators only. Password: for Overwrite on a whole
			// shared folder.
			Apply    string `json:"apply"`
			Password string `json:"password"`
			// Inherit: a folder's new files and folders get the same
			// entries (its default ACL is set to them too).
			Inherit bool `json:"inherit"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !acl.ValidMode(req.Apply) {
			return nil, badRequest("choose merge, overwrite or none")
		}
		inside := req.Apply == acl.ModeMerge || req.Apply == acl.ModeOverwrite
		if inside && !isAdmin(r) {
			return nil, &Error{Status: http.StatusForbidden, Msg: "only an administrator can apply rights to subfolders"}
		}
		t, err := s.aclTarget(r, req.Path, true)
		if err != nil {
			return nil, err
		}
		if inside {
			// Every check of the apply comes before the folder's own ACL
			// changes: a refused apply changes nothing.
			sh, err := s.aclApplyTarget(t.abs)
			if err != nil {
				return nil, err
			}
			if needApplyConfirm(req.Apply, t.abs, sh) {
				if err := s.requireConfirm(r, req.Password); err != nil {
					return nil, err
				}
			}
			if err := aclApplyFree(t.abs); err != nil {
				return nil, err
			}
		}
		af, err := aclOpen(t)
		if err != nil {
			return nil, err
		}
		defer af.Close()
		if !isAdmin(r) {
			// Only the owner of the file (or an administrator) may change its
			// ACL: write access to the share is not enough.
			// NSS-aware: directory accounts (winbind, sssd) own files too.
			uid, _, err := accounts.LookupIDs(userOf(r))
			if err != nil {
				return nil, &Error{Status: http.StatusForbidden, Msg: "unknown account"}
			}
			if af.uid != uid {
				return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of a file can change its advanced permissions"}
			}
		}
		if !acl.Has() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the acl tools (getfacl/setfacl) are not installed on this NAS"}
		}
		if err := acl.Set(af.path(), req.Entries); err != nil {
			return nil, badRequest(err.Error())
		}
		if req.Inherit && af.dir {
			if err := acl.SetDefault(af.path(), req.Entries); err != nil {
				return nil, badRequest(err.Error())
			}
		}
		s.audit(r, "files", "ACL changed on "+t.abs)
		entries, _ := acl.Get(af.path())
		res := map[string]any{"available": true, "entries": entries}
		if inside {
			job, err := s.startACLApply(userOf(r), t.abs, req.Apply)
			if err != nil {
				return nil, err
			}
			s.audit(r, "files", "Rights applied inside "+t.abs+" ("+req.Apply+")")
			res["job"] = job
		}
		return res, nil
	})
}
