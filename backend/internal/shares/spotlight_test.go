package shares

import (
	"strings"
	"testing"

	"strataos/internal/store"
)

func TestSpotlightGlobal(t *testing.T) {
	on := smbGlobal(store.Settings{}, store.Directory{})
	for _, want := range []string{"spotlight backend = elasticsearch", "elasticsearch:address = 127.0.0.1", "elasticsearch:port = 9230", "elasticsearch:index = strataos"} {
		if !strings.Contains(on, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Index(on, "spotlight backend") > strings.Index(on, "include =") {
		t.Error("the Spotlight lines must come before the include of the shares")
	}
	if off := smbGlobal(store.Settings{SpotlightOff: true}, store.Directory{}); strings.Contains(off, "spotlight") || strings.Contains(off, "elasticsearch") {
		t.Errorf("turned off: %s", off)
	}
}
