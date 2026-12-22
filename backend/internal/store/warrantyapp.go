package store

// WarrantyApp holds the administrator's settings of the "Warranties and
// invoices" app (the items themselves live in their own folder,
// internal/warranty).
type WarrantyApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the photos and files of each account (0: the
	// default, 2048).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest file (0: the default, 50).
	FileMB int `json:"fileMb,omitempty"`
}
