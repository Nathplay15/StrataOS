package api

import (
	"archive/zip"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/jobs"
	"strataos/internal/store"
	"strataos/internal/takeout"
)

func writeTestZip(t *testing.T, p string, files map[string]string) {
	t.Helper()
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	f.Close()
}

// The albums and favourites of a Takeout become albums of Photos owned by
// the account; a second import completes an album of the same name
// instead of making another one.
func TestTakeoutAlbums(t *testing.T) {
	s := newTestServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		st.Photos.Albums = append(st.Photos.Albums, &store.Album{ID: "a1", Name: "Holidays", Owner: "alice", Items: []string{"/srv/strata/main/Photos/x.jpg"}},
			&store.Album{ID: "b1", Name: "Holidays", Owner: "bob", Items: []string{}})
		return nil
	})
	st := &takeout.State{
		Albums: map[string]*takeout.Album{
			"Takeout/Google Photos/Holidays": {Title: "Holidays", Items: []string{"Photos/2019/07/IMG_1.jpg", "Photos/x.jpg"}},
			"Takeout/Google Photos/Wedding":  {Title: "Wedding", Items: []string{"Photos/2020/05/IMG_2.jpg"}},
			"Takeout/Google Photos/Empty":    {Title: "Empty"},
		},
		Favorites: []string{"Photos/2019/07/IMG_1.jpg"},
	}
	made, err := s.takeoutAlbums("alice", "fr", "/srv/strata/main", st)
	if err != nil || made != 3 {
		t.Fatalf("made %d %v", made, err)
	}
	var albums []store.Album
	s.store.Read(func(x *store.State) {
		for _, a := range x.Photos.Albums {
			albums = append(albums, *a)
		}
	})
	if len(albums) != 4 {
		t.Fatalf("albums: %+v", albums)
	}
	hol := albums[0]
	if hol.ID != "a1" || len(hol.Items) != 2 || !slices.Contains(hol.Items, "/srv/strata/main/Photos/2019/07/IMG_1.jpg") {
		t.Fatalf("existing album not completed: %+v", hol)
	}
	if len(albums[1].Items) != 0 {
		t.Fatal("another account's album changed")
	}
	if albums[2].Name != "Wedding" || albums[2].Owner != "alice" || albums[3].Owner != "alice" || len(albums[3].Items) != 1 || albums[3].Name == "" {
		t.Fatalf("new albums: %+v", albums[2:])
	}
	// Again: nothing new.
	if made, _ := s.takeoutAlbums("alice", "fr", "/srv/strata/main", st); made != 0 {
		t.Fatalf("second run made %d", made)
	}
	// The Google favourites are also alice's favourites (once).
	var fav []string
	s.store.Read(func(x *store.State) { fav = x.User("alice").PhotoFavorites })
	if !slices.Equal(fav, []string{"/srv/strata/main/Photos/2019/07/IMG_1.jpg"}) {
		t.Fatalf("favourites: %v", fav)
	}
}

