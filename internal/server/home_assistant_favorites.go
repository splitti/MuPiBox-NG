package server

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

type haFavorite struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Provider string `json:"provider"`
	target   PlaybackTarget
}

func (a *API) haFavorites() ([]haFavorite, error) {
	items, _, scope, err := a.scopedFavoriteItems()
	if err != nil {
		return nil, err
	}
	out := make([]haFavorite, 0, len(items))
	settings := a.parentalSettings()
	for _, item := range parentalFilterItems(settings, items) {
		if item.PlaybackTarget == nil {
			continue
		}
		target := *item.PlaybackTarget
		if parentalProviderBlocked(settings, parentalProviderForTarget(target)) {
			continue
		}
		digest := sha256.Sum256([]byte(favoriteKey(item)))
		if scope != favoriteScope("") {
			digest = sha256.Sum256([]byte(scope + ":" + favoriteKey(item)))
		}
		out = append(out, haFavorite{ID: hex.EncodeToString(digest[:]), Title: item.Title, Provider: item.Provider, target: target})
	}
	return out, nil
}

func (a *API) registerHAFavoritesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ha/v1/favorites", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		items, err := a.haFavorites()
		if err != nil {
			haV1Error(w, 500, "internal_error", "Cannot read favorites")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"favorites": items})
	})
	mux.HandleFunc("POST /api/ha/v1/favorites/play", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "control") {
			return
		}
		var request struct {
			ID string `json:"id"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		if _, err := hex.DecodeString(request.ID); len(request.ID) != 64 || err != nil {
			haV1Error(w, 400, "invalid_value", "Invalid favorite ID")
			return
		}
		items, err := a.haFavorites()
		if err != nil {
			haV1Error(w, 500, "internal_error", "Cannot read favorites")
			return
		}
		for _, item := range items {
			if item.ID != request.ID {
				continue
			}
			if err := a.ExecutePlaybackTarget(r.Context(), item.target); err != nil {
				haV1Error(w, 409, "playback_failed", "Favorite cannot be played")
				return
			}
			jsonResponse(w, 200, map[string]any{"success": true})
			return
		}
		haV1Error(w, 404, "not_found", "Favorite unavailable")
	})
}
