package api

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"strataos/internal/camfaces"
	"strataos/internal/detect"
	"strataos/internal/nvr"
	"strataos/internal/store"
)

func camJPEG(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 200, 150)), nil); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// fakeDetection sees a person at the right of the picture, and the face
// given by the axis of its embedding when faces are asked.
func fakeDetection(t *testing.T, faceAxis *int) {
	t.Helper()
	oldI, oldD, oldF, oldDir := nvr.ClassifierInstalled, nvr.Detect, facesReady, camfaces.Dir
	t.Cleanup(func() { nvr.ClassifierInstalled, nvr.Detect, facesReady, camfaces.Dir = oldI, oldD, oldF, oldDir })
	camfaces.Dir = filepath.Join(t.TempDir(), "faces")
	nvr.ClassifierInstalled = func() bool { return true }
	facesReady = func() bool { return false }
	nvr.Detect = func(_ context.Context, _ []byte, o detect.Options) (detect.Result, error) {
		r := detect.Result{Objects: []detect.Object{{Label: "person", Score: 0.9, Box: &detect.Box{X: 0.7, Y: 0.2, W: 0.1, H: 0.6}}}}
		if o.Faces {
			e := make([]int8, detect.FaceDim)
			e[*faceAxis] = 120
			r.Faces = []detect.Face{{Box: detect.Box{X: 0.72, Y: 0.22, W: 0.05, H: 0.07}, Score: 0.9, Emb: e}}
		}
		return r, nil
	}
}

