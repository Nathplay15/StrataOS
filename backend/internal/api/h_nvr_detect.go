package api

// Local detection of the surveillance (0.21): each movement picture of a
// camera is analyzed on the NAS (internal/detect, CPU-limited), the alert
// rules decide whether it notifies ("someone at the door between 22:00 and
// 07:00", internal/nvr/rules.go) through the usual notifications, and the
// optional face recognition (internal/camfaces) names the people the
// administrator taught it. Administrators only.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"time"

	"strataos/internal/camfaces"
	"strataos/internal/detect"
	"strataos/internal/nvr"
	"strataos/internal/store"
)

// facesReady reports whether the face models are installed (a variable for tests).
var facesReady = detect.FacesInstalled

// motionAnalysis is what the detection made of one movement picture.
type motionAnalysis struct {
	Seen     nvr.Seen
	Label    string // best label ("" = none or not analyzed)
	Filtered bool   // only background, shadows, foliage
	Busy     bool   // not analyzed: the NAS was too busy
	Objects  []detect.Object
	Faces    camfaces.Identified
}

// analyzeMotion runs the detection (and the face recognition when on for
// the camera) on a movement picture. learn records the unknown faces (a
// real event); the check of the settings does not.
func (s *Server) analyzeMotion(ctx context.Context, n store.NVR, cam *store.Camera, at time.Time, picture []byte, learn bool) motionAnalysis {
	var a motionAnalysis
	a.Faces = camfaces.Identified{Known: []string{}, Unknown: []string{}}
	if !nvr.ClassifierInstalled() || len(picture) == 0 {
		return a
	}
	facesOn := n.Faces && cam != nil && cam.Faces && cam.Engine == "" && facesReady()
	var res detect.Result
	err := detect.Limited(ctx, n.DetectLight, func(threads int) error {
		var err error
		res, err = nvr.Detect(ctx, picture, detect.Options{Faces: facesOn, Threads: threads})
		return err
	})
	if err != nil {
		a.Busy = errors.Is(err, detect.ErrBusy)
		if !a.Busy {
			slog.Warn("detection failed", "err", err)
		}
		return a
	}
	a.Objects = res.Objects
	a.Seen = nvr.Seen{Analyzed: true, Objects: res.Objects, FacesOn: facesOn}
	if len(res.Objects) > 0 {
		a.Label, a.Filtered = nvr.Verdict(res.Labels())
	} else {
		a.Filtered = true
	}
	if facesOn && len(res.Faces) > 0 {
		id, err := camfaces.Identify(cam.ID, at, res.Faces, picture, learn)
		if err != nil {
			slog.Warn("face recognition failed", "err", err)
		}
		a.Faces = id
		a.Seen.Known, a.Seen.Unknown = id.Known, len(id.Unknown)
	}
	return a
}

// motionAlert decides whether an event notifies and with which texts.
// rules: the rules matched (nil when the camera has none).
func motionAlert(n store.NVR, camID, camName string, at time.Time, a motionAnalysis) (notify bool, subject, msg string, rules []*store.DetectRule) {
	when := at.Format("15:04:05")
	subject, msg = "Motion detected", fmt.Sprintf("Movement detected on camera %s at %s", camName, when)
	switch {
	case a.Label == "person" && len(a.Faces.Known) > 0:
		subject, msg = "Person detected", fmt.Sprintf("%s in front of camera %s at %s", strings.Join(a.Faces.Known, ", "), camName, when)
	case a.Label == "person" && len(a.Faces.Unknown) > 0:
		subject, msg = "Person detected", fmt.Sprintf("Someone unknown in front of camera %s at %s", camName, when)
	case a.Label == "person":
		subject, msg = "Person detected", fmt.Sprintf("Someone in front of camera %s at %s", camName, when)
	case detect.Vehicle(a.Label):
		subject, msg = "Vehicle detected", fmt.Sprintf("A vehicle in front of camera %s at %s", camName, when)
	case a.Label != "":
		msg += " (" + a.Label + ")"
	case a.Busy:
		msg = fmt.Sprintf("Movement detected on camera %s at %s, not analyzed: the NAS was too busy", camName, when)
	}
	if len(nvr.RulesFor(n.Rules, camID)) == 0 {
		return !a.Filtered, subject, msg, nil
	}
	rules = nvr.Matching(n.Rules, camID, at, a.Seen)
	if len(rules) == 0 {
		return false, subject, msg, nil
	}
	if rules[0].Name != "" {
		subject = rules[0].Name
	}
	return true, subject, msg, rules
}

