package mediasrv

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Plex is a Plex Media Server, signed in once it is claimed: its own
// account token (PlexOnlineToken of Preferences.xml) is accepted from the
// NAS itself.
type Plex struct {
	Base  string
	Token string
	HTTP  *http.Client
}

// PlexTV is plex.tv (tests point it at a fake server).
var PlexTV = "https://plex.tv"

// PlexPrefsPath is Preferences.xml under a Plex data folder: the package's
// /var/lib/plexmediaserver, or the container's /config.
func PlexPrefsPath(dataDir string) string {
	return dataDir + "/Library/Application Support/Plex Media Server/Preferences.xml"
}

var claimRe = regexp.MustCompile(`^claim-[A-Za-z0-9_-]{10,64}$`)

// ValidClaim checks a claim code copied from plex.tv/claim.
func ValidClaim(c string) error {
	if !claimRe.MatchString(c) {
		return errors.New("paste the code shown on plex.tv/claim (it starts with claim-)")
	}
	return nil
}

// Prefs are the attributes of Preferences.xml, in their order.
type Prefs []xml.Attr

// ParsePrefs reads Preferences.xml (a single Preferences element whose
// attributes are the settings).
func ParsePrefs(data []byte) (Prefs, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	for {
		t, err := d.Token()
		if err != nil {
			return nil, fmt.Errorf("Preferences.xml: %w", err)
		}
		if se, ok := t.(xml.StartElement); ok {
			if se.Name.Local != "Preferences" {
				return nil, errors.New("Preferences.xml: no Preferences element")
			}
			return Prefs(se.Attr), nil
		}
	}
}

// Get returns a setting.
func (p Prefs) Get(k string) string {
	for _, a := range p {
		if a.Name.Local == k {
			return a.Value
		}
	}
	return ""
}

// Set changes or adds a setting.
func (p Prefs) Set(k, v string) Prefs {
	for i, a := range p {
		if a.Name.Local == k {
			p[i].Value = v
			return p
		}
	}
	return append(p, xml.Attr{Name: xml.Name{Local: k}, Value: v})
}

// Bytes renders Preferences.xml again.
func (p Prefs) Bytes() []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>` + "\n<Preferences")
	for _, a := range p {
		b.WriteString(" " + a.Name.Local + `="`)
		_ = xml.EscapeText(&b, []byte(a.Value))
		b.WriteString(`"`)
	}
	b.WriteString("/>\n")
	return b.Bytes()
}

// FixContainerPaths drops the settings that point into a container (the
// transcoder's temporary folder) after a move to the package.
func (p Prefs) FixContainerPaths() Prefs {
	out := p[:0:0]
	for _, a := range p {
		if a.Name.Local == "TranscoderTempDirectory" && containerPath(a.Value) {
			continue
		}
		out = append(out, a)
	}
	return out
}

// Claimed tells whether the server is linked to a Plex account.
func (p Prefs) Claimed() bool { return p.Get("PlexOnlineToken") != "" }

var tokenRe = regexp.MustCompile(`<authentication-token>([A-Za-z0-9_-]+)</authentication-token>|authToken="([A-Za-z0-9_-]+)"`)

