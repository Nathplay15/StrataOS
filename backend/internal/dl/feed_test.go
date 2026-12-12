package dl

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"strataos/internal/store"
)

const rssSample = `<?xml version="1.0"?>
<rss version="2.0"><channel><title>Releases</title>
<item><title>App 1.2 released</title><link>https://example.com/app-1.2</link><guid>g1</guid>
<enclosure url="https://example.com/files/app-1.2.iso" type="application/octet-stream" length="100"/></item>
<item><title>App 1.1 released</title><link>https://example.com/app-1.1</link><guid>g2</guid></item>
</channel></rss>`

const atomSample = `<?xml version="1.0" encoding="utf-8"?>
<feed xmlns="http://www.w3.org/2005/Atom"><title>Releases</title>
<entry><title>Tool 3.0</title><id>urn:tool-3.0</id><link rel="alternate" href="https://example.com/tool-3.0"/></entry>
<entry><title>Tool 2.9</title><id>urn:tool-2.9</id><link rel="enclosure" href="https://example.com/tool-2.9.tar.gz"/></entry>
</feed>`

func TestParseFeedRSS(t *testing.T) {
	items, err := ParseFeed([]byte(rssSample))
	if err != nil || len(items) != 2 {
		t.Fatalf("rss: %v %v", items, err)
	}
	if items[0].URL != "https://example.com/files/app-1.2.iso" || items[0].ID != "g1" || items[0].Title != "App 1.2 released" {
		t.Fatalf("item 0: %+v", items[0])
	}
	if items[1].URL != "https://example.com/app-1.1" { // no enclosure: the link
		t.Fatalf("item 1: %+v", items[1])
	}
}

func TestParseFeedAtom(t *testing.T) {
	items, err := ParseFeed([]byte(atomSample))
	if err != nil || len(items) != 2 {
		t.Fatalf("atom: %v %v", items, err)
	}
	if items[0].URL != "https://example.com/tool-3.0" || items[0].ID != "urn:tool-3.0" {
		t.Fatalf("entry 0: %+v", items[0])
	}
	if items[1].URL != "https://example.com/tool-2.9.tar.gz" {
		t.Fatalf("entry 1 should use the enclosure link: %+v", items[1])
	}
}

func TestParseFeedInvalid(t *testing.T) {
	if _, err := ParseFeed([]byte("<rss><channel><item>")); err == nil {
		t.Fatal("broken XML should fail")
	}
}

func TestFetchFeedGuard(t *testing.T) {
	old, oldHTTP := checkURL, feedHTTP
	checkURL = func(u *url.URL, httpsOnly, allowPrivate bool) error { return nil } // stub: allow the test server
	feedHTTP = func() *http.Client { return &http.Client{} }                       // plain client: no guard dial for the test server
	t.Cleanup(func() { checkURL, feedHTTP = old, oldHTTP })
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(rssSample))
	}))
	defer srv.Close()
	items, err := FetchFeed(context.Background(), srv.URL+"/feed.xml")
	if err != nil || len(items) != 2 {
		t.Fatalf("fetch: %v %v", items, err)
	}
	// A refused address must not be fetched.
	checkURL = func(u *url.URL, httpsOnly, allowPrivate bool) error { return errBlockedStub }
	if _, err := FetchFeed(context.Background(), srv.URL+"/feed.xml"); err == nil {
		t.Fatal("blocked address should fail")
	}
}

var errBlockedStub = errStub("blocked")

type errStub string

func (e errStub) Error() string { return string(e) }

func TestPollFeeds(t *testing.T) {
	// Stub the feed fetch and the aria2 call.
	oldFetch := fetchFeedFn
	fetchFeedFn = func(ctx context.Context, rawURL string) ([]FeedItem, error) {
		return ParseFeed([]byte(rssSample))
	}
	t.Cleanup(func() { fetchFeedFn = oldFetch })
	useTempConf(t)
	var added []string
	fakeRPC(t, func(method string, params []any) (any, error) {
		if method == "addUri" {
			added = append(added, params[0].([]any)[0].(string))
			return "GID", nil
		}
		return "OK", nil
	})

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	set := store.DLSettings{
		Dir: "/Documents/dl",
		Feeds: []store.DLFeed{
			{URL: "https://example.com/rss", Enabled: true, Filter: "1\\.2"},
		},
	}
	resolve := func(rel string) (string, error) { return "/srv/strata" + rel, nil }
	n, err := PollFeeds(context.Background(), st, set, resolve, func(string, ...any) {})
	if err != nil || n != 1 {
		t.Fatalf("poll: n=%d err=%v added=%v", n, err, added)
	}
	if len(added) != 1 || !strings.Contains(added[0], "app-1.2.iso") {
		t.Fatalf("only the filtered item should be added: %v", added)
	}
	// Second poll: nothing new (seen).
	n, err = PollFeeds(context.Background(), st, set, resolve, func(string, ...any) {})
	if err != nil || n != 0 {
		t.Fatalf("second poll: n=%d err=%v", n, err)
	}
}
