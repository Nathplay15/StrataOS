package api

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Compression of what the daemon sends: the built interface is precompressed
// at build time (frontend/scripts/precompress.mjs writes <file>.br and
// <file>.gz next to each text asset), and JSON answers of the API over
// gzipMin bytes are gzipped on the fly. Downloads, ranges, media, WebSocket
// and event streams never go through here: they are written by their own
// handlers, not by wrap or static.

const gzipMin = 1024

// acceptsEncoding tells whether an Accept-Encoding header allows enc (a q of
// 0 refuses it; "*" allows what is not named).
func acceptsEncoding(header, enc string) bool {
	star := false
	for _, part := range strings.Split(header, ",") {
		name, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		name = strings.ToLower(strings.TrimSpace(name))
		q := 1.0
		if v, ok := strings.CutPrefix(strings.TrimSpace(params), "q="); ok {
			if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
				q = f
			}
		}
		switch name {
		case enc:
			return q > 0
		case "*":
			star = q > 0
		}
	}
	return star
}

var gzipPool = sync.Pool{New: func() any {
	w, _ := gzip.NewWriterLevel(nil, 5)
	return w
}}

// writeJSONBody writes a JSON body, gzipped when it is big enough and the
// client accepts it.
func writeJSONBody(w http.ResponseWriter, r *http.Request, status int, body []byte) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	if len(body) >= gzipMin {
		h.Add("Vary", "Accept-Encoding")
		if acceptsEncoding(r.Header.Get("Accept-Encoding"), "gzip") {
			var buf bytes.Buffer
			gz := gzipPool.Get().(*gzip.Writer)
			gz.Reset(&buf)
			_, _ = gz.Write(body)
			if gz.Close() == nil {
				gzipPool.Put(gz)
				h.Set("Content-Encoding", "gzip")
				h.Set("Content-Length", strconv.Itoa(buf.Len()))
				w.WriteHeader(status)
				_, _ = w.Write(buf.Bytes())
				return
			}
		}
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// staticFile is one file of the built interface, read once.
type staticFile struct {
	data []byte
	etag string // quoted, from the content (the build hash of the file)
}

var staticCache sync.Map // path (with .br/.gz) -> *staticFile, or nil when absent

func readStatic(fsys fs.FS, p string) *staticFile {
	if v, ok := staticCache.Load(p); ok {
		f, _ := v.(*staticFile)
		return f
	}
	var f *staticFile
	if b, err := fs.ReadFile(fsys, p); err == nil {
		sum := sha256.Sum256(b)
		f = &staticFile{data: b, etag: `"` + hex.EncodeToString(sum[:8]) + `"`}
	}
	staticCache.Store(p, f)
	return f
}

// serveStatic serves a file of the interface: the precompressed variant the
// client accepts (none for a range request), its type, and an ETag so that
// index.html and sw.js, which are never cached for long, are revalidated
// with a 304 instead of downloaded again.
func serveStatic(w http.ResponseWriter, r *http.Request, fsys fs.FS, p string) {
	f := readStatic(fsys, p)
	if f == nil {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	ctype := mime.TypeByExtension(path.Ext(p))
	if path.Ext(p) == ".webmanifest" {
		ctype = "application/manifest+json"
	}
	if ctype == "" {
		ctype = http.DetectContentType(f.data)
	}
	h.Set("Content-Type", ctype)
	body, etag := f.data, f.etag
	br, gz := readStatic(fsys, p+".br"), readStatic(fsys, p+".gz")
	if br != nil || gz != nil {
		h.Add("Vary", "Accept-Encoding")
		ae := r.Header.Get("Accept-Encoding")
		if r.Header.Get("Range") == "" {
			switch {
			case br != nil && acceptsEncoding(ae, "br"):
				h.Set("Content-Encoding", "br")
				body, etag = br.data, strings.TrimSuffix(f.etag, `"`)+`-br"`
			case gz != nil && acceptsEncoding(ae, "gzip"):
				h.Set("Content-Encoding", "gzip")
				body, etag = gz.data, strings.TrimSuffix(f.etag, `"`)+`-gz"`
			}
		}
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
