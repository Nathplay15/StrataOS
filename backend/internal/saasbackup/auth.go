package saasbackup

// Signing in. StrataOS has no app of its own registered at Microsoft or
// Google (an app secret shipped in a public program would be anyone's), so
// the owner registers one, for free, in their own Microsoft or Google
// console, and gives its id here:
//
//   - Microsoft, one account (personal or work): "device code" sign-in
//     (RFC 8628): the NAS shows a short code, the owner types it at
//     microsoft.com/devicelogin and approves; the app must allow "public
//     client flows". No secret.
//   - Microsoft, a whole organisation: the app gets application
//     permissions with an administrator's consent and a secret
//     (client credentials): every user of the tenant can be read.
//   - Google, one account: Google refuses the device-code sign-in for mail
//     and Drive, so it is the "desktop app" sign-in: the owner opens a
//     Google page, approves, and Google sends the browser to
//     http://127.0.0.1:53682/?code=… which does not open (nothing listens
//     there): the owner copies that address back into the NAS.
//   - Google Workspace: a service account with domain-wide delegation; its
//     JSON key is pasted into the NAS, which then acts as each user.
//
// Every permission asked is read-only, plus, only when the owner wants to
// put files back into the account, the narrowest write permission.

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"strataos/internal/store"
)

// Data kinds.
const (
	Mail      = "mail"
	Contacts  = "contacts"
	Calendars = "calendars"
	Files     = "files"
)

var AllData = []string{Mail, Contacts, Calendars, Files}

// GoogleRedirect is the address Google sends the browser back to after
// the sign-in (a desktop app may only use the computer's own address).
const GoogleRedirect = "http://127.0.0.1:53682/"

// Scopes are the permissions asked, the least that reads the chosen data.
func Scopes(provider, mode string, data []string, writeBack bool) []string {
	has := func(d string) bool { return slices.Contains(data, d) }
	var out []string
	switch provider {
	case "microsoft":
		if mode == "org" {
			// Application permissions are granted in the portal; the token
			// asks for all of them at once.
			return []string{"https://graph.microsoft.com/.default"}
		}
		out = []string{"offline_access", "User.Read"}
		if has(Mail) {
			out = append(out, "Mail.Read")
		}
		if has(Contacts) {
			out = append(out, "Contacts.Read")
		}
		if has(Calendars) {
			out = append(out, "Calendars.Read")
		}
		if has(Files) {
			if writeBack {
				out = append(out, "Files.ReadWrite")
			} else {
				out = append(out, "Files.Read")
			}
		}
	case "google":
		if mode != "org" {
			out = []string{"openid", "email"}
		}
		g := "https://www.googleapis.com/auth/"
		if has(Mail) {
			out = append(out, g+"gmail.readonly")
			if writeBack {
				out = append(out, g+"gmail.insert")
			}
		}
		if has(Contacts) {
			out = append(out, g+"contacts.readonly")
		}
		if has(Calendars) {
			out = append(out, g+"calendar.readonly")
		}
		if has(Files) {
			out = append(out, g+"drive.readonly")
			if writeBack {
				out = append(out, g+"drive.file") // only the files the NAS puts back
			}
		}
	}
	return out
}

// GoogleDirectoryScope lists the users of a Workspace domain.
const GoogleDirectoryScope = "https://www.googleapis.com/auth/admin.directory.user.readonly"

// OrgScopes are the permissions an administrator grants for a whole
// organisation (shown in the guide of the connection).
func OrgScopes(provider string, data []string, writeBack bool) []string {
	if provider == "google" {
		return append(Scopes("google", "org", data, writeBack), GoogleDirectoryScope)
	}
	has := func(d string) bool { return slices.Contains(data, d) }
	out := []string{"User.Read.All"}
	if has(Mail) {
		out = append(out, "Mail.Read")
	}
	if has(Contacts) {
		out = append(out, "Contacts.Read")
	}
	if has(Calendars) {
		out = append(out, "Calendars.Read")
	}
	if has(Files) {
		if writeBack {
			out = append(out, "Files.ReadWrite.All")
		} else {
			out = append(out, "Files.Read.All")
		}
	}
	return out
}

// TokenResult is the answer of a token endpoint.
type TokenResult struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	IDToken      string `json:"id_token"`
	Scope        string `json:"scope"`
}

