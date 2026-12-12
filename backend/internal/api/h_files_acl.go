package api

// POSIX ACLs of a file or folder of a share ("advanced permissions" in the
// properties of the file manager): read with getfacl, replaced with setfacl.
// The path goes through locate (share confinement) and is checked against
// symlinks through the share's os.Root, so setfacl can never be pointed
// outside the share. Writing needs write access to the share.

import (
	"io/fs"
	"net/http"

	"strataos/internal/acl"
)

// aclTarget locates p and refuses a symlink at the end (setfacl follows
// symlinks; the share's os.Root already confines every component).
func (s *Server) aclTarget(r *http.Request, p string, write bool) (target, error) {
	t, err := s.locate(r, p)
	if err != nil {
		return t, err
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

func (s *Server) aclRoutes() {
	s.user("GET /api/files/acl", func(r *http.Request) (any, error) {
		p := r.URL.Query().Get("path")
		t, err := s.aclTarget(r, p, false)
		if err != nil {
			return nil, err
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
