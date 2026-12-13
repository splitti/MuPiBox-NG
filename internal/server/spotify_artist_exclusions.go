package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

// In an explicit allowlist the already-selected albums keep playing even
// when the Spotify artist has hundreds of unseen singles. The allowlist is
// stored in the existing portable artist filter table, so backups preserve it.
const spotifyOnlySelectedMarker = "only-selected"
const spotifyAlbumAllowPrefix = "allow:"

func artistAllowlistEnabled(keys map[string]bool) bool { return keys[spotifyOnlySelectedMarker] }

type spotifyArtistRelease struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	AlbumType   string   `json:"album_type"`
	ReleaseDate string   `json:"release_date,omitempty"`
	Hidden      bool     `json:"hidden"`
	Keys        []string `json:"keys,omitempty"`
}

func (a *API) artistExcludedKeys(artistID string) map[string]bool {
	if a.Store == nil || artistID == "" {
		return nil
	}
	keys, err := a.Store.HiddenSpotifyArtistAlbums(artistID)
	if err != nil {
		return nil
	}
	// An album may first be discovered through go-librespot without its URI.
	// Keep the local context key applicable after its real album ID appears.
	if len(keys) == 0 {
		return keys
	}
	if ctx, found := a.loadCtxAlbums(artistID); found {
		for _, album := range ctx.Albums {
			if keys[artistReleaseNameKey(album.Name, album.ReleaseDate)] {
				keys["ctx-"+album.Key] = true
				if album.AlbumID != "" {
					keys[album.AlbumID] = true
				}
			}
			if keys["ctx-"+album.Key] && album.AlbumID != "" {
				keys[album.AlbumID] = true
			}
			if keys[album.AlbumID] && album.Key != "" {
				keys["ctx-"+album.Key] = true
			}
		}
	}
	if crawl, found := a.loadCrawl(artistID); found {
		for _, album := range crawl.Albums {
			if keys[artistReleaseNameKey(album.Name, album.ReleaseDate)] {
				keys[album.ID] = true
			}
		}
	}
	if artistAllowlistEnabled(keys) {
		// Existing exclusion preferences remain in the database for legacy
		// clients, but the positive selection is authoritative in this mode.
		// Stable ID + title/year + go-librespot context aliases preserve
		// selection when the provider changes its catalog representation.
		if crawl, found := a.loadCrawl(artistID); found {
			for _, album := range crawl.Albums {
				if !keys[spotifyAlbumAllowPrefix+album.ID] && !keys[spotifyAlbumAllowPrefix+artistReleaseNameKey(album.Name, album.ReleaseDate)] {
					keys[album.ID] = true
				} else {
					delete(keys, album.ID)
				}
			}
		}
		if ctx, found := a.loadCtxAlbums(artistID); found {
			for _, album := range ctx.Albums {
				allowed := keys[spotifyAlbumAllowPrefix+"ctx-"+album.Key] || keys[spotifyAlbumAllowPrefix+album.AlbumID] || keys[spotifyAlbumAllowPrefix+artistReleaseNameKey(album.Name, album.ReleaseDate)]
				if !allowed {
					keys["ctx-"+album.Key] = true
					if album.AlbumID != "" {
						keys[album.AlbumID] = true
					}
				} else {
					delete(keys, "ctx-"+album.Key)
					delete(keys, album.AlbumID)
				}
			}
		}
	}
	return keys
}

func artistReleaseNameKey(name, releaseDate string) string {
	year := releaseYear(releaseDate)
	if year == "" {
		year = strings.TrimSpace(releaseDate)
	}
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name)) + "|" + year))
	return "title-" + hex.EncodeToString(sum[:12])
}

func (a *API) artistReleases(artistID string) ([]spotifyArtistRelease, int, bool) {
	hidden := a.artistExcludedKeys(artistID)
	releases := make([]spotifyArtistRelease, 0)
	seen := map[string]bool{}
	total := 0
	complete := false
	if crawl, ok := a.loadCrawl(artistID); ok {
		total = crawl.Total
		complete = crawl.Complete
		for _, album := range crawl.Albums {
			if album.ID == "" || seen[album.ID] {
				continue
			}
			seen[album.ID] = true
			kind := strings.ToLower(strings.TrimSpace(album.AlbumType))
			if kind != "album" && kind != "single" {
				kind = "other"
			}
			releases = append(releases, spotifyArtistRelease{ID: album.ID, Name: album.Name, AlbumType: kind, ReleaseDate: album.ReleaseDate, Hidden: hidden[album.ID], Keys: []string{album.ID, artistReleaseNameKey(album.Name, album.ReleaseDate)}})
		}
	}
	if ctx, ok := a.loadCtxAlbums(artistID); ok {
		for _, album := range ctx.Albums {
			id := album.AlbumID
			if id == "" {
				id = "ctx-" + album.Key
			}
			if id == "" {
				continue
			}
			alias := "ctx-" + album.Key
			already := -1
			for i := range releases {
				if releases[i].ID == id || (strings.EqualFold(releases[i].Name, album.Name) && releases[i].ReleaseDate == album.ReleaseDate) {
					already = i
					break
				}
			}
			if already >= 0 {
				releases[already].Keys = append(releases[already].Keys, alias, artistReleaseNameKey(album.Name, album.ReleaseDate))
				releases[already].Hidden = releases[already].Hidden || hidden[alias]
				continue
			}
			seen[id] = true
			releases = append(releases, spotifyArtistRelease{ID: id, Name: album.Name, AlbumType: "other", ReleaseDate: album.ReleaseDate, Hidden: hidden[id] || hidden[alias], Keys: []string{id, alias, artistReleaseNameKey(album.Name, album.ReleaseDate)}})
		}
		if total == 0 {
			total = len(ctx.Albums)
			complete = !ctx.Truncated
		}
	}
	return releases, total, complete
}

// All endpoints use cached catalog data only. Browsing in Admin must not
// trigger large Spotify API crawls or consume the shared request budget.
func (a *API) registerSpotifyArtistExclusionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/spotify/artist/{id}/releases", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		if id == "" || len(id) > 128 {
			problem(w, http.StatusBadRequest, errors.New("invalid artist"))
			return
		}
		releases, total, complete := a.artistReleases(id)
		hidden, err := a.Store.HiddenSpotifyArtistAlbums(id)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		excluded := make([]string, 0, len(hidden))
		for key := range hidden {
			excluded = append(excluded, key)
		}
		jsonResponse(w, http.StatusOK, map[string]any{"items": releases, "total": total, "complete": complete, "excluded": excluded})
	})
	mux.HandleFunc("PUT /api/admin/spotify/artist/{id}/releases", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("store unavailable"))
			return
		}
		id := strings.TrimSpace(r.PathValue("id"))
		var payload struct {
			Excluded []string `json:"excluded"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128*1024)).Decode(&payload); err != nil {
			problem(w, http.StatusBadRequest, errors.New("invalid exclusions"))
			return
		}
		if payload.Excluded == nil {
			problem(w, http.StatusBadRequest, errors.New("excluded list required"))
			return
		}
		if err := a.Store.ReplaceHiddenSpotifyArtistAlbums(id, payload.Excluded); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]bool{"saved": true})
	})
}
