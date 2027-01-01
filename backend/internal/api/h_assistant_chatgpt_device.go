package api

// ChatGPT sign-in by device code, as `codex login --device-auth` does it
// (openai/codex, codex-rs/login/src/device_code_auth.rs): the NAS asks
// auth.openai.com for a one-time code, the administrator opens
// https://auth.openai.com/codex/device on any device, signs in and types the
// code, and the NAS polls until OpenAI hands it an authorization code and
// its PKCE verifier, which it exchanges for tokens like the browser
// sign-in (redirect https://auth.openai.com/deviceauth/callback). Nothing
// has to be copied back. The device_auth_id stays on the NAS.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var chatgptIssuer = "https://auth.openai.com"

// chatgptDevice is one started device sign-in, keyed by a random id given
// to the interface.
type chatgptDevice struct {
	authID, userCode string
	provider         string
	interval         time.Duration
	next             time.Time // no poll of OpenAI before this
	expire           time.Time
}

// chatgptPostJSON posts a JSON body to the issuer and returns the status
// and the body (at most 1 MB).
func chatgptPostJSON(ctx context.Context, endpoint string, payload any) (int, []byte, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := llmClient.Do(req)
	if err != nil {
		return 0, nil, llmDoError(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, raw, nil
}

// chatgptDeviceStart asks OpenAI for a user code.
func (s *Server) chatgptDeviceStart(ctx context.Context, provider string) (id string, d chatgptDevice, err error) {
	status, raw, err := chatgptPostJSON(ctx, chatgptIssuer+"/api/accounts/deviceauth/usercode", map[string]string{"client_id": chatgptClientID})
	if err != nil {
		return "", d, err
	}
	if status == http.StatusNotFound {
		return "", d, badRequest("OpenAI does not offer the sign-in by code here: use the sign-in in the browser")
	}
	if status/100 != 2 {
		if m := providerMessage(raw); m != "" {
			return "", d, badRequest(fmt.Sprintf("OpenAI refused the sign-in request (%d): %s", status, m))
		}
		return "", d, badRequest(fmt.Sprintf("OpenAI refused the sign-in request (%d)", status))
	}
	var uc struct {
		DeviceAuthID string          `json:"device_auth_id"`
		UserCode     string          `json:"user_code"`
		Usercode     string          `json:"usercode"`
		Interval     json.RawMessage `json:"interval"`
	}
	if json.Unmarshal(raw, &uc) != nil || uc.DeviceAuthID == "" || firstNonEmpty(uc.UserCode, uc.Usercode) == "" {
		return "", d, badRequest("the ChatGPT sign-in failed: invalid token answer")
	}
	// The interval comes as a string ("5") in the Codex client's schema.
	sec, _ := strconv.Atoi(strings.Trim(string(uc.Interval), `" `))
	if sec < 1 || sec > 60 {
		sec = 5
	}
	d = chatgptDevice{authID: uc.DeviceAuthID, userCode: firstNonEmpty(uc.UserCode, uc.Usercode), provider: provider,
		interval: time.Duration(sec) * time.Second, expire: time.Now().Add(15 * time.Minute)}
	id = token()[:24]
	s.chatgptMu.Lock()
	if s.chatgptDevices == nil {
		s.chatgptDevices = map[string]*chatgptDevice{}
	}
	for k, v := range s.chatgptDevices {
		if time.Now().After(v.expire) {
			delete(s.chatgptDevices, k)
		}
	}
	if len(s.chatgptDevices) >= 20 {
		s.chatgptMu.Unlock()
		return "", d, badRequest("too many sign-ins in progress: wait a few minutes")
	}
	s.chatgptDevices[id] = &d
	s.chatgptMu.Unlock()
	return id, d, nil
}

// chatgptDevicePoll checks once whether the code was approved. It returns
// done=false while it waits (or when polled sooner than OpenAI's interval).
func (s *Server) chatgptDevicePoll(ctx context.Context, id string) (tok chatgptTokens, provider string, done bool, err error) {
	s.chatgptMu.Lock()
	d := s.chatgptDevices[id]
	if d == nil || time.Now().After(d.expire) {
		delete(s.chatgptDevices, id)
		s.chatgptMu.Unlock()
		return tok, "", false, badRequest("the sign-in code expired: start a new sign-in")
	}
	if time.Now().Before(d.next) {
		s.chatgptMu.Unlock()
		return tok, "", false, nil
	}
	d.next = time.Now().Add(d.interval)
	dev := *d
	s.chatgptMu.Unlock()

	status, raw, err := chatgptPostJSON(ctx, chatgptIssuer+"/api/accounts/deviceauth/token",
		map[string]string{"device_auth_id": dev.authID, "user_code": dev.userCode})
	if err != nil {
		return tok, "", false, err
	}
	// 403 and 404 mean "not approved yet" for the Codex client.
	if status == http.StatusForbidden || status == http.StatusNotFound {
		return tok, "", false, nil
	}
	if status/100 != 2 {
		s.chatgptDeviceDrop(id)
		if m := providerMessage(raw); m != "" {
			return tok, "", false, badRequest(fmt.Sprintf("OpenAI refused the sign-in request (%d): %s", status, m))
		}
		return tok, "", false, badRequest(fmt.Sprintf("OpenAI refused the sign-in request (%d)", status))
	}
	var code struct {
		AuthorizationCode string `json:"authorization_code"`
		CodeVerifier      string `json:"code_verifier"`
	}
	if json.Unmarshal(raw, &code) != nil || code.AuthorizationCode == "" || code.CodeVerifier == "" {
		s.chatgptDeviceDrop(id)
		return tok, "", false, badRequest("the ChatGPT sign-in failed: invalid token answer")
	}
	s.chatgptDeviceDrop(id)
	// The code exchange is form-encoded, with the device callback address.
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code.AuthorizationCode},
		"redirect_uri":  {chatgptIssuer + "/deviceauth/callback"},
		"client_id":     {chatgptClientID},
		"code_verifier": {code.CodeVerifier},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatgptTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return tok, "", false, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := llmClient.Do(req)
	if err != nil {
		return tok, "", false, llmDoError(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode/100 != 2 {
		if m := providerMessage(body); m != "" {
			return tok, "", false, badRequest("the ChatGPT sign-in failed: " + m)
		}
		return tok, "", false, badRequest("the ChatGPT sign-in failed: the tokens are incomplete")
	}
	if json.Unmarshal(body, &tok) != nil {
		return tok, "", false, badRequest("the ChatGPT sign-in failed: invalid token answer")
	}
	if err := tok.check(); err != nil {
		return tok, "", false, err
	}
	return tok, dev.provider, true, nil
}

func (s *Server) chatgptDeviceDrop(id string) {
	s.chatgptMu.Lock()
	delete(s.chatgptDevices, id)
	s.chatgptMu.Unlock()
}

func (s *Server) chatgptDeviceRoutes() {
	s.admin("POST /api/assistant/chatgpt/device/start", func(r *http.Request) (any, error) {
		if err := s.needExperimental(); err != nil {
			return nil, err
		}
		var req struct {
			Provider string `json:"provider"`
		}
		_ = decode(r, &req)
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		id, d, err := s.chatgptDeviceStart(ctx, req.Provider)
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"id":           id,
			"userCode":     d.userCode,
			"verification": chatgptIssuer + "/codex/device",
			"interval":     int(d.interval / time.Second),
			"expiresIn":    int(time.Until(d.expire) / time.Second),
		}, nil
	})

	s.admin("POST /api/assistant/chatgpt/device/poll", func(r *http.Request) (any, error) {
		if err := s.needExperimental(); err != nil {
			return nil, err
		}
		var req struct {
			ID string `json:"id"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		tok, provider, done, err := s.chatgptDevicePoll(ctx, req.ID)
		if err != nil {
			return nil, err
		}
		if !done {
			return map[string]any{"done": false}, nil
		}
		return s.chatgptConnected(r, provider, tok)
	})

	s.admin("POST /api/assistant/chatgpt/device/cancel", func(r *http.Request) (any, error) {
		var req struct {
			ID string `json:"id"`
		}
		_ = decode(r, &req)
		s.chatgptDeviceDrop(req.ID)
		return nil, nil
	})
}
