package plainerr

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"strataos/internal/i18n"
)

func TestExplain(t *testing.T) {
	cases := map[string]string{
		"ssh: ssh: connect to host 192.0.2.10 port 22: Connection timed out":          "timeout",
		"ssh: connect to host 192.0.2.10 port 22: Connection refused":                 "refused",
		"ssh: connect to host 192.0.2.10 port 22: No route to host":                   "unreachable",
		"ssh: Could not resolve hostname nas.invalid: Name or service not known":      "unknown-host",
		"user@192.0.2.10: Permission denied (publickey,password).":                    "auth",
		"Host key verification failed.":                                               "host-key",
		"cp: error writing '/srv/strata/a/x': No space left on device":                "no-space",
		"touch: cannot touch '/srv/strata/a/x': Read-only file system":                "read-only",
		"umount: /srv/strata/a: target is busy.":                                      "busy",
		"mount: /srv/strata/a: special device /dev/disk/by-uuid/1234 does not exist.": "missing",
		"dial tcp 192.0.2.10:443: i/o timeout":                                        "timeout",
		"Get \"https://192.0.2.10\": context deadline exceeded":                       "timeout",
	}
	for raw, code := range cases {
		e := Explain(raw)
		if e == nil || e.Code != code || e.Detail != raw {
			t.Errorf("%q: got %+v, want code %s", raw, e, code)
		}
	}
	if e := Explain("invalid share name"); e != nil {
		t.Errorf("plain text explained: %+v", e)
	}
}

func TestOf(t *testing.T) {
	pe := New("refused", "plain", "raw")
	if got := Of(fmt.Errorf("context: %w", pe)); got != pe {
		t.Errorf("wrapped plain error not found: %+v", got)
	}
	if got := Of(errors.New("rsync: No space left on device (28)")); got == nil || got.Code != "no-space" {
		t.Errorf("raw text not explained: %+v", got)
	}
	if Of(nil) != nil || Of(errors.New("bad name")) != nil {
		t.Error("unexpected explanation")
	}
}

// Every plain sentence has its translations (server.ts, texts.json).
func TestTranslated(t *testing.T) {
	for _, m := range Messages() {
		if !i18n.HasKey(m) {
			t.Errorf("not in the server text tables: %q", m)
		}
		if i18n.T("fr", m) == m {
			t.Errorf("not translated to French: %q", m)
		}
	}
}

func TestOfKeepsContext(t *testing.T) {
	raw := errors.New("open /var/lib/x: no such file or directory")
	err := fmt.Errorf("update failed, previous version restored: %w", raw)
	pe := Of(err)
	if pe == nil || !strings.HasPrefix(pe.Msg, "update failed, previous version restored: A disk or file") {
		t.Fatalf("context lost: %+v", pe)
	}
	if pe.Detail != err.Error() {
		t.Fatalf("detail: %q", pe.Detail)
	}
	// A bare raw error is replaced whole, as before.
	if pe := Of(raw); pe == nil || strings.Contains(pe.Msg, "/var/lib") {
		t.Fatalf("bare: %+v", pe)
	}
	// %v (no wrapping): the whole text is explained, as before.
	if pe := Of(fmt.Errorf("x: %v", raw)); pe == nil || strings.HasPrefix(pe.Msg, "x:") {
		t.Fatalf("unwrapped: %+v", pe)
	}
}
