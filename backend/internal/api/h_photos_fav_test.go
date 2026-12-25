package api

import (
	"net/http"
	"slices"
	"testing"

	"strataos/internal/store"
)

func favPaths(t *testing.T, c *jarClient) []string {
	t.Helper()
	code, out := c.do("GET", "/api/favorites", nil)
	if code != http.StatusOK {
		t.Fatalf("favorites: %d %v", code, out)
	}
	var paths []string
	for _, p := range out["paths"].([]any) {
		paths = append(paths, p.(string))
	}
	return paths
}

func TestPhotoFavoritesPerAccount(t *testing.T) {
	s, c := familyServer(t)
	alice, marie := c["alice"], c["marie"]

	// Alice marks two of her photos; marie's photo is not hers: 404, nothing added.
	if code, out := alice.do("PUT", "/api/favorites", map[string]any{"paths": []string{alicePhoto, alicePhoto2}, "on": true}); code != http.StatusOK {
		t.Fatalf("add: %d %v", code, out)
	}
	if code, _ := alice.do("PUT", "/api/favorites", map[string]any{"paths": []string{mariePhoto}, "on": true}); code != http.StatusNotFound {
		t.Fatalf("other's photo: %d, want 404", code)
	}
	if code, _ := alice.do("PUT", "/api/favorites", map[string]any{"paths": []string{alicePhoto, "/srv/strata/alice/not-indexed.jpg"}, "on": true}); code != http.StatusNotFound {
		t.Fatalf("unknown file: %d, want 404", code)
	}
	if code, _ := alice.do("PUT", "/api/favorites", map[string]any{"paths": []string{"relative.jpg"}, "on": true}); code != http.StatusBadRequest {
		t.Fatalf("relative path: %d, want 400", code)
	}
	if got := favPaths(t, alice); !slices.Equal(got, []string{alicePhoto, alicePhoto2}) {
		t.Fatalf("alice favourites: %v", got)
	}
	// Per account: marie sees none of them.
	if got := favPaths(t, marie); len(got) != 0 {
		t.Fatalf("marie favourites: %v", got)
	}
	// The Favourites view of Photos lists only them.
	_, out := alice.do("GET", "/api/photos?favorites=1", nil)
	if out["total"].(float64) != 2 {
		t.Fatalf("photos?favorites: %v", out)
	}
	_, out = marie.do("GET", "/api/photos?favorites=1", nil)
	if out["total"].(float64) != 0 {
		t.Fatalf("marie photos?favorites: %v", out)
	}

	// Remove one.
	if code, _ := alice.do("PUT", "/api/favorites", map[string]any{"paths": []string{alicePhoto2}, "on": false}); code != http.StatusOK {
		t.Fatal("remove")
	}
	if got := favPaths(t, alice); !slices.Equal(got, []string{alicePhoto}) {
		t.Fatalf("after remove: %v", got)
	}

	// A share closed to alice later hides her favourite (kept, not shown).
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").PhotoFavorites = append(st.User("alice").PhotoFavorites, secretPhoto)
		return nil
	})
	if got := favPaths(t, alice); len(got) != 2 {
		t.Fatalf("secret readable: %v", got)
	}
	_ = s.store.Update(func(st *store.State) error {
		for _, sh := range st.Shares {
			if sh.Name == "secret" {
				sh.Permissions = map[string]string{"alice": "none"}
			}
		}
		return nil
	})
	if got := favPaths(t, alice); !slices.Equal(got, []string{alicePhoto}) {
		t.Fatalf("closed share: %v", got)
	}
}

func TestPhotoFavoritesSharedAlbum(t *testing.T) {
	s, c := familyServer(t)
	// Marie may open a photo of alice's share through an album an
	// administrator shared with her.
	_ = s.store.Update(func(st *store.State) error {
		st.Users = append(st.Users, &store.User{Username: "olga", Role: "admin"})
		st.Photos.Albums = append(st.Photos.Albums, &store.Album{ID: "al1", Name: "Beach", Owner: "olga", Items: []string{alicePhoto}, With: []string{"marie"}})
		return nil
	})
	if code, out := c["marie"].do("PUT", "/api/favorites", map[string]any{"paths": []string{alicePhoto}, "on": true}); code != http.StatusOK {
		t.Fatalf("album photo: %d %v", code, out)
	}
	if got := favPaths(t, c["marie"]); !slices.Equal(got, []string{alicePhoto}) {
		t.Fatalf("marie: %v", got)
	}
	// Eve has no album with it.
	if code, _ := c["eve"].do("PUT", "/api/favorites", map[string]any{"paths": []string{alicePhoto}, "on": true}); code != http.StatusNotFound {
		t.Fatalf("eve: %d, want 404", code)
	}
}

func TestPhotoFavoritesFollowFiles(t *testing.T) {
	s, c := familyServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").PhotoFavorites = []string{alicePhoto, "/srv/strata/alice/Trip/a.jpg"}
		st.User("marie").PhotoFavorites = []string{mariePhoto}
		return nil
	})
	s.fileMetaMoved("/srv/strata/alice/Trip", "/srv/strata/alice/2024/Trip")
	s.fileMetaGone(alicePhoto)
	s.favoritesFollow(map[string]string{mariePhoto: "/srv/strata/marie/cake.jpg"}, nil)
	var a, m []string
	s.store.Read(func(st *store.State) {
		a, m = st.User("alice").PhotoFavorites, st.User("marie").PhotoFavorites
	})
	if !slices.Equal(a, []string{"/srv/strata/alice/2024/Trip/a.jpg"}) || !slices.Equal(m, []string{"/srv/strata/marie/cake.jpg"}) {
		t.Fatalf("alice %v marie %v", a, m)
	}
	_ = c
}

func TestPhotoFavoritesBackup(t *testing.T) {
	s, _ := familyServer(t)
	_ = s.store.Update(func(st *store.State) error {
		st.User("alice").PhotoFavorites = []string{alicePhoto}
		return nil
	})
	b := s.photoFavoritesBackup()
	if !slices.Equal(b["alice"], []string{alicePhoto}) || len(b) != 1 {
		t.Fatalf("backup: %v", b)
	}
	sec := s.photoFavoritesPlan(map[string][]string{"alice": {alicePhoto, alicePhoto2}, "ghost": {alicePhoto}}, nil)
	if len(sec.Items) != 2 || sec.Items[0].Key != "alice" || sec.Items[0].Action != "create" || sec.Items[1].Action != "skip" {
		t.Fatalf("plan: %+v", sec.Items)
	}
}
