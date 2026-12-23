package store

// MealsApp holds the administrator's settings of the Meal planning app
// (the plans themselves live in their own file, internal/meals).
type MealsApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
