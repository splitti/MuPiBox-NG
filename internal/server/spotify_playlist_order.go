package server

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"mupibox/internal/providers/spotify"
)

// spotifyPlaylistPlaybackSort only applies to a specifically configured
// Spotify playlist. Row-level sort_mode is intentionally unrelated.
func (a *API) spotifyPlaylistPlaybackSort(id string) (string, error) {
	if a.Store == nil {
		return "spotify", nil
	}
	item, found, err := a.Store.FindSpotifyContentItemByProvider("playlist", id)
	if err != nil {
		return "", err
	}
	if !found || item.PlaybackSort == "" {
		return "spotify", nil
	}
	return item.PlaybackSort, nil
}

func (a *API) sortedSpotifyPlaylistTracks(ctx context.Context, id, mode string) ([]spotify.CatalogTrack, error) {
	if a.SpotifyWebAPI == nil {
		return nil, errors.New("Spotify Web API is required for date-sorted playlist playback")
	}
	entries, err := a.SpotifyWebAPI.GetPlaylistTrackEntries(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("Spotify could not read playlist timestamps (requires an owned or collaborative playlist): %w", err)
	}
	return spotify.SortPlaylistTrackEntries(entries, mode)
}

// spotifyOrderURIs preserves duplicates and only launches from the requested
// occurrence when a user deliberately selects a track within a playlist.
// Spotify's Web API uris playback then handles next/previous and continuation.
func spotifyOrderURIs(tracks []spotify.CatalogTrack, skipTo string) ([]string, error) {
	out := make([]string, 0, len(tracks))
	for _, t := range tracks {
		uri := strings.TrimSpace(t.URI)
		if uri == "" && t.ID != "" {
			uri = "spotify:track:" + t.ID
		}
		if !strings.HasPrefix(uri, "spotify:track:") {
			return nil, fmt.Errorf("Spotify playlist contains unsupported track %q", uri)
		}
		out = append(out, uri)
	}
	if len(out) == 0 {
		return nil, errors.New("Spotify playlist has no playable tracks")
	}
	if skipTo != "" {
		for i, uri := range out {
			if uri == skipTo {
				return out[i:], nil
			}
		}
		return nil, fmt.Errorf("selected track %s is no longer in the playlist", skipTo)
	}
	return out, nil
}

// playSpotifyContext respects the saved per-playlist ordering for touch,
// RFID, resume and direct Spotify commands. Native Spotify ordering does not
// use the Web API, keeping the old behavior and its offline metadata fallback.
func (a *API) playSpotifyContext(ctx context.Context, client spotify.PlaybackClient, contextURI, skipTo string) error {
	const prefix = "spotify:playlist:"
	if !strings.HasPrefix(contextURI, prefix) {
		return client.Play(ctx, contextURI, skipTo)
	}
	id := strings.TrimPrefix(contextURI, prefix)
	mode, err := a.spotifyPlaylistPlaybackSort(id)
	if err != nil {
		return err
	}
	if mode == "spotify" {
		return client.Play(ctx, contextURI, skipTo)
	}
	tracks, err := a.sortedSpotifyPlaylistTracks(ctx, id, mode)
	if err != nil {
		return err
	}
	uris, err := spotifyOrderURIs(tracks, skipTo)
	if err != nil {
		return err
	}

	// Do not accidentally take over a different Spotify Connect device.
	// We resolve the MuPiBox by its configured name rather than relying on
	// the API's "currently active" default.
	if strings.TrimSpace(a.SpotifyDeviceName) == "" {
		return errors.New("MuPiBox Spotify Connect device name is not configured")
	}
	status, statusErr := client.FetchStatus(ctx)
	if statusErr != nil {
		return fmt.Errorf("read local Spotify playback status: %w", statusErr)
	}
	if !status.Connected {
		if err := a.activateSpotifyPlaybackSession(ctx, client); err != nil {
			return err
		}
	}
	devices, err := a.SpotifyWebAPI.PlaybackDevices(ctx)
	if err != nil {
		return err
	}
	deviceID := ""
	for _, device := range devices {
		if strings.EqualFold(strings.TrimSpace(device.Name), strings.TrimSpace(a.SpotifyDeviceName)) && device.ID != "" && !device.IsRestricted {
			deviceID = device.ID
			if device.IsActive {
				break
			}
		}
	}
	if deviceID == "" {
		return fmt.Errorf("MuPiBox Spotify device %q is not available for sorted playback", a.SpotifyDeviceName)
	}
	if modes, ok := client.(spotify.PlayModeClient); ok {
		spotify.StartInOrder(ctx, a.Spotify.Status(), modes)
	}
	if marker, ok := a.Spotify.(interface{ MarkLocalStart() }); ok {
		marker.MarkLocalStart()
	}
	return a.SpotifyWebAPI.StartPlaybackURIs(ctx, deviceID, uris)
}
