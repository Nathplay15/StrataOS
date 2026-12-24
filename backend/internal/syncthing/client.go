package syncthing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Client talks to Syncthing's REST API (http://127.0.0.1:8384 on the NAS)
// with its API key (config.xml).
type Client struct {
	Base   string
	APIKey string
	HTTP   *http.Client
}

// ErrStatus is an HTTP error of Syncthing.
type ErrStatus struct {
	Code int
	Body string
}

func (e *ErrStatus) Error() string {
	return fmt.Sprintf("Syncthing answered %d: %s", e.Code, strings.TrimSpace(e.Body))
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.Base, "/")+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("X-API-Key", c.APIKey)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.client().Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		if len(data) > 300 {
			data = data[:300]
		}
		return &ErrStatus{res.StatusCode, string(data)}
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

// WaitReady waits until Syncthing answers with the API key (after a start
// or a restart).
func (c *Client) WaitReady(ctx context.Context, max time.Duration) error {
	deadline := time.Now().Add(max)
	for {
		err := c.do(ctx, "GET", "/rest/system/ping", nil, nil)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Syncthing did not start: %w", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// Status is /rest/system/status (the fields used).
type Status struct {
	MyID string `json:"myID"`
}

// Status returns the device ID of the NAS.
func (c *Client) Status(ctx context.Context) (Status, error) {
	var s Status
	err := c.do(ctx, "GET", "/rest/system/status", nil, &s)
	return s, err
}

// Version is the running version ("v2.2.0").
func (c *Client) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := c.do(ctx, "GET", "/rest/system/version", nil, &v)
	return v.Version, err
}

// Folders lists the folders.
func (c *Client) Folders(ctx context.Context) ([]Folder, error) {
	var f []Folder
	err := c.do(ctx, "GET", "/rest/config/folders", nil, &f)
	return f, err
}

// AddFolder adds a folder (Syncthing fills the other settings from its
// defaults).
func (c *Client) AddFolder(ctx context.Context, f Folder) error {
	return c.do(ctx, "POST", "/rest/config/folders", f, nil)
}

// PatchFolder changes some settings of a folder.
func (c *Client) PatchFolder(ctx context.Context, id string, fields map[string]any) error {
	return c.do(ctx, "PATCH", "/rest/config/folders/"+url.PathEscape(id), fields, nil)
}

// ShareFolder shares a folder with a device. The folder's devices are
// read and written back whole, so what Syncthing keeps for each (the
// password of an untrusted device's encrypted copy…) is never lost.
func (c *Client) ShareFolder(ctx context.Context, folderID, deviceID string) error {
	var f map[string]any
	if err := c.do(ctx, "GET", "/rest/config/folders/"+url.PathEscape(folderID), nil, &f); err != nil {
		return err
	}
	devs, _ := f["devices"].([]any)
	for _, d := range devs {
		if m, ok := d.(map[string]any); ok && m["deviceID"] == deviceID {
			return nil
		}
	}
	devs = append(devs, map[string]any{"deviceID": deviceID})
	return c.PatchFolder(ctx, folderID, map[string]any{"devices": devs})
}

// RemoveFolder removes a folder from Syncthing (its files stay).
func (c *Client) RemoveFolder(ctx context.Context, id string) error {
	return c.do(ctx, "DELETE", "/rest/config/folders/"+url.PathEscape(id), nil, nil)
}

// Device is a device of /rest/config/devices.
type Device struct {
	DeviceID string `json:"deviceID"`
	Name     string `json:"name"`
}

// Devices lists the devices (the NAS itself included).
func (c *Client) Devices(ctx context.Context) ([]Device, error) {
	var d []Device
	err := c.do(ctx, "GET", "/rest/config/devices", nil, &d)
	return d, err
}

// AddDevice adds a device (defaults for the rest: dynamic addresses).
func (c *Client) AddDevice(ctx context.Context, d Device) error {
	return c.do(ctx, "POST", "/rest/config/devices", d, nil)
}

// Connected lists the devices connected now.
func (c *Client) Connected(ctx context.Context) (map[string]bool, error) {
	var r struct {
		Connections map[string]struct {
			Connected bool `json:"connected"`
		} `json:"connections"`
	}
	if err := c.do(ctx, "GET", "/rest/system/connections", nil, &r); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for id, x := range r.Connections {
		out[id] = x.Connected
	}
	return out, nil
}

// Pending is a device that asked to connect.
type Pending struct {
	DeviceID string `json:"deviceID"`
	Name     string `json:"name"`
	Address  string `json:"address"`
}

// PendingDevices lists the devices that asked to connect.
func (c *Client) PendingDevices(ctx context.Context) ([]Pending, error) {
	var r map[string]struct {
		Name    string `json:"name"`
		Address string `json:"address"`
	}
	if err := c.do(ctx, "GET", "/rest/cluster/pending/devices", nil, &r); err != nil {
		return nil, err
	}
	out := []Pending{}
	for id, x := range r {
		out = append(out, Pending{DeviceID: id, Name: x.Name, Address: x.Address})
	}
	return out, nil
}

// PatchGUI changes settings of the web interface (a plain password is
// hashed by Syncthing).
func (c *Client) PatchGUI(ctx context.Context, fields map[string]any) error {
	return c.do(ctx, "PATCH", "/rest/config/gui", fields, nil)
}

// GUI returns the settings of the web interface (the fields used).
func (c *Client) GUI(ctx context.Context) (user string, password bool, err error) {
	var g struct {
		User     string `json:"user"`
		Password string `json:"password"`
	}
	err = c.do(ctx, "GET", "/rest/config/gui", nil, &g)
	return g.User, g.Password != "", err
}

// URAccepted returns the usage-report choice (0: not asked yet, -1: declined).
func (c *Client) URAccepted(ctx context.Context) (int, error) {
	var o struct {
		URAccepted int `json:"urAccepted"`
	}
	err := c.do(ctx, "GET", "/rest/config/options", nil, &o)
	return o.URAccepted, err
}

// PatchOptions changes general settings.
func (c *Client) PatchOptions(ctx context.Context, fields map[string]any) error {
	return c.do(ctx, "PATCH", "/rest/config/options", fields, nil)
}

// deviceIDRe is a device ID: 8 groups of 7 (or 52/56 characters unbroken).
var deviceIDRe = regexp.MustCompile(`^[A-Z2-7]{7}(-[A-Z2-7]{7}){7}$`)

// NormalizeDeviceID checks a device ID typed or pasted (spaces, lower
// case, without its dashes) and returns it as Syncthing writes it.
func NormalizeDeviceID(s string) (string, error) {
	s = strings.ToUpper(strings.Join(strings.Fields(s), ""))
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 56 {
		return "", errors.New("a device ID has 56 letters and digits (eight groups of seven)")
	}
	var b strings.Builder
	for i := 0; i < 56; i += 7 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(s[i : i+7])
	}
	if !deviceIDRe.MatchString(b.String()) {
		return "", errors.New("a device ID has only letters A to Z and digits 2 to 7")
	}
	// Each group of 14 ends with a check character (Luhn mod 32, as
	// Syncthing writes it): a typo is caught here, not refused later by
	// Syncthing with its own message.
	for g := 0; g < 56; g += 14 {
		if luhn32(s[g:g+13]) != s[g+13] {
			return "", errors.New("this device ID has a typo: check it letter by letter")
		}
	}
	return b.String(), nil
}

// luhn32 is the check character of Syncthing's device IDs (Luhn mod N over
// the base32 alphabet).
func luhn32(s string) byte {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
	factor, sum := 1, 0
	for i := 0; i < len(s); i++ {
		add := factor * strings.IndexByte(alphabet, s[i])
		if factor == 2 {
			factor = 1
		} else {
			factor = 2
		}
		sum += add/32 + add%32
	}
	return alphabet[(32-sum%32)%32]
}
