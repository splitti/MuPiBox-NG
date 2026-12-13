package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/tts"
)

// Adding many links at once ("Massenaufnahme").
//
// An artist's album list is the main catalog operation that costs Web API
// requests (10 albums per request). Names and covers for artists, albums and
// playlists come from the official oEmbed endpoint, so those known links can
// be added with zero Web API requests. Show entries deliberately use one
// official metadata request because oEmbed does not reliably identify the Show
// itself. Artist/album/playlist bulk entries never fall back to the Web API.

const bulkMaxLinks = 25

type noAPIKey struct{}

// withoutWebAPI marks a context whose lookups must not fall back to the Web
// API (see fetchArtistMeta and friends).
func withoutWebAPI(ctx context.Context) context.Context {
	return context.WithValue(ctx, noAPIKey{}, true)
}

func webAPIAllowed(ctx context.Context) bool {
	v, _ := ctx.Value(noAPIKey{}).(bool)
	return !v
}

var errWebAPIFallbackOff = errors.New("oEmbed answered nothing usable; the Web API is deliberately not used for bulk adds")

type bulkResult struct {
	URL    string `json:"url"`
	Status string `json:"status"` // added | exists | error
	Name   string `json:"name,omitempty"`
	Type   string `json:"type,omitempty"`
	Error  string `json:"error,omitempty"`
}

func (a *API) bulkAddOne(ctx context.Context, rowID, line string) bulkResult {
	res := bulkResult{URL: line}
	rtype, id, err := spotify.ParseURL(line)
	if err != nil {
		res.Status, res.Error = "error", err.Error()
		return res
	}
	res.Type = string(rtype)
	if rtype != spotify.ResourceArtist && rtype != spotify.ResourceAlbum && rtype != spotify.ResourcePlaylist && rtype != spotify.ResourceShow {
		res.Status, res.Error = "error", "only artists, albums, playlists and shows can be added"
		return res
	}
	if existing, found, err := a.Store.FindSpotifyContentItemByProvider(string(rtype), id); err == nil && found && existing.RowID == rowID {
		res.Status, res.Name = "exists", existing.DisplayName
		return res
	}
	lookupCtx := ctx
	if rtype != spotify.ResourceShow {
		// Artists/albums/playlists keep the bulk-import promise of no Web API
		// metadata calls. Shows are the deliberate exception: Spotify oEmbed
		// can return the latest episode instead of the Show identity, so Show
		// metadata must come from the official Web API.
		lookupCtx = withoutWebAPI(ctx)
	}
	itemCtx, cancel := context.WithTimeout(lookupCtx, 20*time.Second)
	defer cancel()
	resolved, err := a.resolveSpotifyResource(itemCtx, rtype, id)
	if err != nil {
		res.Status, res.Error = "error", err.Error()
		return res
	}
	item, err := a.Store.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: rowID, ProviderType: resolved.ProviderType, ProviderID: resolved.ProviderID, ProviderURI: resolved.ProviderURI,
		ProviderName: resolved.ProviderName, DisplayName: resolved.ProviderName, ArtworkURL: resolved.Cover,
	})
	if err != nil {
		res.Status, res.Error = "error", err.Error()
		return res
	}
	if served := a.cacheSpotifyArtwork(itemCtx, item, resolved.Cover); served != "" {
		item.ArtworkCachePath = served
	}
	a.autoEnsureTTS(ctx, "spotify-item", item.ID, item.DisplayName, tts.PriorityLow)
	a.warmAddedItem(item)
	res.Status, res.Name = "added", item.DisplayName
	return res
}

func (a *API) registerSpotifyBulkRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/admin/spotify/content/bulk", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			RowID string   `json:"row_id"`
			URLs  []string `json:"urls"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.RowID) == "" {
			problem(w, http.StatusBadRequest, errors.New("row_id is required"))
			return
		}
		var lines []string
		for _, l := range input.URLs {
			if l = strings.TrimSpace(l); l != "" {
				lines = append(lines, l)
			}
		}
		if len(lines) == 0 || len(lines) > bulkMaxLinks {
			problem(w, http.StatusBadRequest, errors.New("between 1 and 25 links per request"))
			return
		}
		results := make([]bulkResult, 0, len(lines))
		for _, line := range lines {
			if r.Context().Err() != nil {
				break
			}
			results = append(results, a.bulkAddOne(r.Context(), input.RowID, line))
		}
		jsonResponse(w, http.StatusOK, map[string]any{"results": results})
	})
}
