package restore

import (
	"context"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"strings"
	"time"

	"strataos/internal/protect"
	"strataos/internal/saasbackup"
	"strataos/internal/store"
)

// ---- Copy of Microsoft 365 / Google accounts (internal/saasbackup) ----
//
// Points: the current copy ("latest"), the folders of replaced and deleted
// items ("v:<date>", without a datastore) and the datastore snapshots.

type saasSource struct {
	a    store.SaaSAccount
	repo *store.BackupTask
}

// SaaSSource reads the copy of an account; repo is its datastore task (nil without).
func SaaSSource(a store.SaaSAccount, repo *store.BackupTask) Source {
	return saasSource{a: a, repo: repo}
}

func (s saasSource) Info() Info {
	return Info{ID: "saas:" + s.a.ID, Kind: "backup", Name: s.a.Name, Detail: s.a.Folder, DownloadDirs: true}
}

func (s saasSource) Points(ctx context.Context) ([]Point, error) {
	out := []Point{}
	if !s.a.LastOK.IsZero() {
		out = append(out, Point{ID: "latest", Time: s.a.LastOK, Label: "Current copy", Roots: []string{s.a.Folder}})
	}
	if s.repo != nil {
		pts, err := resticSource{*s.repo}.Points(ctx)
		if err != nil {
			return nil, err
		}
		out = append(out, pts...)
	} else {
		for _, t := range saasbackup.Versions(s.a.Folder) {
			out = append(out, Point{ID: "v:" + t.Format("20060102T150405"), Time: t, Label: "Replaced or deleted items", Roots: []string{s.a.Folder}})
		}
	}
	return out, nil
}

// tree of a point read from the folder ("latest" or a versions folder).
func (s saasSource) tree(point string) (tree, bool, error) {
	if point == "latest" {
		return tree{Root: s.a.Folder, Base: s.a.Folder}, true, nil
	}
	if v, ok := strings.CutPrefix(point, "v:"); ok {
		t, err := time.ParseInLocation("20060102T150405", v, time.Local)
		if err != nil {
			return tree{}, false, fmt.Errorf("invalid version")
		}
		return tree{Root: saasbackup.VersionDir(s.a.Folder, t), Base: s.a.Folder}, true, nil
	}
	if s.repo == nil {
		return tree{}, false, fmt.Errorf("unknown version")
	}
	return tree{}, false, nil
}

// hidden: the working files of the copy, not shown.
func (s saasSource) hidden(p string) bool {
	for _, d := range []string{saasbackup.VersionsDir, ".strata-saas"} {
		x := path.Join(s.a.Folder, d)
		if p == x || strings.HasPrefix(p, x+"/") {
			return true
		}
	}
	return strings.HasPrefix(path.Base(p), ".strata-part-")
}

func (s saasSource) List(ctx context.Context, point, dir string, recursive bool) ([]protect.Entry, bool, error) {
	var list []protect.Entry
	var trunc bool
	t, local, err := s.tree(point)
	switch {
	case err != nil:
		return nil, false, err
	case local:
		list, trunc, err = t.list(ctx, dir, recursive, 200000)
	default:
		list, trunc, err = resticSource{*s.repo}.List(ctx, point, dir, recursive)
	}
	if err != nil {
		return nil, false, err
	}
	out := list[:0]
	for _, e := range list {
		if !s.hidden(e.Path) {
			out = append(out, e)
		}
	}
	return out, trunc, nil
}

func (s saasSource) Stat(ctx context.Context, point, abs string) (protect.Entry, error) {
	if s.hidden(abs) {
		return protect.Entry{}, errOutside
	}
	t, local, err := s.tree(point)
	if err != nil {
		return protect.Entry{}, err
	}
	if local {
		return t.stat(abs)
	}
	return resticSource{*s.repo}.Stat(ctx, point, abs)
}

func (s saasSource) Stage(ctx context.Context, point string, sel []protect.Entry, scratch string, p Progress) (Locator, error) {
	t, local, err := s.tree(point)
	if err != nil {
		return nil, err
	}
	if local {
		return func(string) (tree, bool) { return t, true }, nil
	}
	return resticSource{*s.repo}.Stage(ctx, point, sel, scratch, p)
}

func (s saasSource) Dump(ctx context.Context, point, abs string, w io.Writer) error {
	if s.hidden(abs) {
		return errOutside
	}
	t, local, err := s.tree(point)
	if err != nil {
		return err
	}
	if local {
		return t.dump(ctx, abs, w)
	}
	return resticSource{*s.repo}.Dump(ctx, point, abs, w)
}

// LocalPath is where an original path can be read after Stage.
func LocalPath(loc Locator, abs string) (string, bool) {
	t, ok := loc(abs)
	if !ok {
		return "", false
	}
	rel, ok := t.rel(abs)
	if !ok {
		return "", false
	}
	return filepath.Join(t.Root, filepath.FromSlash(rel)), true
}
