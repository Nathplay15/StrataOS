package store

// NewsApp holds the administrator's settings of the News app (the feeds
// and articles live in their own folder, internal/news).
type NewsApp struct {
	// Off hides the app, refuses its API and stops fetching feeds (on by
	// default: the NAS fetches nothing while nobody follows a feed).
	Off bool `json:"off,omitempty"`
	// IntervalMin: minutes between two fetches of a feed (0: the default, 60;
	// 15 at least).
	IntervalMin int `json:"intervalMin,omitempty"`
	// RetentionDays: an article gone from its feed is kept this long (0:
	// the default, 30).
	RetentionDays int `json:"retentionDays,omitempty"`
	// MaxFeeds an account may follow (0: the default, 200).
	MaxFeeds int `json:"maxFeeds,omitempty"`
	// NoImages: the articles' pictures are never shown (the NAS never
	// fetches them); otherwise they go through the NAS (the sites never see
	// who reads).
	NoImages bool `json:"noImages,omitempty"`
}
