// Package weather reads the current weather for the TV screen saver from
// Open-Meteo (https://open-meteo.com): free for non-commercial use, no key,
// data under CC BY 4.0 (the screen saver credits it). Answers are cached and
// the service is asked at most every 30 minutes per place; offline, the last
// answer is kept a few hours, then the weather is simply not shown.
package weather

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Default addresses (Open-Meteo's documentation: /en/docs and
// /en/docs/geocoding-api).
const (
	ForecastURL  = "https://api.open-meteo.com/v1/forecast"
	GeocodingURL = "https://geocoding-api.open-meteo.com/v1/search"
)

// Refresh is the shortest time between two calls for the same place, and
// MaxAge how long an answer is shown when the service cannot be reached.
const (
	Refresh = 30 * time.Minute
	MaxAge  = 3 * time.Hour
)

// Current is the weather now at a place.
type Current struct {
	Temperature float64   `json:"temperature"`
	Unit        string    `json:"unit"` // °C or °F
	Code        int       `json:"code"` // WMO weather code
	Fetched     time.Time `json:"fetched"`
}

// Client fetches and caches the weather (one per daemon).
type Client struct {
	HTTP *http.Client
	Now  func() time.Time

	mu    sync.Mutex
	cache map[string]entry
}

type entry struct {
	cur     *Current
	asked   time.Time // last call, answered or not
	fetched time.Time // last answer
}

// New returns a client with a short timeout.
func New() *Client {
	return &Client{HTTP: &http.Client{Timeout: 10 * time.Second}, Now: time.Now, cache: map[string]entry{}}
}

// ValidCoords: a place on Earth.
func ValidCoords(lat, lon float64) bool {
	return !math.IsNaN(lat) && !math.IsNaN(lon) && lat >= -90 && lat <= 90 && lon >= -180 && lon <= 180 && (lat != 0 || lon != 0)
}

// ValidBase checks an Open-Meteo compatible forecast address.
func ValidBase(base string) error {
	if base == "" {
		return nil
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the weather address must be an http(s) address without parameters")
	}
	return nil
}

// ForecastQuery is the address asked for the current weather.
func ForecastQuery(base string, lat, lon float64, fahrenheit bool) string {
	if base == "" {
		base = ForecastURL
	}
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 4, 64))
	q.Set("current", "temperature_2m,weather_code")
	q.Set("timezone", "auto")
	if fahrenheit {
		q.Set("temperature_unit", "fahrenheit")
	}
	return base + "?" + q.Encode()
}

// Get returns the current weather at lat, lon: from the cache when it was
// asked less than Refresh ago, else from the service. nil, without error,
// when nothing recent enough is known (offline): the screen saver then
// shows no weather.
func (c *Client) Get(ctx context.Context, base string, lat, lon float64, fahrenheit bool) *Current {
	if !ValidCoords(lat, lon) || ValidBase(base) != nil {
		return nil
	}
	key := ForecastQuery(base, lat, lon, fahrenheit)
	now := c.Now()
	c.mu.Lock()
	e := c.cache[key]
	if !e.asked.IsZero() && now.Sub(e.asked) < Refresh {
		c.mu.Unlock()
		return fresh(e, now)
	}
	// Asked now, whatever the answer: a failing service is not called again
	// before Refresh.
	e.asked = now
	c.cache[key] = e
	c.mu.Unlock()

	cur, err := c.fetch(ctx, key, fahrenheit)
	c.mu.Lock()
	defer c.mu.Unlock()
	e = c.cache[key]
	if err == nil {
		cur.Fetched = now
		e.cur, e.fetched = cur, now
		c.cache[key] = e
	}
	return fresh(e, now)
}

func fresh(e entry, now time.Time) *Current {
	if e.cur == nil || now.Sub(e.fetched) > MaxAge {
		return nil
	}
	cp := *e.cur
	return &cp
}

func (c *Client) fetch(ctx context.Context, u string, fahrenheit bool) (*Current, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("weather service: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Current *struct {
			Temperature *float64 `json:"temperature_2m"`
			Code        *int     `json:"weather_code"`
		} `json:"current"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	if out.Current == nil || out.Current.Temperature == nil || out.Current.Code == nil {
		return nil, errors.New("weather service: no current weather in the answer")
	}
	unit := "°C"
	if fahrenheit {
		unit = "°F"
	}
	return &Current{Temperature: math.Round(*out.Current.Temperature*10) / 10, Unit: unit, Code: *out.Current.Code}, nil
}

// Place is a result of the city search.
type Place struct {
	Name    string  `json:"name"`
	Region  string  `json:"region,omitempty"`
	Country string  `json:"country,omitempty"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// Search finds places by name with Open-Meteo's geocoding (GeoNames data),
// names in lang. base: the geocoding address ("" for Open-Meteo's).
func (c *Client) Search(ctx context.Context, base, name, lang string) ([]Place, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return nil, errors.New("type the name of a city")
	}
	if base == "" {
		base = GeocodingURL
	}
	q := url.Values{}
	q.Set("name", name)
	q.Set("count", "8")
	q.Set("format", "json")
	if lang != "" {
		q.Set("language", lang)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, errors.New("the weather service cannot be reached: enter the coordinates instead")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("weather service: HTTP %d", resp.StatusCode)
	}
	var out struct {
		Results []struct {
			Name      string  `json:"name"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
			Country   string  `json:"country"`
			Admin1    string  `json:"admin1"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return nil, err
	}
	list := []Place{}
	for _, r := range out.Results {
		if ValidCoords(r.Latitude, r.Longitude) && r.Name != "" {
			list = append(list, Place{Name: r.Name, Region: r.Admin1, Country: r.Country, Lat: r.Latitude, Lon: r.Longitude})
		}
	}
	return list, nil
}
