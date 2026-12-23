package news

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

func mustURL(s string) *url.URL {
	u, _ := url.Parse(s)
	return u
}

func TestSanitizeRemovesDanger(t *testing.T) {
	base := mustURL("https://example.org/blog/post")
	cases := []string{
		`<script>alert(1)</script>`,
		`<img src=x onerror=alert(1)>`,
		`<a href="javascript:alert(1)">x</a>`,
		`<a href="  JaVaScRiPt:alert(1)">x</a>`,
		`<a href="java&#09;script:alert(1)">x</a>`,
		`<iframe src="https://evil.example/"></iframe>`,
		`<svg><script>alert(1)</script></svg>`,
		`<svg onload=alert(1)>`,
		`<math><mtext><table><mglyph><style><img src=x onerror=alert(1)>`,
		`<style>body{display:none}</style>`,
		`<div style="background:url(javascript:alert(1))">x</div>`,
		`<form action="https://evil.example"><input name=p></form>`,
		`<object data="x.swf"></object><embed src="x.swf">`,
		`<meta http-equiv="refresh" content="0;url=https://evil.example">`,
		`<base href="https://evil.example/">`,
		`<img src="data:image/svg+xml;base64,PHN2Zz4=">`,
		`<noscript><p title="</noscript><img src=x onerror=alert(1)>">`,
		`<p class="x" id="y" onclick="z">t</p>`,
		`<!-- <script>alert(1)</script> -->`,
		`<template><script>alert(1)</script></template>`,
		`<a href="vbscript:msgbox(1)">x</a>`,
		`<link rel=stylesheet href="https://evil.example/x.css">`,
		`<video src=x onerror=alert(1)></video>`,
	}
	bad := regexp.MustCompile(`(?i)<script|<iframe|<svg|<style|<form|<input|<object|<embed|<meta|<base|<link|<video|javascript:|vbscript:|data:|\son[a-z]+=|style=|class=|\sid=`)
	for _, c := range cases {
		out, _ := Sanitize(c, base, nil)
		if bad.MatchString(out) {
			t.Errorf("%q → %q", c, out)
		}
	}
}

