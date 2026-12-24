package tiering

// A small S3 client: just what cloud tiering needs (put, get, head, delete,
// multipart upload for big files, a listing to test the bucket), signed with
// AWS Signature Version 4. It speaks to any S3-compatible service: AWS,
// Backblaze B2 (its S3 endpoint), Wasabi, MinIO, the built-in S3 service of
// another StrataOS... Every request body is in memory (at most one part),
// so it carries Content-MD5 and its SHA-256: the service checks both, and a
// part damaged on the way is refused instead of stored.

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// S3 is one bucket of an S3-compatible service.
type S3 struct {
	Endpoint  string // https://s3.eu-west-3.amazonaws.com, http://192.0.2.10:9000…
	Region    string // us-east-1 when empty
	Bucket    string
	AccessKey string
	SecretKey string
	// PathStyle puts the bucket in the path (MinIO, B2, Wasabi, most
	// services) rather than in the host name (AWS).
	PathStyle bool
	Client    *http.Client
	now       func() time.Time // tests
}

// ErrNotFound is answered when the object does not exist.
var ErrNotFound = errors.New("object not found in the bucket")

// S3Error is an error answered by the service.
type S3Error struct {
	Status  int
	Code    string
	Message string
}

func (e *S3Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("cloud storage answered %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("cloud storage answered %d", e.Status)
}

func (c *S3) client() *http.Client {
	if c.Client != nil {
		return c.Client
	}
	return &http.Client{Timeout: 30 * time.Minute}
}

func (c *S3) region() string {
	if c.Region == "" {
		return "us-east-1"
	}
	return c.Region
}

// objectURL is the address of an object (key "" = the bucket).
func (c *S3) objectURL(key string, q url.Values) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || u.Host == "" {
		return nil, errors.New("invalid cloud storage address")
	}
	p := strings.TrimRight(u.Path, "/")
	if c.PathStyle {
		p += "/" + c.Bucket
	} else {
		u.Host = c.Bucket + "." + u.Host
	}
	if key != "" {
		p += "/" + key
	} else if c.PathStyle {
		p += "/"
	}
	if p == "" {
		p = "/"
	}
	u.Path = p
	u.RawPath = ""
	if q != nil {
		u.RawQuery = canonicalQuery(q)
	}
	return u, nil
}

// uriEncode is the S3 path/query encoding: everything except A-Z a-z 0-9
// - _ . ~ is %XX, and "/" too unless it separates path segments.
func uriEncode(s string, slash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case ch >= 'A' && ch <= 'Z', ch >= 'a' && ch <= 'z', ch >= '0' && ch <= '9', ch == '-', ch == '_', ch == '.', ch == '~':
			b.WriteByte(ch)
		case ch == '/' && !slash:
			b.WriteByte(ch)
		default:
			fmt.Fprintf(&b, "%%%02X", ch)
		}
	}
	return b.String()
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, uriEncode(k, true)+"="+uriEncode(v, true))
		}
	}
	return strings.Join(parts, "&")
}

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// sign adds the Signature Version 4 headers to req. payloadHash is the
// hex SHA-256 of the body.
func (c *S3) sign(req *http.Request, payloadHash string, now time.Time) {
	amzDate := now.UTC().Format("20060102T150405Z")
	day := amzDate[:8]
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	signAt(req, payloadHash, amzDate, c.region(), "s3", c.AccessKey, c.SecretKey, day)
}

// signAt computes the Authorization header (shared with the test vector of
// the AWS documentation, whose service is not "s3").
func signAt(req *http.Request, payloadHash, amzDate, region, service, access, secret, day string) {
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	hdr := map[string]string{"host": host}
	for k, vs := range req.Header {
		lk := strings.ToLower(k)
		if lk == "authorization" || lk == "user-agent" {
			continue
		}
		hdr[lk] = strings.TrimSpace(strings.Join(vs, ","))
	}
	names := make([]string, 0, len(hdr))
	for k := range hdr {
		names = append(names, k)
	}
	sort.Strings(names)
	var ch strings.Builder
	for _, k := range names {
		ch.WriteString(k + ":" + hdr[k] + "\n")
	}
	signed := strings.Join(names, ";")
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	// Re-encode the path the S3 way (url.URL leaves some characters).
	segs := strings.Split(path, "/")
	for i, s := range segs {
		if u, err := url.PathUnescape(s); err == nil {
			segs[i] = uriEncode(u, true)
		}
	}
	path = strings.Join(segs, "/")
	q, _ := url.ParseQuery(req.URL.RawQuery)
	creq := strings.Join([]string{req.Method, path, canonicalQuery(q), ch.String(), signed, payloadHash}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	h := sha256.Sum256([]byte(creq))
	sts := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(h[:])
	k := hmacSHA256([]byte("AWS4"+secret), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, sts))
	req.Header.Set("Authorization", fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s", access, scope, signed, sig))
}

// do sends one signed request; body may be nil. A response with a status
// of 300 or more is turned into an error (the body is read for its code).
func (c *S3) do(ctx context.Context, method, key string, q url.Values, body []byte, hdr map[string]string) (*http.Response, error) {
	u, err := c.objectURL(key, q)
	if err != nil {
		return nil, err
	}
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, err
	}
	req.URL.RawQuery = u.RawQuery
	if body != nil {
		req.ContentLength = int64(len(body))
		sum := md5.Sum(body)
		req.Header.Set("Content-Md5", base64.StdEncoding.EncodeToString(sum[:]))
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	sum := sha256.Sum256(body)
	now := time.Now()
	if c.now != nil {
		now = c.now()
	}
	c.sign(req, hex.EncodeToString(sum[:]), now)
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, unreachable(err)
	}
	if resp.StatusCode >= 300 {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound && method != http.MethodPost {
			var e s3ErrorBody
			data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			_ = xml.Unmarshal(data, &e)
			if e.Code == "" || e.Code == "NoSuchKey" {
				return nil, ErrNotFound
			}
			return nil, &S3Error{Status: resp.StatusCode, Code: e.Code, Message: e.Message}
		}
		var e s3ErrorBody
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = xml.Unmarshal(data, &e)
		return nil, &S3Error{Status: resp.StatusCode, Code: e.Code, Message: e.Message}
	}
	return resp, nil
}

