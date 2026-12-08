package weather

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeMeteo answers like api.open-meteo.com; down makes it fail.
func fakeMeteo(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Bool) {
	var calls atomic.Int32
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if down.Load() {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		q := r.URL.Query()
		if r.URL.Path == "/v1/search" {
			if q.Get("name") != "Lyon" || q.Get("language") != "fr" {
				t.Errorf("search query %v", q)
			}
			w.Write([]byte(`{"results":[{"id":2996944,"name":"Lyon","latitude":45.74846,"longitude":4.84671,"country":"France","admin1":"Auvergne-Rhône-Alpes"},{"name":"Nowhere","latitude":0,"longitude":0}]}`))
			return
		}
		if q.Get("current") != "temperature_2m,weather_code" || q.Get("latitude") != "45.7485" || q.Get("longitude") != "4.8467" || q.Get("timezone") != "auto" {
			t.Errorf("forecast query %v", q)
		}
		temp := "12.34"
		if q.Get("temperature_unit") == "fahrenheit" {
			temp = "54.2"
		}
		w.Write([]byte(`{"latitude":45.75,"longitude":4.85,"current_units":{"temperature_2m":"°C"},"current":{"time":"2026-12-08T14:00","interval":900,"temperature_2m":` + temp + `,"weather_code":3}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls, &down
}

func TestGetCachesAndRefreshes(t *testing.T) {
	srv, calls, down := fakeMeteo(t)
	c := New()
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	c.Now = func() time.Time { return now }
	base := srv.URL + "/v1/forecast"
	ctx := context.Background()

	cur := c.Get(ctx, base, 45.74846, 4.84671, false)
	if cur == nil || cur.Temperature != 12.3 || cur.Code != 3 || cur.Unit != "°C" {
		t.Fatalf("current %+v", cur)
	}
	// Within 30 minutes: from the cache.
	now = now.Add(29 * time.Minute)
	if c.Get(ctx, base, 45.74846, 4.84671, false) == nil || calls.Load() != 1 {
		t.Errorf("not cached: %d calls", calls.Load())
	}
	// After 30 minutes: asked again.
	now = now.Add(2 * time.Minute)
	c.Get(ctx, base, 45.74846, 4.84671, false)
	if calls.Load() != 2 {
		t.Errorf("not refreshed: %d calls", calls.Load())
	}
	// Offline: the last answer is kept, the service is not hammered.
	down.Store(true)
	now = now.Add(31 * time.Minute)
	if c.Get(ctx, base, 45.74846, 4.84671, false) == nil {
		t.Error("recent answer dropped while offline")
	}
	for i := 0; i < 5; i++ {
		c.Get(ctx, base, 45.74846, 4.84671, false)
	}
	if calls.Load() != 3 {
		t.Errorf("failing service called %d times", calls.Load())
	}
	// Offline for long: nothing is shown, no error.
	now = now.Add(4 * time.Hour)
	if cur := c.Get(ctx, base, 45.74846, 4.84671, false); cur != nil {
		t.Errorf("stale weather shown: %+v", cur)
	}
	// Fahrenheit is another query.
	down.Store(false)
	if cur := c.Get(ctx, base, 45.74846, 4.84671, true); cur == nil || cur.Unit != "°F" || cur.Temperature != 54.2 {
		t.Errorf("fahrenheit %+v", cur)
	}
}

func TestGetUnreachable(t *testing.T) {
	c := New()
	c.HTTP.Timeout = time.Second
	// A closed port: no answer, no error, no weather.
	if cur := c.Get(context.Background(), "http://127.0.0.1:1/v1/forecast", 45.7, 4.8, false); cur != nil {
		t.Errorf("weather without a service: %+v", cur)
	}
	// No place chosen, or a bad address: not even asked.
	if c.Get(context.Background(), "", 0, 0, false) != nil || c.Get(context.Background(), "ftp://x", 45, 4, false) != nil {
		t.Error("weather without a place")
	}
}

func TestDefaultQuery(t *testing.T) {
	u := ForecastQuery("", 48.8566, 2.3522, false)
	if !strings.HasPrefix(u, "https://api.open-meteo.com/v1/forecast?") || !strings.Contains(u, "current=temperature_2m%2Cweather_code") || strings.Contains(u, "apikey") {
		t.Errorf("query %s", u)
	}
}

func TestSearch(t *testing.T) {
	srv, _, _ := fakeMeteo(t)
	c := New()
	list, err := c.Search(context.Background(), srv.URL+"/v1/search", "Lyon", "fr")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "Lyon" || list[0].Country != "France" || list[0].Lat != 45.74846 {
		t.Errorf("places %+v", list)
	}
	if _, err := c.Search(context.Background(), srv.URL+"/v1/search", "  ", "fr"); err == nil {
		t.Error("empty name accepted")
	}
}

func TestValidBase(t *testing.T) {
	for base, ok := range map[string]bool{
		"":                                       true,
		"https://api.open-meteo.com/v1/forecast": true,
		"http://192.0.2.10:8080/v1/forecast":     true,
		"ftp://x/y":                              false,
		"https://u:p@x/v1/forecast":              false,
		"https://x/v1/forecast?apikey=1":         false,
	} {
		if (ValidBase(base) == nil) != ok {
			t.Errorf("%q: want ok=%v", base, ok)
		}
	}
}
