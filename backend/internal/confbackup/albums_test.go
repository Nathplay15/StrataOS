package confbackup

import (
	"testing"
	"time"

	"strataos/internal/store"
)

// Albums travel with the configuration: created when missing, left alone
// when they exist, skipped when their owner is not an account.
func TestAlbumsSection(t *testing.T) {
	src := testSource()
	src.State.Photos.Albums = []*store.Album{
		{ID: "a1", Name: "Vacances", Owner: "alice", Items: []string{"/srv/strata/main/Photos/x.jpg"}, Created: time.Now(),
			Members:  []store.AlbumMember{{Name: "famille", Group: true, Role: store.AlbumAdd}},
			Comments: []store.AlbumComment{{ID: "c1", User: "alice", Text: "Super"}},
			Likes:    map[string][]string{"/srv/strata/main/Photos/x.jpg": {"alice"}}},
		{ID: "a2", Name: "Orphan", Owner: "ghost"},
	}
	cfg, _ := Build(src)
	if len(cfg.Albums) != 2 || cfg.Albums[0].Members[0].Name != "famille" || cfg.Albums[0].Comments[0].Text != "Super" {
		t.Fatalf("export: %+v", cfg.Albums)
	}
	// The export is a copy: changing the store later does not change it.
	src.State.Photos.Albums[0].Name = "Changed"
	if cfg.Albums[0].Name != "Vacances" {
		t.Fatal("the export shares memory with the store")
	}
	env := Env{Self: "admin", OnVolume: onVolumes("/srv/strata/main"), Exists: func(string) bool { return true }}
	empty := Config{Users: []User{{Username: "admin"}, {Username: "alice"}}, Settings: &store.Settings{}}
	got := items(Plan(&cfg, &empty, env), "albums")
	if got["a1"].Action != Create || got["a2"].Action != Skip {
		t.Fatalf("plan: %+v", got)
	}
	cur := empty
	cur.Albums = []store.Album{{ID: "a1"}}
	if it := items(Plan(&cfg, &cur, env), "albums")["a1"]; it.Action != Same {
		t.Fatalf("existing album: %+v", it)
	}
}
