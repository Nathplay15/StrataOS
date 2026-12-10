package market

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// fakeFetch serves files of testdata by address.
func fakeFetch(t *testing.T, files map[string]string) StackFetcher {
	return func(ctx context.Context, u string) ([]byte, int, error) {
		name, ok := files[u]
		if !ok {
			return nil, 404, os.ErrNotExist
		}
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return b, 200, nil
	}
}

// The addresses people copy: a GitHub file page, a repository page, a
// branch page, a .zip archive.
func TestParseLocationForms(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/portainer/templates/blob/v3/templates.json":           "https https://raw.githubusercontent.com/portainer/templates/v3/templates.json ",
		"https://github.com/portainer/templates/raw/master/templates-2.0.json":    "https https://raw.githubusercontent.com/portainer/templates/master/templates-2.0.json ",
		"https://github.com/IceWhaleTech/CasaOS-AppStore":                         "git https://github.com/IceWhaleTech/CasaOS-AppStore.git ",
		"https://github.com/IceWhaleTech/CasaOS-AppStore/":                        "git https://github.com/IceWhaleTech/CasaOS-AppStore.git ",
		"https://github.com/IceWhaleTech/CasaOS-AppStore/tree/dev":                "git https://github.com/IceWhaleTech/CasaOS-AppStore.git dev",
		"https://github.com/IceWhaleTech/_appstore/archive/refs/heads/main.zip":   "zip https://github.com/IceWhaleTech/_appstore/archive/refs/heads/main.zip ",
		"https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages":       "https https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages ",
		"https://raw.githubusercontent.com/portainer/templates/v3/templates.json": "https https://raw.githubusercontent.com/portainer/templates/v3/templates.json ",
	} {
		l, err := ParseLocation(in)
		if got := l.Kind + " " + l.URL + " " + l.Ref; err != nil || got != want {
			t.Errorf("%s: %q %v, want %q", in, got, err, want)
		}
	}
	if _, err := ParseLocation("http://github.com/a/b"); err == nil {
		t.Error("plain http accepted")
	}
	if got := zipRawBase("https://github.com/IceWhaleTech/_appstore/archive/refs/heads/main.zip", "_appstore-main"); got != "https://raw.githubusercontent.com/IceWhaleTech/_appstore/main/Apps" {
		t.Errorf("raw base = %q", got)
	}
	if got := jsdelivrToRaw("https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages/apps/x/docker-compose.yml"); got != "https://raw.githubusercontent.com/IceWhaleTech/CasaOS-AppStore/gh-pages/apps/x/docker-compose.yml" {
		t.Errorf("jsdelivr = %q", got)
	}
}

// A trimmed Portainer v3 list (official templates): lower-case variables of
// a stack become the catalog's upper-case ones, Swarm stacks are left out.
func TestPortainerV3Sample(t *testing.T) {
	b, _ := os.ReadFile("testdata/portainer-v3.json")
	out, err := Convert(context.Background(), b, fakeFetch(t, map[string]string{
		"https://raw.githubusercontent.com/portainer/templates/HEAD/edge/grafana/docker-compose.yml":     "portainer-grafana-compose.yml",
		"https://raw.githubusercontent.com/portainer/templates/HEAD/stacks/wordpress/docker-compose.yml": "portainer-wordpress-compose.yml",
	}))
	if err != nil {
		t.Fatal(err)
	}
	cat, invalid, err := Parse(out)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]*App{}
	for i := range cat.Apps {
		ids[cat.Apps[i].ID] = &cat.Apps[i]
	}
	g := ids["grafana-dashboard"]
	if g == nil || !strings.Contains(g.Compose, "${GRAFANA_ADMIN}") || strings.Contains(g.Compose, "grafana_admin") {
		t.Fatalf("grafana: %+v, invalid %v", g, invalid)
	}
	if ids["wordpress"] == nil || ids["nginx"] == nil || ids["redis"] == nil {
		t.Fatalf("apps: %v, invalid %v", cat.Apps, invalid)
	}
	swarm := false
	for _, i := range invalid {
		swarm = swarm || strings.Contains(i.Error, "Swarm")
	}
	if !swarm {
		t.Errorf("the Swarm stack is not reported: %v", invalid)
	}
}

