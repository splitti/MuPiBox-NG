package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"mupibox/internal/core"
)

// nowPlayingResponse is one view of whatever the box plays, whichever
// player it runs on (local player for files, radio, podcasts, Audible, …;
// Soloist for Spotify; Sendspin for Music Assistant). The Admin's quick controls show it; covers are
// always box-local URLs because the Admin's CSP allows images from the box
// only.
type nowPlayingResponse struct {
	Source     string `json:"source"` // "local", "spotify", "music-assistant", "phone" or ""
	State      string `json:"state"`  // "playing", "paused" or "stopped"
	Provider   string `json:"provider,omitempty"`
	Title      string `json:"title,omitempty"`
	Artist     string `json:"artist,omitempty"`
	Album      string `json:"album,omitempty"`
	Cover      string `json:"cover,omitempty"`
	PositionMS int64  `json:"position_ms"`
	DurationMS int64  `json:"duration_ms"`
	Live       bool   `json:"live,omitempty"` // radio, phone: no length, no seeking
}

func (a *API) registerNowPlayingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/now-playing", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, a.nowPlaying())
	})
	// Port-80 player: a compact snapshot rather than serializing the full
	// local queue via /api/status on every poll.
	mux.HandleFunc("GET /api/library/player-state", func(w http.ResponseWriter, r *http.Request) {
		now := a.nowPlaying()
		volume, maximum := 0, 100
		if a.Player != nil {
			status := a.Player.Status()
			volume, maximum = status.Volume, status.MaxVolume
			if maximum <= 0 {
				maximum = 100
			}
		}
		if now.Source == "music-assistant" {
			maximum = a.maMaxVolume()
			if current, known := a.sendspinVolumeSnapshot(); known {
				volume = min(current, maximum)
			}
		}
		// Only tiny queue metadata is returned on each poll. The full title
		// list is requested once per album/session, not every three seconds.
		queueSession, queueIndex, queueSize, queueFolder := uint64(0), -1, 0, ""
		if status, ok := a.webPlayerTrackQueue(now); ok {
			queueSession, queueIndex, queueSize, queueFolder = status.PlaybackSession, status.Index, len(status.Queue), status.FolderID
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"playback": now, "volume": volume, "max_volume": maximum,
			"queue_session": queueSession, "queue_index": queueIndex, "queue_size": queueSize, "queue_folder_id": queueFolder,
		})
	})
	// The title list only exposes already loaded local/NAS queue entries.
	// In particular, it cannot enumerate arbitrary media folders or Spotify.
	mux.HandleFunc("GET /api/library/player-tracks", func(w http.ResponseWriter, r *http.Request) {
		status, ok := a.webPlayerTrackQueue(a.nowPlaying())
		if !ok {
			jsonResponse(w, http.StatusOK, map[string]any{"available": false})
			return
		}
		type titleEntry struct {
			Index int    `json:"index"`
			Title string `json:"title"`
		}
		tracks := make([]titleEntry, 0, len(status.Queue))
		for index, item := range status.Queue {
			tracks = append(tracks, titleEntry{Index: index, Title: firstText(item.Metadata.Title, item.Title)})
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"available": true, "folder_id": status.FolderID,
			"session": status.PlaybackSession, "index": status.Index, "tracks": tracks,
		})
	})
	mux.HandleFunc("POST /api/library/player-track", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			FolderID string  `json:"folder_id"`
			Session  *uint64 `json:"session"`
			Index    *int    `json:"index"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Session == nil || input.Index == nil || input.FolderID == "" || *input.Index < 0 {
			problem(w, http.StatusBadRequest, errors.New("folder_id, session and nonnegative index are required"))
			return
		}
		now := a.nowPlaying()
		status, ok := a.webPlayerTrackQueue(now)
		if !ok || status.PlaybackSession != *input.Session ||
			status.FolderID != input.FolderID || *input.Index >= len(status.Queue) {
			problem(w, http.StatusConflict, errors.New("title list is no longer current"))
			return
		}
		cmd := core.Command{Action: "select_track", FolderID: input.FolderID,
			ItemIndex: *input.Index, ExpectedSession: input.Session}
		if err := a.parentalCommandAllowed(cmd); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		if parentalProviderBlocked(a.parentalSettings(), now.Provider) {
			problem(w, http.StatusForbidden, errors.New("source blocked by parental controls"))
			return
		}
		if err := a.pauseSpotifyIfPlaying(cmd.Action); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		if err := a.Player.Execute(cmd); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"index": a.Player.Status().Index})
	})
	mux.HandleFunc("POST /api/library/player-seek", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			PositionMS *int64 `json:"position_ms"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.PositionMS == nil || *input.PositionMS < 0 {
			problem(w, http.StatusBadRequest, errors.New("position_ms must be nonnegative"))
			return
		}
		now := a.nowPlaying()
		if now.Source == "" || now.Live || now.DurationMS <= 0 {
			problem(w, http.StatusConflict, errors.New("active track cannot be seeked"))
			return
		}
		if parentalProviderBlocked(a.parentalSettings(), now.Provider) {
			problem(w, http.StatusForbidden, errors.New("source blocked by parental controls"))
			return
		}
		position := *input.PositionMS
		if position > now.DurationMS {
			position = now.DurationMS
		}
		var err error
		switch now.Source {
		case "spotify":
			if a.Spotify == nil {
				err = errors.New("Spotify player unavailable")
			} else {
				err = a.Spotify.Client().Seek(r.Context(), position)
			}
		case "local":
			if a.Player == nil {
				err = errors.New("local player unavailable")
			} else {
				err = a.Player.Execute(core.Command{Action: "seek", Value: float64(position) / 1000})
			}
		case "music-assistant":
			err = errors.New("Music Assistant seeking is not supported by the MuPiBox web player yet")
		default:
			err = errors.New("playback source cannot be seeked")
		}
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"position_ms": position})
	})
}