func TestSanitizeKeepsArticle(t *testing.T) {
	base := mustURL("https://example.org/blog/post")
	in := `<h1>Title</h1><p>Hello <b>world</b> &amp; <a href="/about" onclick="x">friends</a>.</p>
<img src="pic.jpg" alt="A picture" width="600"><img src="https://t.example/pixel.gif" width="1" height="1">
<table><tr><td colspan="2">c</td></tr></table><blockquote>q</blockquote><pre>a  b</pre><foo>kept text</foo>`
	out, first := Sanitize(in, base, nil)
	for _, want := range []string{
		`<h3>Title</h3>`, `<b>world</b> &amp; `,
		`<a href="https://example.org/about" target="_blank" rel="noopener noreferrer nofollow">friends</a>`,
		`<img src="https://example.org/blog/pic.jpg" alt="A picture" width="600" loading="lazy" referrerpolicy="no-referrer">`,
		`<td colspan="2">c</td>`, `<pre>a  b</pre>`, `kept text`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if strings.Contains(out, "pixel.gif") {
		t.Errorf("tracking pixel kept: %s", out)
	}
	if first != "https://example.org/blog/pic.jpg" {
		t.Errorf("first image %q", first)
	}
	// Images through the proxy, or none.
	out, _ = Sanitize(in, base, func(abs string) string { return "/api/news/img?u=" + url.QueryEscape(abs) })
	if !strings.Contains(out, `src="/api/news/img?u=https%3A%2F%2Fexample.org%2Fblog%2Fpic.jpg"`) {
		t.Errorf("proxied: %s", out)
	}
	out, _ = Sanitize(in, base, func(string) string { return "" })
	if strings.Contains(out, "<img") {
		t.Errorf("images kept: %s", out)
	}
	// Sanitizing twice changes nothing.
	once, _ := Sanitize(in, base, nil)
	twice, _ := Sanitize(once, nil, nil)
	if once != twice {
		t.Errorf("not stable:\n%s\n%s", once, twice)
	}
}

func TestSanitizeLimits(t *testing.T) {
	deep := strings.Repeat("<div>", 5000) + "x" + strings.Repeat("</div>", 5000)
	out, _ := Sanitize(deep, nil, nil)
	if strings.Count(out, "<div>") > maxDepth+1 || !strings.Contains(out, "x") || strings.Contains(out, "&lt;") {
		t.Errorf("depth: %d divs", strings.Count(out, "<div>"))
	}
	big := strings.Repeat("<p>"+strings.Repeat("a", 1000)+"</p>", 300)
	out, _ = Sanitize(big, nil, nil)
	if len(out) > MaxContent || !strings.HasSuffix(out, "</p>") {
		t.Errorf("size %d, end %q", len(out), out[len(out)-10:])
	}
}

// checkSafe parses sanitized HTML as a browser would and refuses any tag or
// attribute outside the allowed lists, and any address that is not http(s)
// or mailto.
func checkSafe(out string) error {
	okAttr := map[string]bool{"href": true, "src": true, "alt": true, "title": true, "width": true, "height": true, "loading": true,
		"referrerpolicy": true, "target": true, "rel": true, "colspan": true, "rowspan": true, "start": true, "datetime": true}
	z := html.NewTokenizer(strings.NewReader(out))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			tok := z.Token()
			if !allowed[tok.DataAtom] {
				return fmt.Errorf("tag %s", tok.Data)
			}
			for _, a := range tok.Attr {
				if !okAttr[a.Key] {
					return fmt.Errorf("attribute %s", a.Key)
				}
				if (a.Key == "href" || a.Key == "src") && !strings.HasPrefix(a.Val, "https://") && !strings.HasPrefix(a.Val, "http://") && !strings.HasPrefix(a.Val, "mailto:") {
					return fmt.Errorf("address %q", a.Val)
				}
			}
		}
	}
}

func FuzzSanitize(f *testing.F) {
	f.Add(`<a href="javascript:x">y</a><img src=x onerror=y>`)
	f.Add(`<svg><p><style><img src=x onerror=alert(1)></style>`)
	f.Add(`<table><td><select><textarea></select><img src=x onerror=1>`)
	f.Fuzz(func(t *testing.T, s string) {
		out, _ := Sanitize(s, mustURL("https://example.org/"), nil)
		if err := checkSafe(out); err != nil {
			t.Fatalf("%q → %q: %v", s, out, err)
		}
		// Shown again (as stored, then rewritten for the images), it stays safe.
		again, _ := Sanitize(out, nil, nil)
		if err := checkSafe(again); err != nil {
			t.Fatalf("%q → %q: %v", out, again, err)
		}
	})
}

func TestPlainText(t *testing.T) {
	got := PlainText(`<p>Hello<br>world</p><script>x()</script><p>`+strings.Repeat("é", 400)+`</p>`, 20)
	if got != "Hello world "+strings.Repeat("é", 7)+"…" {
		t.Errorf("%q", got)
	}
}

const rss2 = `<?xml version="1.0" encoding="ISO-8859-1"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:media="http://search.yahoo.com/mrss/" xmlns:atom="http://www.w3.org/2005/Atom">
<channel><title>Le blog &amp; caf` + "\xe9" + `</title><link>https://example.org/</link>
<atom:link rel="self" href="https://example.org/feed"/>
<item><title>Premier</title><link>https://example.org/1</link><guid isPermaLink="false">id-1</guid>
<pubDate>Tue, 10 Jun 2025 04:00:00 GMT</pubDate><dc:creator>Marie</dc:creator>
<description>short</description><content:encoded><![CDATA[<p>Long <img src="/i.png"></p><script>x</script>]]></content:encoded>
<media:thumbnail url="https://example.org/thumb.jpg"/></item>
<item><title>Second &lt;b&gt;bold&lt;/b&gt;</title><link>/2</link><dc:date>2025-06-11T08:00:00+02:00</dc:date>
<description>&lt;p&gt;Two&lt;/p&gt;</description><enclosure url="https://example.org/2.jpg" type="image/jpeg" length="1"/></item>
</channel></rss>`

