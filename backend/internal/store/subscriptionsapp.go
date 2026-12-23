package store

// SubscriptionsApp holds the administrator's settings of the
// "Subscriptions" app (the subscriptions themselves live in their own
// folder, internal/subscriptions).
type SubscriptionsApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody uses it).
	Off bool `json:"off,omitempty"`
}
