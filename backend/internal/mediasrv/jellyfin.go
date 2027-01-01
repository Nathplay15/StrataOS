package mediasrv

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Jellyfin talks to a Jellyfin server's HTTP API (from the NAS itself,
// http://127.0.0.1:<port>). Token is an API key or a user's access token.
type Jellyfin struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// JellyfinApp is the name StrataOS's API key carries in Jellyfin.
const JellyfinApp = "StrataOS"

// ErrStatus is an HTTP error of a media server.
type ErrStatus struct {
	Code int
	Body string
}

func (e *ErrStatus) Error() string {
	return fmt.Sprintf("the media server answered %d: %s", e.Code, strings.TrimSpace(e.Body))
}

func (c *Jellyfin) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Jellyfin) auth() string {
	a := `MediaBrowser Client="StrataOS", Device="NAS", DeviceId="strataos-nas", Version="1.0"`
	if c.Token != "" {
		a += `, Token="` + c.Token + `"`
	}
	return a
}

func (c *Jellyfin) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	u := strings.TrimRight(c.Base, "/") + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var payload []byte
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = b
	}
	// Jellyfin answers 503 while it starts (its page "server is starting"),
	// also after it answered once when its container was just recreated,
	// and refuses connections while it restarts: asked again for a while.
	deadline := time.Now().Add(jellyfinStartWait)
	for {
		var rd io.Reader
		if payload != nil {
			rd = bytes.NewReader(payload)
		}
		req, err := http.NewRequestWithContext(ctx, method, u, rd)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", c.auth())
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, err := c.client().Do(req)
		if err != nil {
			// Refused: Jellyfin is (re)starting and the request never
			// reached it, so it is safe to send again.
			if errors.Is(err, syscall.ECONNREFUSED) && time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(2 * time.Second):
				}
				continue
			}
			return err
		}
		data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
		res.Body.Close()
		if res.StatusCode == http.StatusServiceUnavailable && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
			continue
		}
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
}

// jellyfinStartWait is how long a 503 or a refused connection (Jellyfin
// starting) is waited out.
var jellyfinStartWait = 2 * time.Minute

// JellyfinInfo is GET /System/Info/Public.
type JellyfinInfo struct {
	ServerName             string `json:"ServerName"`
	Version                string `json:"Version"`
	ID                     string `json:"Id"`
	StartupWizardCompleted bool   `json:"StartupWizardCompleted"`
}

// Info returns the public information of the server.
func (c *Jellyfin) Info(ctx context.Context) (JellyfinInfo, error) {
	var i JellyfinInfo
	err := c.do(ctx, "GET", "/System/Info/Public", nil, nil, &i)
	return i, err
}

