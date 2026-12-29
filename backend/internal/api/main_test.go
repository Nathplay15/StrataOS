package api

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/docker"
)

// TestMain keeps the whole package away from the machine's Docker and
// libvirt: no Docker daemon answers (a socket that does not exist),
// systemctl for Docker fails the test loudly unless a test records it with
// its own stub, and virsh / virt-install are stand-ins that fail (the code
// names qemu:///system, which on a developer machine asks polkit).
func TestMain(m *testing.M) {
	d, err := os.MkdirTemp("", "strata-api-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	docker.Socket = filepath.Join(d, "no-docker.sock")
	bin := filepath.Join(d, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, c := range []string{"virsh", "virt-install"} {
		stub := "#!/bin/sh\necho \"" + c + ": no libvirt in the tests\" >&2\nexit 1\n"
		if err := os.WriteFile(filepath.Join(bin, c), []byte(stub), 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	os.Setenv("LIBVIRT_DEFAULT_URI", "test:///default")
	dockerSystemctl = func(args ...string) error {
		panic(fmt.Sprintf("test reached the real systemctl %v: stub dockerSystemctl", args))
	}
	code := m.Run()
	_ = os.RemoveAll(d)
	os.Exit(code)
}
