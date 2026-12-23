package store

// LoansApp holds the administrator's settings of the Loans app (the loans
// themselves live in their own folder, internal/loans).
type LoansApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it; its reminder pass is a few reads an hour).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the photos of the loans of each account (0: the
	// default, 256).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest photo sent (0: the default, 25).
	FileMB int `json:"fileMb,omitempty"`
}
