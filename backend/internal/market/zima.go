package market

// ZimaOS app stores (protocol v2 of the CasaOS AppStore, published as static
// files: index.json lists the apps with the address of each compose file,
// store.json names the store). The compose files are fetched like the
// stacks of Portainer templates (https, public addresses, 64 KB each) and
// converted like a CasaOS repository; the converted catalog is what the
// administrator pins.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"
)

var errNotZima = errors.New("not a ZimaOS store index")

type zimaIndex struct {
	Version json.Number `json:"version"`
	BaseURL string      `json:"base_url"`
	Apps    []struct {
		ID         string `json:"id"`
		Title      string `json:"title"`
		Tagline    string `json:"tagline"`
		Category   string `json:"category"`
		Icon       string `json:"icon"`
		ComposeURL string `json:"compose_url"`
	} `json:"apps"`
}

// zimaURL resolves an address of the index against its base (https only).
func zimaURL(base *url.URL, ref string) string {
	r, err := url.Parse(strings.TrimSpace(ref))
	if err != nil || ref == "" {
		return ""
	}
	if !r.IsAbs() {
		r = &url.URL{Scheme: base.Scheme, Host: base.Host, Path: strings.TrimSuffix(base.Path, "/") + "/" + strings.TrimPrefix(r.Path, "/")}
	}
	if r.Scheme != "https" || r.Host == "" || r.User != nil {
		return ""
	}
	return r.String()
}

func parseZimaStore(ctx context.Context, b []byte, fetch StackFetcher) (*Catalog, []Invalid, error) {
	var idx zimaIndex
	if json.Unmarshal(b, &idx) != nil || idx.Version.String() != "2" || len(idx.Apps) == 0 || idx.Apps[0].ComposeURL == "" {
		return nil, nil, errNotZima
	}
	base, err := url.Parse(strings.TrimSpace(idx.BaseURL))
	if err != nil || base.Scheme != "https" || base.Host == "" || base.User != nil {
		return nil, nil, errors.New("the store index has no https base address")
	}
	apps := idx.Apps
	if len(apps) > maxForeignApps {
		apps = apps[:maxForeignApps]
	}
	cat := &Catalog{Format: FormatVersion, Name: "ZimaOS AppStore", Maintainer: "imported from ZimaOS"}
	if sb, _, err := fetch(ctx, zimaURL(base, "store.json")); err == nil {
		var st struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(sb, &st) == nil && st.Name != "" {
			cat.Name = cut(st.Name, 64)
		}
	}
	type result struct {
		app *App
		bad *Invalid
	}
	results := make([]result, len(apps))
	cctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i := range apps {
		a := apps[i]
		folder := a.ID
		if j := strings.LastIndexByte(folder, '.'); j >= 0 && j < len(folder)-1 {
			folder = folder[j+1:] // com.icewhale.bentopdf → bentopdf
		}
		id := cut(slug(folder), 40)
		cu := zimaURL(base, a.ComposeURL)
		if cu == "" || id == "" {
			results[i].bad = &Invalid{ID: cut(firstNonEmpty(id, a.ID), 40), Error: "no https address of its compose file"}
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			cb, _, err := fetch(cctx, cu)
			if err != nil || !bytes.Contains(cb, []byte("services")) {
				// jsDelivr refuses the files of a large repository ("Package
				// size exceeded"): the same file from GitHub.
				if alt := jsdelivrToRaw(cu); alt != "" {
					if b2, _, err2 := fetch(cctx, alt); err2 == nil {
						cb, err = b2, nil
					}
				}
			}
			if err != nil {
				results[i].bad = &Invalid{ID: id, Error: cut(err.Error(), 300)}
				return
			}
			app := casaosApp(folder, cb, zimaURL(base, a.Icon))
			if app == nil {
				results[i].bad = &Invalid{ID: id, Error: "its compose file could not be read"}
				return
			}
			if app.Name == folder && a.Title != "" {
				app.Name = cut(a.Title, 64)
			}
			if app.Description == "" {
				app.Description = cut(a.Tagline, 500)
			}
			if app.Category == "" {
				app.Category = cut(a.Category, 32)
			}
			results[i].app = app
		}()
	}
	wg.Wait()
	var bad []Invalid
	seen := map[string]bool{}
	for _, r := range results {
		switch {
		case r.bad != nil:
			bad = append(bad, *r.bad)
		case r.app != nil && seen[r.app.ID]:
			bad = append(bad, Invalid{ID: r.app.ID, Error: "duplicate app id"})
		case r.app != nil:
			seen[r.app.ID] = true
			cat.Apps = append(cat.Apps, *r.app)
		}
	}
	if len(cat.Apps) == 0 {
		return nil, bad, errors.New("no app of the store could be read")
	}
	return cat, bad, nil
}

// jsdelivrToRaw turns https://cdn.jsdelivr.net/gh/<owner>/<repo>@<ref>/<path>
// into the raw GitHub address of the same file ("" for other addresses).
func jsdelivrToRaw(u string) string {
	rest, ok := strings.CutPrefix(u, "https://cdn.jsdelivr.net/gh/")
	if !ok {
		return ""
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 {
		return ""
	}
	repo, ref, ok := strings.Cut(parts[1], "@")
	if !ok || !refRe.MatchString(ref) {
		return ""
	}
	return "https://raw.githubusercontent.com/" + parts[0] + "/" + repo + "/" + ref + "/" + parts[2]
}
