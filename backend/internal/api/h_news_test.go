package api

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"strataos/internal/news"
	"strataos/internal/store"
)

const newsTestPNG = "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89"

func newsTestFeed(base string) string {
	return `<?xml version="1.0"?><rss version="2.0"><channel><title>Le Journal</title><link>` + base + `/</link>
<item><title>Bonjour</title><link>` + base + `/a1</link><guid>a1</guid><pubDate>Mon, 01 Jun 2026 10:00:00 GMT</pubDate>
<description><![CDATA[<p onclick="x()">Texte <img src="/pic.png" alt="p"><script>alert(1)</script><a href="javascript:alert(1)">lien</a></p>]]></description></item>
<item><title>Deux</title><link>` + base + `/a2</link><guid>a2</guid><pubDate>Mon, 01 Jun 2026 09:00:00 GMT</pubDate><description>Deux</description></item>
</channel></rss>`
}

func newsServer(t *testing.T) (*Server, map[string]*jarClient, *httptest.Server) {
	t.Helper()
	feeds := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		base := "http://" + r.Host
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<html><head><link rel="alternate" type="application/rss+xml" href="/feed.xml"></head><body>site</body></html>`)
		case "/feed.xml":
			fmt.Fprint(w, newsTestFeed(base))
		case "/other.xml":
			fmt.Fprint(w, strings.ReplaceAll(newsTestFeed(base), "Le Journal", "Autre"))
		case "/pic.png":
			fmt.Fprint(w, newsTestPNG)
		case "/evil.png":
			fmt.Fprint(w, `<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(feeds.Close)
	s := newTestServer(t)
	s.newsRoutes()
	s.uiRoutes()
	oldG, oldL, oldF, oldI := newsGroupsOf, newsGroups, newsFetcher, newsImageHTTP
	newsGroupsOf = func(u string) []string {
		if u == "bob" || u == "alice" {
			return []string{"famille"}
		}
		return nil
	}
	newsGroups = func() []string { return []string{"famille"} }
	// The test server is on 127.0.0.1, which netguard refuses: the tests
	// fetch through a plain client (the URL checks of the routes still run
	// on a public-looking host name, mapped to the test server).
	tr := &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, feeds.Listener.Addr().String())
	}}
	cl := &http.Client{Transport: tr}
	newsFetcher = func() *news.Fetcher { return &news.Fetcher{Client: cl} }
	newsImageHTTP = func(ctx context.Context, raw string) (*http.Response, error) {
		req, _ := http.NewRequestWithContext(ctx, "GET", raw, nil)
		return cl.Do(req)
	}
	t.Cleanup(func() { newsGroupsOf, newsGroups, newsFetcher, newsImageHTTP = oldG, oldL, oldF, oldI })
	_ = s.store.Update(func(st *store.State) error {
		for _, u := range []string{"alice", "bob", "carl"} {
			st.Users = append(st.Users, &store.User{Username: u, Role: "user"})
		}
		st.Users = append(st.Users, &store.User{Username: "admin", Role: "admin"})
		return nil
	})
	c := map[string]*jarClient{}
	for _, u := range []string{"alice", "bob", "carl"} {
		c[u] = albumClient(t, s, u, "user")
	}
	c["admin"] = albumClient(t, s, "admin", "admin")
	return s, c, feeds
}

// newsSite is the public-looking address of the test site.
const newsSite = "http://news.example.com"

