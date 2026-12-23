package store

// EmergencyApp holds the administrator's settings of the emergency vault
// app (the vaults themselves are encrypted in their own folder,
// internal/emergency).
type EmergencyApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it). The vaults are kept.
	Off bool `json:"off,omitempty"`
}
