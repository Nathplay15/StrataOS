package api

import (
	"testing"
	"time"
)

// A success must only clear its own scoped counter: from one address, a
// user signing in (or unlocking a share link) must not reset the failed
// attempts against another account.
func TestLimiterScopedReset(t *testing.T) {
	l := &limiter{hits: map[string][]time.Time{}}
	admin := limitKey("login", "192.0.2.1", "admin")
	user := limitKey("login", "192.0.2.1", "user")
	link := limitKey("share-link", "192.0.2.1", "abc")
	for range limiterMax - 1 {
		if !l.attempt(admin) {
			t.Fatal("admin blocked early")
		}
	}
	if !l.attempt(user) || !l.attempt(link) {
		t.Fatal("other scopes blocked")
	}
	l.reset(user)
	l.reset(link)
	if !l.attempt(admin) {
		t.Fatal("admin blocked before the limit")
	}
	if l.attempt(admin) {
		t.Fatal("success on another account or endpoint reset the admin counter")
	}
	if !l.attempt(user) {
		t.Fatal("own reset did not clear the user counter")
	}
}
