package sys

import (
	"os/user"
	"testing"
)

func TestParseID(t *testing.T) {
	for _, s := range []string{"", "-1", "abc", "4294967295", "4294967296", "1e3", " 1000"} {
		if _, err := ParseID(s); err == nil {
			t.Errorf("ParseID(%q) accepted", s)
		}
	}
	if n, err := ParseID("1000"); err != nil || n != 1000 {
		t.Errorf("ParseID(1000) = %d, %v", n, err)
	}
}

func TestAccountIDs(t *testing.T) {
	if uid, gid, err := AccountIDs(&user.User{Username: "strata-preview", Uid: "998", Gid: "997"}); err != nil || uid != 998 || gid != 997 {
		t.Fatalf("AccountIDs = %d %d %v", uid, gid, err)
	}
	// An id that does not parse used to become 0 (root) through Atoi.
	for _, u := range []user.User{
		{Username: "bad", Uid: "x", Gid: "997"},
		{Username: "bad", Uid: "998", Gid: ""},
		{Username: "root", Uid: "0", Gid: "0"},
		{Username: "wheel", Uid: "998", Gid: "0"},
	} {
		if _, _, err := AccountIDs(&u); err == nil {
			t.Errorf("AccountIDs(%+v) accepted", u)
		}
	}
}