// WaitReady waits until the server answers (it takes a while to start the
// first time), up to timeout.
func (c *Jellyfin) WaitReady(ctx context.Context, timeout time.Duration) (JellyfinInfo, error) {
	deadline := time.Now().Add(timeout)
	for {
		i, err := c.Info(ctx)
		if err == nil {
			return i, nil
		}
		if time.Now().After(deadline) {
			return i, fmt.Errorf("Jellyfin did not answer in %s: %w", timeout, err)
		}
		select {
		case <-ctx.Done():
			return i, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// Startup is the first-run wizard's answers.
type Startup struct {
	Culture  string // UI and metadata language, e.g. fr-FR
	Country  string // metadata country, e.g. FR
	Admin    string
	Password string
}

// CompleteStartup answers the first-run wizard: language, the
// administrator's account, remote access (no UPnP), then marks it done.
func (c *Jellyfin) CompleteStartup(ctx context.Context, s Startup) error {
	lang, _, _ := strings.Cut(s.Culture, "-")
	if err := c.do(ctx, "POST", "/Startup/Configuration", nil, map[string]any{
		"UICulture": s.Culture, "MetadataCountryCode": s.Country, "PreferredMetadataLanguage": lang,
	}, nil); err != nil {
		return fmt.Errorf("language: %w", err)
	}
	// GET creates the first user; POST names it.
	var first map[string]any
	if err := c.do(ctx, "GET", "/Startup/User", nil, nil, &first); err != nil {
		return fmt.Errorf("first account: %w", err)
	}
	if err := c.do(ctx, "POST", "/Startup/User", nil, map[string]any{"Name": s.Admin, "Password": s.Password}, nil); err != nil {
		return fmt.Errorf("first account: %w", err)
	}
	if err := c.do(ctx, "POST", "/Startup/RemoteAccess", nil, map[string]any{"EnableRemoteAccess": true, "EnableAutomaticPortMapping": false}, nil); err != nil {
		return fmt.Errorf("remote access: %w", err)
	}
	if err := c.do(ctx, "POST", "/Startup/Complete", nil, nil, nil); err != nil {
		return fmt.Errorf("end of the wizard: %w", err)
	}
	return nil
}

// Login signs a user in and returns the access token.
func (c *Jellyfin) Login(ctx context.Context, user, password string) (string, error) {
	var res struct {
		AccessToken string `json:"AccessToken"`
	}
	if err := c.do(ctx, "POST", "/Users/AuthenticateByName", nil, map[string]string{"Username": user, "Pw": password}, &res); err != nil {
		return "", err
	}
	if res.AccessToken == "" {
		return "", errors.New("Jellyfin gave no access token")
	}
	return res.AccessToken, nil
}

// EnsureAPIKey returns StrataOS's API key, created when missing (the
// client must be signed in as an administrator).
func (c *Jellyfin) EnsureAPIKey(ctx context.Context) (string, error) {
	find := func() (string, error) {
		var res struct {
			Items []struct {
				AccessToken string `json:"AccessToken"`
				AppName     string `json:"AppName"`
			} `json:"Items"`
		}
		if err := c.do(ctx, "GET", "/Auth/Keys", nil, nil, &res); err != nil {
			return "", err
		}
		for _, k := range res.Items {
			if k.AppName == JellyfinApp && k.AccessToken != "" {
				return k.AccessToken, nil
			}
		}
		return "", nil
	}
	if k, err := find(); err != nil || k != "" {
		return k, err
	}
	if err := c.do(ctx, "POST", "/Auth/Keys", url.Values{"app": {JellyfinApp}}, nil, nil); err != nil {
		return "", err
	}
	k, err := find()
	if err == nil && k == "" {
		err = errors.New("Jellyfin did not create the API key")
	}
	return k, err
}

// VirtualFolder is a Jellyfin library.
type VirtualFolder struct {
	Name           string   `json:"Name"`
	Locations      []string `json:"Locations"`
	CollectionType string   `json:"CollectionType"`
}

// Libraries lists the libraries.
func (c *Jellyfin) Libraries(ctx context.Context) ([]VirtualFolder, error) {
	var out []VirtualFolder
	err := c.do(ctx, "GET", "/Library/VirtualFolders", nil, nil, &out)
	return out, err
}

// jellyfinType is the collection type of a library kind ("" for mixed).
func jellyfinType(kind string) string {
	switch kind {
	case KindPhotos:
		return "homevideos"
	case KindMixed:
		return ""
	}
	return kind
}

// AddLibrary creates a library over paths (as the server sees them).
func (c *Jellyfin) AddLibrary(ctx context.Context, name, kind string, paths []string) error {
	q := url.Values{"name": {name}, "refreshLibrary": {"true"}}
	if t := jellyfinType(kind); t != "" {
		q.Set("collectionType", t)
	}
	infos := []map[string]string{}
	for _, p := range paths {
		infos = append(infos, map[string]string{"Path": p})
	}
	return c.do(ctx, "POST", "/Library/VirtualFolders", q, map[string]any{"LibraryOptions": map[string]any{"PathInfos": infos}}, nil)
}

// MissingLibraries keeps the planned libraries the server does not have
// yet: none of its libraries has that name or one of those folders.
func MissingLibraries(have []VirtualFolder, plan []Library, path func(string) string) []Library {
	var out []Library
	for _, l := range plan {
		dup := false
		for _, h := range have {
			if strings.EqualFold(h.Name, l.Name) {
				dup = true
			}
			for _, p := range l.Paths {
				if slices.Contains(h.Locations, path(p)) {
					dup = true
				}
			}
		}
		if !dup {
			out = append(out, l)
		}
	}
	return out
}

// HW is the hardware transcoding to set, from the graphics card found.
type HW struct {
	Method   string   `json:"method"` // qsv | vaapi | "" (none)
	Device   string   `json:"device,omitempty"`
	Decode   []string `json:"decode"` // codecs as the gpu package names them (H.264, HEVC…)
	HEVC     bool     `json:"hevc"`   // may encode HEVC
	LowPower bool     `json:"lowPower,omitempty"`
}

// jellyfinCodecs maps the gpu package's codec names to Jellyfin's.
var jellyfinCodecs = map[string]string{"H.264": "h264", "HEVC": "hevc", "MPEG-2": "mpeg2video", "VC-1": "vc1", "VP8": "vp8", "VP9": "vp9", "AV1": "av1"}

// ApplyHW sets hw on Jellyfin's encoding options (the other options are
// kept as they are). An empty Method turns hardware transcoding off.
func ApplyHW(opts map[string]any, hw HW) map[string]any {
	if opts == nil {
		opts = map[string]any{}
	}
	// A transcoding folder of a container (after a move to the package)
	// does not exist here: back to the default.
	if p, _ := opts["TranscodingTempPath"].(string); containerPath(p) {
		opts["TranscodingTempPath"] = ""
	}
	if hw.Method == "" {
		opts["HardwareAccelerationType"] = "none"
		return opts
	}
	opts["HardwareAccelerationType"] = hw.Method
	opts["VaapiDevice"] = hw.Device
	opts["EnableHardwareEncoding"] = true
	codecs := []string{}
	for _, c := range hw.Decode {
		if j, ok := jellyfinCodecs[c]; ok && !slices.Contains(codecs, j) {
			codecs = append(codecs, j)
		}
	}
	opts["HardwareDecodingCodecs"] = codecs
	opts["EnableDecodingColorDepth10Hevc"] = slices.Contains(hw.Decode, "HEVC 10-bit")
	opts["EnableDecodingColorDepth10Vp9"] = slices.Contains(hw.Decode, "VP9 10-bit")
	opts["AllowHevcEncoding"] = hw.HEVC
	opts["EnableIntelLowPowerH264HwEncoder"] = hw.LowPower
	opts["EnableIntelLowPowerHevcHwEncoder"] = hw.LowPower && hw.HEVC
	return opts
}

// SetHW applies the hardware transcoding settings.
func (c *Jellyfin) SetHW(ctx context.Context, hw HW) error {
	var opts map[string]any
	if err := c.do(ctx, "GET", "/System/Configuration/encoding", nil, nil, &opts); err != nil {
		return err
	}
	return c.do(ctx, "POST", "/System/Configuration/encoding", nil, ApplyHW(opts, hw), nil)
}

// JellyfinUser is an account of the server.
type JellyfinUser struct {
	ID     string `json:"Id"`
	Name   string `json:"Name"`
	Policy struct {
		IsAdministrator bool `json:"IsAdministrator"`
	} `json:"Policy"`
}

// Users lists the accounts.
func (c *Jellyfin) Users(ctx context.Context) ([]JellyfinUser, error) {
	var out []JellyfinUser
	err := c.do(ctx, "GET", "/Users", nil, nil, &out)
	return out, err
}

// CreateUser creates an account (all libraries, not an administrator).
func (c *Jellyfin) CreateUser(ctx context.Context, name, password string) error {
	return c.do(ctx, "POST", "/Users/New", nil, map[string]string{"Name": name, "Password": password}, nil)
}

// LDAPPlugin is the official LDAP Authentication plugin (Jellyfin's own
// plugin repository, set by default in every server).
const (
	LDAPPluginName = "LDAP Authentication"
	LDAPPluginGUID = "958aad66-3784-4d2a-b89a-a7b6fab6e25c"
)

// LDAP is the directory the NAS is joined to, for the plugin.
type LDAP struct {
	URI, BaseDN, BindDN, BindPassword string
	StartTLS, Verify                  bool
}

// LDAPConfig renders the plugin's configuration from the NAS's directory
// (POSIX accounts, uid as the user name; accounts are created in Jellyfin
// at their first sign-in, with every library; nobody becomes an
// administrator through the directory).
func LDAPConfig(l LDAP) (map[string]any, error) {
	u, err := url.Parse(l.URI)
	if err != nil || (u.Scheme != "ldap" && u.Scheme != "ldaps") || u.Hostname() == "" {
		return nil, fmt.Errorf("invalid directory address %q", l.URI)
	}
	port := 389
	if u.Scheme == "ldaps" {
		port = 636
	}
	if p := u.Port(); p != "" {
		fmt.Sscan(p, &port)
	}
	return map[string]any{
		"LdapServer": u.Hostname(), "LdapPort": port,
		"UseSsl": u.Scheme == "ldaps", "UseStartTls": l.StartTLS, "SkipSslVerify": !l.Verify,
		"LdapBindUser": l.BindDN, "LdapBindPassword": l.BindPassword, "LdapBaseDn": l.BaseDN,
		"LdapSearchFilter": "(objectClass=posixAccount)", "LdapSearchAttributes": "uid, cn, mail",
		"LdapUsernameAttribute": "uid", "LdapUidAttribute": "uid",
		"LdapAdminFilter": "", "CreateUsersFromLdap": true, "AllowPassChange": false, "EnableAllFolders": true,
	}, nil
}

// pluginID finds an installed plugin's id by its GUID.
func (c *Jellyfin) pluginID(ctx context.Context, guid string) (string, error) {
	var ps []struct {
		ID string `json:"Id"`
	}
	if err := c.do(ctx, "GET", "/Plugins", nil, nil, &ps); err != nil {
		return "", err
	}
	want := strings.ReplaceAll(guid, "-", "")
	for _, p := range ps {
		if strings.EqualFold(strings.ReplaceAll(p.ID, "-", ""), want) {
			return p.ID, nil
		}
	}
	return "", nil
}

// InstallLDAP installs the LDAP plugin when missing; true when the server
// must restart before it can be configured.
func (c *Jellyfin) InstallLDAP(ctx context.Context) (bool, error) {
	id, err := c.pluginID(ctx, LDAPPluginGUID)
	if err != nil || id != "" {
		return false, err
	}
	if err := c.do(ctx, "POST", "/Packages/Installed/"+url.PathEscape(LDAPPluginName), url.Values{"assemblyGuid": {LDAPPluginGUID}}, nil, nil); err != nil {
		return false, err
	}
	return true, nil
}

// ConfigureLDAP writes the LDAP plugin's configuration.
func (c *Jellyfin) ConfigureLDAP(ctx context.Context, conf map[string]any) error {
	id, err := c.pluginID(ctx, LDAPPluginGUID)
	if err != nil {
		return err
	}
	if id == "" {
		return errors.New("the LDAP plugin is not loaded yet: restart Jellyfin")
	}
	return c.do(ctx, "POST", "/Plugins/"+url.PathEscape(id)+"/Configuration", nil, conf, nil)
}

// Restart asks the server to restart.
func (c *Jellyfin) Restart(ctx context.Context) error {
	return c.do(ctx, "POST", "/System/Restart", nil, nil, nil)
}
