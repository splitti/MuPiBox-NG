package server

import (
	"encoding/json"
	"strings"
	"time"

	"mupibox/internal/providers/spotify"
)

// Only explicit box content (and verified children of selected containers)
// qualifies. Cache presence alone is not library membership. No network
// requests, no title matching, no account-history guesses.
func (a *API) spotifyExternalContent(status spotify.Status) string {
	if a.Store == nil || status.Track == nil || status.Track.URI == "" {
		return ""
	}
	t := status.Track
	key := status.Username + "\x00" + t.URI + "\x00" + t.AlbumURI + "\x00" + status.ContextURI
	a.spotifyExternalMatchMu.Lock()
	defer a.spotifyExternalMatchMu.Unlock()
	revision, err := a.Store.ChangeCount()
	if err == nil && revision == a.spotifyExternalMatchRevision && key == a.spotifyExternalMatchKey && time.Now().Before(a.spotifyExternalMatchUntil) {
		return a.spotifyExternalMatchURI
	}
	result := a.matchSpotifyExternalContent(status)
	a.spotifyExternalMatchKey, a.spotifyExternalMatchURI = key, result
	a.spotifyExternalMatchRevision = revision
	a.spotifyExternalMatchUntil = time.Now().Add(30 * time.Second)
	return result
}

func (a *API) matchSpotifyExternalContent(status spotify.Status) string {
	track := status.Track
	items, err := a.Store.ListAllSpotifyContentItems()
	if err != nil {
		return ""
	}
	matches := map[string]bool{}
	albumMatches := map[string]bool{}
	var cachedAlbumIDs map[string]bool
	albumContains := func(id string) bool {
		if strings.HasPrefix(track.AlbumURI, "spotify:album:") {
			return track.AlbumURI == "spotify:album:"+id
		}
		if cachedAlbumIDs == nil {
			cachedAlbumIDs = map[string]bool{}
			if ids, err := a.Store.FindCachedSpotifyAlbumsForTrack(track.URI); err == nil {
				for _, id := range ids {
					cachedAlbumIDs[id] = true
				}
			}
		}
		return cachedAlbumIDs[id]
	}
	addAlbum := func(id string) {
		if id != "" && albumContains(id) {
			uri := "spotify:album:" + id
			matches[uri], albumMatches[uri] = true, true
		}
	}
	for _, item := range items {
		switch item.ProviderType {
		case "track":
			if item.ProviderURI == track.URI {
				matches[track.URI] = true
			}
		case "album":
			addAlbum(item.ProviderID)
		case "playlist":
			listing, found, _, err := a.loadPlaylistTrackListing(item.ProviderID)
			if err == nil && found {
				for _, t := range listing.Tracks {
					if t.URI == track.URI || (t.ID != "" && "spotify:track:"+t.ID == track.URI) {
						matches[item.ProviderURI] = true
						break
					}
				}
			}
		case "show":
			episodes, found, _ := a.cachedShowEpisodes(item.ProviderID)
			if found {
				for _, e := range episodes {
					if e.URI == track.URI || (e.ID != "" && "spotify:episode:"+e.ID == track.URI) {
						matches[item.ProviderURI] = true
						break
					}
				}
			}
			if strings.HasPrefix(track.URI, "spotify:episode:") && track.AlbumURI == item.ProviderURI {
				matches[item.ProviderURI] = true
			}
		case "artist":
			// Respect manually hidden albums and positive selection rules.
			hidden := a.artistExcludedKeys(item.ProviderID)
			addVisibleAlbum := func(id string) {
				if !hidden[id] {
					addAlbum(id)
				}
			}
			// Read only persisted album lists. Never start a crawl here.
			raw, found, _, _ := a.Store.GetSpotifyCache(crawlCacheType, item.ProviderID)
			if found {
				var crawl artistCrawl
				if json.Unmarshal([]byte(raw), &crawl) == nil {
					for _, album := range crawl.Albums {
						addVisibleAlbum(album.ID)
					}
				}
			} else {
				raw, found, _, _ = a.Store.GetSpotifyCache("artist-albums", item.ProviderID)
				var albums []spotify.CatalogAlbum
				if found && json.Unmarshal([]byte(raw), &albums) == nil {
					for _, album := range albums {
						addVisibleAlbum(album.ID)
					}
				}
			}
			if albums, found := a.loadCtxAlbums(item.ProviderID); found {
				for _, album := range albums.Albums {
					if !hidden["ctx-"+album.Key] {
						addVisibleAlbum(album.AlbumID)
					}
				}
			}
		}
	}
	// A provider-reported context wins only if membership was verified.
	if matches[status.ContextURI] {
		return status.ContextURI
	}
	if matches[track.AlbumURI] {
		return track.AlbumURI
	}
	if len(matches) == 1 {
		for uri := range matches {
			return uri
		}
	}
	// If the same track is on several registered playlists, do not invent
	// which playlist is playing. Prefer a unique album, otherwise retain
	// track-only progress and leave the queue unavailable.
	if len(albumMatches) == 1 {
		for uri := range albumMatches {
			return uri
		}
	}
	if len(matches) > 0 {
		return track.URI
	}
	return ""
}
