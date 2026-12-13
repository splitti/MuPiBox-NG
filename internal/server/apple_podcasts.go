package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	applepodcastsprovider "mupibox/internal/providers/applepodcasts"
)

func (a *API) applePodcastsClient() *applepodcastsprovider.Client {
	a.applePodcastsOnce.Do(func() {
		if a.ApplePodcasts == nil {
			a.ApplePodcasts = applepodcastsprovider.NewClient()
		}
	})
	return a.ApplePodcasts
}

func (a *API) registerApplePodcastsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/apple-podcasts/search", func(w http.ResponseWriter, r *http.Request) {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		if len([]rune(query)) < 3 {
			problem(w, http.StatusBadRequest, errors.New("Apple Podcasts search requires at least 3 characters"))
			return
		}
		if len([]rune(query)) > 120 {
			problem(w, http.StatusBadRequest, errors.New("Apple Podcasts search is too long"))
			return
		}
		country := strings.TrimSpace(r.URL.Query().Get("country"))
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		items, err := a.applePodcastsClient().Search(ctx, query, country, 15)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
}
