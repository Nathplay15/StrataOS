package api

// Dropbox sign-in of the migration assistant (0.21), without rclone on a
// computer: OAuth 2 with PKCE and no redirect address. The NAS makes the
// sign-in address; the person signs in on dropbox.com, which then shows a
// code; pasted back here, the NAS trades it (with the PKCE verifier, no
// client secret) for a lasting token, written the way rclone keeps it, so
// the import runs like a cloud sync task (cloudsync, rclone copy
// --ignore-existing).
//
// Dropbox needs an app key. A key built into StrataOS (dropboxAppKey, set at
// build time) skips that step; otherwise the person registers a Dropbox app
// of her own (a few clicks, explained by the assistant) and pastes its key.
// Only public documentation was followed: see the notes of 0.21.

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// dropboxAppKey is the Dropbox app key of StrataOS, when the project has one
// ("Allow public clients" on; not a secret with PKCE):
// -ldflags "-X strataos/internal/api.dropboxAppKey=…". Empty: each NAS
// owner uses an app of her own.
var dropboxAppKey = ""

// Dropbox addresses (variables for the tests).
var (
	dropboxAuthorizeURL = "https://www.dropbox.com/oauth2/authorize"
	dropboxTokenURL     = "https://api.dropboxapi.com/oauth2/token"
	dropboxClient       = &http.Client{Timeout: 30 * time.Second}
)

var (
	dropboxKeyRe  = regexp.MustCompile(`^[A-Za-z0-9]{8,40}$`)
	dropboxCodeRe = regexp.MustCompile(`^[A-Za-z0-9_.~-]{10,400}$`)
)

// dropboxWait is a started sign-in, for 15 minutes.
type dropboxWait struct {
	user, key, verifier string
	expire              time.Time
}

var dropboxWaits = struct {
	sync.Mutex
	m map[string]dropboxWait
}{m: map[string]dropboxWait{}}

// dropboxStart remembers a new sign-in and returns its state and address.
func dropboxStart(user, key string) (string, string) {
	verifier := token() + token() // 128 characters, within PKCE's 43..128
	sum := sha256.Sum256([]byte(verifier))
	state := token()[:24]
	dropboxWaits.Lock()
	for k, w := range dropboxWaits.m {
		if time.Now().After(w.expire) || (w.user == user && len(dropboxWaits.m) > 50) {
			delete(dropboxWaits.m, k)
		}
	}
	dropboxWaits.m[state] = dropboxWait{user, key, verifier, time.Now().Add(15 * time.Minute)}
	dropboxWaits.Unlock()
	q := url.Values{
		"client_id":             {key},
		"response_type":         {"code"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
		"code_challenge_method": {"S256"},
		"token_access_type":     {"offline"},
	}
	return state, dropboxAuthorizeURL + "?" + q.Encode()
}

// dropboxToken is Dropbox's answer to a code or refresh exchange.
type dropboxToken struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int64  `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Error        string `json:"error"`
	Description  string `json:"error_description"`
}

// dropboxFinish trades the pasted code for a token, as rclone writes it.
func dropboxFinish(ctx context.Context, user, state, code string) (string, string, error) {
	dropboxWaits.Lock()
	w, ok := dropboxWaits.m[state]
	if ok && w.user == user {
		delete(dropboxWaits.m, state) // one try per sign-in
	}
	dropboxWaits.Unlock()
	if !ok || w.user != user || time.Now().After(w.expire) {
		return "", "", badRequest("this Dropbox sign-in has expired: open Dropbox again")
	}
	code = strings.TrimSpace(code)
	if !dropboxCodeRe.MatchString(code) {
		return "", "", badRequest("paste the code Dropbox shows after you allow access")
	}
	form := url.Values{
		"code":          {code},
		"grant_type":    {"authorization_code"},
		"code_verifier": {w.verifier},
		"client_id":     {w.key},
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dropboxTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := dropboxClient.Do(req)
	if err != nil {
		return "", "", &Error{Status: http.StatusBadGateway, Msg: "Dropbox cannot be reached: check the internet connection of the NAS"}
	}
	defer resp.Body.Close()
	var t dropboxToken
	if json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&t) != nil || resp.StatusCode != http.StatusOK || t.AccessToken == "" {
		if t.Error == "invalid_grant" {
			return "", "", badRequest("Dropbox refused the code: it is used once and only for a few minutes, open Dropbox again")
		}
		if strings.Contains(t.Description, "client") || t.Error == "invalid_client" || t.Error == "unauthorized_client" {
			return "", "", badRequest("Dropbox refused the app key: check it, and that \"Allow public clients\" is on in the app settings")
		}
		return "", "", &Error{Status: http.StatusBadGateway, Msg: "the Dropbox sign-in failed: try again"}
	}
	if t.RefreshToken == "" {
		return "", "", &Error{Status: http.StatusBadGateway, Msg: "Dropbox gave no lasting access: try again"}
	}
	// rclone's token format (golang.org/x/oauth2 Token): it renews the
	// access token with the refresh token and the app key (client_id).
	exp := time.Now().Add(time.Duration(max(t.ExpiresIn, 60)) * time.Second)
	b, _ := json.Marshal(map[string]string{
		"access_token":  t.AccessToken,
		"token_type":    "bearer",
		"refresh_token": t.RefreshToken,
		"expiry":        exp.UTC().Format(time.RFC3339Nano),
	})
	return string(b), w.key, nil
}

func (s *Server) dropboxRoutes() {
	// Whether StrataOS has its own Dropbox app key (no app to register).
	s.user("GET /api/migrations/dropbox", func(r *http.Request) (any, error) {
		return map[string]bool{"builtinKey": dropboxAppKey != ""}, nil
	})
	s.user("POST /api/migrations/dropbox/auth", func(r *http.Request) (any, error) {
		var req struct {
			AppKey string `json:"appKey"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		key := strings.TrimSpace(req.AppKey)
		if key == "" {
			key = dropboxAppKey
		}
		if !dropboxKeyRe.MatchString(key) {
			return nil, badRequest("paste the app key of your Dropbox app (letters and digits)")
		}
		state, u := dropboxStart(userOf(r), key)
		return map[string]string{"state": state, "url": u}, nil
	})
	s.user("POST /api/migrations/dropbox/token", func(r *http.Request) (any, error) {
		var req struct {
			State string `json:"state"`
			Code  string `json:"code"`
		}
		if err := decode(r, &req); err != nil {
			return nil, err
		}
		tok, key, err := dropboxFinish(r.Context(), userOf(r), req.State, req.Code)
		if err != nil {
			return nil, err
		}
		s.audit(r, "migration", "Dropbox account connected for an import")
		// The task keeps the key (client_id): rclone renews the token with it.
		return map[string]string{"token": tok, "appKey": key}, nil
	})
}
