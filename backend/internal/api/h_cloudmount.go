package api

// Cloud folders mounted as local folders (rclone): the administrator adds a
// mount (S3, WebDAV or a custom rclone remote), the NAS writes the rclone
// configuration (root-only, 0600), a systemd unit per mount, and starts it.
// Secrets are masked ("********") in every answer and kept on update when
// masked. The mountpoint /srv/strata/<name> can then be shared like any
// folder.

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"strataos/internal/cloudmount"
	"strataos/internal/store"
)

// cloudmountsView is the masked list of mounts with their status.
func (s *Server) cloudmountsView() map[string]any {
	var mounts []store.CloudMount
	s.store.Read(func(st *store.State) { mounts = slices.Clone(st.CloudMounts) })
	if mounts == nil {
		mounts = []store.CloudMount{}
	}
	out := make([]map[string]any, 0, len(mounts))
	for i := range mounts {
		m := mounts[i]
		cloudmount.MaskSecrets(&m)
		active, mounted := cloudmount.Status(m.Name)
		out = append(out, map[string]any{"mount": m, "active": active, "mounted": mounted})
	}
	return map[string]any{"rclone": cloudmount.HasRclone(), "mounts": out}
}

// cloudmountTaken are the names already used by shares or other mounts.
func (s *Server) cloudmountTaken(except string) map[string]bool {
	var taken map[string]bool
	s.store.Read(func(st *store.State) { taken = cloudmountTakenIn(st, except) })
	return taken
}

func cloudmountTakenIn(st *store.State, except string) map[string]bool {
	taken := map[string]bool{}
	for _, sh := range st.Shares {
		taken[sh.Name] = true
		if sh.Path != "" {
			taken[strings.TrimPrefix(sh.Path, cloudmount.MountRoot+"/")] = true
		}
	}
	for _, m := range st.CloudMounts {
		if m.Name != except {
			taken[m.Name] = true
		}
	}
	return taken
}

// cloudmountRollback puts the stored mounts back as they were after a
// failed configuration write or start, and rewrites the configuration.
func (s *Server) cloudmountRollback(prev []store.CloudMount) {
	_ = s.store.Update(func(st *store.State) error {
		st.CloudMounts = slices.Clone(prev)
		return nil
	})
	_ = cloudmount.WriteAll(prev)
}