type s3ErrorBody struct {
	Code    string `xml:"Code"`
	Message string `xml:"Message"`
}

// UnreachableError is a network failure: the service could not be reached.
type UnreachableError struct{ Err error }

func (e *UnreachableError) Error() string { return "cloud storage unreachable: " + e.Err.Error() }
func (e *UnreachableError) Unwrap() error { return e.Err }

func unreachable(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return &UnreachableError{Err: err}
}

// Put stores a small object in one request.
func (c *S3) Put(ctx context.Context, key string, body []byte) error {
	resp, err := c.do(ctx, http.MethodPut, key, nil, body, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

// Get opens an object for reading.
func (c *S3) Get(ctx context.Context, key string) (io.ReadCloser, int64, error) {
	resp, err := c.do(ctx, http.MethodGet, key, nil, nil, nil)
	if err != nil {
		return nil, 0, err
	}
	return resp.Body, resp.ContentLength, nil
}

// Head answers the size of an object.
func (c *S3) Head(ctx context.Context, key string) (int64, error) {
	resp, err := c.do(ctx, http.MethodHead, key, nil, nil, nil)
	if err != nil {
		return 0, err
	}
	resp.Body.Close()
	return resp.ContentLength, nil
}

// Delete removes an object (an object already gone is not an error).
func (c *S3) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, nil, nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

// List answers the keys under a prefix (at most max).
func (c *S3) List(ctx context.Context, prefix string, max int) ([]string, error) {
	q := url.Values{"list-type": {"2"}, "prefix": {prefix}, "max-keys": {strconv.Itoa(max)}}
	resp, err := c.do(ctx, http.MethodGet, "", q, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var out struct {
		Contents []struct {
			Key string `xml:"Key"`
		} `xml:"Contents"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&out); err != nil {
		return nil, fmt.Errorf("listing of the bucket: %w", err)
	}
	keys := make([]string, 0, len(out.Contents))
	for _, x := range out.Contents {
		keys = append(keys, x.Key)
	}
	return keys, nil
}

// PartSize is the size of one part of a multipart upload (and the most a
// single PUT carries).
var PartSize = 16 << 20

// Upload stores what r gives, of any size: one PUT when it fits in a part,
// otherwise a multipart upload (aborted on error, so no orphan part stays
// billed).
func (c *S3) Upload(ctx context.Context, key string, r io.Reader) error {
	first := make([]byte, PartSize)
	n, err := io.ReadFull(r, first)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		return err
	}
	if n < PartSize {
		return c.Put(ctx, key, first[:n])
	}
	// Multipart.
	resp, err := c.do(ctx, http.MethodPost, key, url.Values{"uploads": {""}}, nil, map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return err
	}
	var init struct {
		UploadID string `xml:"UploadId"`
	}
	err = xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&init)
	resp.Body.Close()
	if err != nil || init.UploadID == "" {
		return errors.New("the cloud storage did not start the upload")
	}
	abort := func() {
		actx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if r, err := c.do(actx, http.MethodDelete, key, url.Values{"uploadId": {init.UploadID}}, nil, nil); err == nil {
			r.Body.Close()
		}
	}
	type part struct {
		XMLName    xml.Name `xml:"Part"`
		PartNumber int      `xml:"PartNumber"`
		ETag       string   `xml:"ETag"`
	}
	var parts []part
	buf := first[:n]
	for num := 1; ; num++ {
		if num > 10000 {
			abort()
			return errors.New("file too big for the cloud storage (more than 10,000 parts)")
		}
		q := url.Values{"partNumber": {strconv.Itoa(num)}, "uploadId": {init.UploadID}}
		resp, err := c.do(ctx, http.MethodPut, key, q, buf, nil)
		if err != nil {
			abort()
			return err
		}
		etag := resp.Header.Get("ETag")
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		parts = append(parts, part{PartNumber: num, ETag: etag})
		n, err := io.ReadFull(r, first)
		if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
			abort()
			return err
		}
		if n == 0 {
			break
		}
		buf = first[:n]
	}
	body, _ := xml.Marshal(struct {
		XMLName xml.Name `xml:"CompleteMultipartUpload"`
		Parts   []part
	}{Parts: parts})
	resp, err = c.do(ctx, http.MethodPost, key, url.Values{"uploadId": {init.UploadID}}, body, map[string]string{"Content-Type": "application/xml"})
	if err != nil {
		abort()
		return err
	}
	// A completion can fail with a 200 and an error in the body.
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	if bytes.Contains(data, []byte("<Error>")) {
		var e s3ErrorBody
		_ = xml.Unmarshal(data, &e)
		abort()
		return &S3Error{Status: 200, Code: e.Code, Message: e.Message}
	}
	return nil
}
