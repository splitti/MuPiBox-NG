package server

import (
	"errors"
	"net/http"
	"strings"
)

func (a *API) gamesEnabled() bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	return err == nil && ok && settings.Services.Games.Enabled && len(settings.Services.Games.AllowedGames) > 0
}

func (a *API) gameAllowed(id string) bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return false
	}
	return settings.Services.Games.Allows(id)
}

// Legacy note requests without a game ID come from Klang-Memory.
func (a *API) gameRequestAllowed(id string) bool {
	if id == "" {
		id = "memory"
	}
	return a.gameAllowed(id)
}

func (a *API) gamesItemsForRow(row HomeRowConfig) []HomeItem {
	if !a.gamesEnabled() {
		return []HomeItem{}
	}
	subtitles := map[string]string{
		"de": "Klang-Memory, Cover-Memory & mehr",
		"en": "Sound Memory, Cover Memory & more",
		"nl": "Geluidsmemory & meer",
		"fr": "Mémoire sonore & plus",
		"es": "Memoria sonora y más",
		"it": "Memory sonoro e altro",
		"sv": "Ljudmemory & mer",
	}
	language := strings.ToLower(strings.TrimSpace(a.boxLanguage()))
	subtitle := subtitles[language]
	if subtitle == "" {
		subtitle = subtitles["en"]
	}
	return []HomeItem{{
		ID:           "games-" + row.ID,
		Kind:         "games-app",
		Title:        "Spiele",
		Subtitle:     subtitle,
		Cover:        "/games-cover.png",
		Provider:     "games",
		Capabilities: CapabilitiesForKind("games-app"),
	}}
}

func (a *API) registerGamesRoutes(mux *http.ServeMux) {
	a.registerCoverMemoryRoute(mux)
	mux.HandleFunc("POST /api/games/prepare", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("games are local-only"))
			return
		}
		if !a.gamesEnabled() {
			problem(w, http.StatusConflict, errors.New("games service is disabled"))
			return
		}
		if err := a.pianoPlayer().prepare(); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/games/stop", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("games are local-only"))
			return
		}
		a.stopPiano()
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("POST /api/games/note", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("games are local-only"))
			return
		}
		if !a.gamesEnabled() {
			problem(w, http.StatusConflict, errors.New("games service is disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		var input struct {
			Note       string `json:"note"`
			Instrument string `json:"instrument"`
			Volume     int    `json:"volume"`
			Game       string `json:"game"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if !a.gameRequestAllowed(input.Game) {
			problem(w, http.StatusForbidden, errors.New("game is not allowed"))
			return
		}
		input.Note = strings.ToUpper(strings.TrimSpace(input.Note))
		input.Instrument = strings.ToLower(strings.TrimSpace(input.Instrument))
		if input.Instrument == "" {
			input.Instrument = "musicbox"
		}
		if _, ok := pianoNoteMIDI[input.Note]; !ok {
			problem(w, http.StatusBadRequest, errors.New("unsupported game note"))
			return
		}
		if !pianoInstruments[input.Instrument] {
			problem(w, http.StatusBadRequest, errors.New("unsupported game instrument"))
			return
		}
		if input.Volume < 0 || input.Volume > 100 {
			problem(w, http.StatusBadRequest, errors.New("game volume must be 0..100"))
			return
		}
		if input.Volume == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		maxVolume := settings.Audio.MaxVolume
		if maxVolume <= 0 || maxVolume > 100 {
			maxVolume = 100
		}
		actualVolume := (input.Volume*maxVolume + 50) / 100
		if err = a.pianoPlayer().play(input.Note, input.Instrument, actualVolume); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{
			"playing": true, "note": input.Note, "instrument": input.Instrument,
		})
	})
}
