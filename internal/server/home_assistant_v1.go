package server

import (
	"math"
	"net/http"
	"strings"

	"mupibox/internal/core"
)

// haV1Error is independent of the legacy problem() JSON shape.
func haV1Error(w http.ResponseWriter, status int, code, message string) {
	jsonResponse(w, status, map[string]any{"success": false, "error": code, "message": message})
}

// haV1RequireCredentials fails closed until TLS pinning, pairing and scoped
// bearer token verification have been implemented. It MUST NOT accept legacy
// admin cookies or infer authorization from a private-network address.
func haV1RequireCredentials(w http.ResponseWriter, r *http.Request) bool {
	if r.TLS == nil {
		haV1Error(w, http.StatusUpgradeRequired, "https_required", "This API requires verified HTTPS")
		return false
	}
	haV1Error(w, http.StatusUnauthorized, "unauthorized", "Home Assistant v1 pairing is not yet enabled")
	return false
}

type haV1Playback struct {
	State    string   `json:"state"`
	Provider string   `json:"provider"`
	Title    *string  `json:"title"`
	Artist   *string  `json:"artist"`
	Album    *string  `json:"album"`
	MediaID  *string  `json:"media_id"`
	Duration *float64 `json:"duration"`
	Position *float64 `json:"position"`
	CoverURL *string  `json:"cover_url"`
	Volume   *int     `json:"volume"`
	Muted    *bool    `json:"muted"`
}

// Home Assistant shows the volume as a percentage of the configured maximum.
// Both directions round to the nearest step: truncating them lost up to two
// points per request, so writing a reported value back made the box quieter.
func haVolumePercent(volume, maxVolume int) int {
	maxVolume = max(1, maxVolume)
	return min(100, max(0, (volume*100+maxVolume/2)/maxVolume))
}

func haVolumeFromPercent(percent float64, maxVolume int) int {
	return int(math.Round(percent * float64(maxVolume) / 100))
}

func haV1PlayerState(status core.Status) haV1Playback {
	state := strings.ToLower(status.State)
	switch state {
	case "stopped":
		state = "idle"
	case "error":
		state = "unavailable"
	}
	switch state {
	case "playing", "paused", "idle", "buffering", "unavailable":
	default:
		state = "unavailable"
	}
	provider := "local"
	var title, artist, mediaID *string
	if status.Index >= 0 && status.Index < len(status.Queue) {
		track := status.Queue[status.Index]
		if track.Title != "" {
			v := track.Title
			title = &v
		}
		if track.Provider != "" {
			provider = track.Provider
		}
		if track.Metadata.Artist != "" {
			v := track.Metadata.Artist
			artist = &v
		}
		if track.ID != "" {
			v := track.ID
			mediaID = &v
		}
	}
	var album *string
	if status.Folder != "" {
		v := status.Folder
		album = &v
	}
	var cover *string
	if status.Cover != "" {
		v := status.Cover
		cover = &v
	}
	var duration, position *float64
	if status.Duration > 0 {
		v := status.Duration
		duration = &v
	}
	if status.Position >= 0 && duration != nil {
		v := status.Position
		position = &v
	}
	var volume *int
	if status.MaxVolume > 0 {
		v := haVolumePercent(status.Volume, status.MaxVolume)
		volume = &v
	}
	return haV1Playback{State: state, Provider: provider, Title: title, Artist: artist, Album: album, MediaID: mediaID, Duration: duration, Position: position, CoverURL: cover, Volume: volume}
}
