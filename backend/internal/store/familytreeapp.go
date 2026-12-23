package store

// FamilyTreeApp holds the administrator's settings of the Family tree app
// (the trees themselves live in their own folder, internal/familytree).
type FamilyTreeApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
