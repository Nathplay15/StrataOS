// Watched RSS/Atom feeds: new items (optionally filtered by a regular
// expression on the title) are added to the download queue. Feeds are
// fetched with the same guard as the other outbound requests of StrataOS;
// private addresses are allowed because an administrator may watch a feed
// on the LAN (a private tracker, for example).
package dl

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"strataos/internal/netguard"
	"strataos/internal/store"
)

// FeedItem is one item of a feed, normalized (RSS 2.0 and Atom).
type FeedItem struct {
	ID    string // guid / id / link, used to detect new items
	Title string
	URL   string // the enclosure address, else the link
}

type rssDoc struct {
	Channel struct {
		Items []struct {
			Title     string `xml:"title"`
			Link      string `xml:"link"`
			GUID      string `xml:"guid"`
			Enclosure struct {
				URL string `xml:"url,attr"`
			} `xml:"enclosure"`
		} `xml:"item"`
	} `xml:"channel"`
}

type atomDoc struct {
	Entries []struct {
		Title string `xml:"title"`
		ID    string `xml:"id"`
		Links []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// ParseFeed parses an RSS 2.0 or Atom feed body into normalized items.
func ParseFeed(data []byte) ([]FeedItem, error) {
	trimmed := strings.TrimSpace(string(data))
	var items []FeedItem
	if strings.Contains(trimmed, "<rss") || strings.Contains(trimmed, "<channel") {
		var doc rssDoc
		if err := xml.Unmarshal(data, &doc); err != nil {
			return nil, fmt.Errorf("invalid RSS feed: %v", err)
		}
		for _, it := range doc.Channel.Items {
			u := it.Enclosure.URL
			if u == "" {
				u = it.Link
			}
			id := it.GUID
			if id == "" {
				id = u
			}
			items = append(items, FeedItem{ID: id, Title: it.Title, URL: u})
		}
		return items, nil
	}
	var doc atomDoc
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("invalid Atom feed: %v", err)
	}
	for _, e := range doc.Entries {
		// The enclosure link is the downloadable file; else the alternate (page) link.
		u, alt := "", ""
		for _, l := range e.Links {
			if l.Rel == "enclosure" && u == "" {
				u = l.Href
			} else if (l.Rel == "" || l.Rel == "alternate") && alt == "" {
				alt = l.Href
			}
		}
		if u == "" {
			u = alt
		}
		id := e.ID
		if id == "" {
			id = u
		}
		items = append(items, FeedItem{ID: id, Title: e.Title, URL: u})
	}
	return items, nil
}

// feedHTTP is the guarded client for feeds (a variable for tests): private
// LAN addresses allowed, like the administrators' webhook targets.
var feedHTTP = func() *http.Client {
	return netguard.Client(netguard.Options{AllowPrivate: true, Timeout: 30 * time.Second})
}

// checkURL is the feed address guard (a variable for tests).
var checkURL = netguard.CheckURLLAN

// FetchFeed downloads and parses one feed, with SSRF protection.
func FetchFeed(ctx context.Context, rawURL string) ([]FeedItem, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid feed address")
	}
	if err := checkURL(u, false, true); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "StrataOS download manager")
	resp, err := feedHTTP().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the feed answered %s", resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 5<<20))
	if err != nil {
		return nil, err
	}
	return ParseFeed(body)
}

// fetchFeedFn is FetchFeed as a variable, so tests can stub it.
var fetchFeedFn = FetchFeed

// PollFeeds fetches every enabled feed, downloads the new items matching the
// filter into the given folder, and records them as seen in the store.
// resolve maps a share path to the absolute folder aria2 downloads one
// item into (a new staging folder for that share path).
func PollFeeds(ctx context.Context, st *store.Store, set store.DLSettings, resolve func(rel string) (string, error), logf func(string, ...any)) (added int, err error) {
	for _, f := range set.Feeds {
		if !f.Enabled || f.URL == "" {
			continue
		}
		items, ferr := fetchFeedFn(ctx, f.URL)
		if ferr != nil {
			logf("feed %s: %v", f.URL, ferr)
			if err == nil {
				err = ferr
			}
			continue
		}
		var re *regexp.Regexp
		if f.Filter != "" {
			re, ferr = regexp.Compile(f.Filter)
			if ferr != nil {
				logf("feed %s: invalid filter %q: %v", f.URL, f.Filter, ferr)
				if err == nil {
					err = fmt.Errorf("feed %s: invalid filter: %v", f.URL, ferr)
				}
				continue
			}
		}
		dir := set.Dir
		if f.Dir != "" {
			dir = f.Dir
		}
		for _, it := range items {
			if it.URL == "" || !strings.HasPrefix(it.URL, "http") {
				continue
			}
			if re != nil && !re.MatchString(it.Title) {
				continue
			}
			key := f.URL + "\x00" + it.ID
			seen := false
			_ = st.Update(func(s *store.State) error {
				if s.DLSeen[key] {
					seen = true
					return nil
				}
				if s.DLSeen == nil {
					s.DLSeen = map[string]bool{}
				}
				if len(s.DLSeen) > 2000 { // keep the map bounded
					s.DLSeen = map[string]bool{}
				}
				s.DLSeen[key] = true
				return nil
			})
			if seen {
				continue
			}
			// A staging folder per download (resolve creates it).
			abs, ferr := resolve(dir)
			if ferr != nil {
				logf("feed %s: download folder %s: %v", f.URL, dir, ferr)
				if err == nil {
					err = ferr
				}
				_ = st.Update(func(s *store.State) error { delete(s.DLSeen, key); return nil }) // tried again next time
				break
			}
			gid, aerr := AddURI(ctx, []string{it.URL}, abs, "")
			if aerr != nil {
				logf("feed %s: %q: %v", f.URL, it.Title, aerr)
				if err == nil {
					err = aerr
				}
				continue
			}
			// Feed downloads belong to the system (admin-managed), not to a user.
			_ = st.Update(func(s *store.State) error {
				if s.DLOwners == nil {
					s.DLOwners = map[string]string{}
				}
				s.DLOwners[gid] = ""
				return nil
			})
			added++
			logf("feed %s: added %q", f.URL, it.Title)
		}
	}
	return added, err
}
