package store

import "time"

// Syncthing is how StrataOS runs the NAS's Syncthing installed as a
// package (internal/syncthing).
type Syncthing struct {
	// Binds: the folders it sees (the shared folders given, read-only
	// unless RW; a moved container's other folders too).
	Binds []MediaBind `json:"binds,omitempty"`
	// Folders: the Syncthing folder ID of each shared folder given, by its path.
	Folders map[string]string `json:"folders,omitempty"`
	// DeviceID of the NAS (shown, and compared on a configuration import).
	DeviceID string `json:"deviceID,omitempty"`
	// MigratedFrom: the App Center stack its settings came from (kept stopped).
	MigratedFrom string    `json:"migratedFrom,omitempty"`
	SetupAt      time.Time `json:"setupAt,omitzero"`
	// Problem: what the last setup could not do ("" when all went well).
	Problem string `json:"problem,omitempty"`
}
