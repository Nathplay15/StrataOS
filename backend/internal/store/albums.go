package store

import "time"

// Family albums (0.19.1): an album shared with people and groups, who view
// it or add their own photos, comment and like; an activity feed tells the
// family what changed.

// Album roles.
const (
	AlbumView = "view" // sees the album, comments and likes
	AlbumAdd  = "add"  // also adds (and takes back) their own photos
)

// AlbumMember is an account or a group an album is shared with.
type AlbumMember struct {
	Name  string `json:"name"`
	Group bool   `json:"group,omitempty"`
	Role  string `json:"role"` // AlbumView | AlbumAdd
}

// AlbumComment is a comment on an album, or on one of its photos.
type AlbumComment struct {
	ID    string    `json:"id"`
	User  string    `json:"user"`
	Photo string    `json:"photo,omitempty"` // "" = the album itself
	Text  string    `json:"text"`            // plain text, shown escaped
	Time  time.Time `json:"time"`
}

// AlbumEvent is one line of the family activity feed.
type AlbumEvent struct {
	ID    int64     `json:"id"`
	Time  time.Time `json:"time"`
	Album string    `json:"album"`
	User  string    `json:"user"`
	Kind  string    `json:"kind"`            // create | share | add | comment | like
	Count int       `json:"count,omitempty"` // photos added
	Photo string    `json:"photo,omitempty"` // the photo commented or liked
}

// Limits of the family albums.
const (
	MaxAlbumComments = 2000 // per album (the oldest go)
	MaxAlbumActivity = 1000 // the whole feed (the oldest go)
	MaxCommentRunes  = 1000
	MaxAlbumMembers  = 100
)

// AlbumRef finds an album by ID.
func (s *State) AlbumRef(id string) *Album {
	for _, a := range s.Photos.Albums {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// DeletedUser stands for a deleted account in the comments, likes and feed
// of albums: what it wrote stays, but nobody can be it again.
const DeletedUser = "~deleted"

// ForgetAlbumUser takes a deleted account out of the albums, so that a new
// account with the same name gets nothing of it: its own albums go (with
// their share links and feed; the photos stay in their folders), it leaves
// the albums shared with it, the photos it added leave them too, and its
// comments, likes and feed lines become those of a deleted account.
func (s *State) ForgetAlbumUser(name string) {
	if name == "" {
		return
	}
	gone := map[string]bool{}
	kept := s.Photos.Albums[:0]
	for _, a := range s.Photos.Albums {
		if a.Owner == name {
			gone[a.ID] = true
			continue
		}
		kept = append(kept, a)
	}
	for i := len(kept); i < len(s.Photos.Albums); i++ {
		s.Photos.Albums[i] = nil
	}
	s.Photos.Albums = kept
	if len(gone) > 0 {
		links := s.Links[:0]
		for _, l := range s.Links {
			if !gone[l.Album] {
				links = append(links, l)
			}
		}
		s.Links = links
	}
	for _, a := range s.Photos.Albums {
		with := a.With[:0]
		for _, w := range a.With {
			if w != name {
				with = append(with, w)
			}
		}
		a.With = with
		members := a.Members[:0]
		for _, m := range a.Members {
			if m.Group || m.Name != name {
				members = append(members, m)
			}
		}
		a.Members = members
		dropped := map[string]bool{}
		for p, who := range a.AddedBy {
			if who == name {
				dropped[p] = true
				delete(a.AddedBy, p)
				delete(a.Likes, p)
			}
		}
		if len(dropped) > 0 {
			items := a.Items[:0]
			for _, p := range a.Items {
				if !dropped[p] {
					items = append(items, p)
				}
			}
			a.Items = items
		}
		for i := range a.Comments {
			if a.Comments[i].User == name {
				a.Comments[i].User = DeletedUser
			}
		}
		for p, users := range a.Likes {
			for i, u := range users {
				if u == name {
					users[i] = DeletedUser
				}
			}
			a.Likes[p] = users
		}
	}
	act := s.Photos.Activity[:0]
	for _, e := range s.Photos.Activity {
		if gone[e.Album] {
			continue
		}
		if e.User == name {
			e.User = DeletedUser
		}
		act = append(act, e)
	}
	s.Photos.Activity = act
	delete(s.Photos.Seen, name)
}
