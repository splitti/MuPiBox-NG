package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

// Only the reviewed weather app can invoke this operation. The location is
// read from authenticated, owner-managed settings, never from plugin input.
type weatherSettings struct {
	Enabled bool   `json:"enabled"`
	Place   string `json:"place"`
	Country string `json:"country"`
}
type weatherLocation struct {
	Name      string  `json:"name"`
	Admin1    string  `json:"admin1"`
	Country   string  `json:"country"`
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}
type weatherDay struct {
	Date    string   `json:"date"`
	Code    *int     `json:"code"`
	Min     *float64 `json:"min"`
	Max     *float64 `json:"max"`
	Rain    *float64 `json:"rain"`
	Wind    *float64 `json:"wind"`
	UV      *float64 `json:"uv"`
	Sunrise string   `json:"sunrise"`
	Sunset  string   `json:"sunset"`
}

// weatherNow holds the measured-like values for the app's gauges. A value the
// provider did not send or that is implausible stays empty.
type weatherNow struct {
	Temperature   *float64 `json:"temperature"`
	Humidity      *float64 `json:"humidity"`
	Wind          *float64 `json:"wind"`
	WindDirection *float64 `json:"wind_direction"`
	Pressure      *float64 `json:"pressure"`
	Rain          *float64 `json:"rain"`
}
type weatherResult struct {
	Place      string       `json:"place"`
	Timezone   string       `json:"timezone"`
	Hemisphere string       `json:"hemisphere"`
	Updated    time.Time    `json:"updated"`
	Stale      bool         `json:"stale"`
	Days       []weatherDay `json:"days"`
	Current    *weatherNow  `json:"current,omitempty"`
}

var weatherPlacePattern = regexp.MustCompile(`^[\p{L}\p{M}\p{N} ,.'’()-]{2,80}$`)
var weatherCountryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

func validWeatherSettings(s weatherSettings) bool {
	return s.Enabled && weatherPlacePattern.MatchString(s.Place) &&
		(s.Country == "" || weatherCountryPattern.MatchString(s.Country))
}

// Fixed HTTPS endpoints only, no proxy, no redirect, no private-address
// connections. DNS is resolved once per dial and the checked IP is dialed.
var weatherHTTP = &http.Client{
	Timeout:       3 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("redirect denied") },
	Transport: &http.Transport{
		Proxy: nil, MaxIdleConns: 2, MaxIdleConnsPerHost: 1, IdleConnTimeout: 30 * time.Second,
		TLSHandshakeTimeout: 2 * time.Second, ResponseHeaderTimeout: 2 * time.Second,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil || port != "443" || (host != "api.open-meteo.com" && host != "geocoding-api.open-meteo.com") {
				return nil, errors.New("weather host denied")
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			dialer := net.Dialer{Timeout: 2 * time.Second}
			for _, ip := range ips {
				if !ip.IP.IsGlobalUnicast() || ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
				if err == nil {
					return conn, nil
				}
			}
			return nil, errors.New("weather connection unavailable")
		},
	},
}

