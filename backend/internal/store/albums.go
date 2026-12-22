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
