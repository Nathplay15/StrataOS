package store

// UpkeepApp holds the administrator's settings of the Upkeep app (the
// house and car logbook; the logbook itself lives in its own folder,
// internal/upkeep).
type UpkeepApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the logbook of each account, invoices included
	// (0: the default, 1024).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest invoice or photo (0: the default, 25).
	FileMB int `json:"fileMb,omitempty"`
	// Currency of the costs (ISO 4217; "": EUR).
	Currency string `json:"currency,omitempty"`
}