func TestParseRSS(t *testing.T) {
	f, err := Parse([]byte(rss2), mustURL("https://example.org/feed"))
	if err != nil {
		t.Fatal(err)
	}
	if f.Title != "Le blog & café" || f.Site != "https://example.org/" || len(f.Items) != 2 {
		t.Fatalf("%+v", f)
	}
	a, b := f.Items[0], f.Items[1]
	if a.GUID != "id-1" || a.Author != "Marie" || !strings.Contains(a.Content, "Long") || a.Image != "https://example.org/thumb.jpg" ||
		!a.Published.Equal(time.Date(2025, 6, 10, 4, 0, 0, 0, time.UTC)) {
		t.Errorf("first %+v", a)
	}
	if b.Title != "Second bold" || b.Link != "https://example.org/2" || b.GUID != "https://example.org/2" || b.Image != "https://example.org/2.jpg" ||
		!b.Published.Equal(time.Date(2025, 6, 11, 6, 0, 0, 0, time.UTC)) || b.Content != "<p>Two</p>" {
		t.Errorf("second %+v", b)
	}
}

func TestParseAtomRDFJSON(t *testing.T) {
	atom := `<feed xmlns="http://www.w3.org/2005/Atom" xmlns:media="http://search.yahoo.com/mrss/"><title type="html">A &amp;lt;3</title>
<link href="https://a.example/" rel="alternate"/><link href="https://a.example/feed" rel="self"/>
<entry><title>E1</title><id>urn:1</id><link href="/e1"/><updated>2024-01-02T03:04:05Z</updated>
<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>Hi <em>there</em></p></div></content>
<media:content url="https://a.example/v.jpg" medium="image"/><author><name>Al</name></author></entry>
<entry><title type="text">E2 &lt;tag&gt;</title><id>urn:2</id><summary>plain &lt;b&gt;text&lt;/b&gt;</summary></entry></feed>`
	f, err := Parse([]byte(atom), mustURL("https://a.example/feed"))
	if err != nil || len(f.Items) != 2 {
		t.Fatalf("%v %+v", err, f)
	}
	if f.Site != "https://a.example/" || f.Items[0].Link != "https://a.example/e1" || !strings.Contains(f.Items[0].Content, "<em>there</em>") ||
		f.Items[0].Author != "Al" || f.Items[0].Image != "https://a.example/v.jpg" || f.Items[0].Published.Year() != 2024 {
		t.Errorf("atom %+v", f.Items[0])
	}
	if f.Items[1].Title != "E2 <tag>" || f.Items[1].Content != "plain &lt;b&gt;text&lt;/b&gt;" {
		t.Errorf("atom text %+v", f.Items[1])
	}
	rdf := `<?xml version="1.0"?><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/">
<channel rdf:about="x"><title>R</title><link>https://r.example/</link></channel>
<item rdf:about="https://r.example/1"><title>One</title><link>https://r.example/1</link></item></rdf:RDF>`
	f, err = Parse([]byte(rdf), mustURL("https://r.example/rss"))
	if err != nil || f.Title != "R" || len(f.Items) != 1 || f.Items[0].Link != "https://r.example/1" {
		t.Fatalf("rdf %v %+v", err, f)
	}
	js := `{"version":"https://jsonfeed.org/version/1.1","title":"J","home_page_url":"https://j.example/","items":[{"id":7,"url":"/p","title":"P","content_text":"<x>","date_published":"2024-05-06T07:08:09+00:00"}]}`
	f, err = Parse([]byte(js), mustURL("https://j.example/feed.json"))
	if err != nil || len(f.Items) != 1 || f.Items[0].GUID != "7" || f.Items[0].Content != "&lt;x&gt;" || f.Items[0].Link != "https://j.example/p" {
		t.Fatalf("json %v %+v", err, f)
	}
	for _, junk := range []string{"", "hello", "<html><body>x</body></html>", `{"a":1}`, "<rss><channel><item>"} {
		if f, err := Parse([]byte(junk), nil); err == nil && len(f.Items) > 0 {
			t.Errorf("%q parsed: %+v", junk, f)
		}
	}
}