// detectionView is the local detection of the Surveillance settings.
func (s *Server) detectionView() map[string]any {
	builtin := detect.Installed()
	n := s.nvrState()
	rules := []*store.DetectRule{}
	for _, r := range n.Rules {
		c := *r
		if c.Objects == nil {
			c.Objects = []string{}
		}
		if c.Days == nil {
			c.Days = []int{}
		}
		rules = append(rules, &c)
	}
	people, unknown := 0, 0
	if n.Faces {
		people, unknown = camfaces.Count()
	}
	return map[string]any{
		"installed": nvr.ClassifierInstalled(),
		"builtin":   builtin,
		"hook":      !builtin && nvr.ClassifierInstalled(),
		"modelSize": detect.ModelBytes(),
		"tvAlerts":  n.TVAlerts,
		// CPU limits: light mode, threads used, cores of the NAS.
		"light":   n.DetectLight,
		"threads": detect.Threads(n.DetectLight),
		"cpus":    runtime.NumCPU(),
		"rules":   rules,
		"faces": map[string]any{
			"installed": facesReady(), "enabled": n.Faces, "modelSize": detect.FaceModelBytes(),
			"people": people, "unknown": unknown,
		},
	}
}

func (s *Server) cameraIDs() []string {
	var ids []string
	for _, c := range s.nvrState().Cameras {
		ids = append(ids, c.ID)
	}
	return ids
}

// facesOff turns face recognition off and deletes every face and name.
func (s *Server) facesOff() error {
	err := s.store.Update(func(st *store.State) error {
		st.NVR.Faces = false
		for _, c := range st.NVR.Cameras {
			c.Faces = false
		}
		return nil
	})
	if werr := camfaces.Wipe(); err == nil {
		err = werr
	}
	return err
}

// readJPEG reads a JPEG picture sent as the request body (16 MB at most).
func readJPEG(r *http.Request) ([]byte, error) {
	b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 16<<20))
	if err != nil {
		return nil, badRequest("the picture is too big (16 MB at most)")
	}
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return nil, badRequest("send a JPEG picture")
	}
	return b, nil
}

func facesErr(err error) error {
	if errors.Is(err, camfaces.ErrNotFound) {
		return notFound("face not found")
	}
	if err != nil && !strings.Contains(err.Error(), "/") {
		return badErr(err)
	}
	return err
}

