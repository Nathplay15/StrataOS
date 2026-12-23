package store

// RecipesApp holds the administrator's settings of the Recipes app (the
// recipes themselves live in their own folder, internal/recipes).
type RecipesApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
	// QuotaMB: space for the recipes of each account, photos included
	// (0: the default, 1024).
	QuotaMB int `json:"quotaMb,omitempty"`
	// PhotoMB: largest photo (0: the default, 15).
	PhotoMB int `json:"photoMb,omitempty"`
	// NoImport turns off the import from a web page (the NAS then never
	// fetches a page for the Recipes app).
	NoImport bool `json:"noImport,omitempty"`
}
