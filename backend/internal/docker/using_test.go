package docker

import (
	"encoding/json"
	"testing"
)

func TestUsersOf(t *testing.T) {
	var list []psEntry
	_ = json.Unmarshal([]byte(`[
	 {"Id":"a1","Names":["/immich-server"],"State":"running","Labels":{"com.docker.compose.project":"immich"},"Mounts":[{"Source":"/srv/strata/usb1/photos"}]},
	 {"Id":"b2","Names":["/kuma"],"State":"running","Mounts":[{"Source":"/srv/strata/usb10"}]},
	 {"Id":"c3","Names":["/old"],"State":"exited","Mounts":[{"Source":"/srv/strata/usb1"}]},
	 {"Id":"d4","Names":["/root"],"State":"running","Mounts":[{"Source":"/srv/strata/usb1"}]}
	]`), &list)
	got := usersOf(list, []string{"/srv/strata/usb1/"})
	if len(got) != 2 || got[0].Name != "immich-server" || got[0].Stack != "immich" || got[1].ID != "d4" {
		t.Fatalf("got %+v", got)
	}
	if len(usersOf(list, nil)) != 0 {
		t.Error("no roots, no users")
	}
}
