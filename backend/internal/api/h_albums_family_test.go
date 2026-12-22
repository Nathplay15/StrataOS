package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"strataos/internal/photos"
	"strataos/internal/store"
)

// familyIndex loads a photo index with these paths (restored afterwards).
func familyIndex(t *testing.T, paths ...string) {
	t.Helper()
	old := photos.Dir
	photos.Dir = t.TempDir()
	write := func(items []photos.Item) {
		b, _ := json.Marshal(map[string]any{"updated": time.Now(), "version": 2, "items": items})
		if err := os.WriteFile(filepath.Join(photos.Dir, "index.json"), b, 0o600); err != nil {
			t.Fatal(err)
		}
		photos.Default.Load()
	}
	var items []photos.Item
	for i, p := range paths {
		items = append(items, photos.Item{Path: p, Date: int64(1700000000 + i), Mtime: 1, Size: 10})
	}
	write(items)
	t.Cleanup(func() { write([]photos.Item{}); photos.Dir = old })
}

const (
	alicePhoto  = "/srv/strata/alice/plage.jpg"
	alicePhoto2 = "/srv/strata/alice/dune.jpg"
	mariePhoto  = "/srv/strata/marie/gateau.jpg"
	secretPhoto = "/srv/strata/secret/cache.jpg"
)

// familyServer: alice owns albums; marie and bob are family (bob through the
// group "famille"), eve is not. Each has her own share; "secret" is open to
// alice only.
func familyServer(t *testing.T) (*Server, map[string]*jarClient) {
	t.Helper()
	s := newTestServer(t)
	s.albumRoutes()
	s.photoRoutes()
	familyIndex(t, alicePhoto, alicePhoto2, mariePhoto, secretPhoto)
	groups := map[string][]string{"bob": {"famille"}, "eve": {"autres"}}
	oldG, oldL := albumUserGroups, albumGroupList
	albumUserGroups = func(u string) []string { return groups[u] }
	albumGroupList = func() []string { return []string{"famille", "autres"} }
	t.Cleanup(func() { albumUserGroups, albumGroupList = oldG, oldL })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "marie", "bob", "eve"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user", FullName: strings.ToUpper(u[:1]) + u[1:]})
		}
		st.Shares = append(st.Shares,
			&store.Share{Name: "alice", Path: "/srv/strata/alice", Permissions: map[string]string{"alice": "rw"}},
			&store.Share{Name: "marie", Path: "/srv/strata/marie", Permissions: map[string]string{"marie": "rw"}},
			&store.Share{Name: "secret", Path: "/srv/strata/secret", Permissions: map[string]string{"alice": "rw"}})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "marie", "bob", "eve"} {
		c[u] = albumClient(t, s, u, "user")
	}
	return s, c
}

func albumPaths(t *testing.T, c *jarClient, id string) ([]string, int) {
	t.Helper()
	code, out := c.do("GET", "/api/photos?album="+id, nil)
	var paths []string
	items, _ := out["items"].([]any)
	for _, it := range items {
		paths = append(paths, it.(map[string]any)["path"].(string))
	}
	return paths, code
}

func listAlbums(t *testing.T, c *jarClient) []map[string]any {
	t.Helper()
	w := c.req("GET", "/api/photos/albums", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("albums: %d", w.Code)
	}
	var list []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	return list
}