func TestParseDate(t *testing.T) {
	for _, s := range []string{"Mon, 02 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 GMT", "2006-01-02T15:04:05Z", "2006-01-02T15:04:05.123+01:00", "02 Jan 2006 15:04:05 +0000", "2006-01-02", "Mon, 2 Jan 2006 15:04 +0100"} {
		if ParseDate(s).Year() != 2006 {
			t.Errorf("%q not read", s)
		}
	}
	if !ParseDate("someday").IsZero() {
		t.Error("junk date")
	}
}

func TestDiscover(t *testing.T) {
	page := `<!doctype html><html><head><link rel="alternate" type="application/rss+xml" href="/feed.xml">
<link rel="stylesheet" href="x.css"><link rel="alternate" type="application/atom+xml" href="javascript:x"></head><body><link rel="alternate" type="application/rss+xml" href="/late"></body></html>`
	got := Discover([]byte(page), mustURL("https://s.example/blog/"))
	if len(got) != 1 || got[0] != "https://s.example/feed.xml" {
		t.Errorf("%v", got)
	}
	if !LooksLikeHTML([]byte(page)) || LooksLikeHTML([]byte(rss2)) {
		t.Error("html detection")
	}
}

func TestOPML(t *testing.T) {
	in := `<?xml version="1.0"?><opml version="1.0"><head><title>x</title></head><body>
<outline text="Tech"><outline text="Blog A" type="rss" xmlUrl="https://a.example/feed"/><outline text="Bad" xmlUrl="file:///etc/passwd"/>
<outline text="Deeper"><outline title="C" xmlUrl="https://c.example/rss"/></outline></outline>
<outline text="B" xmlUrl="https://b.example/rss"/><outline text="dup" xmlUrl="https://b.example/rss"/></body></opml>`
	feeds, err := ParseOPML([]byte(in), 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []OPMLFeed{{"https://a.example/feed", "Blog A", "Tech"}, {"https://c.example/rss", "C", "Tech"}, {"https://b.example/rss", "B", ""}}
	if fmt.Sprint(feeds) != fmt.Sprint(want) {
		t.Fatalf("%v", feeds)
	}
	out := WriteOPML("Mes flux", feeds, time.Unix(0, 0))
	back, err := ParseOPML(out, 100)
	if err != nil || fmt.Sprint(back) != fmt.Sprint(want) {
		t.Fatalf("round trip %v %v\n%s", err, back, out)
	}
	if f, _ := ParseOPML([]byte(in), 1); len(f) != 1 {
		t.Errorf("max: %d", len(f))
	}
	if _, err := ParseOPML([]byte("<html>"), 10); err == nil {
		t.Error("not opml")
	}
}

func openStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	s.SetClock(func() time.Time { return now })
	return s, &now
}

