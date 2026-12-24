//go:build !windows && !darwin

package backup

import "io/fs"

func cloudOnly(fs.FileInfo) bool { return false }

func inUse(error) bool { return false }