func weatherJSON(ctx context.Context, client *http.Client, endpoint string, query url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?"+query.Encode(), nil)
	if err != nil {
		return errors.New("weather request unavailable")
	}
	req.Header.Set("Accept", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return errors.New("weather connection unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return errors.New("weather provider unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 128*1024+1))
	if err != nil || len(raw) > 128*1024 || json.Unmarshal(raw, out) != nil {
		return errors.New("invalid weather response")
	}
	return nil
}
func weatherLookup(ctx context.Context, client *http.Client, s weatherSettings) (weatherLocation, error) {
	// Numeric postcodes are not globally unique. Never silently choose another
	// country. Germany uses the bundled public centroid data because the
	// upstream location-name index does not cover all German postal codes.
	if weatherNumericPostcode.MatchString(s.Place) {
		if s.Country == "" {
			return weatherLocation{}, errors.New("postcode requires country code")
		}
		if s.Country == "DE" {
			location, found, err := weatherLookupGermanPostcode(s.Place)
			if err != nil {
				return weatherLocation{}, err
			}
			if !found {
				return weatherLocation{}, errors.New("place not found; check town or postcode")
			}
			return location, nil
		}
	}
	var geo struct {
		Results []weatherLocation `json:"results"`
	}
	q := url.Values{"name": {s.Place}, "count": {"10"}, "language": {"en"}, "format": {"json"}}
	if s.Country != "" {
		q.Set("countryCode", s.Country)
	}
	if err := weatherJSON(ctx, client, "https://geocoding-api.open-meteo.com/v1/search", q, &geo); err != nil {
		return weatherLocation{}, err
	}
	if len(geo.Results) == 0 {
		return weatherLocation{}, errors.New("place not found; check town or postcode")
	}
	// Prefer the provider's ranked result; display the full resolved location
	// prominently so owners can correct ambiguous names with postcode/region.
	l := geo.Results[0]
	if l.Name == "" || len(l.Name) > 120 || len(l.Admin1) > 120 || len(l.Country) > 120 ||
		l.Latitude < -90 || l.Latitude > 90 || l.Longitude < -180 || l.Longitude > 180 {
		return weatherLocation{}, errors.New("invalid weather location")
	}
	return l, nil
}
func weatherFetch(ctx context.Context, client *http.Client, l weatherLocation) (weatherResult, error) {
	var res struct {
		Timezone string `json:"timezone"`
		Current  *struct {
			Temperature   *float64 `json:"temperature_2m"`
			Humidity      *float64 `json:"relative_humidity_2m"`
			Wind          *float64 `json:"wind_speed_10m"`
			WindDirection *float64 `json:"wind_direction_10m"`
			Pressure      *float64 `json:"pressure_msl"`
			Rain          *float64 `json:"precipitation"`
		} `json:"current"`
		Daily struct {
			Time    []string   `json:"time"`
			Code    []*int     `json:"weather_code"`
			Min     []*float64 `json:"temperature_2m_min"`
			Max     []*float64 `json:"temperature_2m_max"`
			Rain    []*float64 `json:"precipitation_probability_max"`
			Wind    []*float64 `json:"wind_speed_10m_max"`
			UV      []*float64 `json:"uv_index_max"`
			Sunrise []string   `json:"sunrise"`
			Sunset  []string   `json:"sunset"`
		} `json:"daily"`
	}
	q := url.Values{"latitude": {strconv.FormatFloat(l.Latitude, 'f', 2, 64)}, "longitude": {strconv.FormatFloat(l.Longitude, 'f', 2, 64)},
		"timezone": {"auto"}, "forecast_days": {"3"}, "temperature_unit": {"celsius"}, "wind_speed_unit": {"kmh"},
		"current": {"temperature_2m,relative_humidity_2m,wind_speed_10m,wind_direction_10m,pressure_msl,precipitation"},
		"daily":   {"weather_code,temperature_2m_min,temperature_2m_max,precipitation_probability_max,wind_speed_10m_max,uv_index_max,sunrise,sunset"}}
	if err := weatherJSON(ctx, client, "https://api.open-meteo.com/v1/forecast", q, &res); err != nil {
		return weatherResult{}, err
	}
	d := res.Daily
	if len(d.Time) != 3 || len(d.Code) != 3 || len(d.Min) != 3 || len(d.Max) != 3 || len(d.Rain) != 3 || len(d.Wind) != 3 || len(d.UV) != 3 || len(d.Sunrise) != 3 || len(d.Sunset) != 3 {
		return weatherResult{}, errors.New("incomplete weather forecast")
	}
	zone, err := time.LoadLocation(res.Timezone)
	if err != nil {
		return weatherResult{}, errors.New("invalid forecast timezone")
	}
	now := time.Now()
	hemisphere := "north"
	if l.Latitude < 0 {
		hemisphere = "south"
	}
	out := weatherResult{Place: strings.Trim(strings.Join([]string{l.Name, l.Admin1, l.Country}, ", "), ", "), Timezone: res.Timezone, Hemisphere: hemisphere, Updated: now, Days: make([]weatherDay, 0, 3)}
	for i, date := range d.Time {
		if date != now.In(zone).AddDate(0, 0, i).Format("2006-01-02") {
			return weatherResult{}, errors.New("forecast date mismatch")
		}
		out.Days = append(out.Days, weatherDay{date, d.Code[i], d.Min[i], d.Max[i], d.Rain[i], d.Wind[i], d.UV[i], d.Sunrise[i], d.Sunset[i]})
	}
	if c := res.Current; c != nil {
		within := func(v *float64, low, high float64) *float64 {
			if v == nil || *v < low || *v > high {
				return nil
			}
			return v
		}
		out.Current = &weatherNow{Temperature: within(c.Temperature, -90, 65), Humidity: within(c.Humidity, 0, 100),
			Wind: within(c.Wind, 0, 450), WindDirection: within(c.WindDirection, 0, 360),
			Pressure: within(c.Pressure, 850, 1100), Rain: within(c.Rain, 0, 500)}
	}
	return out, nil
}

