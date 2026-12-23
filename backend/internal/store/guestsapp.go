package store

import "strataos/internal/guests"

// GuestsApp holds the "Babysitter and guests" app: the administrator's
// settings, the house books of the accounts and the guest passes
// (internal/guests; API in api/h_guests.go).
type GuestsApp struct {
	// Off hides the app, refuses its API and stops every pass (on by
	// default: it costs nothing while no pass is given).
	Off bool `json:"off,omitempty"`
	// MaxDays: the longest pass (0: guests.DefaultMaxDays).
	MaxDays int `json:"maxDays,omitempty"`
	// AdminsOnly: only administrators may give passes.
	AdminsOnly bool `json:"adminsOnly,omitempty"`

	Homes  []*guests.Home `json:"homes,omitempty"`
	Passes []*guests.Pass `json:"passes,omitempty"`
}