// webPlayerTrackQueue restricts the browser title list to a currently
// loaded local/NAS folder. Single streams and the Spotify backend deliberately
// do not masquerade as multi-track local albums.
func (a *API) webPlayerTrackQueue(now nowPlayingResponse) (core.Status, bool) {
	if now.Source != "local" || a.Player == nil {
		return core.Status{}, false
	}
	status := a.Player.Status()
	if (status.State != "playing" && status.State != "paused") ||
		status.FolderID == "" || status.Index < 0 || len(status.Queue) < 2 || status.Index >= len(status.Queue) {
		return core.Status{}, false
	}
	for _, track := range status.Queue {
		switch track.Provider {
		case "local", "nas", "usb", "local-library", "nas-library":
		default:
			return core.Status{}, false
		}
	}
	return status, true
}

// maNumber reads a numeric MA field without allowing invalid input to
// overflow positions. MA's elapsed_time and duration values are in seconds.
func maNumber(value any) float64 {
	v, ok := value.(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	return v
}

func maText(value any) string {
	v, _ := value.(string)
	return strings.TrimSpace(v)
}

// MA normally advertises album covers through its authenticated imageproxy.
// Translate URLs for the *configured* MA server into the existing same-origin
// box proxy. Do not fetch arbitrary LAN URLs or expose the MA access token.
func (a *API) sendspinCoverURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if a != nil && a.Store != nil {
		settings, ok, err := a.Store.LoadBoxSettings()
		if err == nil && ok {
			base, baseErr := url.Parse(strings.TrimRight(settings.Providers.MusicAssistant.ServerURL, "/"))
			cover, coverErr := url.Parse(raw)
			if baseErr == nil && coverErr == nil && base.Host != "" &&
				strings.EqualFold(base.Host, cover.Host) && base.Scheme == cover.Scheme &&
				strings.HasPrefix(cover.Path, "/imageproxy/") {
				id := strings.TrimPrefix(cover.Path, "/imageproxy/")
				if id != "" && !strings.Contains(id, "/") {
					return "/api/external/music-assistant/image/" + url.PathEscape(id)
				}
			}
		}
	}
	return a.nowPlayingCover(raw)
}

// Keep touch and web player timing consistent.
func sendspinTiming(player map[string]any) (position, duration float64) {
	media, _ := player["current_media"].(map[string]any)
	duration = maNumber(media["duration"])
	if duration == 0 {
		duration = maNumber(player["media_duration"])
	}
	position = maNumber(player["elapsed_time"])
	if duration > 0 && position > duration {
		position = duration
	}
	return position, duration
}

func (a *API) sendspinNowPlaying() (nowPlayingResponse, bool) {
	state, player, active := a.sendspinPlaybackSnapshot()
	if !active {
		return nowPlayingResponse{}, false
	}
	media, _ := player["current_media"].(map[string]any)
	playing := "paused"
	if state == "playing" || state == "buffering" {
		playing = "playing"
	}
	title := firstText(maText(media["title"]), maText(player["media_title"]), "Music Assistant")
	artist := firstText(maText(media["artist"]), maText(player["media_artist"]))
	album := firstText(maText(media["album"]), maText(player["media_album_name"]))
	cover := firstText(maText(media["image_url"]), maText(player["media_image_url"]))
	position, duration := sendspinTiming(player)
	return nowPlayingResponse{
		Source: "music-assistant", State: playing, Provider: "music-assistant",
		Title: title, Artist: artist, Album: album, Cover: a.sendspinCoverURL(cover),
		PositionMS: int64(math.Round(position * 1000)), DurationMS: int64(math.Round(duration * 1000)),
	}, true
}

