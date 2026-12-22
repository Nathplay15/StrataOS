package store

import "testing"

func TestForgetAlbumUser(t *testing.T) {
	st := &State{}
	st.Photos.Albums = []*Album{
		{ID: "own", Owner: "marie"},
		{ID: "fam", Owner: "alice", Items: []string{"/a.jpg", "/m.jpg"}, With: []string{"marie", "bob"},
			Members:  []AlbumMember{{Name: "marie", Role: AlbumAdd}, {Name: "marie", Group: true, Role: AlbumView}},
			AddedBy:  map[string]string{"/m.jpg": "marie"},
			Comments: []AlbumComment{{ID: "c", User: "marie"}},
			Likes:    map[string][]string{"/a.jpg": {"marie", "bob"}, "/m.jpg": {"bob"}}},
	}
	st.Links = []*ShareLink{{ID: "l1", Album: "own"}, {ID: "l2", Album: "fam"}}
	st.Photos.Activity = []AlbumEvent{{ID: 1, Album: "own", User: "marie"}, {ID: 2, Album: "fam", User: "marie"}}
	st.Photos.Seen = map[string]int64{"marie": 2}
	st.ForgetAlbumUser("marie")
	if len(st.Photos.Albums) != 1 || len(st.Links) != 1 || st.Links[0].ID != "l2" {
		t.Fatalf("own album and its link: %+v %+v", st.Photos.Albums, st.Links)
	}
	a := st.Photos.Albums[0]
	if len(a.With) != 1 || len(a.Members) != 1 || !a.Members[0].Group || len(a.Items) != 1 || a.Items[0] != "/a.jpg" || a.AddedBy["/m.jpg"] != "" || a.Likes["/m.jpg"] != nil {
		t.Fatalf("shared album: %+v", a)
	}
	if a.Comments[0].User != DeletedUser || a.Likes["/a.jpg"][0] != DeletedUser {
		t.Fatalf("comments and likes: %+v %+v", a.Comments, a.Likes)
	}
	if len(st.Photos.Activity) != 1 || st.Photos.Activity[0].User != DeletedUser || st.Photos.Seen["marie"] != 0 {
		t.Fatalf("feed: %+v %+v", st.Photos.Activity, st.Photos.Seen)
	}
}
