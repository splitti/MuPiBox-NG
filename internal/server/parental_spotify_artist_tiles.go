package server

import (
	"encoding/json"
	"sort"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

// Only configured artist quotas are considered; no network calls or name
// guesses. A bounded single-entry cache avoids decoding a series catalogue
// for every parental monitor tick.
func (a *API) addSpotifyArtistTileKeys(keys map[string]bool, contextURI, trackURI string) {
	if a.Store == nil {
		return
	}
	const prefix = "spotify:artist:"
	artists := map[string]bool{}
	a.parentalRuntimeMu.Lock()
	r := a.loadParentalRuntimeLocked()
	collect := func(budgets map[string]store.TileBudget) {
		for _, b := range budgets {
			if b.Kind == "spotify" && strings.HasPrefix(b.Ref, prefix) {
				artists[strings.TrimPrefix(b.Ref, prefix)] = true
			}
		}
	}
	collect(r.Tiles)
	if p, ok := r.Profiles[r.ActiveProfile]; ok {
		collect(p.Tiles)
	}
	a.parentalRuntimeMu.Unlock()
	if len(artists) == 0 {
		return
	}
	ids := make([]string, 0, len(artists))
	for id := range artists {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	key := strings.Join(ids, "\x00") + "\x01" + contextURI + "\x01" + trackURI
	a.spotifyArtistTileMu.Lock()
	defer a.spotifyArtistTileMu.Unlock()
	rev, err := a.Store.ChangeCount()
	if err == nil && key == a.spotifyArtistTileKey && rev == a.spotifyArtistTileRevision && time.Now().Before(a.spotifyArtistTileUntil) {
		for _, id := range a.spotifyArtistTileMatches {
			addTileKey(keys, "spotify", prefix+id)
		}
		return
	}
	albumIDs := map[string]bool{}
	if strings.HasPrefix(contextURI, "spotify:album:") {
		albumIDs[strings.TrimPrefix(contextURI, "spotify:album:")] = true
	}
	if len(albumIDs) == 0 && strings.HasPrefix(trackURI, "spotify:track:") {
		if found, e := a.Store.FindCachedSpotifyAlbumsForTrack(trackURI); e == nil {
			for _, id := range found {
				albumIDs[id] = true
			}
		}
	}
	matches := []string{}
	for _, id := range ids {
		if contextURI == prefix+id || a.spotifyArtistContainsQuotaAlbum(id, albumIDs) {
			addTileKey(keys, "spotify", prefix+id)
			matches = append(matches, id)
		}
	}
	a.spotifyArtistTileKey = key
	a.spotifyArtistTileRevision = rev
	a.spotifyArtistTileUntil = time.Now().Add(20 * time.Second)
	a.spotifyArtistTileMatches = matches
}

func (a *API) spotifyArtistContainsQuotaAlbum(id string, albums map[string]bool) bool {
	if len(albums) == 0 {
		return false
	}
	hidden := a.artistExcludedKeys(id)
	match := func(album string) bool { return album != "" && albums[album] && !hidden[album] }
	if raw, found, _, _ := a.Store.GetSpotifyCache(crawlCacheType, id); found {
		var crawl artistCrawl
		if json.Unmarshal([]byte(raw), &crawl) == nil {
			for _, album := range crawl.Albums {
				if match(album.ID) {
					return true
				}
			}
		}
	} else if raw, found, _, _ := a.Store.GetSpotifyCache("artist-albums", id); found {
		var list []spotify.CatalogAlbum
		if json.Unmarshal([]byte(raw), &list) == nil {
			for _, album := range list {
				if match(album.ID) {
					return true
				}
			}
		}
	}
	if ctx, found := a.loadCtxAlbums(id); found {
		for _, album := range ctx.Albums {
			if !hidden["ctx-"+album.Key] && match(album.AlbumID) {
				return true
			}
		}
	}
	return false
}
