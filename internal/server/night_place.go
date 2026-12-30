package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/store"
)

// nightPlaceAnswer is a place with today's sunrise and sunset, empty when the
// sun does not rise or set there today.
func nightPlaceAnswer(place *store.NightPlace, now time.Time) map[string]any {
	answer := map[string]any{"place": place, "sunrise": "", "sunset": ""}
	if place == nil {
		return answer
	}
	if sunrise, sunset, ok := store.SunMinutes(*place, now); ok {
		answer["sunrise"] = fmt.Sprintf("%02d:%02d", sunrise/60, sunrise%60)
		answer["sunset"] = fmt.Sprintf("%02d:%02d", sunset/60, sunset%60)
	}
	return answer
}

// registerNightPlaceRoutes: the place for "from sunset to sunrise". A search
// saves nothing, the place is saved with the display settings. A town name
// goes to Open-Meteo, a German postcode is looked up on the box.
func (a *API) registerNightPlaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/display/night-place", func(w http.ResponseWriter, _ *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("settings are not available"))
			return
		}
		settings, _, err := a.Store.LoadBoxSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, nightPlaceAnswer(settings.Display.NightPlace, time.Now()))
	})
	mux.HandleFunc("POST /api/admin/display/night-place/search", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Place string `json:"place"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		search := weatherSettings{Enabled: true, Place: strings.TrimSpace(body.Place)}
		if weatherGermanPostcode.MatchString(search.Place) {
			search.Country = "DE"
		}
		if !validWeatherSettings(search) {
			problem(w, http.StatusBadRequest, errors.New("a town or a German postcode is needed"))
			return
		}
		found, err := weatherLookup(r.Context(), weatherHTTP, search)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		parts := []string{found.Name}
		for _, part := range []string{found.Admin1, found.Country} {
			if part != "" && part != parts[len(parts)-1] {
				parts = append(parts, part)
			}
		}
		place := store.NormalizeBoxSettings(store.BoxSettings{Display: store.DisplaySettings{NightPlace: &store.NightPlace{
			Name: strings.Join(parts, ", "), Latitude: found.Latitude, Longitude: found.Longitude}}}).Display.NightPlace
		jsonResponse(w, http.StatusOK, nightPlaceAnswer(place, time.Now()))
	})
}
