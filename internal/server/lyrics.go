package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/lyrics"
)

type lyricsCurrentResponse struct {
	lyrics.Result
	Enabled bool   `json:"enabled"`
	TrackID string `json:"track_id,omitempty"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
}

func (a *API) registerLyricsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/lyrics/current", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !settings.Player.KaraokeEnabled {
			jsonResponse(w, http.StatusOK, lyricsCurrentResponse{
				Result:  lyrics.Result{Available: false, SyncType: lyrics.SyncNone},
				Enabled: false,
			})
			return
		}

		playbackSource := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("source")))
		trackID := strings.TrimSpace(r.URL.Query().Get("track_id"))
		query, ok := a.currentLyricsQuery(playbackSource, trackID, settings.Player.KaraokeSource, settings.Player.KaraokeCache)
		if !ok {
			jsonResponse(w, http.StatusOK, lyricsCurrentResponse{
				Result:  lyrics.Result{Available: false, SyncType: lyrics.SyncNone},
				Enabled: true,
				TrackID: trackID,
			})
			return
		}

		resolver := a.Lyrics
		if resolver == nil {
			// Tests and minimal/headless API constructions may not wire a
			// persistent resolver. They still get a functional endpoint.
			resolver = lyrics.NewResolver("")
		}
		ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
		defer cancel()
		result, err := resolver.Resolve(ctx, query)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, lyricsCurrentResponse{
			Result: result, Enabled: true, TrackID: query.TrackID,
			Title: query.Title, Artist: query.Artist,
		})
	})
}

func (a *API) currentLyricsQuery(playbackSource, trackID, lyricsSource string, cache bool) (lyrics.Query, bool) {
	if playbackSource == "spotify" {
		if a.Spotify == nil {
			return lyrics.Query{}, false
		}
		status := a.Spotify.Status()
		if status.Track == nil || strings.TrimSpace(status.Track.URI) == "" {
			return lyrics.Query{}, false
		}
		if trackID != "" && trackID != status.Track.URI {
			// A track changed while the UI's request was in flight. Returning
			// no match is safer than briefly showing the previous song's lyrics.
			return lyrics.Query{}, false
		}
		return lyrics.Query{
			TrackID: status.Track.URI, Title: status.Track.Name,
			Artist: strings.Join(status.Track.ArtistNames, ", "), Album: status.Track.AlbumName,
			DurationSeconds: int((status.Track.DurationMS + 500) / 1000),
			Source:          lyricsSource, Cache: cache,
		}, true
	}

	if a.Player == nil {
		return lyrics.Query{}, false
	}
	status := a.Player.Status()
	if status.Index < 0 || status.Index >= len(status.Queue) {
		return lyrics.Query{}, false
	}
	track := status.Queue[status.Index]
	if trackID != "" && trackID != track.ID {
		return lyrics.Query{}, false
	}
	return localLyricsQuery(track, status.Folder, status.Duration, lyricsSource, cache)
}

// localLyricsQuery uses scanned ID3/Vorbis metadata before any filename
// fallback, and restricts karaoke to real local/NAS music. Remote book
// providers also use the local player controller and must be excluded.
func localLyricsQuery(track library.Track, folder string, duration float64, lyricsSource string, cache bool) (lyrics.Query, bool) {
	if (track.Provider != "local" && track.Provider != "nas" && track.Provider != "usb") ||
		strings.TrimSpace(track.Path) == "" || isAudiobookTrack(track) {
		return lyrics.Query{}, false
	}
	title := strings.TrimSpace(track.Metadata.Title)
	artist := strings.TrimSpace(track.Metadata.Artist)
	if artist == "" {
		artist = strings.TrimSpace(track.Metadata.AlbumArtist)
	}
	if title == "" {
		var filenameArtist string
		title, filenameArtist = splitLocalArtistTitle(track.Title)
		if artist == "" {
			artist = filenameArtist
		}
	}
	if title == "" {
		return lyrics.Query{}, false
	}
	album := strings.TrimSpace(track.Metadata.Album)
	if album == "" {
		album = folder
	}
	return lyrics.Query{
		TrackID: track.ID, Title: title, Artist: artist, Album: album,
		DurationSeconds: int(duration + 0.5), LocalPath: track.Path,
		Source: lyricsSource, Cache: cache,
	}, true
}

// Scanned libraries have no universal media-kind tag. Use explicit audiobook
// genres and dedicated audiobook folder names, not short track titles or
// duration heuristics (which could also reject legitimate music).
func isAudiobookTrack(track library.Track) bool {
	genre := strings.ToLower(strings.TrimSpace(track.Metadata.Genre))
	for _, marker := range []string{"audiobook", "audio book", "hörbuch", "hoerbuch", "hörspiel", "hoerspiel", "spoken word", "spokenword"} {
		if strings.Contains(genre, marker) {
			return true
		}
	}
	for _, component := range strings.Split(filepath.ToSlash(track.Path), "/") {
		switch strings.ToLower(strings.TrimSpace(component)) {
		case "audiobooks", "audiobook", "audio books", "hörbücher", "hoerbuecher",
			"hörbuch", "hoerbuch", "hörspiele", "hoerspiele":
			return true
		}
	}
	return false
}

func splitLocalArtistTitle(value string) (title, artist string) {
	value = strings.TrimSpace(value)
	for _, separator := range []string{" - ", " – ", " — "} {
		if idx := strings.Index(value, separator); idx > 0 && idx+len(separator) < len(value) {
			return strings.TrimSpace(value[idx+len(separator):]), strings.TrimSpace(value[:idx])
		}
	}
	return value, ""
}