func TestStoreAccess(t *testing.T) {
	s, _ := openStore(t)
	alice, bob, carl := Who{User: "alice"}, Who{User: "bob", Groups: []string{"famille"}}, Who{User: "carl"}
	fv, fresh, err := s.Add(alice, FeedInput{URL: "https://example.org/feed", Folder: " Tech "}, 0)
	if err != nil || !fresh || fv.Folder != "Tech" {
		t.Fatalf("%v %v %+v", err, fresh, fv)
	}
	if _, _, err := s.Add(alice, FeedInput{URL: "https://example.org/feed"}, 0); err != ErrExists {
		t.Fatalf("dup: %v", err)
	}
	if _, fresh, err := s.Add(carl, FeedInput{URL: "https://example.org/feed"}, 0); err != nil || fresh {
		t.Fatalf("carl: %v %v", err, fresh)
	}
	if _, _, err := s.Add(alice, FeedInput{URL: "ftp://x"}, 0); err == nil {
		t.Fatal("ftp accepted")
	}
	f, _ := Parse([]byte(rss2), mustURL("https://example.org/feed"))
	if err := s.Record(fv.Source, Result{Feed: f, Final: "https://example.org/feed", Next: time.Hour}, 30*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	items, total := s.Items(alice, Query{})
	if total != 2 || items[0].Title != "Second bold" {
		t.Fatalf("%d %+v", total, items)
	}
	it, err := s.Item(alice, items[1].Source, items[1].ID)
	if err != nil || strings.Contains(it.Content, "script") || !strings.Contains(it.Content, `src="https://example.org/i.png"`) {
		t.Fatalf("%v %q", err, it.Content)
	}
	// Bob follows nothing: he sees nothing, reads nothing, stars nothing.
	if l, n := s.Items(bob, Query{}); n != 0 || len(l) != 0 {
		t.Fatalf("bob sees %d", n)
	}
	if _, err := s.Item(bob, it.Source, it.ID); err != ErrNoItem {
		t.Fatalf("bob reads: %v", err)
	}
	if err := s.Star(bob, it.Source, it.ID, true); err != ErrNoItem {
		t.Fatalf("bob stars: %v", err)
	}
	for _, fn := range []func() error{
		func() error { _, err := s.Update(bob, fv.ID, nil, nil); return err },
		func() error { _, err := s.SetShare(bob, fv.ID, Share{Users: []string{"bob"}}); return err },
		func() error { return s.Remove(bob, fv.ID) },
		func() error { _, err := s.Feed(bob, fv.ID); return err },
	} {
		if err := fn(); err != ErrNotFound {
			t.Errorf("bob on alice's feed: %v", err)
		}
	}
	// Shared with the family group: bob reads, cannot change.
	if _, err := s.SetShare(alice, fv.ID, Share{Groups: []string{"famille"}}); err != nil {
		t.Fatal(err)
	}
	if l := s.Feeds(bob); len(l) != 1 || l[0].Mine || len(l[0].Share.Groups) != 0 || l[0].Unread != 2 {
		t.Fatalf("bob's feeds %+v", l)
	}
	if _, err := s.Update(bob, fv.ID, nil, nil); err != ErrOwner {
		t.Fatalf("bob renames: %v", err)
	}
	if err := s.Remove(bob, fv.ID); err != ErrOwner {
		t.Fatalf("bob removes: %v", err)
	}
	// Read marks are per account.
	if err := s.MarkRead(bob, []Ref{{it.Source, it.ID}}, true); err != nil {
		t.Fatal(err)
	}
	if l := s.Feeds(bob); l[0].Unread != 1 {
		t.Fatalf("bob unread %d", l[0].Unread)
	}
	if l := s.Feeds(alice); l[0].Unread != 2 {
		t.Fatalf("alice unread %d", l[0].Unread)
	}
	// A star keeps a copy, even when the feed drops the article.
	if err := s.Star(bob, it.Source, it.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetShare(alice, fv.ID, Share{}); err != nil {
		t.Fatal(err)
	}
	if l, _ := s.Items(bob, Query{Starred: true}); len(l) != 1 || l[0].Feed != "" {
		t.Fatalf("starred %+v", l)
	}
	if got, err := s.Item(bob, it.Source, it.ID); err != nil || !strings.Contains(got.Content, "Long") {
		t.Fatalf("starred copy: %v", err)
	}
	if n, _ := s.MarkAllRead(alice, "", "Tech", time.Time{}); n != 2 {
		t.Fatalf("mark all: %d", n)
	}
	// Removing the last follower drops the source.
	if err := s.Remove(alice, fv.ID); err != nil {
		t.Fatal(err)
	}
	if st := s.Stats(); st.Sources != 1 || st.Feeds != 1 {
		t.Fatalf("stats %+v", st)
	}
	s.ForgetUser("carl")
	if st := s.Stats(); st.Sources != 0 || st.Feeds != 0 {
		t.Fatalf("stats after carl %+v", st)
	}
}

func TestStoreRetentionAndReopen(t *testing.T) {
	s, now := openStore(t)
	w := Who{User: "alice"}
	fv, _, _ := s.Add(w, FeedInput{URL: "https://example.org/feed"}, 0)
	mk := func(ids ...int) *Feed {
		f := &Feed{Title: "F"}
		for _, i := range ids {
			f.Items = append(f.Items, Entry{GUID: fmt.Sprint(i), Title: fmt.Sprint("t", i), Content: "<p>c</p>"})
		}
		return f
	}
	_ = s.Record(fv.Source, Result{Feed: mk(1, 2), Next: time.Hour}, 24*time.Hour)
	*now = now.Add(2 * time.Hour)
	_ = s.Record(fv.Source, Result{Feed: mk(2, 3), Next: time.Hour}, 24*time.Hour)
	if _, n := s.Items(w, Query{}); n != 3 {
		t.Fatalf("kept %d", n)
	}
	*now = now.Add(48 * time.Hour)
	_ = s.Record(fv.Source, Result{Feed: mk(3), Next: time.Hour}, 24*time.Hour)
	if l, n := s.Items(w, Query{}); n != 1 || l[0].Title != "t3" {
		t.Fatalf("after retention %d %+v", n, l)
	}
	_ = s.Record(fv.Source, Result{Err: ErrUnreachable, Next: time.Hour}, 24*time.Hour)
	s2, err := Open(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	l := s2.Feeds(w)
	if len(l) != 1 || l[0].Title != "F" || l[0].Error != ErrUnreachable || l[0].Total != 1 {
		t.Fatalf("reopened %+v", l)
	}
	if d := s2.Due(now.Add(2*time.Hour), 10); len(d) != 1 {
		t.Fatalf("due %v", d)
	}
}

func TestFetch(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		switch r.URL.Path {
		case "/page":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><link rel="alternate" type="application/rss+xml" href="/feed"></head></html>`)
		case "/feed":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			fmt.Fprint(w, rss2)
		case "/big":
			fmt.Fprint(w, strings.Repeat("x", MaxBody+10))
		case "/slow":
			w.Header().Set("Retry-After", "7200")
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := &Fetcher{Client: srv.Client()}
	ctx := context.Background()
	u, feed, err := f.Resolve(ctx, srv.URL+"/page")
	if err != nil || u != srv.URL+"/feed" || len(feed.Items) != 2 {
		t.Fatalf("resolve %v %q", err, u)
	}
	r := f.Fetch(ctx, Due{URL: srv.URL + "/feed"}, time.Hour, 0)
	if r.Err != "" || r.ETag != `"v1"` || r.Feed == nil {
		t.Fatalf("fetch %+v", r)
	}
	r = f.Fetch(ctx, Due{URL: srv.URL + "/feed", ETag: `"v1"`}, time.Hour, 0)
	if r.Err != "" || r.Feed != nil || r.ETag != `"v1"` {
		t.Fatalf("304 %+v", r)
	}
	if r := f.Fetch(ctx, Due{URL: srv.URL + "/big"}, time.Hour, 0); r.Err != ErrTooLarge {
		t.Fatalf("big %+v", r)
	}
	if r := f.Fetch(ctx, Due{URL: srv.URL + "/none"}, time.Hour, 2); r.Err != ErrGone || r.Next != 8*time.Hour {
		t.Fatalf("gone %+v", r)
	}
	if r := f.Fetch(ctx, Due{URL: srv.URL + "/slow"}, 30*time.Minute, 0); r.Err != ErrSlowDown || r.Next != 2*time.Hour {
		t.Fatalf("slow %+v", r)
	}
	if _, _, err := f.Resolve(ctx, srv.URL+"/none"); err == nil || err.Error() != ErrGone {
		t.Fatalf("resolve 404: %v", err)
	}
}