func TestFamilyAlbumRolesAndContributions(t *testing.T) {
	s, c := familyServer(t)
	code, out := c["alice"].do("POST", "/api/photos/albums", map[string]any{"name": "Vacances 2026", "items": []string{alicePhoto, secretPhoto}})
	if code != http.StatusOK {
		t.Fatalf("create: %d %v", code, out)
	}
	id := out["id"].(string)

	// Unknown group and bad role refuse the whole list.
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", map[string]any{"members": []map[string]any{{"name": "nope", "group": true, "role": "view"}}}); code != http.StatusBadRequest {
		t.Fatalf("unknown group: %d", code)
	}
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", map[string]any{"members": []map[string]any{{"name": "marie", "role": "admin"}}}); code != http.StatusBadRequest {
		t.Fatalf("bad role: %d", code)
	}
	share := map[string]any{"members": []map[string]any{{"name": "marie", "role": "add"}, {"name": "famille", "group": true, "role": "view"}}}
	if code, out := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", share); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, out)
	}

	// Roles as listed.
	role := func(u string) string {
		for _, a := range listAlbums(t, c[u]) {
			if a["id"] == id {
				return a["role"].(string)
			}
		}
		return ""
	}
	if r := role("alice"); r != "owner" {
		t.Fatalf("alice role %q", r)
	}
	if r := role("marie"); r != "add" {
		t.Fatalf("marie role %q", r)
	}
	if r := role("bob"); r != "view" {
		t.Fatalf("bob (group famille) role %q", r)
	}
	if r := role("eve"); r != "" {
		t.Fatalf("eve sees the album: %q", r)
	}

	// eve cannot reach it in any way.
	if _, code := albumPaths(t, c["eve"], id); code != http.StatusNotFound {
		t.Fatalf("eve photos: %d", code)
	}
	for _, try := range []struct{ m, p string }{
		{"GET", "/api/photos/albums/" + id + "/comments"},
		{"POST", "/api/photos/albums/" + id + "/comments"},
		{"PUT", "/api/photos/albums/" + id + "/like"},
		{"PUT", "/api/photos/albums/" + id},
	} {
		if code, _ := c["eve"].do(try.m, try.p, map[string]any{"text": "hi", "on": true, "add": []string{}}); code != http.StatusNotFound {
			t.Errorf("eve %s %s: %d, want 404", try.m, try.p, code)
		}
	}

	// A viewer adds nothing; a contributor adds only what she can read.
	if code, _ := c["bob"].do("PUT", "/api/photos/albums/"+id, map[string]any{"add": []string{mariePhoto}}); code != http.StatusForbidden {
		t.Fatalf("bob adds: %d", code)
	}
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"add": []string{secretPhoto}}); code != http.StatusNotFound {
		t.Fatalf("marie adds a photo she cannot read: %d", code)
	}
	if code, out := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"add": []string{mariePhoto}}); code != http.StatusOK {
		t.Fatalf("marie adds: %d %v", code, out)
	}
	// Nobody but the owner renames, shares or deletes.
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"name": "Mine"}); code != http.StatusForbidden {
		t.Fatalf("marie renames: %d", code)
	}
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id+"/share", map[string]any{"members": []map[string]any{{"name": "eve", "role": "add"}}}); code != http.StatusForbidden {
		t.Fatalf("marie shares: %d", code)
	}
	if code, _ := c["marie"].do("DELETE", "/api/photos/albums/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("marie deletes: %d", code)
	}

	// bob sees alice's and marie's photos, though he reads neither share.
	got, _ := albumPaths(t, c["bob"], id)
	if !slices.Contains(got, alicePhoto) || !slices.Contains(got, mariePhoto) || !slices.Contains(got, secretPhoto) {
		t.Fatalf("bob sees %v", got)
	}
	// ...but not as photos of his own library.
	if allow := s.aclAllowFor("bob", false); allow(mariePhoto) || allow(alicePhoto) {
		t.Fatal("bob reads the shares themselves")
	}

	// marie takes back only her own photos.
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"remove": []string{alicePhoto}}); code != http.StatusOK {
		t.Fatalf("marie remove: %d", code)
	}
	if got, _ := albumPaths(t, c["alice"], id); !slices.Contains(got, alicePhoto) {
		t.Fatal("marie removed a photo of alice")
	}

	// The account that added a photo loses her access: it is hidden from all.
	_ = s.store.Update(func(st *store.State) error {
		for _, sh := range st.Shares {
			if sh.Name == "secret" {
				sh.Permissions = map[string]string{}
			}
		}
		return nil
	})
	if got, _ := albumPaths(t, c["bob"], id); slices.Contains(got, secretPhoto) {
		t.Fatal("a photo its owner can no longer read is still shown")
	}

	// marie leaves the album: her photos go with her (owner included).
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", map[string]any{"members": []map[string]any{{"name": "famille", "group": true, "role": "view"}}}); code != http.StatusOK {
		t.Fatal("reshare")
	}
	for _, u := range []string{"alice", "bob"} {
		if got, _ := albumPaths(t, c[u], id); slices.Contains(got, mariePhoto) || !slices.Contains(got, alicePhoto) {
			t.Fatalf("%s after marie left: %v", u, got)
		}
	}
	if _, code := albumPaths(t, c["marie"], id); code != http.StatusNotFound {
		t.Fatalf("marie still reaches the album: %d", code)
	}
	// bob leaves the group: the album is gone for him.
	albumUserGroups = func(string) []string { return nil }
	if _, code := albumPaths(t, c["bob"], id); code != http.StatusNotFound {
		t.Fatalf("bob outside the group: %d", code)
	}
}

