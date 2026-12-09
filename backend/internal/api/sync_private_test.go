package api

import (
	"os"
	"path/filepath"
	"testing"

	"strataos/internal/store"
)

func TestSharePrivate(t *testing.T) {
	cases := []struct {
		name string
		sh   store.Share
		want bool
	}{
		{"own rw", store.Share{Permissions: map[string]string{"alice": "rw"}}, true},
		{"others none", store.Share{Permissions: map[string]string{"alice": "rw", "bob": "none", "@staff": "none"}}, true},
		{"read only for me", store.Share{Permissions: map[string]string{"alice": "ro"}}, false},
		{"not mine", store.Share{Permissions: map[string]string{"bob": "rw"}}, false},
		{"guest", store.Share{Guest: true, Permissions: map[string]string{"alice": "rw"}}, false},
		{"another reads", store.Share{Permissions: map[string]string{"alice": "rw", "bob": "ro"}}, false},
		{"another writes", store.Share{Permissions: map[string]string{"alice": "rw", "bob": "rw"}}, false},
		{"group reads", store.Share{Permissions: map[string]string{"alice": "rw", "@family": "ro"}}, false},
		{"group writes", store.Share{Permissions: map[string]string{"alice": "rw", "@users": "rw"}}, false},
	}
	for _, c := range cases {
		if got := sharePrivate(c.sh, "alice"); got != c.want {
			t.Errorf("%s: private = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPrivateFolderPlace(t *testing.T) {
	mount := t.TempDir()
	st := &store.State{
		Volumes: []*store.Volume{{MountPoint: "/mnt/empty"}, {MountPoint: mount}},
		Shares:  []*store.Share{{Name: "Shared", Path: mount + "/Shared"}, {Name: "Bob", Path: mount + "/Bob"}},
	}
	if got := privateFolderVolume(st); got != mount {
		t.Fatalf("volume = %q, want the one holding the shares %q", got, mount)
	}
	if got := privateFolderVolume(&store.State{}); got != "" {
		t.Fatalf("no volume: got %q", got)
	}
	if got := privateFolderName(st, mount, "alice"); got != "alice" {
		t.Fatalf("free name: got %q", got)
	}
	// Taken by a share (whatever the case), or by a folder on the volume.
	if got := privateFolderName(st, mount, "bob"); got != "bob-backups" {
		t.Fatalf("share named bob: got %q", got)
	}
	if err := os.Mkdir(filepath.Join(mount, "carol"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := privateFolderName(st, mount, "carol"); got != "carol-backups" {
		t.Fatalf("folder named carol: got %q", got)
	}
	// Reserved names.
	if got := privateFolderName(st, mount, "homes"); got != "homes-backups" {
		t.Fatalf("reserved: got %q", got)
	}
	st.Shares = append(st.Shares, &store.Share{Name: "bob-backups"})
	if got := privateFolderName(st, mount, "bob"); got != "" {
		t.Fatalf("both taken: got %q", got)
	}
}

func TestPrivateFolderAdminOnly(t *testing.T) {
	s := newTestServer(t)
	s.syncRoutes()
	for _, r := range s.recorded {
		if r.Method == "POST" && r.Path == "/api/sync/private-folder" {
			if r.Level != "admin" {
				t.Fatalf("level = %q, want admin", r.Level)
			}
			return
		}
	}
	t.Fatal("route not registered")
}
