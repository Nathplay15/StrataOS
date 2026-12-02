package api

import (
	"testing"

	"strataos/internal/store"
)

func TestNeedsDocker(t *testing.T) {
	for p, want := range map[string]bool{
		"POST /api/apps/{id}/install":      true,
		"POST /api/docker/stacks":          true,
		"DELETE /api/docker/images/{id}":   true,
		"GET /api/docker/containers":       false,
		"GET /api/apps":                    false,
		"POST /api/nvr/frigate/install":    true,
		"POST /api/system/components/{n}":  false,
		"/api/docker/containers/{id}/logs": false,
	} {
		if got := needsDocker(p); got != want {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestProfileSettings(t *testing.T) {
	s := newTestServer(t)
	auto, _ := profileAuto()
	set := func(profile, index string) {
		_ = s.store.Update(func(st *store.State) error {
			st.Settings.ResourceProfile, st.Settings.BackgroundIndex = profile, index
			return nil
		})
	}
	set("", "")
	if s.lowResource() != auto || s.backgroundIndexing() == auto {
		t.Fatalf("automatic: low %v, indexing %v (auto %v)", s.lowResource(), s.backgroundIndexing(), auto)
	}
	set("low", "")
	if !s.lowResource() || s.backgroundIndexing() {
		t.Fatal("low profile: indexing must be off by default")
	}
	set("low", "on")
	if !s.backgroundIndexing() {
		t.Fatal("indexing turned on in the low profile")
	}
	set("normal", "off")
	if s.lowResource() || s.backgroundIndexing() {
		t.Fatal("normal profile, indexing off")
	}
}
