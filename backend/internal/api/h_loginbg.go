package api

import (
	"io"
	"net/http"
	"os"
	"path/filepath"

	"strataos/internal/sys"
)

// Background image of the sign-in page, chosen by an administrator
// (Settings, "Sign-in page"). Checked and re-encoded as a JPEG like the
// desktop wallpapers (h_wallpaper.go). Anyone may read it: it is shown
// before signing in. It is a file of this NAS, not part of the
// configuration backup.

func (s *Server) loginBackgroundPath() string {
	return filepath.Join(s.dataDir, "wallpapers", "login.jpg")
}

// loginBackgroundVersion is the modification time of the image (for caches), 0 without one.
func (s *Server) loginBackgroundVersion() int64 {
	if fi, err := os.Stat(s.loginBackgroundPath()); err == nil {
		return fi.ModTime().Unix()
	}
	return 0
}

func (s *Server) loginBackgroundRoutes() {
	// Raw: the JSON handlers cap bodies at 4 MB, under the 5 MB allowed here.
	s.record("PUT /api/login/background", "admin")
	s.adminRaw("PUT /api/login/background", func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(io.LimitReader(r.Body, maxWallpaperBytes+1))
		if err != nil {
			writeErr(w, err)
			return
		}
		img, err := normalizeWallpaper(data)
		if err != nil {
			writeErr(w, badErr(err))
			return
		}
		p := s.loginBackgroundPath()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			writeErr(w, err)
			return
		}
		// 0644: read by the server only, but nothing secret in it.
		if err := sys.WriteFileAtomic(p, img, 0o644); err != nil {
			writeErr(w, err)
			return
		}
		s.audit(r, "settings", "sign-in page background changed")
		writeJSON(w, http.StatusOK, map[string]int64{"version": s.loginBackgroundVersion()})
	})

	s.record("GET /api/login/background", "public")
	s.mux.HandleFunc("GET /api/login/background", func(w http.ResponseWriter, r *http.Request) {
		f, err := os.Open(s.loginBackgroundPath())
		if err != nil {
			writeErr(w, notFound("no wallpaper"))
			return
		}
		defer f.Close()
		fi, err := f.Stat()
		if err != nil {
			writeErr(w, err)
			return
		}
		// Always served as a JPEG that cannot be sniffed into anything else.
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})

	s.admin("DELETE /api/login/background", func(r *http.Request) (any, error) {
		if err := os.Remove(s.loginBackgroundPath()); err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		s.audit(r, "settings", "sign-in page background removed")
		return nil, nil
	})
}
