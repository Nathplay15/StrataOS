package store

// PapersApp holds the administrator's settings of the "My papers" app (the
// papers themselves live in their own folder, internal/papers).
type PapersApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it; text recognition runs only on new papers).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the papers of each account (0: the default, 2048).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest paper (0: the default, 50).
	FileMB int `json:"fileMb,omitempty"`
	// Dir: the folder holding the papers, chosen once (on the first data
	// volume when there is one) so that they never move by themselves.
	Dir string `json:"dir,omitempty"`
}
