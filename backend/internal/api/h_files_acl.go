package api

// POSIX ACLs of a file or folder of a share ("advanced permissions" in the
// properties of the file manager): read with getfacl, replaced with setfacl.
// The path goes through locate (share confinement) and is checked against
// symlinks through the share's os.Root, so setfacl can never be pointed
// outside the share. Writing needs write access to the share.

import (
	"errors"
	"io/fs"
	"net/http"
	"syscall"

	"strataos/internal/accounts"
	"strataos/internal/acl"
)

// aclTarget locates p and refuses a symlink at the end (setfacl follows
// symlinks; the share's os.Root already confines every component).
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
	if t.rel != "." {
		rt, err := t.open()
		if err != nil {
			return t, err
		}
		fi, err := rt.Lstat(t.rel)
		if err != nil {
			return t, notFound("no such file or folder")
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return t, &Error{Status: http.StatusForbidden, Msg: "ACLs cannot be set on a symbolic link"}
		}
	}
	return t, nil
}

// ownerUID returns the uid owning the target (for the ownership check on ACL
// changes: any writer on a share must not be able to rewrite the permissions
// of the files of the other accounts).
func ownerUID(t target) (int, error) {
	rt, err := t.open()
	if err != nil {
		return 0, err
	}
	defer rt.Close()
	fi, err := rt.Lstat(t.rel)
	if err != nil {
		return 0, err
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return int(st.Uid), nil
	}
	return 0, errors.New("cannot determine the owner of this file")
}

func (s *Server) aclRoutes() {
	s.user("GET /api/files/acl", func(r *http.Request) (any, error) {
		p := r.URL.Query().Get("path")
		t, err := s.aclTarget(r, p, false)
		if err != nil {
			return nil, err
		}
		if !isAdmin(r) && !s.aclAllow(r)(t.abs) {
			// Closed to the caller by ACL: only its owner may still see
			// (and fix) the entries.
			uid, _, err := accounts.LookupIDs(userOf(r))
			owner, oerr := ownerUID(t)
			if err != nil || oerr != nil || owner != uid {
				return nil, &Error{Status: http.StatusForbidden, Msg: "access denied"}
			}
		}
		if !acl.Has() {
			return map[string]any{"available": false, "entries": []acl.Entry{}}, nil
		}
		entries, err := acl.Get(t.abs)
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
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		t, err := s.aclTarget(r, req.Path, true)
		if err != nil {
			return nil, err
		}
		if !isAdmin(r) {
			// Only the owner of the file (or an administrator) may change its
			// ACL: write access to the share is not enough.
			// NSS-aware: directory accounts (winbind, sssd) own files too.
			uid, _, err := accounts.LookupIDs(userOf(r))
			if err != nil {
				return nil, &Error{Status: http.StatusForbidden, Msg: "unknown account"}
			}
			owner, err := ownerUID(t)
			if err != nil {
				return nil, err
			}
			if owner != uid {
				return nil, &Error{Status: http.StatusForbidden, Msg: "only the owner of a file can change its advanced permissions"}
			}
		}
		if !acl.Has() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the acl tools (getfacl/setfacl) are not installed on this NAS"}
		}
		if err := acl.Set(t.abs, req.Entries); err != nil {
			return nil, badRequest(err.Error())
		}
		s.audit(r, "files", "ACL changed on "+t.abs)
		entries, _ := acl.Get(t.abs)
		return map[string]any{"available": true, "entries": entries}, nil
	})
}
