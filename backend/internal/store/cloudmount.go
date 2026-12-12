package store

// CloudMount is a cloud folder mounted as a local folder of the NAS
// (/srv/strata/<name>), so the file manager, the apps and the shares see it
// like any other folder. It is a live mount (rclone), not a sync.
type CloudMount struct {
	// Name is the slug of the mount: the mountpoint is /srv/strata/<name>
	// and the rclone remote is strata-<name>.
	Name string `json:"name"`
	// Type: "s3", "webdav" or "custom" (a whole rclone remote, given in
	// Config).
	Type string `json:"type"`
	// Path is the remote path: bucket or bucket/prefix for s3, the URL path
	// for webdav, "remote:path" for custom.
	Path string `json:"path"`
	// S3 fields.
	Endpoint  string `json:"endpoint,omitempty"`
	Region    string `json:"region,omitempty"`
	AccessKey string `json:"accessKey,omitempty"`
	SecretKey string `json:"secretKey,omitempty"`
	// WebDAV fields.
	URL  string `json:"url,omitempty"`
	User string `json:"user,omitempty"`
	Pass string `json:"pass,omitempty"`
	// Config holds the rclone configuration of the remote (type "custom").
	Config string `json:"config,omitempty"`
	// ReadOnly mounts the folder read-only.
	ReadOnly bool `json:"readOnly,omitempty"`
	// AutoStart mounts it at boot.
	AutoStart bool `json:"autoStart,omitempty"`
}
