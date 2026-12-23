package store

import "time"

// MediaServer is how StrataOS integrates a media server (Jellyfin, Plex;
// internal/mediasrv), installed as a Debian package or in a container.
type MediaServer struct {
	// Mode: "native" (package) or "container" (App Center stack Stack).
	Mode  string `json:"mode"`
	Stack string `json:"stack,omitempty"`
	// Binds: the shared folders it sees (read-only unless RW); nil until
	// first set up (then the media shares are given).
	Binds []MediaBind `json:"binds,omitempty"`
	// Jellyfin: the administrator account StrataOS created in the first-run
	// wizard (its password, for the administrator of the NAS to sign in),
	// StrataOS's API key, the directory sign-in and the accounts made for
	// NAS users.
	Admin         string   `json:"admin,omitempty"`
	AdminPassword string   `json:"adminPassword,omitempty"`
	APIKey        string   `json:"apiKey,omitempty"`
	LDAP          bool     `json:"ldap,omitempty"`
	Accounts      []string `json:"accounts,omitempty"`
	// Libraries made by StrataOS (names), HW: hardware transcoding set.
	Libraries []string `json:"libraries,omitempty"`
	HW        string   `json:"hw,omitempty"` // qsv | vaapi | "" (none)
	// MigratedFrom: the container stack its data came from (kept stopped).
	MigratedFrom string    `json:"migratedFrom,omitempty"`
	SetupAt      time.Time `json:"setupAt,omitzero"`
	// Problem: what the last setup could not do ("" when all went well).
	Problem string `json:"problem,omitempty"`
}

// MediaBind is a shared folder given to a media server.
type MediaBind struct {
	Share string `json:"share,omitempty"`
	Src   string `json:"src"`
	Dst   string `json:"dst"`
	RW    bool   `json:"rw,omitempty"`
}