// nowPlaying picks the active source like the touch UI: the player that
// plays; when more than one backend keeps a paused track, the last active
// backend wins. Sendspin metadata comes from a short-lived async MA cache.
func (a *API) nowPlaying() nowPlayingResponse {
	var out nowPlayingResponse
	localLoaded, localPlaying := false, false
	if a.Player != nil {
		status := a.Player.Status()
		if status.Index >= 0 && status.Index < len(status.Queue) && (status.State == "playing" || status.State == "paused") {
			localLoaded, localPlaying = true, status.State == "playing"
			track := status.Queue[status.Index]
			out = nowPlayingResponse{
				Source: "local", State: status.State, Provider: track.Provider,
				Title:      firstText(track.Metadata.Title, track.Title),
				Artist:     firstText(track.Metadata.Artist, track.Metadata.AlbumArtist),
				Album:      firstText(track.Metadata.Album, status.Folder),
				Cover:      a.nowPlayingCover(status.Cover),
				PositionMS: int64(math.Round(status.Position * 1000)),
				DurationMS: int64(math.Round(status.Duration * 1000)),
				Live:       track.Provider == "radio",
			}
			if out.Live {
				// The station is the "album"; the stream's song, if it
				// sends one, is the title.
				station := firstText(status.Folder, track.Title)
				out.Title, out.Artist, out.Album = firstText(status.NowPlaying, station), "", station
				if out.Title == station {
					out.Album = ""
				}
				out.DurationMS = 0
			}
		}
	}
	var spotifyOut nowPlayingResponse
	spotifyLoaded, spotifyPlaying := false, false
	if a.Spotify != nil {
		status := a.Spotify.Status()
		if status.Connected && !status.Stopped && status.Track != nil {
			spotifyLoaded, spotifyPlaying = true, status.Playing()
			state := "paused"
			if spotifyPlaying {
				state = "playing"
			}
			spotifyOut = nowPlayingResponse{
				Source: "spotify", State: state, Provider: "spotify",
				Title: status.Track.Name, Artist: strings.Join(status.Track.ArtistNames, ", "),
				Album: status.Track.AlbumName, Cover: a.nowPlayingCover(status.Track.AlbumCoverURL),
				PositionMS: status.Track.PositionMS, DurationMS: status.Track.DurationMS,
			}
		}
	}

	sendspinOut, sendspinLoaded := a.sendspinNowPlaying()
	sendspinPlaying := sendspinLoaded && sendspinOut.State == "playing"
	phoneOut, phoneLoaded := a.phoneNowPlaying()
	a.nowPlayingMu.Lock()
	defer a.nowPlayingMu.Unlock()
	switch {
	case sendspinPlaying:
		a.nowPlayingLast = "music-assistant"
	case localPlaying:
		a.nowPlayingLast = "local"
	case spotifyPlaying:
		a.nowPlayingLast = "spotify"
	}
	switch {
	case phoneLoaded && phoneOut.State == "playing":
		return phoneOut
	case sendspinPlaying:
		return sendspinOut
	case localPlaying:
		return out
	case spotifyPlaying:
		return spotifyOut
	case phoneLoaded: // paused, and nothing else played since
		return phoneOut
	case sendspinLoaded: // active MA pause is fenced on explicit local handoff
		return sendspinOut
	case localLoaded && spotifyLoaded && a.nowPlayingLast == "spotify":
		return spotifyOut
	case localLoaded:
		return out
	case spotifyLoaded:
		return spotifyOut
	}
	return nowPlayingResponse{State: "stopped"}
}

func firstText(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// nowPlayingCover returns a box-local cover URL. A remote one (Spotify's CDN,
// a radio logo) is fetched into the artwork cache in the background; until
// it is there the answer carries no cover.
func (a *API) nowPlayingCover(cover string) string {
	cover = strings.TrimSpace(cover)
	switch {
	case cover == "":
		return ""
	case strings.HasPrefix(cover, "/"):
		return cover
	case a.ArtworkCache == nil:
		return ""
	}
	if !a.AllowInsecureArtworkURLs {
		if err := validateArtworkCoverURL(cover); err != nil {
			return ""
		}
	}
	sum := sha256.Sum256([]byte(cover))
	key := "now-playing:" + hex.EncodeToString(sum[:8])
	if path := a.ArtworkCache.CachedPath(key); path != "" {
		return "/api/artwork/" + filepath.Base(path)
	}
	if _, loading := a.nowPlayingCoverFetches.LoadOrStore(key, true); !loading {
		go func() {
			defer a.nowPlayingCoverFetches.Delete(key)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := a.ArtworkCache.Fetch(ctx, key, cover); err != nil {
				log.Printf("artwork: now-playing cover: %v", err)
			}
		}()
	}
	return ""
}
