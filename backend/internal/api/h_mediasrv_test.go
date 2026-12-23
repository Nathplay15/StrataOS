package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/components"
	"strataos/internal/mediasrv"
	"strataos/internal/store"
	"strataos/internal/tvapps"
)

// The components (uninstall) and the install scripts follow the media
// server definitions, and the scripts pin the upstream signing keys.
func TestMediaServersComponentsAndScripts(t *testing.T) {
	fprs := map[string]string{"jellyfin": "4918AABC486CA052358D778D49023CD01DE21A7B", "plex": "6EFFEB478A6559D75C7C4FE706C521790B9CFFDE"}
	for _, d := range mediasrv.Servers {
		c := components.Find(d.ID)
		if c == nil {
			t.Fatalf("%s: no component", d.ID)
		}
		if !slices.Equal(c.Packages, d.Packages) || !slices.Contains(c.Services, d.Service) || !slices.Contains(c.Files, d.DropIn()) {
			t.Errorf("%s: component %+v", d.ID, c)
		}
		for _, p := range append(slices.Clone(d.Data), d.Repo...) {
			if !slices.Contains(c.Data, p) && !slices.Contains(c.Repo, p) {
				t.Errorf("%s: %s not removed with the component", d.ID, p)
			}
		}
		b, err := os.ReadFile("../../../packaging/scripts/" + d.Script)
		if err != nil {
			t.Fatal(err)
		}
		script := string(b)
		if !strings.Contains(script, fprs[d.ID]) || !strings.Contains(script, "--proto '=https'") {
			t.Errorf("%s: signing key not pinned", d.Script)
		}
		for _, r := range d.Repo {
			if !strings.Contains(script, r) && !strings.Contains(script, strings.TrimPrefix(r, "/etc/apt/sources.list.d/")) {
				t.Errorf("%s does not write %s", d.Script, r)
			}
		}
	}
}

func TestMediaServersView(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		st.Shares = append(st.Shares, &store.Share{Name: "Musique", Path: "/srv/strata/v1/Musique"}, &store.Share{Name: "Documents", Path: "/srv/strata/v1/Documents"},
			&store.Share{Name: "Films", Path: "/srv/strata/v1/Films", Encrypted: true})
		return nil
	})
	s.mediaServerRoutes()
	tok := s.sessions.create("admin", "admin", "192.0.2.10", time.Hour)
	call := func(method, path, body string) (int, []byte) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "192.0.2.10:5555"
		req.Header.Set("X-Strata", "1")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: cookieName, Value: tok})
		w := httptest.NewRecorder()
		s.mux.ServeHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}
	old := mediaNativeInstalled
	mediaNativeInstalled = func(*mediasrv.Def) bool { return false }
	t.Cleanup(func() { mediaNativeInstalled = old })
	code, body := call("GET", "/api/mediaservers", "")
	var views []mediaView
	if code != 200 || json.Unmarshal(body, &views) != nil || len(views) != 2 {
		t.Fatalf("%d %s", code, body)
	}
	jf := views[0]
	if jf.ID != "jellyfin" || jf.Mode != "" || len(jf.Binds) != 1 || jf.Binds[0].Share != "Musique" || jf.Binds[0].RW || len(jf.Plan) != 1 || jf.Plan[0].Kind != mediasrv.KindMusic {
		t.Errorf("jellyfin %+v", jf)
	}
	if views[1].License != "proprietary" {
		t.Error("Plex not marked proprietary")
	}
	// Not installed: nothing to set up, migrate, claim or update.
	for _, c := range [][2]string{{"POST", "/api/mediaservers/jellyfin/setup"}, {"PUT", "/api/mediaservers/plex/folders"}, {"POST", "/api/mediaservers/plex/update"}, {"POST", "/api/mediaservers/jellyfin/migrate"}} {
		if code, body := call(c[0], c[1], `{"folders":[]}`); code != 400 {
			t.Errorf("%v: %d %s", c, code, body)
		}
	}
	if code, _ := call("POST", "/api/mediaservers/emby/setup", ""); code != 404 {
		t.Errorf("unknown server: %d", code)
	}
	if code, body := call("POST", "/api/mediaservers/plex/claim", `{"code":"nope"}`); code != 400 || !strings.Contains(string(body), "plex.tv/claim") {
		t.Errorf("claim: %d %s", code, body)
	}
	if code, _ := call("GET", "/api/mediaservers/jellyfin/admin", ""); code != 404 {
		t.Errorf("admin: %d", code)
	}
	// Installed as a package: the TV opens it on its port.
	mediaNativeInstalled = func(d *mediasrv.Def) bool { return d.ID == "plex" }
	if p := localPort(map[string]string{}, tvapps.Builtin().Find("plex")); p != 32400 {
		t.Errorf("TV port %d", p)
	}
	if p := localPort(map[string]string{}, tvapps.Builtin().Find("jellyfin")); p != 0 {
		t.Errorf("TV port %d", p)
	}
}
