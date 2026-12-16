package store

import "time"

// SetupState is where the first-run wizard stands once the administrator
// account exists (its first two steps, welcome and account, need no
// state). A NAS set up before this record existed has none: it counts as
// done, so an upgrade never shows the wizard again.
type SetupState struct {
	// Step is the next step of the wizard to show (2 storage, 3 shared
	// folders, 4 services and alerts, 5 summary).
	Step int `json:"step"`
	// Done: the wizard went to its end.
	Done bool `json:"done,omitempty"`
	// Postponed: the administrator chose "Set up later"; the Overview then
	// offers to finish while there is no data volume.
	Postponed bool `json:"postponed,omitempty"`
	// VolumePath is the volume the wizard created, for its shared folders.
	VolumePath string `json:"volumePath,omitempty"`
	// StorageJob is the job creating the wizard's storage (POST
	// /api/storage/plan), followed again after a reload or a closed tab.
	StorageJob string    `json:"storageJob,omitempty"`
	Updated    time.Time `json:"updated,omitzero"`
}

// Pending says whether the wizard should open again for an administrator.
func (s *SetupState) Pending() bool {
	return s != nil && !s.Done && !s.Postponed
}

// Setup steps.
const (
	SetupStepStorage  = 2
	SetupStepFolders  = 3
	SetupStepServices = 4
	SetupStepSummary  = 5
)

// SetupClaimTTL is how long a first-run setup reservation (SetupClaim) holds:
// past that delay the claim is stale (the daemon died mid-setup) and the next
// request may reserve the setup again.
const SetupClaimTTL = 15 * time.Minute

// SetupClaim reserves the first-run setup atomically (see State.SetupClaim).
type SetupClaim struct {
	// ID identifies the reserving request: completion and rollback only act
	// on their own claim, so a request that outlived the TTL cannot clear
	// (or complete over) a newer reservation.
	ID string    `json:"id,omitempty"`
	At time.Time `json:"at"`
	// By is the address the reserving request came from (audit only).
	By string `json:"by,omitempty"`
}

// Live reports whether the claim still holds at t.
func (c *SetupClaim) Live(t time.Time) bool {
	return c != nil && t.Sub(c.At) < SetupClaimTTL
}
