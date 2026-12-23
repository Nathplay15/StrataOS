package store

// ParcelsApp holds the administrator's settings of the Parcels app (the
// parcels themselves live in their own folder, internal/parcels).
type ParcelsApp struct {
	// Off hides the app and refuses its API (on by default: it costs
	// nothing while nobody follows a parcel).
	Off bool `json:"off,omitempty"`
	// NoFetch: the NAS never asks the carriers (statuses set by hand only).
	NoFetch bool `json:"noFetch,omitempty"`
}
