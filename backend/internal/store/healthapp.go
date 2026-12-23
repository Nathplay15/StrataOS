package store

// HealthApp holds the administrator's settings of the "Health record" app
// (the records themselves live in their own folder, internal/healthbook).
// The administrator turns the app on or off and sets its space; they never
// see the records of the others.
type HealthApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the scans of each account (0: the default, 1024).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest file (0: the default, 25).
	FileMB int `json:"fileMb,omitempty"`
}