func (s *Server) cloudmountRoutes() {
	s.admin("GET /api/system/cloudmounts", func(r *http.Request) (any, error) {
		return s.cloudmountsView(), nil
	})
	s.admin("POST /api/system/cloudmounts", func(r *http.Request) (any, error) {
		var m store.CloudMount
		if err := decode(r, &m); err != nil {
			return nil, err
		}
		if err := cloudmount.Validate(&m, s.cloudmountTaken("")); err != nil {
			return nil, badRequest(err.Error())
		}
		if !cloudmount.HasRclone() {
			return nil, &Error{Status: http.StatusConflict, Msg: "rclone is not installed: install the Cloud folders component first (Settings → Components)"}
		}
		// The name is checked again and added in one store update: two
		// requests at once cannot both take it.
		var prev, all []store.CloudMount
		if err := s.store.Update(func(st *store.State) error {
			if err := cloudmount.Validate(&m, cloudmountTakenIn(st, "")); err != nil {
				return badRequest(err.Error())
			}
			prev = slices.Clone(st.CloudMounts)
			st.CloudMounts = append(st.CloudMounts, m)
			all = slices.Clone(st.CloudMounts)
			return nil
		}); err != nil {
			return nil, err
		}
		if err := cloudmount.WriteAll(all); err != nil {
			s.cloudmountRollback(prev)
			return nil, err
		}
		if err := cloudmount.ApplyOne(&m, true); err != nil {
			_ = cloudmount.Stop(m.Name)
			s.cloudmountRollback(prev)
			return nil, err
		}
		s.audit(r, "system", fmt.Sprintf("Cloud folder added: %s", m.Name))
		return s.cloudmountsView(), nil
	})
	s.admin("PUT /api/system/cloudmounts/{name}", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		var req store.CloudMount
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		req.Name = name
		var prev *store.CloudMount
		var all []store.CloudMount
		s.store.Read(func(st *store.State) {
			all = slices.Clone(st.CloudMounts)
			for i := range all {
				if all[i].Name == name {
					prev = &all[i]
				}
			}
		})
		if prev == nil {
			return nil, notFound("no cloud folder named " + name)
		}
		cloudmount.RestoreMasked(&req, prev)
		if err := cloudmount.Validate(&req, s.cloudmountTaken(name)); err != nil {
			return nil, badRequest(err.Error())
		}
		var prevAll []store.CloudMount
		if err := s.store.Update(func(st *store.State) error {
			prevAll = slices.Clone(st.CloudMounts)
			found := false
			for i := range st.CloudMounts {
				if st.CloudMounts[i].Name == name {
					st.CloudMounts[i] = req
					found = true
				}
			}
			if !found {
				return notFound("no cloud folder named " + name)
			}
			all = slices.Clone(st.CloudMounts)
			return nil
		}); err != nil {
			return nil, err
		}
		if err := cloudmount.WriteAll(all); err != nil {
			s.cloudmountRollback(prevAll)
			return nil, err
		}
		if err := cloudmount.ApplyOne(&req, true); err != nil {
			// The previous settings come back (and their mount with them).
			s.cloudmountRollback(prevAll)
			_ = cloudmount.ApplyOne(prev, true)
			return nil, err
		}
		s.audit(r, "system", fmt.Sprintf("Cloud folder changed: %s", name))
		return s.cloudmountsView(), nil
	})
	s.admin("DELETE /api/system/cloudmounts/{name}", func(r *http.Request) (any, error) {
		name := r.PathValue("name")
		mp := cloudmount.MountPoint(name)
		var shareUsing bool
		s.store.Read(func(st *store.State) {
			for _, sh := range st.Shares {
				if sh.Path == mp {
					shareUsing = true
				}
			}
		})
		if shareUsing {
			return nil, &Error{Status: http.StatusConflict, Msg: "a share still uses this folder: remove or move the share first"}
		}
		var all []store.CloudMount
		s.store.Read(func(st *store.State) { all = slices.Clone(st.CloudMounts) })
		found := false
		for i := range all {
			if all[i].Name == name {
				all = slices.Delete(all, i, i+1)
				found = true
			}
		}
		if !found {
			return nil, notFound("no cloud folder named " + name)
		}
		_ = cloudmount.Stop(name)
		if err := s.store.Update(func(st *store.State) error {
			st.CloudMounts = slices.DeleteFunc(st.CloudMounts, func(m store.CloudMount) bool { return m.Name == name })
			return nil
		}); err != nil {
			return nil, err
		}
		if err := cloudmount.WriteAll(all); err != nil {
			return nil, err
		}
		// Remove the mountpoint when it is empty.
		if entries, err := os.ReadDir(mp); err == nil && len(entries) == 0 {
			_ = os.Remove(mp)
		}
		s.audit(r, "system", fmt.Sprintf("Cloud folder removed: %s", name))
		return s.cloudmountsView(), nil
	})
	s.admin("POST /api/system/cloudmounts/{name}/start", func(r *http.Request) (any, error) {
		return s.cloudmountStartStop(r, true)
	})
	s.admin("POST /api/system/cloudmounts/{name}/stop", func(r *http.Request) (any, error) {
		return s.cloudmountStartStop(r, false)
	})
}

func (s *Server) cloudmountStartStop(r *http.Request, start bool) (any, error) {
	name := r.PathValue("name")
	var m *store.CloudMount
	s.store.Read(func(st *store.State) {
		for i := range st.CloudMounts {
			if st.CloudMounts[i].Name == name {
				m = &st.CloudMounts[i]
			}
		}
	})
	if m == nil {
		return nil, notFound("no cloud folder named " + name)
	}
	if start && !cloudmount.HasRclone() {
		return nil, &Error{Status: http.StatusConflict, Msg: "rclone is not installed: install the Cloud folders component first (Settings → Components)"}
	}
	if err := cloudmount.ApplyOne(m, start); err != nil {
		return nil, err
	}
	return s.cloudmountsView(), nil
}