// ExchangeClaim trades a claim code for the server's account token at
// plex.tv, as Plex's own Docker image does on its first start.
func ExchangeClaim(ctx context.Context, hc *http.Client, prefs Prefs, claim string) (string, error) {
	if err := ValidClaim(claim); err != nil {
		return "", err
	}
	client := prefs.Get("ProcessedMachineIdentifier")
	if client == "" {
		client = prefs.Get("MachineIdentifier")
	}
	if client == "" {
		return "", errors.New("Plex has not started yet: wait a minute and try again")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", PlexTV+"/api/claim/exchange?"+url.Values{"token": {claim}}.Encode(), nil)
	if err != nil {
		return "", err
	}
	for k, v := range map[string]string{"X-Plex-Client-Identifier": client, "X-Plex-Product": "Plex Media Server", "X-Plex-Version": "1.1",
		"X-Plex-Provides": "server", "X-Plex-Platform": "Linux", "X-Plex-Platform-Version": "1.0", "X-Plex-Device-Name": "PlexMediaServer", "X-Plex-Device": "Linux"} {
		req.Header.Set(k, v)
	}
	if hc == nil {
		hc = &http.Client{Timeout: 30 * time.Second}
	}
	res, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("plex.tv could not be reached: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode >= 300 {
		return "", errors.New("plex.tv refused the code: it is valid for 4 minutes, get a new one on plex.tv/claim")
	}
	m := tokenRe.FindSubmatch(data)
	if m == nil {
		return "", errors.New("plex.tv gave no token")
	}
	if len(m[1]) > 0 {
		return string(m[1]), nil
	}
	return string(m[2]), nil
}

func (c *Plex) do(ctx context.Context, method, path string, q url.Values, out any) error {
	if q == nil {
		q = url.Values{}
	}
	u := strings.TrimRight(c.Base, "/") + path + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u, nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Plex-Token", c.Token)
	req.Header.Set("Accept", "application/xml")
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	res, err := hc.Do(req)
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
	if out != nil {
		return xml.Unmarshal(data, out)
	}
	return nil
}

// WaitReady waits until the server answers /identity.
func (c *Plex) WaitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		err := c.do(ctx, "GET", "/identity", nil, nil)
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Plex did not answer in %s: %w", timeout, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

// PlexSection is a library of Plex.
type PlexSection struct {
	Title     string `xml:"title,attr"`
	Type      string `xml:"type,attr"`
	Locations []struct {
		Path string `xml:"path,attr"`
	} `xml:"Location"`
}

// Sections lists the libraries.
func (c *Plex) Sections(ctx context.Context) ([]PlexSection, error) {
	var mc struct {
		Dirs []PlexSection `xml:"Directory"`
	}
	err := c.do(ctx, "GET", "/library/sections", nil, &mc)
	return mc.Dirs, err
}

// plexKinds: section type, agent and scanner of each library kind (Plex
// has no mixed library: a whole media share is a films library).
var plexKinds = map[string][3]string{
	KindMovies: {"movie", "tv.plex.agents.movie", "Plex Movie"},
	KindMixed:  {"movie", "tv.plex.agents.movie", "Plex Movie"},
	KindShows:  {"show", "tv.plex.agents.series", "Plex TV Series"},
	KindMusic:  {"artist", "tv.plex.agents.music", "Plex Music"},
	KindPhotos: {"photo", "com.plexapp.agents.none", "Plex Photo Scanner"},
}

// SectionQuery is the query that creates a library.
func SectionQuery(name, kind, language string, paths []string) url.Values {
	k, ok := plexKinds[kind]
	if !ok {
		k = plexKinds[KindMovies]
	}
	q := url.Values{"name": {name}, "type": {k[0]}, "agent": {k[1]}, "scanner": {k[2]}, "language": {language}}
	for _, p := range paths {
		q.Add("location", p)
	}
	return q
}

// AddSection creates a library.
func (c *Plex) AddSection(ctx context.Context, name, kind, language string, paths []string) error {
	return c.do(ctx, "POST", "/library/sections", SectionQuery(name, kind, language, paths), nil)
}

// MissingSections keeps the planned libraries Plex does not have yet.
func MissingSections(have []PlexSection, plan []Library, path func(string) string) []Library {
	var vf []VirtualFolder
	for _, h := range have {
		v := VirtualFolder{Name: h.Title}
		for _, l := range h.Locations {
			v.Locations = append(v.Locations, l.Path)
		}
		vf = append(vf, v)
	}
	return MissingLibraries(vf, plan, path)
}

// SetHW turns hardware transcoding on or off (Plex uses it with a Plex
// Pass; the setting is kept either way).
func (c *Plex) SetHW(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	return c.do(ctx, "PUT", "/:/prefs", url.Values{"HardwareAcceleratedCodecs": {v}, "HardwareAcceleratedEncoders": {v}}, nil)
}

// plexLanguages: the metadata languages Plex knows, by the NAS's language.
var plexLanguages = []string{"en-US", "fr-FR", "de-DE", "es-ES", "it-IT", "nl-NL", "pt-BR", "pl-PL", "zh-CN"}

// Culture returns the language and country of the media servers' metadata
// for the NAS's interface language ("fr" → fr-FR, FR).
func Culture(lang string) (culture, country string) {
	lang = strings.ToLower(strings.TrimSpace(lang))
	for _, c := range plexLanguages {
		if strings.HasPrefix(strings.ToLower(c), lang+"-") || strings.EqualFold(c, lang) {
			_, cc, _ := strings.Cut(c, "-")
			return c, cc
		}
	}
	return "en-US", "US"
}