func TestFamilyAlbumCommentsLikesFeed(t *testing.T) {
	s, c := familyServer(t)
	_, out := c["alice"].do("POST", "/api/photos/albums", map[string]any{"name": "Noël", "items": []string{alicePhoto}})
	id := out["id"].(string)
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", map[string]any{"members": []map[string]any{{"name": "marie", "role": "add"}, {"name": "bob", "role": "view"}}}); code != http.StatusOK {
		t.Fatal("share")
	}

	// Comments: plain text, kept as typed (shown as text, never as HTML).
	code, out := c["bob"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": "  <b>Superbe</b> !  ", "photo": alicePhoto})
	if code != http.StatusOK || out["text"] != "<b>Superbe</b> !" {
		t.Fatalf("comment: %d %v", code, out)
	}
	cid := out["id"].(string)
	if code, _ := c["bob"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": strings.Repeat("a", store.MaxCommentRunes+1)}); code != http.StatusBadRequest {
		t.Fatalf("long comment: %d", code)
	}
	if code, _ := c["bob"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": " \n "}); code != http.StatusBadRequest {
		t.Fatalf("empty comment: %d", code)
	}
	// A photo that is not in the album is not commented, nor liked.
	if code, _ := c["bob"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": "x", "photo": secretPhoto}); code != http.StatusNotFound {
		t.Fatalf("comment outside the album: %d", code)
	}
	if code, _ := c["bob"].do("PUT", "/api/photos/albums/"+id+"/like", map[string]any{"photo": mariePhoto, "on": true}); code != http.StatusNotFound {
		t.Fatalf("like outside the album: %d", code)
	}
	code, out = c["marie"].do("GET", "/api/photos/albums/"+id+"/comments?photo="+alicePhoto, nil)
	if list, _ := out["comments"].([]any); code != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["userName"] != "Bob" {
		t.Fatalf("comments: %d %v", code, out)
	}
	// Only its author or the owner deletes a comment.
	if code, _ := c["marie"].do("DELETE", "/api/photos/albums/"+id+"/comments/"+cid, nil); code != http.StatusForbidden {
		t.Fatalf("marie deletes bob's comment: %d", code)
	}
	if code, _ := c["alice"].do("DELETE", "/api/photos/albums/"+id+"/comments/"+cid, nil); code != http.StatusOK {
		t.Fatalf("owner deletes: %d", code)
	}

	// Likes: on, twice is once, off.
	for range 2 {
		if code, out := c["marie"].do("PUT", "/api/photos/albums/"+id+"/like", map[string]any{"photo": alicePhoto, "on": true}); code != http.StatusOK || out["likes"] != float64(1) {
			t.Fatalf("like: %d %v", code, out)
		}
	}
	if code, out := c["bob"].do("PUT", "/api/photos/albums/"+id+"/like", map[string]any{"photo": alicePhoto, "on": false}); code != http.StatusOK || out["likes"] != float64(1) {
		t.Fatalf("unlike (never liked): %d %v", code, out)
	}

	// Feed: marie's photo, the like, the comment, the share; unread for alice.
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"add": []string{mariePhoto}}); code != http.StatusOK {
		t.Fatal("marie adds")
	}
	code, out = c["alice"].do("GET", "/api/photos/activity", nil)
	items, _ := out["items"].([]any)
	if code != http.StatusOK || len(items) < 3 {
		t.Fatalf("feed: %d %v", code, out)
	}
	top := items[0].(map[string]any)
	if top["kind"] != "add" || top["userName"] != "Marie" || top["albumName"] != "Noël" || top["count"] != float64(1) {
		t.Fatalf("feed top: %v", top)
	}
	if out["unread"].(float64) < 3 {
		t.Fatalf("unread: %v", out["unread"])
	}
	if code, _ := c["alice"].do("POST", "/api/photos/activity/read", map[string]any{}); code != http.StatusOK {
		t.Fatal("read")
	}
	if _, out = c["alice"].do("GET", "/api/photos/activity", nil); out["unread"] != float64(0) {
		t.Fatalf("unread after read: %v", out["unread"])
	}
	// eve sees nothing of it.
	if _, out = c["eve"].do("GET", "/api/photos/activity", nil); len(out["items"].([]any)) != 0 {
		t.Fatalf("eve feed: %v", out)
	}

	// Added photos within ten minutes make one line (with marie's first one).
	_ = s.store.Update(func(st *store.State) error {
		n := addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: "marie", Kind: "add", Count: 2})
		m := addAlbumEventLocked(st, store.AlbumEvent{Album: id, User: "marie", Kind: "add", Count: 10})
		last := st.Photos.Activity[len(st.Photos.Activity)-1]
		if m <= n || last.Count != 13 || st.Photos.Activity[len(st.Photos.Activity)-2].ID == n {
			t.Errorf("merge: %d %d %+v", n, m, last)
		}
		return nil
	})

	// Family albums off: received albums and the feed close, the owner keeps hers.
	_ = s.store.Update(func(st *store.State) error { st.Photos.FamilyOff = true; return nil })
	if _, code := albumPaths(t, c["bob"], id); code != http.StatusNotFound {
		t.Fatalf("bob with family albums off: %d", code)
	}
	if _, code := albumPaths(t, c["alice"], id); code != http.StatusOK {
		t.Fatalf("alice with family albums off: %d", code)
	}
	if code, _ := c["alice"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": "x"}); code != http.StatusForbidden {
		t.Fatalf("comment with family albums off: %d", code)
	}
	if len(listAlbums(t, c["marie"])) != 0 {
		t.Fatal("marie lists the album with family albums off")
	}
}

