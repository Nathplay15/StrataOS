package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"strataos/internal/storage"
	"strataos/internal/sys"
)

// Before a copy to a local destination (a USB disk), rsync counts in a dry
// run what it would write; the backup stops before writing anything when it
// does not fit in the free space of the destination, instead of filling
// the disk halfway.

var transferredRe = regexp.MustCompile(`(?m)^Total transferred file size: ([\d,.]+) bytes`)

// parseTransferred reads "Total transferred file size" of rsync --stats.
func parseTransferred(out string) (int64, bool) {
	m := transferredRe.FindStringSubmatch(out)
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseInt(strings.NewReplacer(",", "", ".", "").Replace(m[1]), 10, 64)
	return n, err == nil
}

// dryRunArgs turns the arguments of a copy into those of its dry run with statistics.
func dryRunArgs(args []string) []string {
	out := []string{"--dry-run", "--stats", "--no-human-readable"}
	for _, a := range args {
		if strings.HasPrefix(a, "--info=") || strings.HasPrefix(a, "--max-delete") {
			continue
		}
		out = append(out, a)
	}
	return out
}

// rsyncWouldWrite returns the bytes a copy would write.
var rsyncWouldWrite = func(ctx context.Context, args []string) (int64, error) {
	out, err := sys.RunOpts(ctx, sys.Opts{Timeout: 6 * time.Hour}, "rsync", dryRunArgs(args)...)
	if err != nil {
		if ce, ok := err.(*sys.CmdError); !ok || ce.Code != 24 {
			return 0, err
		}
	}
	n, ok := parseTransferred(out)
	if !ok {
		return 0, fmt.Errorf("rsync gave no statistics")
	}
	return n, nil
}

// freeAt is the free space of the file system holding p (or its closest
// existing parent).
var freeAt = func(p string) (int64, bool) {
	for d := p; d != "/" && d != "."; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			u, err := storage.StatFS(d)
			return u.Free, err == nil
		}
	}
	return 0, false
}

// checkSpace refuses a copy that does not fit: need bytes to write, free
// bytes on the destination (a margin of 1 % and 64 MiB is kept).
func checkSpace(need, free int64) error {
	margin := max(free/100, 64<<20)
	if need > free-margin {
		return fmt.Errorf("Not enough space on the destination: %s to copy, %s free. Choose fewer folders or a larger disk.", humanBytes(need), humanBytes(max(free, 0)))
	}
	return nil
}
