package confbackup

import (
	"testing"

	"strataos/internal/store"
)

// Docker's data volume (0.24): exported without the old copy of a move,
// remapped with the volumes; skipped when that volume is missing here.
func TestDockerDataSection(t *testing.T) {
	src := testSource()
	if cfg, _ := Build(src); cfg.DockerData != nil {
		t.Fatal("default exported")
	}
	src.State.DockerData = store.DockerData{Volume: "/srv/strata/main", OldCopy: []string{"/var/lib/docker.strata-old"}}
	cfg, _ := Build(src)
	if cfg.DockerData == nil || cfg.DockerData.Volume != "/srv/strata/main" {
		t.Fatalf("export: %+v", cfg.DockerData)
	}
	env := Env{Self: "admin", OnVolume: onVolumes("/srv/strata/main"), Exists: func(string) bool { return true }}
	empty := Config{Users: []User{{Username: "admin"}}, Settings: &store.Settings{}}
	if it := items(Plan(&cfg, &empty, env), "dockerData")["dockerData"]; it.Action != Update || it.Detail == "" {
		t.Fatalf("plan: %+v", it)
	}
	// Round trip: nothing to do.
	cur, _ := Build(src)
	if it := items(Plan(&cfg, &cur, env), "dockerData")["dockerData"]; it.Action != Same {
		t.Errorf("round trip: %+v", it)
	}
	Remap(&cfg, map[string]string{"/srv/strata/main": "/srv/strata/big"})
	if cfg.DockerData.Volume != "/srv/strata/big" {
		t.Fatalf("remap: %v", cfg.DockerData.Volume)
	}
	// On a NAS without that volume: skipped.
	if it := items(Plan(&cfg, &empty, env), "dockerData")["dockerData"]; it.Action != Skip {
		t.Errorf("missing volume: %+v", it)
	}
}
