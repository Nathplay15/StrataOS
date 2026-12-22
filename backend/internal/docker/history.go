package docker

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"time"
)

// Compose history: every saved change keeps the previous compose file and
// .env in .history/<unix nanoseconds>/ of the stack folder (root only), the
// last historyKeep of them. A rollback saves an old version again.

const (
	historyDir  = ".history"
	historyKeep = 30
)

// HistoryEntry is a saved earlier version of a stack.
type HistoryEntry struct {
	ID   string    `json:"id"`
	At   time.Time `json:"at"`
	Size int       `json:"size"` // bytes of the compose file
}

var historyIDRe = regexp.MustCompile(`^[0-9]{1,20}$`)

// recordHistory keeps the version of a stack about to be replaced.
func recordHistory(stack string, yml, env []byte) {
	if len(yml) == 0 {
		return
	}
	root := filepath.Join(StacksDir, stack, historyDir)
	if list := History(stack); len(list) > 0 {
		if y, e, err := HistoryVersion(stack, list[0].ID); err == nil && y == string(yml) && e == string(env) {
			return // unchanged since the last one
		}
	}
	dir := filepath.Join(root, strconv.FormatInt(time.Now().UnixNano(), 10))
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(dir, "compose.yaml"), yml, 0o600)
	_ = os.WriteFile(filepath.Join(dir, ".env"), env, 0o600)
	list := History(stack)
	for _, h := range list[min(len(list), historyKeep):] {
		_ = os.RemoveAll(filepath.Join(root, h.ID))
	}
}

// History lists the earlier versions of a stack, newest first.
func History(stack string) []HistoryEntry {
	out := []HistoryEntry{}
	if ValidStack(stack) != nil {
		return out
	}
	root := filepath.Join(StacksDir, stack, historyDir)
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if !e.IsDir() || !historyIDRe.MatchString(e.Name()) {
			continue
		}
		n, _ := strconv.ParseInt(e.Name(), 10, 64)
		h := HistoryEntry{ID: e.Name(), At: time.Unix(0, n)}
		if fi, err := os.Stat(filepath.Join(root, e.Name(), "compose.yaml")); err == nil {
			h.Size = int(fi.Size())
		}
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// HistoryVersion returns the compose file and .env of an earlier version.
func HistoryVersion(stack, id string) (string, string, error) {
	if err := ValidStack(stack); err != nil {
		return "", "", err
	}
	if !historyIDRe.MatchString(id) {
		return "", "", fmt.Errorf("version not found")
	}
	dir := filepath.Join(StacksDir, stack, historyDir, id)
	y, err := os.ReadFile(filepath.Join(dir, "compose.yaml"))
	if err != nil {
		return "", "", fmt.Errorf("version not found")
	}
	e, _ := os.ReadFile(filepath.Join(dir, ".env"))
	return string(y), string(e), nil
}
