package pass

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Admin speaks to the Vaultwarden admin API on the container's local port,
// with the admin token: list the accounts and invite family members.
type Admin struct {
	Base   string // http://127.0.0.1:8222
	Token  string
	Client *http.Client

	// The admin session is kept: Vaultwarden allows only a few admin
	// sign-ins per address and 5 minutes (all of the NAS's come from
	// 127.0.0.1).
	mu     sync.Mutex
	cookie *http.Cookie
	until  time.Time
}

// Account is a Vaultwarden account as the admin API lists it.
type Account struct {
	ID      string `json:"id"`
	Email   string `json:"email"`
	Name    string `json:"name"`
	Status  int    `json:"_status"` // 0 active, 1 invited, 2 disabled
	Enabled bool   `json:"userEnabled"`
}

// Account states, as the NAS shows them.
const (
	StateNone     = "none"
	StateInvited  = "invited"
	StateActive   = "active"
	StateDisabled = "disabled"
)

// State is the state of an account for the interface.
func (a Account) State() string {
	switch {
	case a.Status == 2 || !a.Enabled && a.Status == 0:
		return StateDisabled
	case a.Status == 1:
		return StateInvited
	}
	return StateActive
}

// ErrExists: the address already has an account or an invitation.
var ErrExists = errors.New("this e-mail address already has a vault account or an invitation")

func (a *Admin) client() *http.Client {
	if a.Client != nil {
		return a.Client
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// session returns the admin session cookie, signing in when needed.
func (a *Admin) session(ctx context.Context, fresh bool) (*http.Cookie, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !fresh && a.cookie != nil && time.Now().Before(a.until) {
		return a.cookie, nil
	}
	c, err := a.login(ctx)
	if err != nil {
		a.cookie = nil
		return nil, err
	}
	// Vaultwarden keeps an admin session 20 minutes by default.
	a.cookie, a.until = c, time.Now().Add(15*time.Minute)
	return c, nil
}

// login signs in to the admin page and returns its session cookie.
func (a *Admin) login(ctx context.Context) (*http.Cookie, error) {
	form := url.Values{"token": {a.Token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.Base+"/admin", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := a.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("the password vault does not answer: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	for _, c := range resp.Cookies() {
		if c.Name == "VW_ADMIN" && c.Value != "" {
			return c, nil
		}
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, errors.New("the password vault refused too many sign-ins: try again in a minute")
	}
	return nil, errors.New("the password vault refused its admin token")
}

func (a *Admin) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	code, err := a.try(ctx, method, path, body, out, false)
	if code == http.StatusUnauthorized {
		// The session expired (or the vault restarted): sign in again once.
		code, err = a.try(ctx, method, path, body, out, true)
	}
	return code, err
}

func (a *Admin) try(ctx context.Context, method, path string, body any, out any, fresh bool) (int, error) {
	c, err := a.session(ctx, fresh)
	if err != nil {
		return 0, err
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.Base+path, rd)
	if err != nil {
		return 0, err
	}
	req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client().Do(req)
	if err != nil {
		return 0, fmt.Errorf("the password vault does not answer: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return resp.StatusCode, err
	}
	if resp.StatusCode/100 != 2 {
		return resp.StatusCode, fmt.Errorf("the password vault answered HTTP %d", resp.StatusCode)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return resp.StatusCode, fmt.Errorf("unexpected answer from the password vault")
		}
	}
	return resp.StatusCode, nil
}

// Accounts lists the vault accounts and invitations.
func (a *Admin) Accounts(ctx context.Context) ([]Account, error) {
	var list []Account
	_, err := a.do(ctx, http.MethodGet, "/admin/users", nil, &list)
	return list, err
}

// Invite creates an invitation: that address may then create its account
// (sign-ups stay closed to everyone else). No e-mail is sent.
func (a *Admin) Invite(ctx context.Context, email string) (Account, error) {
	var acc Account
	code, err := a.do(ctx, http.MethodPost, "/admin/invite", map[string]string{"email": email}, &acc)
	if code == http.StatusConflict {
		return acc, ErrExists
	}
	return acc, err
}

// Cancel removes an invitation not used yet (never an account in use:
// its passwords would be lost).
func (a *Admin) Cancel(ctx context.Context, id string) error {
	if id == "" || strings.ContainsAny(id, "/?#%") {
		return errors.New("invalid account")
	}
	_, err := a.do(ctx, http.MethodPost, "/admin/users/"+url.PathEscape(id)+"/delete", map[string]string{}, nil)
	return err
}
