package api

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"strataos/internal/music"
	"strataos/internal/store"
)

// musicServer: a "Music" share alice and bob read, a "Private" one only
// alice reads, three songs.
func musicServer(t *testing.T) (*Server, map[string]*jarClient, map[string]string) {
	t.Helper()
	music.DisableTools()
	s := newTestServer(t)
	s.musicRoutes()
	oldG, oldL := musicGroupsOf, musicGroups
	musicGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	musicGroups = func() []string { return []string{"famille"} }
	t.Cleanup(func() { musicGroupsOf, musicGroups = oldG, oldL })
	root := t.TempDir()
	songs := map[string]string{
		"shared":  filepath.Join(root, "Music", "Queen", "Jazz", "01 - Mustapha.mp3"),
		"shared2": filepath.Join(root, "Music", "Queen", "Jazz", "02 - Fat Bottomed Girls.mp3"),
		"private": filepath.Join(root, "Private", "Me", "Demo", "01 - Secret song.mp3"),
	}
	for _, p := range songs {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, []byte("ID3"), 0o644)
	}
	_ = os.WriteFile(filepath.Join(filepath.Dir(songs["shared"]), "cover.jpg"), []byte(pngBytesMusic), 0o644)
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		st.Shares = append(st.Shares,
			&store.Share{Name: "Music", Path: filepath.Join(root, "Music"), Permissions: map[string]string{"alice": "rw", "bob": "ro"}},
			&store.Share{Name: "Private", Path: filepath.Join(root, "Private"), Permissions: map[string]string{"alice": "rw"}})
		st.MusicApp.Shares = []string{"Music", "Private"}
		return nil
	})
	x, _, err := s.musicData()
	if err != nil {
		t.Fatal(err)
	}
	if n, err := x.Scan(context.Background(), s.musicRoots(), t.Logf); err != nil || n != 3 {
		t.Fatalf("scan: %d %v", n, err)
	}
	ids := map[string]string{}
	for k, p := range songs {
		ids[k] = music.TrackID(p)
	}
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c, ids
}

// A tiny PNG (signature and header are enough for the type check).
const pngBytesMusic = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"

func TestMusicLibraryFollowsPermissions(t *testing.T) {
	_, c, ids := musicServer(t)
	alice, bob, carl := c["alice"], c["bob"], c["carl"]
	if code, out := alice.do("GET", "/api/music", nil); code != 200 || out["count"].(float64) != 3 || len(out["albums"].([]any)) != 2 {
		t.Fatalf("alice library: %d %v", code, out)
	}
	if code, out := bob.do("GET", "/api/music", nil); code != 200 || out["count"].(float64) != 2 {
		t.Fatalf("bob library: %d %v", code, out)
	}
	if code, out := carl.do("GET", "/api/music", nil); code != 200 || out["count"].(float64) != 0 {
		t.Fatalf("carl library: %d %v", code, out)
	}
	_, out := bob.do("GET", "/api/music/tracks?q=secret", nil)
	if len(out["tracks"].([]any)) != 0 {
		t.Fatalf("bob finds a private song: %v", out)
	}
	_, out = alice.do("GET", "/api/music/tracks?q=mustapha", nil)
	tr := out["tracks"].([]any)
	if len(tr) != 1 || tr[0].(map[string]any)["artist"] != "Queen" || tr[0].(map[string]any)["album"] != "Jazz" {
		t.Fatalf("search: %v", out)
	}
	// Genres and folders: only of the songs the account may read.
	_, out = bob.do("GET", "/api/music", nil)
	for _, d := range out["dirs"].([]any) {
		if strings.Contains(d.(map[string]any)["path"].(string), "Private") {
			t.Fatalf("bob sees a private folder: %v", out["dirs"])
		}
	}
	if _, ok := out["genres"].([]any); !ok {
		t.Fatalf("no genres: %v", out)
	}
	_, out = alice.do("GET", "/api/music", nil)
	dir := out["dirs"].([]any)[0].(map[string]any)
	_, out = alice.do("GET", "/api/music/tracks?dir="+url.QueryEscape(dir["path"].(string)), nil)
	if len(out["tracks"].([]any)) != int(dir["tracks"].(float64)) {
		t.Fatalf("songs of folder %v: %v", dir, out)
	}
	_, out = carl.do("GET", "/api/music/tracks?dir="+url.QueryEscape(dir["path"].(string)), nil)
	if len(out["tracks"].([]any)) != 0 {
		t.Fatalf("carl lists a folder: %v", out)
	}
	// A song another account may not read: no stream, no cover, no favourite.
	for _, rq := range []struct{ m, p string }{
		{"GET", "/api/music/play/" + ids["private"]}, {"GET", "/api/music/cover/" + ids["private"]}, {"PUT", "/api/music/favorites/" + ids["private"]},
	} {
		if w := bob.req(rq.m, rq.p, map[string]any{"on": true}); w.Code != http.StatusNotFound {
			t.Errorf("bob %s %s: %d, want 404", rq.m, rq.p, w.Code)
		}
	}
	// The folder picture is the album cover, sandboxed.
	if w := bob.req("GET", "/api/music/cover/"+ids["shared"], nil); w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("cover: %d %v", w.Code, w.Header())
	}
	if w := carl.req("GET", "/api/music/cover/"+ids["shared"], nil); w.Code != http.StatusNotFound {
		t.Fatalf("carl gets the cover: %d", w.Code)
	}
	// Favourites are per account.
	if code, _ := bob.do("PUT", "/api/music/favorites/"+ids["shared"], map[string]any{"on": true}); code != 200 {
		t.Fatal("favourite")
	}
	_, out = bob.do("GET", "/api/music/tracks?favorites=1", nil)
	if len(out["tracks"].([]any)) != 1 {
		t.Fatalf("bob favourites: %v", out)
	}
	_, out = alice.do("GET", "/api/music/tracks?favorites=1", nil)
	if len(out["tracks"].([]any)) != 0 {
		t.Fatalf("alice sees bob's favourites: %v", out)
	}
}

