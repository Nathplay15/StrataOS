package store

// JournalApp holds the administrator's settings of the Journal app (the
// entries themselves live in their own folder, internal/journal).
type JournalApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
