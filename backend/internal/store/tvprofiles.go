package store

// TVProfiles are the people of the family on the TV menu (0.19.1): each
// one has an avatar, its own apps row and its own "continue watching". A
// kids profile sees the films and series certified for its age and only
// the apps chosen for it; an adult profile may be locked with a PIN. Any
// profile may have a daily screen-time limit. With no profile, the TV
// menu works as before (no "who is watching?" screen).
type TVProfiles struct {
	List []TVProfile `json:"list,omitempty"`
	// Positions: where each profile stopped its videos (profile ID → video
	// path → position), like Media.Positions for the accounts.
	Positions map[string]map[string]PlayPos `json:"positions,omitempty"`
}

// TVProfile is one person on the TV.
type TVProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Avatar: one of the pictures of the menu (cat, fox, rocket…) and its
	// background colour.
	Avatar string `json:"avatar,omitempty"`
	Color  string `json:"color,omitempty"`
	// Kids: a child's profile: the films and series above MaxAge (and the
	// ones with no certification) are hidden, the TV store is closed.
	Kids   bool `json:"kids,omitempty"`
	MaxAge int  `json:"maxAge,omitempty"`
	// PINHash: bcrypt of the 4-digit code asked before the profile opens
	// (adult profiles only; empty: no code).
	PINHash string `json:"pinHash,omitempty"`
	// AllApps: the whole apps row of the TV; otherwise only Apps, in the
	// order of the row.
	AllApps bool     `json:"allApps,omitempty"`
	Apps    []string `json:"apps,omitempty"`
	// DailyMinutes: screen time allowed per day (0: no limit).
	DailyMinutes int `json:"dailyMinutes,omitempty"`
}

// TVProfile returns the profile with this ID (nil: none).
func (st *State) TVProfile(id string) *TVProfile {
	for i := range st.TVProfiles.List {
		if st.TVProfiles.List[i].ID == id {
			return &st.TVProfiles.List[i]
		}
	}
	return nil
}
