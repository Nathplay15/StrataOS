package backup

import (
	"strings"
	"testing"
)

func TestSpacePreflight(t *testing.T) {
	out := "Number of files: 3\nTotal file size: 900 bytes\nTotal transferred file size: 468,123,456 bytes\nLiteral data: 0 bytes\n"
	if n, ok := parseTransferred(out); !ok || n != 468123456 {
		t.Fatalf("parseTransferred = %d %v", n, ok)
	}
	if _, ok := parseTransferred("nothing"); ok {
		t.Fatal("parsed without statistics")
	}
	args := dryRunArgs([]string{"-aHAX", "--info=progress2", "--delete", "--max-delete=1000", "--", "/a/", "/b/"})
	if strings.Join(args, " ") != "--dry-run --stats --no-human-readable -aHAX --delete -- /a/ /b/" {
		t.Fatalf("dryRunArgs = %v", args)
	}
	if err := checkSpace(400<<30, 500<<30); err != nil {
		t.Fatalf("fits: %v", err)
	}
	err := checkSpace(888<<30, 500<<30)
	if err == nil || !strings.Contains(err.Error(), "Not enough space on the destination") {
		t.Fatalf("too big: %v", err)
	}
}