var weatherCache struct {
	sync.Mutex
	key     string
	value   weatherResult
	geo     weatherLocation
	geoAt   time.Time
	attempt time.Time
}

func weatherCurrent(v weatherResult, now time.Time) bool {
	zone, err := time.LoadLocation(v.Timezone)
	return err == nil && len(v.Days) == 3 && v.Days[0].Date == now.In(zone).Format("2006-01-02")
}
func getWeather(ctx context.Context, s weatherSettings) (weatherResult, error) {
	if !weatherCache.TryLock() {
		return weatherResult{}, errors.New("weather update already running")
	}
	defer weatherCache.Unlock()
	now := time.Now()
	key := s.Country + "\x00" + s.Place
	same := weatherCache.key == key
	cached := weatherCache.value
	usable := same && weatherCurrent(cached, now)
	if usable && now.Sub(cached.Updated) < 30*time.Minute {
		return cached, nil
	}
	fallback := func(err error) (weatherResult, error) {
		if usable && now.Sub(cached.Updated) < 6*time.Hour {
			cached.Stale = true
			return cached, nil
		}
		return weatherResult{}, err
	}
	if now.Sub(weatherCache.attempt) < time.Minute {
		return fallback(errors.New("weather retry later"))
	}
	weatherCache.attempt = now
	if !same {
		weatherCache.key = key
		weatherCache.value = weatherResult{}
		weatherCache.geoAt = time.Time{}
	}
	ctx, cancel := context.WithTimeout(ctx, 7*time.Second)
	defer cancel()
	if now.Sub(weatherCache.geoAt) > 24*time.Hour {
		geo, err := weatherLookup(ctx, weatherHTTP, s)
		if err != nil {
			return fallback(err)
		}
		weatherCache.geo = geo
		weatherCache.geoAt = now
	}
	v, err := weatherFetch(ctx, weatherHTTP, weatherCache.geo)
	if err != nil {
		return fallback(err)
	}
	weatherCache.value = v
	return v, nil
}
func (a *API) handlePluginWeather(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, payload json.RawMessage) {
	if string(payload) != "{}" && string(payload) != "null" && len(payload) != 0 {
		problem(w, 400, errors.New("weather accepts no parameters"))
		return
	}
	raw, _, err := manager.AppAdminSettingsGet(id)
	var settings weatherSettings
	if err != nil || json.Unmarshal(raw, &settings) != nil {
		problem(w, 403, errors.New("weather settings unavailable"))
		return
	}
	settings.Place = strings.TrimSpace(settings.Place)
	settings.Country = strings.ToUpper(strings.TrimSpace(settings.Country))
	if !validWeatherSettings(settings) {
		problem(w, 400, errors.New("weather disabled or location not configured"))
		return
	}
	result, err := getWeather(r.Context(), settings)
	if err != nil {
		problem(w, 503, fmt.Errorf("forecast unavailable: %w", err))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, 200, result)
}
