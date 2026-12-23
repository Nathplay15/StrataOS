package parental

import (
	"fmt"
	"strings"
	"sync"

	"strataos/internal/sys"
)

// Command runners (replaced in tests).
var (
	runInput = sys.RunInput
	run      = sys.Run
	has      = sys.Has
)

// Applier loads the table and remembers the last script that worked, to go
// back to it when a new one fails.
type Applier struct {
	mu   sync.Mutex
	last string // "" = no table
	done bool   // something was applied since the start
}

// Last returns the script loaded now ("" when there is no table).
func (a *Applier) Last() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.last
}

func (a *Applier) remove() error {
	if !has("nft") {
		return nil
	}
	if out, err := run("nft", "list", "table", "inet", Table); err != nil || out == "" {
		return nil // already absent
	}
	if out, err := run("nft", "delete", "table", "inet", Table); err != nil {
		return fmt.Errorf("nftables: %s", strings.TrimSpace(out+" "+err.Error()))
	}
	return nil
}

// Apply loads a script ("" removes the table). The script is checked by
// Check, then by nftables itself (nft -c) before anything changes; it is
// loaded in one transaction, and the table must be there afterwards. When
// that fails, the previous script is loaded again and the error returned.
func (a *Applier) Apply(script string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if script == a.last && a.done && (script == "" || present()) {
		return nil
	}
	if script == "" {
		if err := a.remove(); err != nil {
			return err
		}
		a.last, a.done = "", true
		return nil
	}
	if err := Check(script); err != nil {
		return err
	}
	if !has("nft") {
		return fmt.Errorf("nftables is not installed")
	}
	if out, err := runInput(script, "nft", "-c", "-f", "-"); err != nil {
		return fmt.Errorf("nftables refused the rules: %s", strings.TrimSpace(out+" "+err.Error()))
	}
	if out, err := runInput(script, "nft", "-f", "-"); err != nil {
		// One transaction: nothing changed.
		return fmt.Errorf("nftables: %s", strings.TrimSpace(out+" "+err.Error()))
	}
	if !present() {
		a.rollback()
		return fmt.Errorf("nftables: the table %s is missing after loading it", Table)
	}
	a.last, a.done = script, true
	return nil
}

// rollback loads the last script that worked again (or removes the table).
func (a *Applier) rollback() {
	if a.last == "" {
		_ = a.remove()
		return
	}
	_, _ = runInput(a.last, "nft", "-f", "-")
}

// present reports whether the table is loaded.
func present() bool {
	out, err := run("nft", "list", "table", "inet", Table)
	return err == nil && strings.Contains(out, "table inet "+Table)
}

// Present reports whether the table is loaded (another tool may have
// flushed the whole ruleset).
func Present() bool {
	if !has("nft") {
		return false
	}
	return present()
}

// SetCommands replaces the command runners (tests of other packages); it
// returns a function that puts the real ones back.
func SetCommands(r func(string, ...string) (string, error), ri func(string, string, ...string) (string, error), h func(string) bool) func() {
	oldR, oldI, oldH := run, runInput, has
	run, runInput, has = r, ri, h
	return func() { run, runInput, has = oldR, oldI, oldH }
}
