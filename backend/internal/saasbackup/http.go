package saasbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The endpoints of the providers' documented APIs. Variables, so the
// tests point them at a local server (nothing here was tried against the
// real services: no account was used while building it).
var (
	MSLogin      = "https://login.microsoftonline.com"
	MSGraph      = "https://graph.microsoft.com/v1.0"
	GoogleAuth   = "https://accounts.google.com/o/oauth2/v2/auth"
	GoogleToken  = "https://oauth2.googleapis.com/token"
	GmailAPI     = "https://gmail.googleapis.com/gmail/v1"
	PeopleAPI    = "https://people.googleapis.com/v1"
	CalendarAPI  = "https://www.googleapis.com/calendar/v3"
	DriveAPI     = "https://www.googleapis.com/drive/v3"
	DriveUpload  = "https://www.googleapis.com/upload/drive/v3"
	DirectoryAPI = "https://admin.googleapis.com/admin/directory/v1"
)

// HTTP is the client of every call (long downloads: no overall timeout,
// the context of the run bounds them).
var HTTP = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	TLSHandshakeTimeout:   20 * time.Second,
	ResponseHeaderTimeout: 2 * time.Minute,
	IdleConnTimeout:       90 * time.Second,
	MaxIdleConnsPerHost:   4,
}}

// sleep waits (tests make it instant).
var sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// APIError is an answer of a provider that is not a success.
type APIError struct {
	Status int
	Code   string // provider's error code, when it gives one
	Msg    string
}

func (e *APIError) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("%d %s: %s", e.Status, e.Code, e.Msg)
	}
	return fmt.Sprintf("the service answered %d %s", e.Status, e.Code)
}

// IsStatus tells whether err is an APIError with this status.
func IsStatus(err error, status int) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.Status == status
}

// ErrReconnect means the provider refused the sign-in: the account must be
// connected again (revoked consent, password changed, token expired).
var ErrReconnect = errors.New("the account refused the NAS's sign-in (permission withdrawn or expired): connect it again")

// apiErr reads the error body of both providers: Graph {"error":{"code",
// "message"}}, Google {"error":{"code":403,"status","message"}} and OAuth
// {"error":"invalid_grant","error_description"}.
func apiErr(status int, body []byte) *APIError {
	e := &APIError{Status: status}
	var g struct {
		Error json.RawMessage `json:"error"`
		Desc  string          `json:"error_description"`
	}
	if json.Unmarshal(body, &g) == nil && len(g.Error) > 0 {
		var code string
		if json.Unmarshal(g.Error, &code) == nil {
			e.Code, e.Msg = code, g.Desc
		} else {
			var o struct {
				Code    any    `json:"code"`
				Status  string `json:"status"`
				Message string `json:"message"`
			}
			if json.Unmarshal(g.Error, &o) == nil {
				e.Msg = o.Message
				if s, ok := o.Code.(string); ok {
					e.Code = s
				} else {
					e.Code = o.Status
				}
			}
		}
	}
	if len(e.Msg) > 300 {
		e.Msg = e.Msg[:300]
	}
	return e
}

// client calls an API with a bearer token: retries when the service asks
// to slow down (429, 503, Retry-After), renews the token once on 401.
type client struct {
	token func(ctx context.Context, force bool) (string, error)
	// extra headers (Graph: Prefer)
	header http.Header
}

const maxTries = 6

func (c *client) do(ctx context.Context, method, u string, body []byte, ctype string, hdr http.Header) (*http.Response, error) {
	renewed := false
	for try := 0; ; try++ {
		tok, err := c.token(ctx, false)
		if err != nil {
			return nil, err
		}
		var rd io.Reader
		if body != nil {
			rd = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Accept", "application/json")
		if ctype != "" {
			req.Header.Set("Content-Type", ctype)
		}
		for k, v := range c.header {
			req.Header[k] = v
		}
		for k, v := range hdr {
			req.Header[k] = v
		}
		resp, err := HTTP.Do(req)
		if err != nil {
			if ctx.Err() != nil || try >= 2 {
				return nil, err
			}
			if serr := sleep(ctx, time.Duration(try+1)*5*time.Second); serr != nil {
				return nil, serr
			}
			continue
		}
		if resp.StatusCode == http.StatusUnauthorized && !renewed {
			resp.Body.Close()
			renewed = true
			if _, err := c.token(ctx, true); err != nil {
				return nil, err
			}
			continue
		}
		if (resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable ||
			resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusGatewayTimeout) && try < maxTries {
			wait := retryAfter(resp.Header.Get("Retry-After"), try)
			resp.Body.Close()
			if err := sleep(ctx, wait); err != nil {
				return nil, err
			}
			continue
		}
		if resp.StatusCode/100 != 2 {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
			resp.Body.Close()
			return nil, apiErr(resp.StatusCode, b)
		}
		return resp, nil
	}
}

// retryAfter reads Retry-After (seconds), or backs off exponentially; at most 2 minutes.
func retryAfter(h string, try int) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(h)); err == nil && n >= 0 {
		return min(time.Duration(n)*time.Second, 2*time.Minute)
	}
	return min(time.Duration(1<<try)*2*time.Second, 2*time.Minute)
}

// getJSON reads a JSON answer.
func (c *client) getJSON(ctx context.Context, u string, out any) error {
	resp, err := c.do(ctx, http.MethodGet, u, nil, "", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return json.NewDecoder(io.LimitReader(resp.Body, 256<<20)).Decode(out)
}

// sendJSON posts (or patches, puts) a JSON body and reads the JSON answer.
func (c *client) sendJSON(ctx context.Context, method, u string, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	resp, err := c.do(ctx, method, u, b, "application/json", nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if out == nil {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out)
}

// get opens a download.
func (c *client) get(ctx context.Context, u string) (io.ReadCloser, error) {
	resp, err := c.do(ctx, http.MethodGet, u, nil, "", http.Header{"Accept": {"*/*"}})
	if err != nil {
		return nil, err
	}
	return resp.Body, nil
}

// formPost posts an OAuth form (no bearer token) and decodes the JSON answer.
func formPost(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return apiErr(resp.StatusCode, body)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unexpected answer from the sign-in service")
	}
	return nil
}

// q builds a URL with query parameters.
func q(base string, kv ...string) string {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		if kv[i+1] != "" {
			v.Set(kv[i], kv[i+1])
		}
	}
	if len(v) == 0 {
		return base
	}
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	return base + sep + v.Encode()
}
