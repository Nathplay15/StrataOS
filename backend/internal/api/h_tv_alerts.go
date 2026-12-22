package api

// Camera alerts on the TV (0.19.1): when the local detection sees a person
// or a vehicle, the TV menu shows a small notification with the picture
// ("Someone in front of camera Door"). The pictures stay in memory a few
// minutes, for the TV only; nothing leaves the NAS.

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"strataos/internal/detect"
	"strataos/internal/nvr"
	"strataos/internal/store"
)

const (
	tvAlertsKept = 10
	tvAlertTTL   = 10 * time.Minute
)

type tvAlertEntry struct {
	ID     string
	Camera string
	Label  string
	At     time.Time
	JPEG   []byte
}

var tvAlerts struct {
	mu   sync.Mutex
	next int
	list []tvAlertEntry
}

// tvAlert keeps the picture and tells the TV menu.
func tvAlert(camera, label string, at time.Time, jpeg []byte) {
	tvAlerts.mu.Lock()
	tvAlerts.next++
	id := strconv.Itoa(tvAlerts.next)
	tvAlerts.list = append(tvAlerts.list, tvAlertEntry{ID: id, Camera: camera, Label: label, At: at, JPEG: slices.Clone(jpeg)})
	if len(tvAlerts.list) > tvAlertsKept {
		tvAlerts.list = slices.Delete(tvAlerts.list, 0, len(tvAlerts.list)-tvAlertsKept)
	}
	tvAlerts.mu.Unlock()
	kind := "person"
	if label != "person" {
		kind = "vehicle"
	}
	hdmiRemoteHub.broadcastJSON(map[string]any{"alert": map[string]any{"id": id, "camera": camera, "kind": kind, "at": at}})
}

// tvAlertPicture serves the picture of a recent alert to the TV menu (and
// to administrators).
func (s *Server) tvAlertPicture(w http.ResponseWriter, r *http.Request) {
	if !isKiosk(r) && !isAdmin(r) {
		writeErr(w, forbidden("only the TV menu shows the camera alerts"))
		return
	}
	id := r.PathValue("id")
	var img []byte
	tvAlerts.mu.Lock()
	for _, a := range tvAlerts.list {
		if a.ID == id && time.Since(a.At) < tvAlertTTL {
			img = a.JPEG
		}
	}
	tvAlerts.mu.Unlock()
	if img == nil {
		writeErr(w, notFound("this alert is over"))
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(img)
}

// detectionView is the local detection of the Surveillance settings.
func (s *Server) detectionView() map[string]any {
	builtin := detect.Installed()
	return map[string]any{
		"installed": nvr.ClassifierInstalled(),
		"builtin":   builtin,
		"hook":      !builtin && nvr.ClassifierInstalled(),
		"modelSize": detect.ModelBytes(),
		"tvAlerts":  s.nvrState().TVAlerts,
	}
}

func (s *Server) detectionRoutes() {
	s.admin("PUT /api/nvr/detection", func(r *http.Request) (any, error) {
		var req struct {
			TVAlerts bool `json:"tvAlerts"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		if err := s.store.Update(func(st *store.State) error {
			st.NVR.TVAlerts = req.TVAlerts
			return nil
		}); err != nil {
			return nil, err
		}
		s.audit(r, "nvr", map[bool]string{true: "Camera alerts shown on the TV", false: "Camera alerts no longer shown on the TV"}[req.TVAlerts])
		return s.detectionView(), nil
	})
	// Try the detection on a picture (the JPEG is the body): what the model
	// sees, and whether such an event would notify.
	s.admin("POST /api/nvr/detection/check", func(r *http.Request) (any, error) {
		if !nvr.ClassifierInstalled() {
			return nil, &Error{Status: http.StatusConflict, Msg: "the person and vehicle detection is not installed"}
		}
		b, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, 16<<20))
		if err != nil {
			return nil, badRequest("the picture is too big (16 MB at most)")
		}
		if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
			return nil, badRequest("send a JPEG picture")
		}
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		labels, err := nvr.Classify(ctx, b)
		if err != nil {
			return nil, &Error{Status: http.StatusBadGateway, Msg: "the detection failed: " + err.Error(), Err: err}
		}
		if labels == nil {
			labels = []string{}
		}
		label, filtered := nvr.Verdict(labels)
		return map[string]any{"labels": labels, "label": label, "notify": !filtered}, nil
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
}
