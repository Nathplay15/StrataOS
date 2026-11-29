package market

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

// FuzzConvert feeds arbitrary Portainer template lists to Convert: no panic,
// and a converted catalog must read back as a native one with every app
// still valid (what the administrator approves is what gets installed).
func FuzzConvert(f *testing.F) {
	f.Add([]byte(`[{"type":1,"title":"Nginx","image":"nginx:1.27","ports":["8080:80/tcp"],"env":[{"name":"A","default":"b"}],"volumes":[{"container":"/data","bind":"/srv/strata/x"}]}]`), "services:\n  web:\n    image: nginx\n")
	f.Add([]byte(`{"templates":[{"type":3,"title":"Stack","repository":{"url":"https://github.com/me/tpl","stackfile":"a/docker-compose.yml"}}]}`), "services:\n  web:\n    image: nginx:1.27\n    ports:\n      - \"8080:80\"\n")
	f.Add([]byte(`[{"type":1,"title":"aéééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééééé","image":"a","description":"x"}]`), "")
	f.Fuzz(func(t *testing.T, b []byte, compose string) {
		fetch := func(context.Context, string) ([]byte, int, error) { return []byte(compose), 200, nil }
		out, err := Convert(context.Background(), b, fetch)
		if err != nil {
			return
		}
		var raw struct {
			Apps []json.RawMessage `json:"apps"`
		}
		if err := json.Unmarshal(out, &raw); err != nil {
			t.Fatalf("converted catalog is not JSON: %v", err)
		}
		cat, bad, err := Parse(out)
		if err != nil {
			t.Fatalf("converted catalog does not read back: %v\n%s", err, out)
		}
		if len(cat.Apps) != len(raw.Apps) {
			t.Fatalf("%d of %d converted apps rejected on reading back: %+v", len(raw.Apps)-len(cat.Apps), len(raw.Apps), bad)
		}
		for _, a := range cat.Apps {
			if strings.ContainsRune(a.Name+a.Description, utf8.RuneError) && !strings.ContainsRune(string(b), utf8.RuneError) && !strings.Contains(strings.ToLower(string(b)), `\\ufffd`) && utf8.Valid(b) {
				t.Fatalf("app %s: a character was cut in two: %q", a.ID, a.Name+" / "+a.Description)
			}
			for _, s := range []string{a.Name, a.Description, a.Maintainer, a.Category} {
				if !utf8.ValidString(s) {
					t.Fatalf("app %s: invalid UTF-8 in %q", a.ID, s)
				}
			}
		}
	})
}

// FuzzCasaosApp converts arbitrary CasaOS compose files: no panic, valid
// UTF-8 metadata, an id usable as a folder name.
func FuzzCasaosApp(f *testing.F) {
	f.Add("jellyfin", []byte("name: jellyfin\nservices:\n  jellyfin:\n    image: linuxserver/jellyfin:10.9\n    ports:\n      - target: 8096\n        published: \"8096\"\n    volumes:\n      - type: bind\n        source: /DATA/AppData/$AppID/config\n        target: /config\n    environment:\n      TZ: $TZ\nx-casaos:\n  main: jellyfin\n  title:\n    en_US: Jellyfin\n  description:\n    en_US: Media\n"))
	f.Add("../x", []byte("services:\n  a:\n    image: b\n"))
	f.Fuzz(func(t *testing.T, folder string, b []byte) {
		a := casaosApp(folder, b, "")
		if a == nil {
			return
		}
		if a.ID != "" && !appIDRe.MatchString(a.ID) {
			t.Fatalf("bad id %q from folder %q", a.ID, folder)
		}
		for _, s := range []string{a.Name, a.Description, a.Maintainer, a.Category} {
			if !utf8.ValidString(s) && utf8.ValidString(folder) && utf8.Valid(b) {
				t.Fatalf("invalid UTF-8 in %q", s)
			}
		}
	})
}

// FuzzBindSource: a relative bind mount never resolves outside the stack folder.
func FuzzBindSource(f *testing.F) {
	for _, s := range []string{".", "./data", "../x", "./a/../../b", "..", "/srv/strata/x", "~/x", "named", "./a/./../.."} {
		f.Add(s)
	}
	const stack = "/srv/strata/apps/demo"
	f.Fuzz(func(t *testing.T, src string) {
		p, err := bindSource(src, stack)
		if err != nil || p == "" || strings.HasPrefix(src, "/") {
			return
		}
		if p != stack && !strings.HasPrefix(p, stack+"/") {
			t.Fatalf("bindSource(%q) = %q leaves %s", src, p, stack)
		}
	})
}

func TestCutKeepsWholeCharacters(t *testing.T) {
	if got := cut("a"+strings.Repeat("é", 40), 64); got != "a"+strings.Repeat("é", 31) {
		t.Fatalf("cut = %q", got)
	}
	if got := cut("abc", 2); got != "ab" {
		t.Fatalf("cut = %q", got)
	}
}
