package backup

import (
	"log/slog"
	"os"

	"strataos/internal/tiering"
)

// placeholdersUnder lists the files of a folder kept in the cloud by cloud
// tiering (a variable for tests).
var placeholdersUnder = tiering.PlaceholdersUnder

// writeTemp writes a root-only temporary file.
func writeTemp(pattern, data string) string {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		slog.Warn("cloud tiering exclusions", "err", err)
		return ""
	}
	defer f.Close()
	if _, err := f.WriteString(data); err != nil {
		os.Remove(f.Name())
		return ""
	}
	return f.Name()
}

// tieringRsyncFilter is the rsync merge file leaving out the placeholders
// of src ("" when there is none) and their number.
func tieringRsyncFilter(src string) (string, int) {
	paths, err := placeholdersUnder(src)
	if err != nil {
		slog.Warn("cloud tiering index", "err", err)
	}
	if len(paths) == 0 {
		return "", 0
	}
	return writeTemp("strata-tier-rsync-*", tiering.RsyncFilter(src, paths)), len(paths)
}

// tieringResticExcludes is the restic exclude file of the placeholders of
// the sources ("" when there is none) and their number.
func tieringResticExcludes(sources []string) (string, int) {
	var all []string
	for _, src := range sources {
		paths, err := placeholdersUnder(src)
		if err != nil {
			slog.Warn("cloud tiering index", "err", err)
		}
		all = append(all, paths...)
	}
	if len(all) == 0 {
		return "", 0
	}
	return writeTemp("strata-tier-restic-*", tiering.ResticExcludes(all)), len(all)
}
