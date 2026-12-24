package tiering

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
)

// Client talks to tierd over its socket (main daemon side).
type Client struct {
	Socket string
	hc     *http.Client
}

// NewClient is a client of the daemon's socket.
func NewClient(socket string) *Client {
	return &Client{Socket: socket, hc: &http.Client{
		Timeout: 2 * time.Minute,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}},
	}}
}

// ErrNotRunning is answered when the daemon does not answer.
var ErrNotRunning = errors.New("the cloud tiering service is not running")

func (c *Client) call(ctx context.Context, method, path string, q url.Values, out any) error {
	u := "http://tierd" + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return ErrNotRunning
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = fmt.Sprintf("tiering service answered %d", resp.StatusCode)
		}
		if resp.StatusCode == http.StatusConflict {
			return &BusyError{Msg: e.Error}
		}
		return errors.New(e.Error)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

// BusyError is answered when an operation already runs.
type BusyError struct{ Msg string }

func (e *BusyError) Error() string { return e.Msg }

// Status asks for the report.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.call(ctx, http.MethodGet, "/status", nil, &s)
	return s, err
}

// Events asks for the events after seq.
func (c *Client) Events(ctx context.Context, after int64) ([]Event, error) {
	var ev []Event
	err := c.call(ctx, http.MethodGet, "/events", url.Values{"after": {fmt.Sprint(after)}}, &ev)
	return ev, err
}

// Reload makes the daemon read its configuration again.
func (c *Client) Reload(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/reload", nil, nil)
}

// Check tries the bucket now.
func (c *Client) Check(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/check", nil, nil)
}

// Pass starts a pass ("" = every rule).
func (c *Client) Pass(ctx context.Context, rule string) error {
	return c.call(ctx, http.MethodPost, "/pass", url.Values{"rule": {rule}}, nil)
}

// RecallAll starts bringing back every file of a rule ("" = all).
func (c *Client) RecallAll(ctx context.Context, rule string) error {
	return c.call(ctx, http.MethodPost, "/recall", url.Values{"rule": {rule}}, nil)
}

// Stop stops the operation in progress.
func (c *Client) Stop(ctx context.Context) error {
	return c.call(ctx, http.MethodPost, "/stop", nil, nil)
}
