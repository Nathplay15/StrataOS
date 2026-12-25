package store

import "time"

// DockerRegistry is the login of a private container registry (Docker Hub
// account, GitHub Container Registry, a registry of one's own), used when
// Docker pulls images (docker/registry.go). Password is a secret: the API
// never sends it back.
type DockerRegistry struct {
	ID        string    `json:"id"`
	Server    string    `json:"server"` // docker.io, ghcr.io, registry.example.com:5000
	Username  string    `json:"username"`
	Password  string    `json:"password"`
	CreatedAt time.Time `json:"createdAt"`
}

// DockerData is where Docker keeps its data (images, containers, volumes)
// and where the App Center puts the data folders of new apps, as chosen
// in Docker › Settings (api/docker_move.go). Volume "" is the default:
// Docker in /var/lib/docker on the system disk, new apps on the first data
// volume.
type DockerData struct {
	// Volume: the mount point of the data volume (/srv/strata/<volume>).
	Volume string `json:"volume,omitempty"`
	// OldCopy: the folders a move left in the previous place, kept until
	// deleted from the page.
	OldCopy []string  `json:"oldCopy,omitempty"`
	MovedAt time.Time `json:"movedAt,omitzero"`
}