var (
	tenantRe = regexp.MustCompile(`^(common|organizations|consumers|[0-9a-fA-F-]{36}|[A-Za-z0-9.-]{3,200})$`)
	clientRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,200}$`)
)

// ValidClientID checks an app id pasted by the owner.
func ValidClientID(id string) bool { return clientRe.MatchString(id) }

// ValidTenant checks a Microsoft directory name or id.
func ValidTenant(t string) bool { return tenantRe.MatchString(t) }

func msToken(tenant string) string {
	return MSLogin + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/token"
}
func msDeviceURL(tenant string) string {
	return MSLogin + "/" + url.PathEscape(tenant) + "/oauth2/v2.0/devicecode"
}

// DeviceStart is a device-code sign-in in progress.
type DeviceStart struct {
	DeviceCode      string `json:"device_code"`
	UserCode        string `json:"user_code"`
	VerificationURI string `json:"verification_uri"`
	ExpiresIn       int    `json:"expires_in"`
	Interval        int    `json:"interval"`
}

// StartDevice asks Microsoft for a device code.
func StartDevice(ctx context.Context, tenant, clientID string, scopes []string) (*DeviceStart, error) {
	var d DeviceStart
	err := formPost(ctx, msDeviceURL(tenant), url.Values{"client_id": {clientID}, "scope": {strings.Join(scopes, " ")}}, &d)
	if err != nil {
		return nil, explainSignIn(err)
	}
	if d.DeviceCode == "" || d.UserCode == "" {
		return nil, fmt.Errorf("unexpected answer from Microsoft")
	}
	if d.Interval <= 0 {
		d.Interval = 5
	}
	return &d, nil
}

// ErrPending: the owner has not approved yet.
var ErrPending = errors.New("waiting for the approval")

// PollDevice asks once whether the device code was approved.
func PollDevice(ctx context.Context, tenant, clientID, deviceCode string) (*TokenResult, error) {
	var t TokenResult
	err := formPost(ctx, msToken(tenant), url.Values{
		"grant_type":  {"urn:ietf:params:oauth:grant-type:device_code"},
		"client_id":   {clientID},
		"device_code": {deviceCode},
	}, &t)
	var ae *APIError
	if errors.As(err, &ae) {
		switch ae.Code {
		case "authorization_pending", "slow_down":
			return nil, ErrPending
		case "authorization_declined":
			return nil, fmt.Errorf("the sign-in was refused")
		case "expired_token", "bad_verification_code":
			return nil, fmt.Errorf("the code expired: start again")
		}
		return nil, explainSignIn(err)
	}
	if err != nil {
		return nil, err
	}
	if t.AccessToken == "" || t.RefreshToken == "" {
		return nil, fmt.Errorf("Microsoft gave no lasting permission (offline_access): start again")
	}
	return &t, nil
}

// explainSignIn turns the usual OAuth errors of a wrong app setup into a sentence.
func explainSignIn(err error) error {
	var ae *APIError
	if !errors.As(err, &ae) {
		return err
	}
	switch ae.Code {
	case "invalid_client", "unauthorized_client":
		if strings.Contains(ae.Msg, "AADSTS7000218") || strings.Contains(ae.Msg, "client_assertion") {
			return fmt.Errorf("the app does not allow this sign-in: in its Authentication page, turn on \"Allow public client flows\"")
		}
		return fmt.Errorf("the app id (or its secret) is not accepted: check it in the console where you registered the app")
	case "invalid_scope":
		return fmt.Errorf("the app is not allowed these permissions: add them to the app, then try again")
	case "invalid_grant":
		return ErrReconnect
	case "invalid_request":
		if strings.Contains(ae.Msg, "AADSTS90002") || strings.Contains(ae.Msg, "AADSTS900023") {
			return fmt.Errorf("unknown directory (tenant): check its id")
		}
	}
	return err
}

// GoogleAuthURL is the Google page where the owner approves the access
// (PKCE S256 with verifier).
func GoogleAuthURL(clientID string, scopes []string, state, verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return q(GoogleAuth, "client_id", clientID, "redirect_uri", GoogleRedirect, "response_type", "code",
		"scope", strings.Join(scopes, " "), "access_type", "offline", "prompt", "consent", "include_granted_scopes", "false",
		"state", state, "code_challenge", base64.RawURLEncoding.EncodeToString(sum[:]), "code_challenge_method", "S256")
}

// ParseGoogleReturn reads the code (and state) from the address the
// browser was sent back to, or a bare code.
func ParseGoogleReturn(s string) (code, state string, err error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", "", fmt.Errorf("paste the address shown by the browser")
	}
	if !strings.Contains(s, "://") && !strings.Contains(s, "?") && !strings.Contains(s, "=") {
		return s, "", nil // the code alone
	}
	i := strings.Index(s, "?")
	if i < 0 {
		return "", "", fmt.Errorf("this address holds no code: copy the whole address of the page Google opened")
	}
	v, perr := url.ParseQuery(s[i+1:])
	if perr != nil {
		return "", "", fmt.Errorf("unreadable address")
	}
	if e := v.Get("error"); e != "" {
		if e == "access_denied" {
			return "", "", fmt.Errorf("the access was refused on Google's page")
		}
		return "", "", fmt.Errorf("Google answered: %s", e)
	}
	if v.Get("code") == "" {
		return "", "", fmt.Errorf("this address holds no code: copy the whole address of the page Google opened")
	}
	return v.Get("code"), v.Get("state"), nil
}

// GoogleExchange trades the code for tokens.
func GoogleExchange(ctx context.Context, clientID, secret, code, verifier string) (*TokenResult, error) {
	var t TokenResult
	err := formPost(ctx, GoogleToken, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"client_secret": {secret},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {GoogleRedirect},
	}, &t)
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) && ae.Code == "invalid_grant" {
			return nil, fmt.Errorf("this code was already used or expired: start the sign-in again")
		}
		return nil, explainSignIn(err)
	}
	if t.RefreshToken == "" {
		return nil, fmt.Errorf("Google gave no lasting permission: remove the app's access in your Google account (Security → Third-party access), then start again")
	}
	return &t, nil
}

// MissingScopes lists the asked scopes Google did not grant (the owner may
// untick some boxes on the consent page).
func MissingScopes(asked []string, granted string) []string {
	if granted == "" {
		return nil
	}
	g := strings.Fields(granted)
	var out []string
	for _, s := range asked {
		if s == "openid" || s == "email" || s == "offline_access" {
			continue
		}
		if !slices.Contains(g, s) {
			out = append(out, s)
		}
	}
	return out
}

// JWTEmail reads the email claim of an id_token (display only; it came
// from the provider over TLS).
func JWTEmail(idToken string) string {
	parts := strings.Split(idToken, ".")
	if len(parts) != 3 {
		return ""
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var c struct {
		Email string `json:"email"`
	}
	_ = json.Unmarshal(b, &c)
	return c.Email
}

// ServiceAccount is the JSON key file of a Google service account.
type ServiceAccount struct {
	Type         string `json:"type"`
	ClientEmail  string `json:"client_email"`
	ClientID     string `json:"client_id"`
	PrivateKey   string `json:"private_key"`
	PrivateKeyID string `json:"private_key_id"`
}

// ParseServiceAccount checks a pasted key file.
func ParseServiceAccount(raw string) (*ServiceAccount, error) {
	var sa ServiceAccount
	if err := json.Unmarshal([]byte(raw), &sa); err != nil {
		return nil, fmt.Errorf("this is not a key file (JSON) of a Google service account")
	}
	if sa.Type != "service_account" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return nil, fmt.Errorf("this is not a key file of a Google service account (type \"service_account\")")
	}
	if _, err := parseRSAKey(sa.PrivateKey); err != nil {
		return nil, err
	}
	return &sa, nil
}

func parseRSAKey(p string) (*rsa.PrivateKey, error) {
	blk, _ := pem.Decode([]byte(p))
	if blk == nil {
		return nil, fmt.Errorf("the private key of the service account is unreadable")
	}
	if k, err := x509.ParsePKCS8PrivateKey(blk.Bytes); err == nil {
		if rk, ok := k.(*rsa.PrivateKey); ok {
			return rk, nil
		}
	}
	if rk, err := x509.ParsePKCS1PrivateKey(blk.Bytes); err == nil {
		return rk, nil
	}
	return nil, fmt.Errorf("the private key of the service account is unreadable")
}

// serviceJWT is the signed assertion (RFC 7523) a service account trades
// for an access token acting as subject.
func serviceJWT(email, keyID, key, subject string, scopes []string, now time.Time) (string, error) {
	rk, err := parseRSAKey(key)
	if err != nil {
		return "", err
	}
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": keyID})
	claims, _ := json.Marshal(map[string]any{
		"iss": email, "sub": subject, "scope": strings.Join(scopes, " "), "aud": GoogleToken,
		"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	})
	in := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(in))
	sig, err := rsa.SignPKCS1v15(rand.Reader, rk, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return in + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ---- Connection: tokens of one account ----

type token struct {
	value   string
	expires time.Time
}

// Conn reads one account. OnRotate is called when the provider gave a new
// refresh token (the caller seals and saves it).
type Conn struct {
	A        store.SaaSAccount
	S        Secrets
	OnRotate func(Secrets)

	mu     sync.Mutex
	tokens map[string]token
}

// NewConn opens the secrets of an account.
func NewConn(a store.SaaSAccount) (*Conn, error) {
	s, err := Open(a.ID, a.Sealed)
	if err != nil {
		return nil, err
	}
	return &Conn{A: a, S: s}, nil
}

// tokenFor returns an access token acting as user (Google Workspace: the
// user's email; "" otherwise).
func (c *Conn) tokenFor(ctx context.Context, user string, scopes []string, force bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.tokens == nil {
		c.tokens = map[string]token{}
	}
	if t, ok := c.tokens[user]; ok && !force && time.Until(t.expires) > 2*time.Minute {
		return t.value, nil
	}
	var res TokenResult
	var err error
	a := &c.A
	switch {
	case a.Provider == "microsoft" && a.Mode == "org":
		err = formPost(ctx, msToken(a.TenantID), url.Values{
			"grant_type": {"client_credentials"}, "client_id": {a.ClientID}, "client_secret": {c.S.ClientSecret},
			"scope": {"https://graph.microsoft.com/.default"},
		}, &res)
	case a.Provider == "microsoft":
		err = formPost(ctx, msToken(a.TenantID), url.Values{
			"grant_type": {"refresh_token"}, "client_id": {a.ClientID}, "refresh_token": {c.S.Refresh},
			"scope": {strings.Join(Scopes("microsoft", "user", a.Data, a.WriteBack), " ")},
		}, &res)
	case a.Provider == "google" && a.Mode == "org":
		var jwt string
		jwt, err = serviceJWT(a.ServiceEmail, c.S.ServiceKeyID, c.S.ServiceKey, user, scopes, time.Now())
		if err == nil {
			err = formPost(ctx, GoogleToken, url.Values{
				"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {jwt},
			}, &res)
		}
	case a.Provider == "google":
		err = formPost(ctx, GoogleToken, url.Values{
			"grant_type": {"refresh_token"}, "client_id": {a.ClientID}, "client_secret": {c.S.ClientSecret},
			"refresh_token": {c.S.Refresh},
		}, &res)
	default:
		return "", fmt.Errorf("unknown provider")
	}
	if err != nil {
		var ae *APIError
		if errors.As(err, &ae) {
			switch ae.Code {
			case "invalid_grant", "invalid_client", "unauthorized_client", "interaction_required", "consent_required":
				if a.Mode == "org" {
					return "", fmt.Errorf("the organisation's app was refused (%s): check its secret or key, and the permissions granted by the administrator", ae.Code)
				}
				return "", ErrReconnect
			}
		}
		return "", err
	}
	if res.AccessToken == "" {
		return "", fmt.Errorf("no access token in the answer of the sign-in service")
	}
	if res.RefreshToken != "" && res.RefreshToken != c.S.Refresh && a.Mode != "org" {
		c.S.Refresh = res.RefreshToken
		if c.OnRotate != nil {
			c.OnRotate(c.S)
		}
	}
	if res.ExpiresIn <= 0 {
		res.ExpiresIn = 3600
	}
	c.tokens[user] = token{res.AccessToken, time.Now().Add(time.Duration(res.ExpiresIn) * time.Second)}
	return res.AccessToken, nil
}

// api is a client acting as user (Google Workspace subject, or "").
func (c *Conn) api(user string, scopes []string) *client {
	return &client{token: func(ctx context.Context, force bool) (string, error) { return c.tokenFor(ctx, user, scopes, force) }}
}
