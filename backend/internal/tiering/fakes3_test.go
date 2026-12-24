package tiering

// A local fake S3 service for the tests: objects in memory, single PUT and
// multipart uploads, GET, HEAD, DELETE, ListObjectsV2. It checks what a
// real service checks on every body (Content-MD5, x-amz-content-sha256) and
// that every request is signed.

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"
)

type fakeS3 struct {
	t       *testing.T
	mu      sync.Mutex
	bucket  string
	objects map[string][]byte
	uploads map[string]map[int][]byte
	puts    int
	parts   int
	fail    bool // answer 500 to everything
	srv     *httptest.Server
}

func newFakeS3(t *testing.T) *fakeS3 {
	f := &fakeS3{t: t, bucket: "tier", objects: map[string][]byte{}, uploads: map[string]map[int][]byte{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeS3) client() *S3 {
	return &S3{Endpoint: f.srv.URL, Bucket: f.bucket, AccessKey: "AKTEST", SecretKey: "secret", PathStyle: true, Region: "us-east-1"}
}

func (f *fakeS3) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for k := range f.objects {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func s3err(w http.ResponseWriter, code int, c string) {
	w.WriteHeader(code)
	fmt.Fprintf(w, "<Error><Code>%s</Code><Message>%s</Message></Error>", c, c)
}

func (f *fakeS3) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		s3err(w, 500, "InternalError")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=AKTEST/") || r.Header.Get("X-Amz-Date") == "" {
		s3err(w, 403, "AccessDenied")
		return
	}
	body, _ := io.ReadAll(r.Body)
	sum := sha256.Sum256(body)
	if r.Header.Get("X-Amz-Content-Sha256") != hex.EncodeToString(sum[:]) {
		s3err(w, 400, "XAmzContentSHA256Mismatch")
		return
	}
	if len(body) > 0 {
		m := md5.Sum(body)
		if r.Header.Get("Content-Md5") != base64.StdEncoding.EncodeToString(m[:]) {
			s3err(w, 400, "BadDigest")
			return
		}
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, _ := strings.Cut(p, "/")
	if bucket != f.bucket {
		s3err(w, 404, "NoSuchBucket")
		return
	}
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && key == "" && q.Get("list-type") == "2":
		var b strings.Builder
		b.WriteString("<ListBucketResult>")
		for k := range f.objects {
			if strings.HasPrefix(k, q.Get("prefix")) {
				fmt.Fprintf(&b, "<Contents><Key>%s</Key></Contents>", k)
			}
		}
		b.WriteString("</ListBucketResult>")
		_, _ = io.WriteString(w, b.String())
	case r.Method == http.MethodPost && q.Has("uploads"):
		id := fmt.Sprintf("up%d", len(f.uploads)+1)
		f.uploads[id] = map[int][]byte{}
		fmt.Fprintf(w, "<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>", id)
	case r.Method == http.MethodPut && q.Get("uploadId") != "":
		up := f.uploads[q.Get("uploadId")]
		if up == nil {
			s3err(w, 404, "NoSuchUpload")
			return
		}
		var n int
		fmt.Sscan(q.Get("partNumber"), &n)
		up[n] = body
		f.parts++
		w.Header().Set("ETag", fmt.Sprintf("\"part%d\"", n))
	case r.Method == http.MethodPost && q.Get("uploadId") != "":
		up := f.uploads[q.Get("uploadId")]
		var c struct {
			Parts []struct {
				PartNumber int `xml:"PartNumber"`
			} `xml:"Part"`
		}
		if up == nil || xml.Unmarshal(body, &c) != nil {
			s3err(w, 400, "InvalidPart")
			return
		}
		var all []byte
		for i, pt := range c.Parts {
			if pt.PartNumber != i+1 || up[pt.PartNumber] == nil {
				s3err(w, 400, "InvalidPartOrder")
				return
			}
			all = append(all, up[pt.PartNumber]...)
		}
		f.objects[key] = all
		delete(f.uploads, q.Get("uploadId"))
		_, _ = io.WriteString(w, "<CompleteMultipartUploadResult/>")
	case r.Method == http.MethodDelete && q.Get("uploadId") != "":
		delete(f.uploads, q.Get("uploadId"))
		w.WriteHeader(204)
	case r.Method == http.MethodPut:
		f.objects[key] = body
		f.puts++
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		b, ok := f.objects[key]
		if !ok {
			if r.Method == http.MethodHead {
				w.WriteHeader(404)
				return
			}
			s3err(w, 404, "NoSuchKey")
			return
		}
		w.Header().Set("Content-Length", fmt.Sprint(len(b)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	case r.Method == http.MethodDelete:
		delete(f.objects, key)
		w.WriteHeader(204)
	default:
		s3err(w, 400, "NotImplemented")
	}
}
