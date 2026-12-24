package backup

import (
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestValidateMediaServers(t *testing.T) {
	for _, c := range []struct {
		t   store.BackupTask
		err string
	}{
		{store.BackupTask{Name: "a", Kind: "rsync", DestType: "local", DestPath: "/srv/strata/usb/b", MediaServers: []string{"jellyfin", "plex"}, StackMode: "live"}, ""},
		{store.BackupTask{Name: "a", Kind: "restic", DestType: "local", DestPath: "/srv/strata/usb/b", Password: "x", MediaServers: []string{"syncthing"}}, ""},
		{store.BackupTask{Name: "a", Kind: "restic", DestType: "local", DestPath: "/srv/strata/usb/b", Password: "x", MediaServers: []string{"emby"}}, "unknown media server"},
		{store.BackupTask{Name: "a", Kind: "rsync", DestType: "local", DestPath: "/srv/strata/usb/b", MediaServers: []string{"plex", "plex"}}, "twice"},
		{store.BackupTask{Name: "a", Kind: "zfs", MediaServers: []string{"plex"}}, "cannot include media servers"},
		{store.BackupTask{Name: "a", Kind: "rsync", DestType: "local", DestPath: "/srv/strata/usb/b", MediaServers: []string{"plex"}, StackMode: "pause"}, "unknown stack backup mode"},
		{store.BackupTask{Name: "a", Kind: "rsync", DestType: "local", DestPath: "/srv/strata/usb/b", MediaServers: []string{"plex"}, Sources: []string{"/srv/strata/v/mediaservers"}}, "would overwrite"},
	} {
		tk := c.t
		err := validateMediaServers(&tk)
		if (err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%+v: %v", c.t.MediaServers, err)
		}
	}
	// The stop mode is kept for the media servers when there is no stack.
	tk := store.BackupTask{MediaServers: []string{"plex"}, StackMode: "live"}
	if err := validateStacks(&tk); err != nil || tk.StackMode != "live" {
		t.Errorf("%v %q", err, tk.StackMode)
	}
	if MediaServerFolder("/var/lib/jellyfin") != "var_lib_jellyfin" {
		t.Error(MediaServerFolder("/var/lib/jellyfin"))
	}
}
