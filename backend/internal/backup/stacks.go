package backup

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"strataos/internal/docker"
	"strataos/internal/store"
)

// Docker compose stacks in backup tasks, next to the VMs and LXC
// containers: each stack listed in t.Stacks is written as stacks/<name>/
// (manifest.json, the stack folder, its volumes and app folders, see
// docker.ExportStack) at the destination (local rsync), or into the staging
// folder sent with the other folders (rsync over SSH, restic). Restore one
// with Compose stacks → New stack → Restore a backup.

// StackShares returns the shared folders, left out of the stack backups
// (set by the API server).
var StackShares = func() []string { return nil }

// StackStaging returns a data volume to stage stack backups on when the
// task has no VM nor LXC container (set by the API server).
var StackStaging = func() string { return "" }

func validateStacks(t *store.BackupTask) error {
	if len(t.Stacks) == 0 {
		if len(t.MediaServers) == 0 { // their stop mode too
			t.StackMode = ""
		}
		return nil
	}
	if t.Kind == "zfs" || t.Kind == "sync" || t.DestType == "datastore" {
		return fmt.Errorf("this backup type cannot include Docker stacks")
	}
	if IsPull(t) {
		return fmt.Errorf("this backup type cannot include Docker stacks")
	}
	if t.StackMode != "" && t.StackMode != "live" {
		return fmt.Errorf("unknown stack backup mode %q", t.StackMode)
	}
	seen := map[string]bool{}
	for _, n := range t.Stacks {
		if err := docker.ValidStack(n); err != nil {
			return err
		}
		if seen[n] {
			return fmt.Errorf("%s is listed twice", n)
		}
		seen[n] = true
	}
	for _, s := range t.Sources {
		if t.Kind == "rsync" && filepath.Base(s) == "stacks" {
			return fmt.Errorf("a source folder named \"stacks\" would overwrite the stack backups")
		}
	}
	return nil
}

// stackVolume is a volume to stage the backups of a task's stacks on.
func stackVolume(t *store.BackupTask) string {
	if len(t.Stacks) == 0 && len(t.MediaServers) == 0 {
		return ""
	}
	return StackStaging()
}

// exportStacks writes the stacks of a task into parent/stacks.
func exportStacks(ctx context.Context, t *store.BackupTask, parent string, p Progress) error {
	if len(t.Stacks) == 0 {
		return nil
	}
	dir := filepath.Join(parent, "stacks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	c := docker.New()
	shares := StackShares()
	for _, n := range t.Stacks {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.Log("Backing up Docker stack %s", n)
		m, err := docker.ExportStack(ctx, c, n, dir, shares, t.StackMode != "live", p.Log)
		if err != nil {
			return fmt.Errorf("stack %s: %w", n, err)
		}
		p.Log("Stack %s: %d volumes, %d folders (left out: %d)", n, len(m.Volumes), len(m.Binds), len(m.Skipped))
	}
	return nil
}
