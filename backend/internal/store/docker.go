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