func TestDetectionRulesAndFaces(t *testing.T) {
	s := newTestServer(t)
	s.nvrRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "root", Role: "admin"}, &store.User{Username: "bob", Role: "user"})
		st.NVR.Cameras = []*store.Camera{{ID: "door1", Name: "Door", URL: "rtsp://192.0.2.1/a", Enabled: false}, {ID: "yard1", Name: "Yard", URL: "rtsp://192.0.2.2/a", Enabled: false}}
		return nil
	})
	axis := 1
	fakeDetection(t, &axis)
	admin, bob := albumClient(t, s, "root", "admin"), albumClient(t, s, "bob", "user")
	pic := camJPEG(t)
	check := func(q string) map[string]any {
		t.Helper()
		code, out := admin.rawPost("/api/nvr/detection/check?"+q, pic)
		if code != 200 {
			t.Fatalf("check %s: %d %v", q, code, out)
		}
		return out
	}

	// Rules: validated, ids given.
	if code, out := admin.do("PUT", "/api/nvr/detection/rules", map[string]any{"rules": []map[string]any{{"objects": []string{"person"}, "camera": "nope", "enabled": true}}}); code != 400 {
		t.Fatalf("unknown camera: %d %v", code, out)
	}
	if code, _ := bob.do("PUT", "/api/nvr/detection/rules", map[string]any{"rules": []any{}}); code != http.StatusForbidden {
		t.Fatalf("member: %d", code)
	}
	rule := map[string]any{"name": "Someone at the door", "enabled": true, "camera": "door1", "objects": []string{"person"},
		"zones": `[{"x":0.5,"y":0,"w":0.5,"h":1}]`, "from": "22:00", "to": "07:00"}
	code, out := admin.do("PUT", "/api/nvr/detection/rules", map[string]any{"rules": []any{rule}})
	if code != 200 {
		t.Fatalf("rules: %d %v", code, out)
	}
	rules := out["rules"].([]any)
	if len(rules) != 1 || rules[0].(map[string]any)["id"] == "" {
		t.Fatalf("rule id: %v", rules)
	}

	// At night at the door: the rule's title; in the day: nothing; the yard
	// has no rule: every person notifies.
	if out := check("camera=door1&at=23:10"); out["notify"] != true || out["subject"] != "Someone at the door" || !strings.Contains(out["message"].(string), "Someone in front of camera Door") {
		t.Fatalf("night: %v", out)
	}
	if out := check("camera=door1&at=12:00"); out["notify"] != false {
		t.Fatalf("day: %v", out)
	}
	if out := check("camera=yard1&at=12:00"); out["notify"] != true || out["subject"] != "Person detected" {
		t.Fatalf("yard: %v", out)
	}
	if code, _ := admin.rawPost("/api/nvr/detection/check?at=25:00", pic); code != 400 {
		t.Fatal("invalid time")
	}

	// Light mode.
	if code, out := admin.do("PUT", "/api/nvr/detection", map[string]any{"light": true}); code != 200 || out["light"] != true || out["threads"] != float64(1) {
		t.Fatalf("light: %d %v", code, out)
	}

	// Faces: refused until installed, then opt-in, per camera.
	if code, _ := admin.do("PUT", "/api/nvr/faces", map[string]any{"enabled": true}); code != http.StatusConflict {
		t.Fatalf("not installed: %d", code)
	}
	facesReady = func() bool { return true }
	if code, _ := admin.do("PUT", "/api/nvr/faces/cameras/door1", map[string]any{"faces": true}); code != 400 {
		t.Fatal("camera before the NAS: refused")
	}
	if code, _ := admin.do("PUT", "/api/nvr/faces", map[string]any{"enabled": true}); code != 200 {
		t.Fatal("faces on")
	}
	if code, _ := admin.do("PUT", "/api/nvr/faces/cameras/door1", map[string]any{"faces": true}); code != 200 {
		t.Fatal("door camera on")
	}
	if out := check("camera=door1&at=23:10"); out["unknown"] != float64(1) || !strings.Contains(out["message"].(string), "Someone unknown") {
		t.Fatalf("unknown face: %v", out)
	}
	if _, n := camfaces.Count(); n != 0 {
		t.Fatal("a check learns nothing")
	}
	// Taught from a photo, then named.
	code, out = admin.rawPost("/api/nvr/faces/photo", pic)
	if code != 200 || len(out["unknown"].([]any)) != 1 {
		t.Fatalf("photo: %d %v", code, out)
	}
	uid := out["unknown"].([]any)[0].(string)
	if w := admin.req("GET", "/api/nvr/faces/"+uid+"/picture", nil); w.Code != 200 || w.Body.Bytes()[0] != 0xff {
		t.Fatalf("picture: %d", w.Code)
	}
	if w := bob.req("GET", "/api/nvr/faces/"+uid+"/picture", nil); w.Code != http.StatusForbidden {
		t.Fatalf("member reads a face: %d", w.Code)
	}
	if code, out := admin.do("POST", "/api/nvr/faces/"+uid+"/name", map[string]any{"name": "Alice"}); code != 200 || out["id"] == "" {
		t.Fatalf("name: %d %v", code, out)
	}
	if out := check("camera=door1&at=23:10"); !strings.Contains(out["message"].(string), "Alice in front of camera Door") {
		t.Fatalf("Alice: %v", out)
	}
	code, out = admin.do("GET", "/api/nvr/faces", nil)
	if code != 200 || len(out["people"].([]any)) != 1 || out["enabled"] != true {
		t.Fatalf("faces list: %d %v", code, out)
	}
	// Only strangers: Alice no longer notifies.
	rule["who"] = "unknown"
	_, _ = admin.do("PUT", "/api/nvr/detection/rules", map[string]any{"rules": []any{rule}})
	if out := check("camera=door1&at=23:10"); out["notify"] != false {
		t.Fatalf("Alice is known: %v", out)
	}
	axis = 40
	if out := check("camera=door1&at=23:10"); out["notify"] != true {
		t.Fatalf("a stranger: %v", out)
	}

	// Off for the NAS: everything deleted, cameras off.
	if code, _ := admin.do("PUT", "/api/nvr/faces", map[string]any{"enabled": false}); code != 200 {
		t.Fatal("faces off")
	}
	if _, err := os.Stat(camfaces.Dir); !os.IsNotExist(err) {
		t.Fatal("face data deleted")
	}
	n := s.nvrState()
	if n.Faces || n.Cameras[0].Faces {
		t.Fatal("flags off")
	}
	if w := admin.req("GET", "/api/nvr/faces/"+uid+"/picture", nil); w.Code != 404 {
		t.Fatal("no picture when off")
	}

	// A deleted camera takes its rules with it.
	if code, _ := admin.do("DELETE", "/api/nvr/cameras/door1", nil); code != 200 {
		t.Fatal("delete camera")
	}
	if len(s.nvrState().Rules) != 0 {
		t.Fatal("rule of the deleted camera kept")
	}
}

func TestMotionAlertBusy(t *testing.T) {
	n := store.NVR{Rules: []*store.DetectRule{{Enabled: true, Camera: "c", Objects: []string{"person"}, Name: "Night"}}}
	at := time.Date(2026, 12, 24, 12, 0, 0, 0, time.Local)
	notify, subject, msg, _ := motionAlert(n, "c", "Door", at, motionAnalysis{Busy: true})
	if !notify || subject != "Night" || !strings.Contains(msg, "too busy") {
		t.Fatalf("busy NAS, rule active: warned (%v %q %q)", notify, subject, msg)
	}
	if notify, _, _, _ := motionAlert(store.NVR{}, "c", "Door", at, motionAnalysis{Filtered: true, Seen: nvr.Seen{Analyzed: true}}); notify {
		t.Fatal("no rule, only shadows: quiet")
	}
}