// A Takeout import that stops (a broken second part) keeps what it did: the
// folder says so, and running it again with a good part goes on, makes the
// album and removes the staging folder. "Start over" forgets a stopped one.
func TestTakeoutResumeRoute(t *testing.T) {
	s, admin := sttTestServer(t)
	s.takeoutRoutes()
	root := "/srv/strata/main"
	os.MkdirAll(filepath.Join(root, "Photos"), 0o755)
	gp := "Takeout/Google Photos/"
	writeTestZip(t, filepath.Join(root, "takeout-001.zip"), map[string]string{
		gp + "Photos from 2020/IMG_9.jpg": "nine",
		gp + "Trip/IMG_9.jpg":             "nine",
		gp + "Trip/metadata.json":         `{"title":"Trip to Rome"}`,
	})
	os.WriteFile(filepath.Join(root, "takeout-002.zip"), []byte("PK broken"), 0o644)
	start := func() jobs.Snapshot {
		w := admin.req("POST", "/api/migrations/takeout", map[string]any{"archives": []string{root + "/takeout-001.zip", root + "/takeout-002.zip"}, "dest": root + "/Photos"})
		if w.Code != 200 {
			t.Fatalf("start: %d %s", w.Code, w.Body.String())
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return waitJobDone(t, s, out)
	}
	if j := start(); j.Status == jobs.Success {
		t.Fatal("a broken part must stop the import")
	}
	w := admin.req("GET", "/api/migrations/takeout?dest="+url.QueryEscape(root+"/Photos"), nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"stopped":true`) || !strings.Contains(w.Body.String(), "takeout-001.zip") {
		t.Fatalf("pending: %d %s", w.Code, w.Body.String())
	}
	writeTestZip(t, filepath.Join(root, "takeout-002.zip"), map[string]string{
		gp + "Photos from 2020/IMG_9.jpg.json": `{"title":"IMG_9.jpg","photoTakenTime":{"timestamp":"1590000000"}}`,
		gp + "Trip/IMG_9.jpg.json":             `{"title":"IMG_9.jpg","photoTakenTime":{"timestamp":"1590000000"}}`,
	})
	// A part cut short (not given again) may hold a half-written file.
	half := filepath.Join(root, "Photos", takeoutStaging, "part-cutshort", "Takeout", "Google Photos", "Photos from 2020")
	os.MkdirAll(half, 0o700)
	os.WriteFile(filepath.Join(half, "HALF.jpg"), []byte("ha"), 0o644)
	j := start()
	if m, _ := filepath.Glob(filepath.Join(root, "Photos", "*", "*", "HALF.jpg")); len(m) > 0 {
		t.Fatalf("half-written file imported: %v", m)
	}
	if j.Status != jobs.Success || !strings.Contains(j.Log, "already extracted") || !strings.Contains(j.Log, "Albums in Photos: 1") {
		t.Fatalf("resume: %s %s", j.Status, j.Log)
	}
	if st, err := os.Stat(filepath.Join(root, "Photos", "2020", "05", "IMG_9.jpg")); err != nil || st.ModTime().Unix() != 1590000000 {
		t.Fatalf("photo: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "Photos", takeoutStaging)); err == nil {
		t.Fatal("staging left after success")
	}
	found := false
	s.store.Read(func(x *store.State) {
		for _, a := range x.Photos.Albums {
			found = found || (a.Name == "Trip to Rome" && slices.Contains(a.Items, filepath.Join(root, "Photos/2020/05/IMG_9.jpg")))
		}
	})
	if !found {
		t.Fatal("album not made")
	}
	os.MkdirAll(filepath.Join(root, "Photos", takeoutStaging, "part-x"), 0o700)
	if w := admin.req("DELETE", "/api/migrations/takeout?dest="+url.QueryEscape(root+"/Photos"), nil); w.Code != 200 {
		t.Fatalf("start over: %d %s", w.Code, w.Body.String())
	}
	if _, err := os.Stat(filepath.Join(root, "Photos", takeoutStaging)); err == nil {
		t.Fatal("start over left the staging folder")
	}
}

// The Dropbox sign-in: PKCE address, one code per sign-in, the token
// trade without a secret, rclone's token format, and the refusals.
func TestDropboxPKCE(t *testing.T) {
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		got = r.PostForm
		if r.PostForm.Get("code") == "bad-code-123" {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":"invalid_grant","error_description":"code doesn't exist or has expired"}`))
			return
		}
		w.Write([]byte(`{"access_token":"sl.AAA","token_type":"bearer","expires_in":14400,"refresh_token":"RRR","scope":"files.content.read","uid":"1","account_id":"dbid:x"}`))
	}))
	defer srv.Close()
	oldTok := dropboxTokenURL
	dropboxTokenURL = srv.URL
	t.Cleanup(func() { dropboxTokenURL = oldTok })

	state, u := dropboxStart("alice", "abcd1234efgh567")
	pu, _ := url.Parse(u)
	q := pu.Query()
	if pu.Host != "www.dropbox.com" || q.Get("client_id") != "abcd1234efgh567" || q.Get("code_challenge_method") != "S256" ||
		q.Get("token_access_type") != "offline" || q.Get("response_type") != "code" || q.Get("redirect_uri") != "" || len(q.Get("code_challenge")) != 43 {
		t.Fatalf("authorize address: %s", u)
	}
	if _, _, err := dropboxFinish(t.Context(), "bob", state, "the-code-1234567"); err == nil {
		t.Fatal("another account finished the sign-in")
	}
	tok, key, err := dropboxFinish(t.Context(), "alice", state, " the-code-1234567 ")
	if err != nil || key != "abcd1234efgh567" {
		t.Fatalf("finish: %v", err)
	}
	if got.Get("grant_type") != "authorization_code" || got.Get("code") != "the-code-1234567" || got.Get("client_id") != "abcd1234efgh567" ||
		len(got.Get("code_verifier")) != 128 || got.Get("client_secret") != "" {
		t.Fatalf("token request: %v", got)
	}
	var rt map[string]string
	if json.Unmarshal([]byte(tok), &rt) != nil || rt["access_token"] != "sl.AAA" || rt["refresh_token"] != "RRR" || rt["token_type"] != "bearer" {
		t.Fatalf("rclone token: %s", tok)
	}
	if exp, err := time.Parse(time.RFC3339Nano, rt["expiry"]); err != nil || time.Until(exp) < 3*time.Hour {
		t.Fatalf("expiry: %v", rt["expiry"])
	}
	if _, _, err := dropboxFinish(t.Context(), "alice", state, "the-code-1234567"); err == nil {
		t.Fatal("a sign-in was used twice")
	}
	state, _ = dropboxStart("alice", "abcd1234efgh567")
	if _, _, err := dropboxFinish(t.Context(), "alice", state, "bad-code-123"); err == nil || !strings.Contains(err.Error(), "refused the code") {
		t.Fatalf("bad code: %v", err)
	}
	state, _ = dropboxStart("alice", "abcd1234efgh567")
	if _, _, err := dropboxFinish(t.Context(), "alice", state, "x\ny"); err == nil {
		t.Fatal("bad characters accepted")
	}
}

// The routes: the app key is checked, the built-in one is used when none
// is given.
func TestDropboxRoutes(t *testing.T) {
	s := newTestServer(t)
	s.dropboxRoutes()
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "alice", Role: "user"})
		return nil
	})
	c := &jarClient{t: t, s: s, host: testHost, jar: map[string]string{cookieName: s.sessions.create("alice", "user", "192.0.2.9", time.Hour)}}
	if w := c.req("GET", "/api/migrations/dropbox", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"builtinKey":false`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if w := c.req("POST", "/api/migrations/dropbox/auth", map[string]string{"appKey": ""}); w.Code != 400 {
		t.Fatalf("no key: %d", w.Code)
	}
	if w := c.req("POST", "/api/migrations/dropbox/auth", map[string]string{"appKey": "a b\nc"}); w.Code != 400 {
		t.Fatalf("bad key: %d", w.Code)
	}
	old := dropboxAppKey
	dropboxAppKey = "builtin0key0123"
	t.Cleanup(func() { dropboxAppKey = old })
	w := c.req("POST", "/api/migrations/dropbox/auth", map[string]string{"appKey": ""})
	if w.Code != 200 || !strings.Contains(w.Body.String(), "client_id=builtin0key0123") {
		t.Fatalf("built-in key: %d %s", w.Code, w.Body.String())
	}
}