func TestCleanComment(t *testing.T) {
	for in, want := range map[string]string{
		"hello":                 "hello",
		"  a\r\nb  ":            "a\nb",
		"x‮evil\x00\x07":        "xevil",
		"<script>1</script>":    "<script>1</script>",
		"ligne 1\n\nligne 2\t!": "ligne 1\n\nligne 2!",
	} {
		if got, err := cleanComment(in); err != nil || got != want {
			t.Errorf("cleanComment(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := cleanComment("\x00 \n"); err == nil {
		t.Error("an empty comment accepted")
	}
}

// A photo added by a contributor is reached as she reaches it, while she is
// in the album; the owner's own access does not matter for it.
func TestAlbumPhotoFollowsContributor(t *testing.T) {
	s := newTestServer(t)
	photo := "/srv/strata/main/Photos/olga.jpg"
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "olga", Role: "admin"}, &store.User{Username: "alice", Role: "user"}, &store.User{Username: "bob", Role: "user"})
		st.Photos.Albums = append(st.Photos.Albums, &store.Album{ID: "a1", Name: "Summer", Owner: "alice",
			Members: []store.AlbumMember{{Name: "olga", Role: store.AlbumAdd}, {Name: "bob", Role: store.AlbumView}},
			Items:   []string{photo}, AddedBy: map[string]string{photo: "olga"}})
		return nil
	})
	oldG := albumUserGroups
	albumUserGroups = func(string) []string { return nil }
	t.Cleanup(func() { albumUserGroups = oldG })
	for _, u := range []string{"alice", "bob"} {
		r := httptestReq(u)
		tg, ok := s.sharedTarget(r, photo)
		if !ok || tg.acc.write || tg.abs != photo {
			t.Fatalf("%s: %+v %v", u, tg, ok)
		}
	}
	// olga leaves the album: her photo is no longer reached through it.
	_ = s.store.Update(func(st *store.State) error {
		st.AlbumRef("a1").Members = []store.AlbumMember{{Name: "bob", Role: store.AlbumView}}
		return nil
	})
	if _, ok := s.sharedTarget(httptestReq("bob"), photo); ok {
		t.Fatal("served after its contributor left the album")
	}
}

