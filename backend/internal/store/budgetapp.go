package store

// BudgetApp holds the administrator's settings of the Budget app (the
// budgets themselves live in their own folder, internal/budget).
type BudgetApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
