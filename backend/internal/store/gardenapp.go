package store

// GardenApp holds the administrator's settings of the Plants and garden app
// (the plants and the journal live in their own folder, internal/garden).
type GardenApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the photos of each account (0: the default, 1024).
	QuotaMB int `json:"quotaMb,omitempty"`
	// PhotoMB: largest photo (0: the default, 15).
	PhotoMB int `json:"photoMb,omitempty"`
}
