package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strings"
	"time"

	"mupibox/internal/core"
)

// radioCatalogType plays a station straight from the Radio-Browser directory.
// The target carries the station ID only; the core looks up the address, so
// the display cannot hand over an arbitrary stream address.
const radioCatalogType = "radio-browser-station"

const mediaCatalogMaxStations = 200

var radioStationUUID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)

// publicRadioStream rejects directory entries that point at the box or the
// home network. Stations a parent enters by hand may still do so.
func publicRadioStream(raw string) bool {
	if validateRadioStreamURL(raw) != nil {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		ip = ip.Unmap()
		return ip.IsGlobalUnicast() && !ip.IsPrivate()
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".local") && !strings.HasSuffix(host, ".localhost")
}

func (a *API) rememberRadioStations(items []radioSearchItem) {
	state := &a.mediaCatalogState
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.stations == nil || len(state.stations)+len(items) > mediaCatalogMaxStations {
		state.stations = map[string]radioSearchItem{}
	}
	for _, item := range items {
		state.stations[item.StationUUID] = item
	}
}

func (a *API) searchRadioCatalogue(ctx context.Context, query string) ([]ProviderContentItem, error) {
	found, err := searchRadioBrowser(ctx, query)
	if err != nil {
		return nil, err
	}
	stations := make([]radioSearchItem, 0, len(found))
	for _, station := range found {
		station.StationUUID = strings.ToLower(station.StationUUID)
		if radioStationUUID.MatchString(station.StationUUID) && publicRadioStream(station.StreamURL) {
			stations = append(stations, station)
		}
	}
	a.prepareRadioSearchArtwork(ctx, stations)
	a.rememberRadioStations(stations)
	items := make([]ProviderContentItem, 0, len(stations))
	for _, station := range stations {
		item := providerContentBase("radio", "radio-station", station.StationUUID, "", station.Name,
			station.Country, station.CoverPreview, "", 0, CapabilitiesForKind("radio-station"), "", "")
		item.PlaybackTarget = &PlaybackTarget{Provider: "radio", Type: radioCatalogType, ID: station.StationUUID, Name: station.Name, Cover: station.CoverPreview}
		items = append(items, item)
	}
	return items, nil
}

// radioCatalogStation resolves a station ID, e.g. of a favourite saved
// earlier, from the last searches or from the directory.
func (a *API) radioCatalogStation(ctx context.Context, id string) (radioSearchItem, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if !radioStationUUID.MatchString(id) {
		return radioSearchItem{}, errors.New("radio station target is incomplete")
	}
	a.mediaCatalogState.mu.Lock()
	station, ok := a.mediaCatalogState.stations[id]
	a.mediaCatalogState.mu.Unlock()
	if ok {
		return station, nil
	}
	lastErr := errors.New("radio directory unavailable")
	for _, base := range radioBrowserBases(ctx) {
		row, err := fetchRadioBrowserStation(ctx, base, id)
		if err != nil {
			lastErr = err
			continue
		}
		station := radioSearchItem{StationUUID: id, Name: strings.TrimSpace(row.Name), StreamURL: strings.TrimSpace(row.URLResolved)}
		if station.StreamURL == "" {
			station.StreamURL = strings.TrimSpace(row.URL)
		}
		if !publicRadioStream(station.StreamURL) {
			return radioSearchItem{}, errors.New("radio station has no usable address")
		}
		a.rememberRadioStations([]radioSearchItem{station})
		return station, nil
	}
	return radioSearchItem{}, lastErr
}

func fetchRadioBrowserStation(ctx context.Context, base, id string) (radioBrowserStation, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/json/stations/byuuid/"+id, nil)
	if err != nil {
		return radioBrowserStation{}, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "MuPiBox-NG/0.1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return radioBrowserStation{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return radioBrowserStation{}, errors.New("radio directory returned " + resp.Status)
	}
	var rows []radioBrowserStation
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rows); err != nil {
		return radioBrowserStation{}, err
	}
	if len(rows) == 0 {
		return radioBrowserStation{}, errors.New("radio station not found in the directory")
	}
	return rows[0], nil
}

func (a *API) playRadioCatalogStation(ctx context.Context, target PlaybackTarget) error {
	if a.Player == nil {
		return errors.New("player unavailable")
	}
	station, err := a.radioCatalogStation(ctx, target.ID)
	if err != nil {
		return err
	}
	if err := a.pauseSpotifyIfPlaying("radio"); err != nil {
		return err
	}
	title := station.Name
	if title == "" {
		title = target.Name
	}
	cover := station.CoverPreview
	if cover == "" && strings.HasPrefix(target.Cover, "/api/artwork/") {
		cover = target.Cover
	}
	return a.Player.Execute(core.Command{Action: "radio", StreamURL: station.StreamURL, Title: title, TrackID: "radio-browser:" + station.StationUUID, Cover: cover})
}
