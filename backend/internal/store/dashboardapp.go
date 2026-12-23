package store

import "time"

// DashboardApp holds the settings of the family dashboard (the TV and
// wall-tablet home screen: today's agenda, the weather, the lists, a
// slideshow of the family albums and the state of the NAS).
type DashboardApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing at rest, it only reads the other apps when a screen asks).
	Off bool `json:"off,omitempty"`
	// Hidden: parts of the dashboard nobody sees.
	Hidden []string `json:"hidden,omitempty"`
	// KidsHidden: parts a kids profile of the TV does not see; KidsSet
	// false means the default (the state of the NAS only).
	KidsHidden []string `json:"kidsHidden,omitempty"`
	KidsSet    bool     `json:"kidsSet,omitempty"`
	// Screens: the wall tablets of the accounts (a link with a token that
	// only opens the dashboard of its account).
	Screens []DashboardScreen `json:"screens,omitempty"`
}

// DashboardScreen is a wall tablet: a device token bound to one account,
// accepted only by the dashboard's read routes.
type DashboardScreen struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Owner     string    `json:"owner"`
	Prefix    string    `json:"prefix"`
	TokenHash string    `json:"tokenHash"`
	Created   time.Time `json:"created"`
	LastUsed  time.Time `json:"lastUsed,omitzero"`
	LastIP    string    `json:"lastIp,omitempty"`
}
