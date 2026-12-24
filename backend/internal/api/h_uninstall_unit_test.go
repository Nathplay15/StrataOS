package api

import "testing"

// A running instance of a template unit (its package's template removed or
// only the template listed) is still stopped before the purge.
func TestUnitLoadedOrActive(t *testing.T) {
	for show, want := range map[string]bool{
		"LoadState=loaded\nActiveState=active\n":      true,
		"LoadState=not-found\nActiveState=active\n":   true,
		"LoadState=loaded\nActiveState=inactive\n":    true,
		"LoadState=not-found\nActiveState=inactive\n": false,
		"LoadState=not-found\nActiveState=failed\n":   false,
		"": false,
	} {
		if got := unitLoadedOrActive(show); got != want {
			t.Errorf("%q: %v, want %v", show, got, want)
		}
	}
}
