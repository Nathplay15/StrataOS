package store

import "time"

// Tiering is cloud tiering: folders whose files nobody used for a while
// move to an S3-compatible bucket, encrypted, leaving placeholders that
// bring them back when opened (0.21).
type Tiering struct {
	Target TieringTarget `json:"target"`
	// Key is the master encryption key (hex, 32 bytes), made once. Losing it
	// loses the files in the cloud: it is in the configuration backup.
	Key     string        `json:"key,omitempty"`
	Rules   []TieringRule `json:"rules"`
	RunHour int           `json:"runHour"` // hour of the nightly pass (0-23)
	// Paused: no new file moves to the cloud (recalls still work).
	Paused bool `json:"paused,omitempty"`
}

// TieringTarget is the bucket. Source names the credentials: "" (given
// here), "cloudsync:<id>" (an S3 or B2 cloud sync task) or
// "cloudmount:<name>" (an S3 cloud folder).
type TieringTarget struct {
	Source    string `json:"source,omitempty"`
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	Bucket    string `json:"bucket"`
	Prefix    string `json:"prefix,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	SecretKey string `json:"secretKey,omitempty"`
}

// TieringRule is one folder.
type TieringRule struct {
	ID      string `json:"id"`
	Folder  string `json:"folder"`  // under /srv/strata
	Days    int    `json:"days"`    // unused for this many days
	MinSize int64  `json:"minSize"` // bytes
	Basis   string `json:"basis"`   // opened | changed (set by the NAS)
	// Since: when the NAS switched access times on for it (zero when the
	// volume already recorded them).
	Since   time.Time `json:"since"`
	Enabled bool      `json:"enabled"`
}
