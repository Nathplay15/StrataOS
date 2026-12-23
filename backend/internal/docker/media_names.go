package docker

import "slices"

// MediaShareNames are the share names (lower case) that hold a kind of
// media ("music", "photos"…), in order of preference.
func MediaShareNames(kind string) []string { return slices.Clone(mediaNames[kind]) }
