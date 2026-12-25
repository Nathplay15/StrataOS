package store

import (
	"slices"
	"strconv"
	"testing"
)

func TestAddRemoveFavorites(t *testing.T) {
	l, n := AddFavorites(nil, []string{"/srv/strata/v/a.jpg", "/srv/strata/v/a.jpg", "relative.jpg", "", "/srv/strata/v/./b.jpg"})
	if n != 2 || !slices.Equal(l, []string{"/srv/strata/v/a.jpg", "/srv/strata/v/b.jpg"}) {
		t.Fatalf("add: %d %v", n, l)
	}
	l, n = AddFavorites(l, []string{"/srv/strata/v/a.jpg"})
	if n != 0 || len(l) != 2 {
		t.Fatalf("add again: %d %v", n, l)
	}
	l, n = RemoveFavorites(l, []string{"/srv/strata/v/a.jpg", "/srv/strata/v/zzz.jpg"})
	if n != 1 || !slices.Equal(l, []string{"/srv/strata/v/b.jpg"}) {
		t.Fatalf("remove: %d %v", n, l)
	}
}

func TestAddFavoritesLimit(t *testing.T) {
	var big []string
	for i := range MaxPhotoFavorites {
		big = append(big, "/srv/strata/v/"+strconv.Itoa(i)+".jpg")
	}
	l, _ := AddFavorites(nil, big)
	l, n := AddFavorites(l, []string{"/srv/strata/v/one-more.jpg"})
	if n != 0 || len(l) > MaxPhotoFavorites {
		t.Fatalf("limit: %d %d", n, len(l))
	}
}

func TestMoveFavorites(t *testing.T) {
	l := []string{"/srv/strata/v/Trip/a.jpg", "/srv/strata/v/Trip/sub/b.jpg", "/srv/strata/v/Trip2/c.jpg", "/srv/strata/v/x.jpg"}
	out, ok := MoveFavorites(l, "/srv/strata/v/Trip", "/srv/strata/v/2024/Trip")
	if !ok || !slices.Equal(out, []string{"/srv/strata/v/2024/Trip/a.jpg", "/srv/strata/v/2024/Trip/sub/b.jpg", "/srv/strata/v/Trip2/c.jpg", "/srv/strata/v/x.jpg"}) {
		t.Fatalf("folder move: %v", out)
	}
	// The original list is not changed in place.
	if l[0] != "/srv/strata/v/Trip/a.jpg" {
		t.Fatalf("list changed in place: %v", l)
	}
	out, ok = MoveFavorites(l, "/srv/strata/v/x.jpg", "/srv/strata/v/y.jpg")
	if !ok || out[3] != "/srv/strata/v/y.jpg" {
		t.Fatalf("file rename: %v", out)
	}
	if _, ok := MoveFavorites(l, "/srv/strata/v/none.jpg", "/srv/strata/v/n2.jpg"); ok {
		t.Fatal("nothing should move")
	}
	// Moved onto a favourite already there: kept once.
	out, _ = MoveFavorites([]string{"/a/1.jpg", "/b/1.jpg"}, "/a/1.jpg", "/b/1.jpg")
	if !slices.Equal(out, []string{"/b/1.jpg"}) {
		t.Fatalf("dedupe: %v", out)
	}
}

func TestForgetFavorites(t *testing.T) {
	l := []string{"/srv/strata/v/Trip/a.jpg", "/srv/strata/v/Trip2/c.jpg", "/srv/strata/v/x.jpg"}
	out, ok := ForgetFavorites(slices.Clone(l), "/srv/strata/v/Trip")
	if !ok || !slices.Equal(out, []string{"/srv/strata/v/Trip2/c.jpg", "/srv/strata/v/x.jpg"}) {
		t.Fatalf("forget folder: %v", out)
	}
	if _, ok := ForgetFavorites(slices.Clone(l), "/"); ok {
		t.Fatal("the root forgets nothing")
	}
	st := &State{Users: []*User{{Username: "alice", PhotoFavorites: l}}}
	if !st.FavoritesUnder("/srv/strata/v/Trip") || st.FavoritesUnder("/srv/strata/v/Tri") {
		t.Fatal("FavoritesUnder")
	}
}