func httptestReq(u string) *http.Request {
	r := httptest.NewRequest("GET", "/", nil)
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, &session{User: u, Role: "user"}))
}

// A deleted account leaves the albums: a new account with the same name gets
// nothing of it (no membership, no album of its own, no photo, no comment of
// "its" own to delete), while what it wrote stays as a deleted account's.
func TestAlbumDeletedAccountNameReuse(t *testing.T) {
	s, c := familyServer(t)
	_, out := c["alice"].do("POST", "/api/photos/albums", map[string]any{"name": "Noël", "items": []string{alicePhoto}})
	id := out["id"].(string)
	share := map[string]any{"members": []map[string]any{{"name": "marie", "role": "add"}, {"name": "bob", "role": "view"}}}
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", share); code != http.StatusOK {
		t.Fatal("share")
	}
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+id, map[string]any{"add": []string{mariePhoto}}); code != http.StatusOK {
		t.Fatal("marie adds")
	}
	_, cm := c["marie"].do("POST", "/api/photos/albums/"+id+"/comments", map[string]any{"text": "Joyeux Noël"})
	c["marie"].do("PUT", "/api/photos/albums/"+id+"/like", map[string]any{"photo": alicePhoto, "on": true})
	_, own := c["marie"].do("POST", "/api/photos/albums", map[string]any{"name": "Mine", "items": []string{mariePhoto}})
	ownID := own["id"].(string)
	if code, _ := c["marie"].do("PUT", "/api/photos/albums/"+ownID+"/share", map[string]any{"members": []map[string]any{{"name": "bob", "role": "view"}}}); code != http.StatusOK {
		t.Fatal("marie shares hers")
	}

	// marie is deleted (as DELETE /api/users/{name} does), then a new
	// "marie" is created.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = slices.DeleteFunc(st.Users, func(u *store.User) bool { return u.Username == "marie" })
		st.ForgetAlbumUser("marie")
		st.Users = append(st.Users, &store.User{Username: "marie", Role: "user"})
		return nil
	})
	if len(listAlbums(t, c["marie"])) != 0 {
		t.Fatalf("the new marie lists albums: %v", listAlbums(t, c["marie"]))
	}
	if _, code := albumPaths(t, c["marie"], id); code != http.StatusNotFound {
		t.Fatalf("the new marie reaches the album: %d", code)
	}
	if _, code := albumPaths(t, c["bob"], ownID); code != http.StatusNotFound {
		t.Fatalf("the old marie's album survived: %d", code)
	}
	if got, _ := albumPaths(t, c["bob"], id); slices.Contains(got, mariePhoto) || !slices.Contains(got, alicePhoto) {
		t.Fatalf("photos after marie left: %v", got)
	}
	// Taken back into the album, the new marie does not get the old photos back.
	if code, _ := c["alice"].do("PUT", "/api/photos/albums/"+id+"/share", share); code != http.StatusOK {
		t.Fatal("reshare")
	}
	if got, _ := albumPaths(t, c["bob"], id); slices.Contains(got, mariePhoto) {
		t.Fatalf("the old marie's photo came back: %v", got)
	}
	_, out = c["marie"].do("GET", "/api/photos/albums/"+id+"/comments", nil)
	list, _ := out["comments"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["user"] != store.DeletedUser || list[0].(map[string]any)["mine"] == true {
		t.Fatalf("comment of the deleted account: %v", out)
	}
	if code, _ := c["marie"].do("DELETE", "/api/photos/albums/"+id+"/comments/"+cm["id"].(string), nil); code != http.StatusForbidden {
		t.Fatalf("the new marie deletes the old one's comment: %d", code)
	}
	_, out = c["marie"].do("GET", "/api/photos/albums/"+id+"/comments?photo="+alicePhoto, nil)
	if out["likes"] != float64(1) || out["liked"] != false {
		t.Fatalf("like of the deleted account: %v", out)
	}
	_, out = c["alice"].do("GET", "/api/photos/activity", nil)
	for _, it := range out["items"].([]any) {
		e := it.(map[string]any)
		if e["user"] == "marie" && e["kind"] != "share" {
			t.Fatalf("feed still names marie: %v", e)
		}
		if e["album"] == ownID {
			t.Fatalf("feed of the deleted album: %v", e)
		}
	}
}
