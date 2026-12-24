// Spotlight search from macOS on the SMB shares: Samba's Spotlight server
// queries internal/spotlight (an Elasticsearch-compatible endpoint on the
// loopback interface), answered here from the full-text index and from the
// file names of the share. Samba checks each path against the permissions of
// the connected user before the Mac sees it.

package api

import (
	"context"
	"io/fs"
	"log/slog"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"strataos/internal/ftsearch"
	"strataos/internal/spotlight"
	"strataos/internal/store"
	"strataos/internal/sys"
)

var (
	// spotlightAddr is where Samba finds the endpoint (also in smb.conf,
	// internal/shares).
	spotlightAddr = spotlight.Addr
	// Bounds of the listing of a share for a query on names.
	spotlightMaxVisit = 200_000
	spotlightMaxTime  = 15 * time.Second
)

// spotlightLoop serves the endpoint for as long as the daemon runs (Samba
// only queries it when Spotlight is on, see shares.Apply).
func (s *Server) spotlightLoop() {
	if !sys.Has("smbd") {
		return
	}
	srv := &spotlight.Server{
		Search:  s.spotlightSearch,
		Allowed: spotlight.RootOnly,
		Enabled: s.spotlightEnabled,
	}
	for {
		if err := srv.Serve(context.Background(), spotlightAddr); err != nil {
			slog.Warn("spotlight endpoint", "addr", spotlightAddr, "err", err)
		}
		time.Sleep(5 * time.Minute)
	}
}

func (s *Server) spotlightEnabled() bool {
	on := false
	s.store.Read(func(st *store.State) { on = !st.Settings.SpotlightOff })
	return on
}

// spotlightScopeOK tells whether a folder Samba asks about is a published
// SMB share or inside one, reached without a symbolic link.
func (s *Server) spotlightScopeOK(scope string) bool {
	if scope == "" || scope != filepath.Clean(scope) {
		return false
	}
	ok := false
	s.store.Read(func(st *store.State) {
		for _, sh := range st.Shares {
			if sh.SMB && under([]string{sh.Path}, scope) {
				ok = true
			}
		}
	})
	if !ok {
		return false
	}
	real, err := filepath.EvalSymlinks(scope)
	return err == nil && real == scope
}

// ftContent looks terms up in the full-text index, once per term.
type ftContent struct {
	memo map[string]map[string]bool
}

func (c *ftContent) Has(path, term string, mode spotlight.Mode) bool {
	key := string(rune('0'+mode)) + term
	set, ok := c.memo[key]
	if !ok {
		set = ftsearch.Default.Containing(term, ftsearch.TermMode(mode))
		c.memo[key] = set
	}
	return set[path]
}

func (s *Server) spotlightSearch(ctx context.Context, scope string, n spotlight.Node, max int) ([]string, error) {
	if !s.spotlightScopeOK(scope) {
		return nil, nil
	}
	items := map[string]spotlight.Item{}
	for _, d := range ftsearch.Default.DocsUnder(scope, 200_000) {
		items[d.Path] = spotlight.Item{Path: d.Path, Name: d.Name, Size: d.Size, Mtime: time.Unix(d.Mtime, 0)}
	}
	// Names, sizes and dates: every file of the folder, unless only the
	// contents can match.
	if !spotlight.NeedsContent(n) {
		for _, it := range spotlightListing(ctx, scope) {
			if _, ok := items[it.Path]; !ok {
				items[it.Path] = it
			}
		}
	}
	c := &ftContent{memo: map[string]map[string]bool{}}
	var hits []spotlight.Item
	for _, it := range items {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if spotlight.Match(n, it, c) {
			hits = append(hits, it)
		}
	}
	// Most recent first: what the Finder shows on top is usually wanted.
	sort.Slice(hits, func(i, j int) bool {
		if !hits[i].Mtime.Equal(hits[j].Mtime) {
			return hits[i].Mtime.After(hits[j].Mtime)
		}
		return hits[i].Path < hits[j].Path
	})
	out := make([]string, 0, min(len(hits), max))
	for _, h := range hits {
		if len(out) >= max {
			break
		}
		out = append(out, h.Path)
	}
	return out, nil
}

// The listing of a folder is kept a minute: the Finder sends a new query at
// each key typed.
var spotlightListings = struct {
	sync.Mutex
	m map[string]spotlightList
}{m: map[string]spotlightList{}}

type spotlightList struct {
	items []spotlight.Item
	at    time.Time
}

// spotlightSkip: folders never listed (the bins, the snapshots, the
// metadata of other NAS systems, hidden ones).
func spotlightSkip(name string) bool {
	return strings.HasPrefix(name, ".") || name == "#recycle" || name == "@eaDir" || name == "#snapshot"
}

// spotlightListing walks scope (without following symbolic links), at most
// spotlightMaxVisit entries for spotlightMaxTime.
func spotlightListing(ctx context.Context, scope string) []spotlight.Item {
	spotlightListings.Lock()
	if l, ok := spotlightListings.m[scope]; ok && time.Since(l.at) < time.Minute {
		spotlightListings.Unlock()
		return l.items
	}
	spotlightListings.Unlock()
	var out []spotlight.Item
	deadline := time.Now().Add(spotlightMaxTime)
	visited := 0
	_ = filepath.WalkDir(scope, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if visited++; visited > spotlightMaxVisit || ctx.Err() != nil || time.Now().After(deadline) {
			return fs.SkipAll
		}
		if p == scope {
			return nil
		}
		if spotlightSkip(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil // links, sockets, devices
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		out = append(out, spotlight.Item{Path: p, Name: d.Name(), Size: info.Size(), Mtime: info.ModTime(), Dir: d.IsDir()})
		return nil
	})
	spotlightListings.Lock()
	if len(spotlightListings.m) >= 8 {
		clear(spotlightListings.m)
	}
	spotlightListings.m[scope] = spotlightList{out, time.Now()}
	spotlightListings.Unlock()
	return out
}