func rawNews(c *jarClient, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://"+c.host+path, strings.NewReader(body))
	r.Header.Set("Origin", "https://"+c.host)
	r.Header.Set("Content-Type", "application/octet-stream")
	for k, v := range c.jar {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	w := httptest.NewRecorder()
	c.s.ServeHTTP(w, r)
	return w
}

func TestNewsFeedsAndAccess(t *testing.T) {
	_, c, _ := newsServer(t)
	alice, bob, carl, admin := c["alice"], c["bob"], c["carl"], c["admin"]

	// The address of the site is enough: its feed is found.
	code, fv := alice.do("POST", "/api/news/feeds", map[string]any{"url": newsSite + "/", "folder": "Actu"})
	if code != http.StatusOK || fv["title"] != "Le Journal" || fv["url"] != newsSite+"/feed.xml" || fv["unread"].(float64) != 2 {
		t.Fatalf("add: %d %v", code, fv)
	}
	id := fv["id"].(string)
	if code, _ := alice.do("POST", "/api/news/feeds", map[string]any{"url": newsSite + "/feed.xml"}); code != http.StatusConflict {
		t.Fatalf("twice: %d", code)
	}
	for _, bad := range []string{"http://127.0.0.1/feed", "http://192.168.1.1/x", "file:///etc/passwd", "javascript:alert(1)", "http://[::1]/"} {
		if code, r := alice.do("POST", "/api/news/feeds", map[string]any{"url": bad}); code != http.StatusBadRequest {
			t.Errorf("%s: %d %v", bad, code, r)
		}
	}
	if code, r := alice.do("POST", "/api/news/feeds", map[string]any{"url": newsSite + "/missing"}); code != http.StatusBadRequest || r["error"] != news.ErrGone {
		t.Fatalf("404 feed: %d %v", code, r)
	}

	_, l := alice.do("GET", "/api/news/items", nil)
	items := l["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items %v", l)
	}
	first := items[0].(map[string]any)
	src, iid := first["source"].(string), first["id"].(string)
	_, it := alice.do("GET", "/api/news/items/"+src+"/"+iid, nil)
	content := it["content"].(string)
	if strings.Contains(content, "script") || strings.Contains(content, "javascript") || strings.Contains(content, "onclick") ||
		!strings.Contains(content, `src="/api/news/img?u=`) {
		t.Fatalf("content %q", content)
	}

	// The picture comes through the NAS, signed addresses only.
	i := strings.Index(content, `/api/news/img?`)
	img := content[i:]
	img = strings.ReplaceAll(img[:strings.IndexByte(img, '"')], "&amp;", "&")
	if w := alice.req("GET", img, nil); w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("image: %d %s", w.Code, w.Header())
	}
	if w := alice.req("GET", "/api/news/img?u="+url.QueryEscape(newsSite+"/pic.png")+"&s=forged", nil); w.Code != http.StatusNotFound {
		t.Fatalf("forged signature: %d", w.Code)
	}
	evil := newsSite + "/evil.png"
	if w := alice.req("GET", "/api/news/img?u="+url.QueryEscape(evil)+"&s="+newsSign(alice.s.newsHolder().key, evil), nil); w.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("svg: %d", w.Code)
	}
	internal := "http://127.0.0.1/x.png"
	if w := alice.req("GET", "/api/news/img?u="+url.QueryEscape(internal)+"&s="+newsSign(alice.s.newsHolder().key, internal), nil); w.Code != http.StatusNotFound {
		t.Fatalf("internal picture: %d", w.Code)
	}

	// Private: nobody else sees, reads, changes or marks it — not even an administrator.
	for name, cl := range map[string]*jarClient{"bob": bob, "carl": carl, "admin": admin} {
		for _, rq := range []struct{ m, p string }{
			{"PUT", "/api/news/feeds/" + id}, {"DELETE", "/api/news/feeds/" + id}, {"PUT", "/api/news/feeds/" + id + "/share"},
			{"POST", "/api/news/feeds/" + id + "/refresh"}, {"GET", "/api/news/items/" + src + "/" + iid}, {"PUT", "/api/news/items/" + src + "/" + iid},
		} {
			if w := cl.req(rq.m, rq.p, map[string]any{"title": "x", "users": []string{name}, "starred": true, "read": true}); w.Code != http.StatusNotFound {
				t.Errorf("%s %s %s: %d, want 404", name, rq.m, rq.p, w.Code)
			}
		}
		if code, _ := cl.do("POST", "/api/news/read", map[string]any{"feed": id}); code != http.StatusNotFound {
			t.Errorf("%s marks the feed read: %d", name, code)
		}
		_, l := cl.do("GET", "/api/news/items", map[string]any{})
		_, f := cl.do("GET", "/api/news", nil)
		_, tv := cl.do("GET", "/api/news/tv", nil)
		if len(l["items"].([]any)) != 0 || len(f["feeds"].([]any)) != 0 || len(tv["items"].([]any)) != 0 {
			t.Errorf("%s sees alice's feed", name)
		}
	}

	// Shared with the family: bob reads it, with his own read marks; carl still not.
	if code, r := alice.do("PUT", "/api/news/feeds/"+id+"/share", map[string]any{"groups": []string{"famille"}}); code != http.StatusOK {
		t.Fatalf("share: %d %v", code, r)
	}
	if code, _ := alice.do("PUT", "/api/news/feeds/"+id+"/share", map[string]any{"users": []string{"mallory"}}); code != http.StatusBadRequest {
		t.Fatalf("unknown user: %d", code)
	}
	_, f := bob.do("GET", "/api/news", nil)
	bf := f["feeds"].([]any)
	if len(bf) != 1 || bf[0].(map[string]any)["mine"] != false || len(bf[0].(map[string]any)["share"].(map[string]any)["groups"].([]any)) != 0 {
		t.Fatalf("bob's feeds %v", f)
	}
	if code, _ := bob.do("PUT", "/api/news/items/"+src+"/"+iid, map[string]any{"read": true, "starred": true}); code != http.StatusOK {
		t.Fatalf("bob marks: %d", code)
	}
	if code, _ := bob.do("DELETE", "/api/news/feeds/"+id, nil); code != http.StatusForbidden {
		t.Fatalf("bob removes: %d", code)
	}
	_, f = alice.do("GET", "/api/news", nil)
	if f["feeds"].([]any)[0].(map[string]any)["unread"].(float64) != 2 {
		t.Fatalf("alice's unread changed: %v", f)
	}
	if w := carl.req("GET", "/api/news/items/"+src+"/"+iid, nil); w.Code != http.StatusNotFound {
		t.Fatalf("carl reads: %d", w.Code)
	}
	_, l = bob.do("GET", "/api/news/items?starred=1", nil)
	if len(l["items"].([]any)) != 1 {
		t.Fatalf("bob's stars %v", l)
	}

	// Pictures off for alice: none in the text.
	if code, _ := alice.do("PUT", "/api/news/prefs", map[string]any{"noImages": true}); code != http.StatusOK {
		t.Fatal("prefs")
	}
	_, it = alice.do("GET", "/api/news/items/"+src+"/"+iid, nil)
	if strings.Contains(it["content"].(string), "<img") {
		t.Fatalf("pictures kept: %v", it["content"])
	}

	// Mark all read.
	if code, r := alice.do("POST", "/api/news/read", map[string]any{"folder": "Actu"}); code != http.StatusOK || r["marked"].(float64) != 2 {
		t.Fatalf("mark folder: %d %v", code, r)
	}

	// Turned off: the API refuses, the menus hide it.
	if code, _ := alice.do("PUT", "/api/news/settings", map[string]any{"off": true}); code != http.StatusForbidden {
		t.Fatalf("user changes settings: %d", code)
	}
	if code, r := admin.do("PUT", "/api/news/settings", map[string]any{"off": true}); code != http.StatusOK || r["count"].(float64) != 1 {
		t.Fatalf("off: %d %v", code, r)
	}
	if code, _ := alice.do("GET", "/api/news", nil); code != http.StatusForbidden {
		t.Fatalf("off, still answers: %d", code)
	}
	_, ui := alice.do("GET", "/api/ui", nil)
	if fmt.Sprint(ui["appsOff"]) != "[news]" {
		t.Fatalf("ui %v", ui)
	}
	if code, _ := admin.do("PUT", "/api/news/settings", map[string]any{"off": false, "intervalMin": 5}); code != http.StatusBadRequest {
		t.Fatalf("5 minutes: %d", code)
	}
	admin.do("PUT", "/api/news/settings", map[string]any{"off": false})

	// A deleted account leaves nothing behind.
	alice.s.newsUserGone("alice")
	if _, f := bob.do("GET", "/api/news", nil); len(f["feeds"].([]any)) != 0 {
		t.Fatalf("alice's feed stays for bob: %v", f)
	}
}