// Two templates of the same title: the second one gets a suffix.
func TestPortainerDuplicateTitles(t *testing.T) {
	b := []byte(`{"version":"3","templates":[{"type":1,"title":"Redis","image":"redis:7"},{"type":1,"title":"Redis","image":"redis:6"}]}`)
	out, err := Convert(context.Background(), b, fakeFetch(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	cat, _, _ := Parse(out)
	if len(cat.Apps) != 2 || cat.Apps[1].ID != "redis-2" {
		t.Fatalf("apps = %+v", cat.Apps)
	}
}

// A .zip archive of a CasaOS store (the real Jellyfin app of the official
// store): its top folder, the x-casaos texts dropped, the data folder a
// variable, a multi-line description on one line, a symbolic link ignored.
func TestCasaosZip(t *testing.T) {
	compose, _ := os.ReadFile("testdata/casaos-jellyfin.yml")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("CasaOS-AppStore-main/Apps/Jellyfin/docker-compose.yml")
	_, _ = w.Write(compose)
	w, _ = zw.Create("CasaOS-AppStore-main/Apps/Jellyfin/icon.png")
	_, _ = w.Write([]byte("png"))
	h := &zip.FileHeader{Name: "CasaOS-AppStore-main/Apps/Evil/docker-compose.yml"}
	h.SetMode(os.ModeSymlink | 0o777)
	w, _ = zw.CreateHeader(h)
	_, _ = w.Write([]byte("/etc/shadow"))
	_ = zw.Close()
	idx, err := zipCatalog(buf.Bytes(), "https://github.com/IceWhaleTech/CasaOS-AppStore/archive/refs/heads/main.zip")
	if err != nil {
		t.Fatal(err)
	}
	cat, invalid, err := Parse(idx)
	if err != nil || len(invalid) != 0 || len(cat.Apps) != 1 {
		t.Fatalf("parse: %v %v %d", err, invalid, len(cat.Apps))
	}
	a := cat.Apps[0]
	if a.ID != "jellyfin" || a.Name != "Jellyfin" || strings.Contains(a.Description, "\n") || a.Description == "" {
		t.Fatalf("app = %+v", a)
	}
	if strings.Contains(a.Compose, "x-casaos") || strings.Contains(a.Compose, "/DATA/AppData") || !strings.Contains(a.Compose, "${DATA_DIR}/config") {
		t.Fatalf("compose = %s", a.Compose)
	}
	if a.Icon != "https://raw.githubusercontent.com/IceWhaleTech/CasaOS-AppStore/main/Apps/Jellyfin/icon.png" || cat.Name != "CasaOS-AppStore" {
		t.Fatalf("icon %q, name %q", a.Icon, cat.Name)
	}
	if _, err := zipCatalog([]byte("<html>"), "https://example.com/x.zip"); err == nil {
		t.Fatal("a web page taken for an archive")
	}
}

// A trimmed ZimaOS store index (protocol v2): compose files fetched next to
// it, from GitHub when jsDelivr refuses them.
func TestZimaStore(t *testing.T) {
	b, _ := os.ReadFile("testdata/zima-index.json")
	base := "https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@gh-pages"
	out, err := Convert(context.Background(), b, fakeFetch(t, map[string]string{
		base + "/apps/com.icewhale.bentopdf/docker-compose.yml":                                                                 "zima-bentopdf.yml",
		"https://raw.githubusercontent.com/IceWhaleTech/CasaOS-AppStore/gh-pages/apps/org.icewhale.jellyfin/docker-compose.yml": "zima-jellyfin.yml",
	}))
	if err != nil {
		t.Fatal(err)
	}
	cat, invalid, err := Parse(out)
	if err != nil || len(invalid) != 0 {
		t.Fatalf("parse: %v %v", err, invalid)
	}
	var ids []string
	for _, a := range cat.Apps {
		ids = append(ids, a.ID+"="+a.Vars[0].Key)
	}
	if strings.Join(ids, " ") != "bentopdf=WEB_PORT jellyfin=WEB_PORT" {
		t.Fatalf("apps = %v", ids)
	}
	if !strings.HasPrefix(cat.Apps[0].Icon, base+"/apps/com.icewhale.bentopdf/") {
		t.Fatalf("icon = %q", cat.Apps[0].Icon)
	}
	// http base addresses are refused.
	var idx map[string]any
	_ = json.Unmarshal(b, &idx)
	idx["base_url"] = "http://example.com"
	bad, _ := json.Marshal(idx)
	if _, err := Convert(context.Background(), bad, fakeFetch(t, nil)); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http base: %v", err)
	}
}

// A web page instead of a list says what to give instead.
func TestConvertWebPage(t *testing.T) {
	_, err := Convert(context.Background(), []byte("\n<!DOCTYPE html><html>"), fakeFetch(t, nil))
	if err == nil || !strings.Contains(err.Error(), "web page") {
		t.Fatalf("err = %v", err)
	}
}
