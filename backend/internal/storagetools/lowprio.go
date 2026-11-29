// Package storagetools holds the space analyzer, the duplicate finder and the
// disk burn-in test.
package storagetools

import "strataos/internal/sys"

// inBackground runs fn at low priority in a dedicated goroutine and waits
// for it (sys.InBackground), so that a scan never slows down file sharing.
func inBackground(fn func()) { sys.InBackground(fn) }