func TestNewsOPMLAndLoop(t *testing.T) {
	s, c, _ := newsServer(t)
	alice := c["alice"]
	opml := `<?xml version="1.0"?><opml version="2.0"><body><outline text="Presse">
<outline text="Journal" xmlUrl="` + newsSite + `/feed.xml"/><outline text="Autre" xmlUrl="` + newsSite + `/other.xml"/></outline>
<outline text="Local" xmlUrl="http://10.0.0.1/rss"/><outline text="Bad" xmlUrl="ftp://x/y"/></body></opml>`
	w := rawNews(alice, "POST", "/api/news/opml", opml)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"added":2`) || !strings.Contains(w.Body.String(), `"refused":1`) {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if w := rawNews(alice, "POST", "/api/news/opml", "<html>no</html>"); w.Code != http.StatusBadRequest {
		t.Fatalf("not opml: %d", w.Code)
	}
	// The loop fetches the new feeds.
	s.newsTick(context.Background())
	_, f := alice.do("GET", "/api/news", nil)
	feeds := f["feeds"].([]any)
	if len(feeds) != 2 {
		t.Fatalf("feeds %v", f)
	}
	for _, x := range feeds {
		fx := x.(map[string]any)
		if fx["folder"] != "Presse" || fx["total"].(float64) != 2 || fx["error"] != "" {
			t.Errorf("feed %v", fx)
		}
	}
	w = alice.req("GET", "/api/news/opml", nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `xmlUrl="`+newsSite+`/other.xml"`) || !strings.Contains(w.Header().Get("Content-Disposition"), "news-alice.opml") {
		t.Fatalf("export: %d %s", w.Code, w.Body)
	}
	if w := c["bob"].req("GET", "/api/news/opml", nil); strings.Contains(w.Body.String(), "feed.xml") {
		t.Fatalf("bob exports alice's feeds")
	}
	// Configuration backup: the feeds, in the encrypted part.
	if b := s.newsBackup(); len(b) != 2 || b[0].Owner != "alice" {
		t.Fatalf("backup %v", b)
	}
}
