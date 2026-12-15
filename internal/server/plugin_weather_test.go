package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestWeatherSettings(t *testing.T) {
	for _, s := range []weatherSettings{{true, "Berlin", "DE"}, {true, "46047", "DE"}, {true, "München, Bayern", "DE"}} {
		if !validWeatherSettings(s) {
			t.Fatal("valid place rejected")
		}
	}
	for _, s := range []weatherSettings{{false, "Berlin", "DE"}, {true, "https://localhost", "DE"}, {true, "Berlin", "DEU"}, {true, "", "DE"}} {
		if validWeatherSettings(s) {
			t.Fatal("invalid place accepted")
		}
	}
}
func TestWeatherCacheDate(t *testing.T) {
	now := time.Date(2026, 12, 15, 23, 30, 0, 0, time.UTC)
	v := weatherResult{Timezone: "Europe/Berlin", Days: []weatherDay{{Date: "2026-12-16"}, {Date: "2026-12-17"}, {Date: "2026-12-18"}}}
	if !weatherCurrent(v, now) {
		t.Fatal("location date rejected")
	}
	v.Days[0].Date = "2026-12-15"
	if weatherCurrent(v, now) {
		t.Fatal("old date accepted")
	}
}

type weatherTestTransport func(*http.Request) (*http.Response, error)

func (f weatherTestTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestWeatherProviderContract(t *testing.T) {
	calls := 0
	now := time.Now().UTC()
	dates := []string{now.Format("2006-01-02"), now.AddDate(0, 0, 1).Format("2006-01-02"), now.AddDate(0, 0, 2).Format("2006-01-02")}
	client := &http.Client{Transport: weatherTestTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var body string
		if r.URL.Host == "geocoding-api.open-meteo.com" {
			if r.URL.Scheme != "https" || r.URL.Path != "/v1/search" || r.URL.Query().Get("name") != "46047" || r.URL.Query().Get("countryCode") != "DE" {
				t.Fatal("unexpected geocoding request")
			}
			body = `{"results":[{"name":"Oberhausen","admin1":"North Rhine-Westphalia","country":"Germany","latitude":51.47,"longitude":6.85}]}`
		} else if r.URL.Host == "api.open-meteo.com" {
			if r.URL.Scheme != "https" || r.URL.Path != "/v1/forecast" || r.URL.Query().Get("forecast_days") != "3" || r.URL.Query().Has("name") || r.URL.Query().Get("latitude") != "51.47" {
				t.Fatal("unexpected forecast request")
			}
			blob, _ := json.Marshal(map[string]any{"timezone": "UTC", "daily": map[string]any{"time": dates, "weather_code": []any{0, 63, nil}, "temperature_2m_min": []any{3, 5, nil}, "temperature_2m_max": []any{12, 10, nil}, "precipitation_probability_max": []any{0, 95, nil}, "wind_speed_10m_max": []any{8, 20, nil}, "uv_index_max": []any{3, 1, nil}, "sunrise": []any{dates[0] + "T07:00", dates[1] + "T07:00", nil}, "sunset": []any{dates[0] + "T17:00", dates[1] + "T17:00", nil}}})
			body = string(blob)
		} else {
			t.Fatal("unexpected host")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	l, err := weatherLookup(context.Background(), client, weatherSettings{true, "46047", "DE"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := weatherFetch(context.Background(), client, l)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || v.Hemisphere != "north" || len(v.Days) != 3 || v.Days[0].Code == nil || *v.Days[0].Code != 0 || v.Days[2].Code != nil || v.Days[2].Max != nil {
		t.Fatal("invalid decoded forecast")
	}
}
