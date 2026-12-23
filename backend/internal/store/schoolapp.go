package store

// SchoolApp holds the administrator's settings of the School app (the
// children's profiles live in their own folder, internal/school).
type SchoolApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing at rest, it has no background task).
	Off bool `json:"off,omitempty"`
}
