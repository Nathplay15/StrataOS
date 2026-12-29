package api

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/docker"
)

// TestMain keeps the whole package away from the machine's Docker: no
// daemon answers (a socket that does not exist), and systemctl for Docker
// fails the test loudly unless a test records it with its own stub.
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "strata-api-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	docker.Socket = filepath.Join(d, "no-docker.sock")
	dockerSystemctl = func(args ...string) error {
		panic(fmt.Sprintf("test reached the real systemctl %v: stub dockerSystemctl", args))
	}
	code := m.Run()
	_ = os.RemoveAll(d)
	os.Exit(code)
}
