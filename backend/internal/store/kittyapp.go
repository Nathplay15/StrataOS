package store

// KittyApp holds the administrator's settings of the Kitty app (the groups
// themselves live in their own folder, internal/kitty).
type KittyApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
