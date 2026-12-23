package store

import "slices"

// MusicApp holds the administrator's settings of the Music app (the
// playlists and favourites live in their own folder, internal/music).
type MusicApp struct {
	// Off hides the app and refuses its API (on by default: its index is
	// refreshed in the background at the lowest priority).
	Off bool `json:"off,omitempty"`
	// Shares: the shared folders of the music library, by name; empty:
	// the music folders of the Media app, else the shares named "Music",
	// "Musique"…
	Shares []string `json:"shares,omitempty"`
}

// FollowShare keeps the music folders on a renamed (to) or deleted ("")
// shared folder.
func (m *MusicApp) FollowShare(from, to string) {
	i := slices.Index(m.Shares, from)
	if i < 0 {
		return
	}
	if to == "" {
		m.Shares = slices.Delete(slices.Clone(m.Shares), i, i+1)
		return
	}
	m.Shares = slices.Clone(m.Shares)
	m.Shares[i] = to
}