func TestMusicPlaylists(t *testing.T) {
	_, c, ids := musicServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]
	code, pl := alice.do("POST", "/api/music/playlists", map[string]any{"name": "Road trip", "tracks": []string{ids["shared"], ids["private"]}})
	if code != 200 || pl["count"].(float64) != 2 {
		t.Fatalf("create: %d %v", code, pl)
	}
	id := pl["id"].(string)
	// A song the caller cannot read cannot be put in a playlist.
	if code, _ := bob.do("POST", "/api/music/playlists", map[string]any{"name": "x", "tracks": []string{ids["private"]}}); code != http.StatusNotFound {
		t.Fatalf("bob adds a private song: %d", code)
	}
	// Private: nobody else sees, changes, shares or deletes it, not even an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"GET", "/api/music/playlists/" + id}, {"PUT", "/api/music/playlists/" + id}, {"DELETE", "/api/music/playlists/" + id},
			{"PUT", "/api/music/playlists/" + id + "/share"},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"name": "pwned", "users": []string{name}}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if _, out := cl.do("GET", "/api/music/playlists", nil); len(out["playlists"].([]any)) != 0 {
			t.Errorf("%s lists alice's playlist", name)
		}
	}
	// Shared with the group, with editing: bob sees only the song he may read.
	if code, out := alice.do("PUT", "/api/music/playlists/"+id+"/share", map[string]any{"groups": []string{"famille"}, "edit": true}); code != 200 {
		t.Fatalf("share: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/music/playlists/"+id+"/share", map[string]any{"users": []string{"ghost"}}); code != http.StatusBadRequest {
		t.Fatalf("share with an unknown account: %d", code)
	}
	_, out := bob.do("GET", "/api/music/playlists/"+id, nil)
	if out["count"].(float64) != 1 || out["hidden"].(float64) != 1 || out["share"] != nil || out["canEdit"] != true {
		t.Fatalf("bob's view: %v", out)
	}
	// bob rewrites the list he sees: alice's private song stays.
	if code, out := bob.do("PUT", "/api/music/playlists/"+id, map[string]any{"tracks": []string{ids["shared2"], ids["shared"]}}); code != 200 || out["count"].(float64) != 2 {
		t.Fatalf("bob edits: %d %v", code, out)
	}
	_, out = alice.do("GET", "/api/music/playlists/"+id, nil)
	if out["count"].(float64) != 3 {
		t.Fatalf("alice's song lost: %v", out)
	}
	// Only the owner renames, shares or deletes.
	if code, _ := bob.do("PUT", "/api/music/playlists/"+id, map[string]any{"name": "Mine"}); code != http.StatusForbidden {
		t.Fatalf("bob renames: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/music/playlists/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes: %d", code)
	}
	if code, _ := carl.do("GET", "/api/music/playlists/"+id, nil); code != http.StatusNotFound {
		t.Fatalf("carl outside the group: %d", code)
	}
	if code, _ := alice.do("DELETE", "/api/music/playlists/"+id, nil); code != 200 {
		t.Fatal("delete")
	}
}

func TestMusicOffAndSettings(t *testing.T) {
	s, c, _ := musicServer(t)
	alice, admin := c["alice"], c["admin"]
	if code, _ := alice.do("GET", "/api/music/settings", nil); code != http.StatusForbidden {
		t.Fatalf("settings for a user: %d", code)
	}
	if code, out := admin.do("PUT", "/api/music/settings", map[string]any{"shares": []string{"Nope"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown share: %d %v", code, out)
	}
	if code, out := admin.do("PUT", "/api/music/settings", map[string]any{"off": true}); code != 200 || out["off"] != true {
		t.Fatalf("turn off: %d %v", code, out)
	}
	if code, _ := alice.do("GET", "/api/music", nil); code != http.StatusForbidden {
		t.Fatalf("app off: %d", code)
	}
	var off []string
	s.store.Read(func(st *store.State) { off = appsOff(st) })
	if len(off) != 1 || off[0] != "music" {
		t.Fatalf("appsOff %v", off)
	}
	// A renamed share is followed.
	_ = s.store.Update(func(st *store.State) error { st.MusicApp.FollowShare("Music", "Musique"); return nil })
	s.store.Read(func(st *store.State) { off = st.MusicApp.Shares })
	if off[0] != "Musique" {
		t.Fatalf("follow %v", off)
	}
}

// A configuration file without music (older, or none to save) is previewed
// without a crash.
func TestMusicPlanWithoutMusic(t *testing.T) {
	s := newTestServer(t)
	if sec := s.musicPlan(nil, nil); len(sec.Items) != 0 {
		t.Fatalf("items: %v", sec.Items)
	}
}