func (s *Server) detectionRoutes() {
	s.admin("PUT /api/nvr/detection", func(r *http.Request) (any, error) {
		var req struct {
			TVAlerts *bool `json:"tvAlerts"`
			Light    *bool `json:"light"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			if req.TVAlerts != nil {
				st.NVR.TVAlerts = *req.TVAlerts
			}
			if req.Light != nil {
				st.NVR.DetectLight = *req.Light
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if req.TVAlerts != nil {
			s.audit(r, "nvr", map[bool]string{true: "Camera alerts shown on the TV", false: "Camera alerts no longer shown on the TV"}[*req.TVAlerts])
		}
		if req.Light != nil {
			s.audit(r, "nvr", map[bool]string{true: "Detection set to the light mode", false: "Detection set to the normal mode"}[*req.Light])
		}
		return s.detectionView(), nil
	})
	// The alert rules, all at once (the interface edits the list).
	s.admin("PUT /api/nvr/detection/rules", func(r *http.Request) (any, error) {
		var req struct {
			Rules []*store.DetectRule `json:"rules"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if len(req.Rules) > nvr.MaxRules {
			return nil, badRequest(fmt.Sprintf("at most %d alert rules", nvr.MaxRules))
		}
		ids := s.cameraIDs()
		seen := map[string]bool{}
		for _, rule := range req.Rules {
			if rule == nil {
				return nil, badRequest("invalid rule")
			}
			if err := nvr.ValidateRule(rule, ids); err != nil {
				return nil, badErr(err)
			}
			if rule.ID == "" || seen[rule.ID] || len(rule.ID) > 32 || strings.Trim(rule.ID, "0123456789abcdefghijklmnopqrstuvwxyz") != "" {
				rule.ID = shortID()
			}
			seen[rule.ID] = true
		}
		if err := s.store.Update(func(st *store.State) error {
			st.NVR.Rules = req.Rules
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Detection alert rules changed")
		return s.detectionView(), nil
	})
	// Try the detection on a picture (the JPEG is the body): what the model
	// sees, and whether such an event would notify. ?camera= applies that
	// camera's rules and face recognition, ?at=HH:MM (and &day=0-6) the time.
	s.admin("POST /api/nvr/detection/check", func(r *http.Request) (any, error) {
		if !nvr.ClassifierInstalled() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the person and vehicle detection is not installed"}
		}
		b, err := readJPEG(r)
		if err != nil {
			return nil, err
		}
		n := s.nvrState()
		var cam *store.Camera
		camID, camName := "", "Test"
		if id := r.URL.Query().Get("camera"); id != "" {
			c, _, err := s.nvrCamera(id)
			if err != nil {
				return nil, err
			}
			cam, camID, camName = c, c.ID, c.Name
		}
		at := time.Now()
		if v := r.URL.Query().Get("at"); v != "" {
			m, err := nvr.ParseClock(v)
			if err != nil {
				return nil, badErr(err)
			}
			at = time.Date(at.Year(), at.Month(), at.Day(), m/60, m%60, 0, 0, time.Local)
			if d := r.URL.Query().Get("day"); d != "" {
				wd := int(d[0] - '0')
				if len(d) != 1 || wd < 0 || wd > 6 {
					return nil, badRequest("invalid day")
				}
				at = at.AddDate(0, 0, (wd-int(at.Weekday())+7)%7)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		// The check runs at once (not CPU-limited beyond one at a time): it
		// is asked for by the administrator.
		facesOn := n.Faces && cam != nil && cam.Faces && cam.Engine == "" && facesReady()
		res, err := nvr.Detect(ctx, b, detect.Options{Faces: facesOn})
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the detection failed: " + err.Error(), Err: err}
		}
		a := motionAnalysis{Objects: res.Objects, Seen: nvr.Seen{Analyzed: true, Objects: res.Objects, FacesOn: facesOn}, Faces: camfaces.Identified{Known: []string{}, Unknown: []string{}}}
		if len(res.Objects) > 0 {
			a.Label, a.Filtered = nvr.Verdict(res.Labels())
		} else {
			a.Filtered = true
		}
		if facesOn && len(res.Faces) > 0 {
			id, _ := camfaces.Identify(cam.ID, at, res.Faces, b, false)
			a.Faces = id
			a.Seen.Known, a.Seen.Unknown = id.Known, len(id.Unknown)
		}
		notify, subject, msg, matched := motionAlert(n, camID, camName, at, a)
		labels := res.Labels()
		if labels == nil {
			labels = []string{}
		}
		objects := res.Objects
		if objects == nil {
			objects = []detect.Object{}
		}
		names := []string{}
		for _, m := range matched {
			names = append(names, m.Name)
		}
		return map[string]any{"labels": labels, "label": a.Label, "notify": notify, "objects": objects,
			"known": a.Faces.Known, "unknown": len(a.Faces.Unknown), "faces": len(res.Faces),
			"rules": names, "subject": subject, "message": msg}, nil
	})
	// A test alert on the TV, with the newest movement picture of a camera
	// (or none): checks that the TV shows it.
	s.admin("POST /api/nvr/detection/test", func(r *http.Request) (any, error) {
		if hdmiRemoteHub.kioskStatus()["connected"] != true {
			return nil, &Error{Status: http.StatusConflict, Msg: "the TV menu is not running"}
		}
		tvAlert("Test", "person", time.Now(), nil)
		return map[string]any{"sent": true}, nil
	})

	// ---- Face recognition (opt-in) ----
	s.admin("GET /api/nvr/faces", func(r *http.Request) (any, error) {
		n := s.nvrState()
		people, unknown := []camfaces.PersonView{}, []camfaces.UnknownView{}
		if n.Faces {
			people, unknown = camfaces.List()
		}
		cams := []map[string]any{}
		for _, c := range n.Cameras {
			if c.Engine == "" {
				cams = append(cams, map[string]any{"id": c.ID, "name": c.Name, "faces": c.Faces})
			}
		}
		return map[string]any{"installed": facesReady(), "detection": detect.Installed(), "enabled": n.Faces,
			"modelSize": detect.FaceModelBytes(), "people": people, "unknown": unknown, "cameras": cams}, nil
	})
	s.admin("PUT /api/nvr/faces", func(r *http.Request) (any, error) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if !req.Enabled {
			if err := s.facesOff(); err != nil {
				return nil, err
			}
			s.audit(r, "nvr", "Face recognition turned off: every face and name deleted")
			return nil, nil
		}
		if !facesReady() {
			return nil, &Error{Status: http.StatusConflict, Msg: "face recognition is not installed"}
		}
		if err := s.store.Update(func(st *store.State) error {
			st.NVR.Faces = true
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Face recognition turned on")
		return nil, nil
	})
	// Turn face recognition on or off for one camera (off: what was learned
	// from it is deleted).
	s.admin("PUT /api/nvr/faces/cameras/{id}", func(r *http.Request) (any, error) {
		var req struct {
			Faces bool `json:"faces"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		id := r.PathValue("id")
		var name string
		err := s.store.Update(func(st *store.State) error {
			if req.Faces && !st.NVR.Faces {
				return badRequest("turn face recognition on first")
			}
			for _, c := range st.NVR.Cameras {
				if c.ID == id {
					if c.Engine != "" {
						return badRequest("face recognition works with the built-in recorder only")
					}
					c.Faces, name = req.Faces, c.Name
					return nil
				}
			}
			return notFound("camera not found")
		})
		if err != nil {
			return nil, err
		}
		if !req.Faces {
			if err := camfaces.ForgetCamera(id); err != nil {
				return nil, err
			}
			s.audit(r, "nvr", "Face recognition turned off for camera "+name+": its faces deleted")
		} else {
			s.audit(r, "nvr", "Face recognition turned on for camera "+name)
		}
		return nil, nil
	})
	// Teach a face from a photo (the JPEG is the body): its faces join the
	// unknown ones, to be named.
	s.admin("POST /api/nvr/faces/photo", func(r *http.Request) (any, error) {
		if !s.nvrState().Faces || !facesReady() {
			return nil, &Error{Status: http.StatusConflict, Msg: "turn face recognition on first"}
		}
		b, err := readJPEG(r)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		res, err := nvr.Detect(ctx, b, detect.Options{Faces: true})
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the detection failed: " + err.Error(), Err: err}
		}
		if len(res.Faces) == 0 {
			return nil, badRequest("no face found in this photo")
		}
		id, err := camfaces.Identify(camfaces.PhotoCamera, time.Now(), res.Faces, b, true)
		if err != nil {
			return nil, err
		}
		s.audit(r, "nvr", "Face taught from a photo")
		return id, nil
	})
	// Name an unknown face (it joins the person of that name, or becomes one).
	s.admin("POST /api/nvr/faces/{id}/name", func(r *http.Request) (any, error) {
		var req struct {
			Name string `json:"name"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		pid, err := camfaces.Name(r.PathValue("id"), req.Name)
		if err != nil {
			return nil, facesErr(err)
		}
		s.audit(r, "nvr", "Face named on the cameras")
		return map[string]any{"id": pid}, nil
	})
	s.admin("PUT /api/nvr/faces/{id}", func(r *http.Request) (any, error) {
		var req struct {
			Name string `json:"name"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := camfaces.Rename(r.PathValue("id"), req.Name); err != nil {
			return nil, facesErr(err)
		}
		s.audit(r, "nvr", "Person renamed on the cameras")
		return nil, nil
	})
	s.admin("DELETE /api/nvr/faces/{id}", func(r *http.Request) (any, error) {
		if err := camfaces.Delete(r.PathValue("id")); err != nil {
			return nil, facesErr(err)
		}
		s.audit(r, "nvr", "Face deleted on the cameras")
		return nil, nil
	})
	s.adminRaw("GET /api/nvr/faces/{id}/picture", func(w http.ResponseWriter, r *http.Request) {
		if !s.nvrState().Faces {
			writeErr(w, notFound("face not found"))
			return
		}
		b, err := camfaces.Thumb(r.PathValue("id"))
		if err != nil {
			writeErr(w, notFound("face not found"))
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		w.Header().Set("Cache-Control", "private, no-store")
		_, _ = w.Write(b)
	})
}

// forgetCameraDetection removes what refers to a deleted camera: its alert
// rules and its faces.
func (s *Server) forgetCameraDetection(id string) {
	_ = s.store.Update(func(st *store.State) error {
		st.NVR.Rules = slices.DeleteFunc(st.NVR.Rules, func(r *store.DetectRule) bool { return r.Camera == id })
		return nil
	})
	if err := camfaces.ForgetCamera(id); err != nil {
		slog.Warn("faces of a deleted camera", "err", err)
	}
}
