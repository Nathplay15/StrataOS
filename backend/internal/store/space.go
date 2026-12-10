package store

import "time"

// SystemSpace is the cleanup of the system disk (api/h_space.go): what the
// updates leave behind (old kernels, downloaded packages, logs).
type SystemSpace struct {
	// NoCleanup: "Clean up after updates" turned off (on by default). The
	// automatic cleanup of a nearly full system disk follows it too.
	NoCleanup bool      `json:"noCleanup,omitempty"`
	Last      *SpaceRun `json:"last,omitempty"`
}

// SpaceRun is the last cleanup.
type SpaceRun struct {
	At time.Time `json:"at"`
	// Reason: manual | update (after an update) | low (the disk was nearly full)
	Reason  string   `json:"reason"`
	Freed   int64    `json:"freed"`             // bytes
	Removed []string `json:"removed,omitempty"` // packages
	// Kept: unused packages left out (protected, installed by hand);
	// Refused: why none was removed (the guard refused the list).
	Kept    []string `json:"kept,omitempty"`
	Refused []string `json:"refused,omitempty"`
	Failed  string   `json:"failed,omitempty"`
}
