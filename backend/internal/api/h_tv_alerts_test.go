package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"strataos/internal/detect"
	"strataos/internal/nvr"
	"strataos/internal/store"
)

func TestDetectionCheckAndTVAlert(t *testing.T) {
	s := newTestServer(t)
	s.detectionRoutes()
	s.hdmiRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "root", Role: "admin"}, &store.User{Username: "bob", Role: "user"})
		return nil
	})
	oldI, oldC := nvr.ClassifierInstalled, nvr.Detect
	t.Cleanup(func() { nvr.ClassifierInstalled, nvr.Detect = oldI, oldC })
	nvr.ClassifierInstalled = func() bool { return false }
	admin := albumClient(t, s, "root", "admin")
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "https://"+testHost+"/api/nvr/detection/check", strings.NewReader(body))
		r.Header.Set("Origin", "https://"+testHost)
		for k, v := range admin.jar {
			r.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}
	if w := post("\xff\xd8jpeg"); w.Code != http.StatusConflict {
		t.Fatalf("not installed: %d %s", w.Code, w.Body)
	}
	nvr.ClassifierInstalled = func() bool { return true }
	nvr.Detect = func(ctx context.Context, b []byte, _ detect.Options) (detect.Result, error) {
		if strings.Contains(string(b), "car") {
			return detect.Result{Objects: []detect.Object{{Label: "car"}}}, nil
		}
		return detect.Result{}, nil
	}
	if w := post("not a picture"); w.Code != http.StatusBadRequest {
		t.Fatalf("not a JPEG: %d", w.Code)
	}
	if w := post("\xff\xd8car"); w.Code != 200 || !strings.Contains(w.Body.String(), `"label":"car"`) || !strings.Contains(w.Body.String(), `"notify":true`) {
		t.Fatalf("car: %d %s", w.Code, w.Body)
	}
	if w := post("\xff\xd8leaves"); w.Code != 200 || !strings.Contains(w.Body.String(), `"notify":false`) {
		t.Fatalf("leaves: %d %s", w.Code, w.Body)
	}

	// The alert's picture: for the TV menu and administrators only, a few minutes.
	tvAlert("Door", "person", time.Now(), []byte("\xff\xd8door"))
	tvAlerts.mu.Lock()
	id := tvAlerts.list[len(tvAlerts.list)-1].ID
	tvAlerts.mu.Unlock()
	if w := admin.req("GET", "/api/tv/alerts/"+id, nil); w.Code != 200 || w.Body.String() != "\xff\xd8door" {
		t.Fatalf("admin picture: %d", w.Code)
	}
	if code, _ := albumClient(t, s, "bob", "user").do("GET", "/api/tv/alerts/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("member reads the alert picture: %d", code)
	}
	tvAlert("Old", "car", time.Now().Add(-time.Hour), []byte("\xff\xd8old"))
	tvAlerts.mu.Lock()
	old := tvAlerts.list[len(tvAlerts.list)-1].ID
	tvAlerts.mu.Unlock()
	if w := admin.req("GET", "/api/tv/alerts/"+old, nil); w.Code != http.StatusNotFound {
		t.Fatalf("old alert still served: %d", w.Code)
	}
	// The setting.
	if code, out := admin.do("PUT", "/api/nvr/detection", map[string]any{"tvAlerts": true}); code != 200 || out["tvAlerts"] != true {
		t.Fatalf("tv alerts on: %d %v", code, out)
	}
	if code, _ := admin.do("POST", "/api/nvr/detection/test", map[string]any{}); code != http.StatusConflict {
		t.Fatalf("test without a TV menu: %d", code)
	}
}
