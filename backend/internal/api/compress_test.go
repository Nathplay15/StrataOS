package api

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestAcceptsEncoding(t *testing.T) {
	for _, c := range []struct {
		h, enc string
		ok     bool
	}{
		{"gzip, deflate, br", "br", true},
		{"gzip;q=0, br", "gzip", false},
		{"identity", "gzip", false},
		{"*", "gzip", true},
		{"*;q=0, br", "gzip", false},
		{"GZIP; q=0.5", "gzip", true},
		{"", "gzip", false},
	} {
		if got := acceptsEncoding(c.h, c.enc); got != c.ok {
			t.Errorf("%q %s: %v", c.h, c.enc, got)
		}
	}
}

func TestServeStatic(t *testing.T) {
	staticCache.Clear()
	defer staticCache.Clear()
	fsys := fstest.MapFS{
		"index.html":           {Data: []byte("<html>plain</html>")},
		"index.html.br":        {Data: []byte("BR")},
		"index.html.gz":        {Data: []byte("GZ")},
		"assets/a.js":          {Data: []byte("js")},
		"manifest.webmanifest": {Data: []byte("{}")},
	}
	get := func(p, ae string, hdr ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/"+p, nil)
		if ae != "" {
			r.Header.Set("Accept-Encoding", ae)
		}
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		serveStatic(w, r, fsys, p)
		return w
	}
	w := get("index.html", "gzip, br")
	if w.Body.String() != "BR" || w.Header().Get("Content-Encoding") != "br" || w.Header().Get("Vary") != "Accept-Encoding" || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("br: %q %v", w.Body.String(), w.Header())
	}
	etag := w.Header().Get("ETag")
	if w := get("index.html", "gzip, br", "If-None-Match", etag); w.Code != http.StatusNotModified {
		t.Fatalf("revalidation: %d", w.Code)
	}
	if w := get("index.html", "gzip"); w.Body.String() != "GZ" || w.Header().Get("ETag") == etag {
		t.Fatalf("gzip: %q %v", w.Body.String(), w.Header())
	}
	if w := get("index.html", ""); w.Body.String() != "<html>plain</html>" || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity: %q", w.Body.String())
	}
	if w := get("index.html", "br", "Range", "bytes=0-3"); w.Code != http.StatusPartialContent || w.Body.String() != "<htm" || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
	if w := get("assets/a.js", "br"); w.Body.String() != "js" || w.Header().Get("Vary") != "" || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("js: %v", w.Header())
	}
	if w := get("manifest.webmanifest", ""); w.Header().Get("Content-Type") != "application/manifest+json" {
		t.Fatalf("manifest: %v", w.Header())
	}
}

func TestWriteJSONBody(t *testing.T) {
	big := []byte(`{"x":"` + strings.Repeat("a", 2000) + `"}`)
	r := httptest.NewRequest("GET", "/api/x", nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	writeJSONBody(w, r, 200, big)
	if w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() >= len(big) {
		t.Fatalf("not gzipped: %v", w.Header())
	}
	zr, err := gzip.NewReader(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if !bytes.Equal(got, big) {
		t.Fatal("round trip")
	}
	w = httptest.NewRecorder()
	writeJSONBody(w, r, 200, []byte(`{"ok":true}`))
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != `{"ok":true}` {
		t.Fatalf("small body: %v", w.Header())
	}
	w = httptest.NewRecorder()
	writeJSONBody(w, httptest.NewRequest("GET", "/api/x", nil), 200, big)
	if w.Header().Get("Content-Encoding") != "" || w.Body.Len() != len(big) {
		t.Fatal("no Accept-Encoding")
	}
}
