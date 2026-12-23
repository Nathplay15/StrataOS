package store

// LibraryApp holds the administrator's settings of the Home library app
// (the items themselves live in their own folder, internal/library).
type LibraryApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// NoLookup: the details of a book are not looked up on Open Library
	// (nothing leaves the NAS; the details are typed by hand).
	NoLookup bool `json:"noLookup,omitempty"`
	// QuotaMB: space for the covers of the items of each account (0: the
	// default, 512).
	QuotaMB int `json:"quotaMb,omitempty"`
	// FileMB: largest picture sent (0: the default, 25).
	FileMB int `json:"fileMb,omitempty"`
}
