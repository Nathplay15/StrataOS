package confbackup

import (
	"testing"

	"strataos/internal/store"
)

// Speech to text (0.21): exported when set, a copy, its voice-note folders
// remapped with the volumes; the plan flags folders on a missing volume.
func TestSpeechSection(t *testing.T) {
	src := testSource()
	if cfg, _ := Build(src); cfg.Speech != nil {
		t.Fatal("default settings exported")
	}
	src.State.Speech = store.Speech{Language: "fr", Format: "vtt", Auto: true, VoiceFolders: []string{"/srv/strata/main/Voice", "/srv/strata/gone/Memos"}, Limits: store.BackgroundLimits{Threads: 2}}
	cfg, _ := Build(src)
	if cfg.Speech == nil || cfg.Speech.Language != "fr" || len(cfg.Speech.VoiceFolders) != 2 {
		t.Fatalf("export: %+v", cfg.Speech)
	}
	src.State.Speech.VoiceFolders[0] = "/changed"
	if cfg.Speech.VoiceFolders[0] != "/srv/strata/main/Voice" {
		t.Fatal("the export shares memory with the store")
	}
	env := Env{Self: "admin", OnVolume: onVolumes("/srv/strata/main"), Exists: func(string) bool { return true }}
	empty := Config{Users: []User{{Username: "admin"}}, Settings: &store.Settings{}}
	it := items(Plan(&cfg, &empty, env), "speech")["speech"]
	if it.Action != Update || it.Detail == "" {
		t.Fatalf("plan: %+v", it)
	}
	Remap(&cfg, map[string]string{"/srv/strata/main": "/srv/strata/big"})
	if cfg.Speech.VoiceFolders[0] != "/srv/strata/big/Voice" {
		t.Fatalf("remap: %v", cfg.Speech.VoiceFolders)
	}
}
