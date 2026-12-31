package server

import (
	"context"
	"errors"
	"mupibox/internal/phone"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultUIMessageDurationMS = 8000
	minUIMessageDurationMS     = 2000
	maxUIMessageDurationMS     = 30000
	maxUIMessageRunes          = 500
	maxUIMessageTitleRunes     = 80
)

type uiMessageState struct {
	ID          uint64 `json:"id"`
	Title       string `json:"title,omitempty"`
	Message     string `json:"message"`
	DurationMS  int    `json:"duration_ms"`
	ExpiresAtMS int64  `json:"expires_at_ms"`
	// Kind "address": Message is the address of the administration, which the
	// display also shows as a QR code.
	Kind string `json:"kind,omitempty"`
}

type uiStateResponse struct {
	CommunityTimerPending bool               `json:"community_timer_pending,omitempty"`
	TouchProfiles         *touchProfileState `json:"touch_profiles,omitempty"`
	RFIDAppPending        bool               `json:"rfid_app_pending,omitempty"`
	RFIDPlayerGeneration  uint64             `json:"rfid_player_generation,omitempty"`
	// Alarm is the ringing alarm, AlarmDue tells that switching off now
	// would lose one.
	Alarm    *uiAlarm `json:"alarm,omitempty"`
	AlarmDue bool     `json:"alarm_due,omitempty"`

	// StatusBarRevision changes when the app symbols must be fetched again.
	StatusBarRevision  uint64 `json:"statusbar_revision,omitempty"`
	RestartGeneration  uint64 `json:"restart_generation"`
	ActivityGeneration uint64 `json:"activity_generation"`
	// ScreenshotGeneration lets the UI poll screenshot requests through the
	// ui-state timer it already runs instead of a second HTTP timer.
	ScreenshotPlayerOnly uint64          `json:"screenshot_player_only,omitempty"`
	ScreenshotGeneration uint64          `json:"screenshot_generation"`
	Message              *uiMessageState `json:"message,omitempty"`
	// Standby asks the UI to cover the screen in black (see standby.go).
	Standby bool `json:"standby"`
	// Playing is true for playing OR paused media sessions. The UI picks its
	// idle sequence by it, so pause must not activate stopped-only power stages
	// that can kill audio or strand the touchscreen (see idle_power.go).
	Playing             bool    `json:"playing"`
	SendspinActive      bool    `json:"sendspin_active,omitempty"`
	SendspinVolume      int     `json:"sendspin_volume,omitempty"`
	SendspinVolumeKnown bool    `json:"sendspin_volume_known,omitempty"`
	SendspinTitle       string  `json:"sendspin_title,omitempty"`
	SendspinArtist      string  `json:"sendspin_artist,omitempty"`
	SendspinArtwork     string  `json:"sendspin_artwork,omitempty"`
	SendspinState       string  `json:"sendspin_state,omitempty"`
	SendspinPosition    float64 `json:"sendspin_position_seconds,omitempty"`
	SendspinDuration    float64 `json:"sendspin_duration_seconds,omitempty"`
	SendspinMediaID     string  `json:"sendspin_media_id,omitempty"`
	SendspinSampleMS    int64   `json:"sendspin_sample_ms,omitempty"`
	// HAPairing carries the Home Assistant pairing display (one-time code or
	// "waiting") for the local QML process only, so the UI needs no second
	// 500 ms poll for it. Never set for network peers or remote app calls.
	HAPairing *uiMessageState `json:"ha_pairing,omitempty"`
	// Phone: what a phone plays on the box, for the local QML process only.
	Phone *phone.Status `json:"phone,omitempty"`
	// Updating: "apps" or "system" while such an update runs. The local
	// display then asks to wait.
	Updating string `json:"updating,omitempty"`
}

func clampUIMessageDuration(value int) int {
	if value <= 0 {
		return defaultUIMessageDurationMS
	}
	if value < minUIMessageDurationMS {
		return minUIMessageDurationMS
	}
	if value > maxUIMessageDurationMS {
		return maxUIMessageDurationMS
	}
	return value
}

func truncateRunes(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit])
}

func (a *API) setUIMessage(title, message string, durationMS int) uiMessageState {
	return a.publishUIMessage(title, message, durationMS, "")
}

func (a *API) publishUIMessage(title, message string, durationMS int, kind string) uiMessageState {
	durationMS = clampUIMessageDuration(durationMS)
	state := uiMessageState{
		ID:          a.uiMessageID.Add(1),
		Title:       truncateRunes(title, maxUIMessageTitleRunes),
		Message:     truncateRunes(message, maxUIMessageRunes),
		DurationMS:  durationMS,
		Kind:        kind,
		ExpiresAtMS: time.Now().Add(time.Duration(durationMS) * time.Millisecond).UnixMilli(),
	}
	a.uiMessageMu.Lock()
	a.uiMessage = state
	a.uiMessageMu.Unlock()
	return state
}

func (a *API) currentUIMessage() *uiMessageState {
	a.uiMessageMu.RLock()
	state := a.uiMessage
	a.uiMessageMu.RUnlock()
	if state.ID == 0 || state.Message == "" || time.Now().UnixMilli() > state.ExpiresAtMS {
		return nil
	}
	copy := state
	return &copy
}

func (a *API) noteUIActivity() uint64 {
	generation := a.uiActivityGeneration.Add(1)
	if a.displaySignalOff() {
		go a.wakeDisplaySignal("activity")
	}
	return generation
}

func (a *API) uiStateResponse() uiStateResponse {
	snapshotState, snapshot, sample, maActive := a.sendspinTimedPlaybackSnapshot()
	maVolume, maKnown := 0, false
	maTitle, maArtist, maArtwork, maState := "", "", "", ""
	var maPosition, maDuration float64
	var maMediaID string
	var maSampleMS int64
	if maActive {
		maVolume, maKnown = a.sendspinVolumeSnapshot()
		maTitle, maArtist, maArtwork, _ = sendspinMetadata(snapshot)
		maState = snapshotState
		maPosition, maDuration = sendspinTiming(snapshot, sample)
		maMediaID = sendspinMediaIdentity(snapshot)
		if !sample.IsZero() {
			maSampleMS = sample.UnixMilli()
		}
		if maState == "" {
			maState = "playing"
		}
		if maTitle == "" {
			maTitle = "Music Assistant"
		}
	}
	return uiStateResponse{
		RestartGeneration:    a.uiRestartGeneration.Load(),
		ActivityGeneration:   a.uiActivityGeneration.Load(),
		ScreenshotGeneration: a.uiScreenshotRequested.Load(),
		ScreenshotPlayerOnly: a.uiScreenshotPlayerOnly.Load(),
		Message:              a.currentUIMessage(),
		Standby:              a.standby.uiBlack.Load(),
		// Idle policy only: a paused queue remains available in the player
		// but follows the "nothing playing" stages.
		Playing:             a.idleAudioSessionActive(),
		SendspinActive:      maActive,
		SendspinVolume:      maVolume,
		SendspinVolumeKnown: maKnown,
		SendspinTitle:       maTitle,
		SendspinArtist:      maArtist,
		SendspinArtwork:     maArtwork,
		SendspinState:       maState,
		SendspinPosition:    maPosition,
		SendspinDuration:    maDuration,
		SendspinMediaID:     maMediaID,
		SendspinSampleMS:    maSampleMS,
	}
}

type providerStatus struct {
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	Connected  bool   `json:"connected"`
	Active     bool   `json:"active,omitempty"`
	State      string `json:"state"`
	Backend    string `json:"backend,omitempty"`
	Error      string `json:"error,omitempty"`
}

func providerState(enabled, configured, connected bool) string {
	switch {
	case connected:
		return "connected"
	case !enabled:
		return "disabled"
	case configured:
		return "configured"
	default:
		return "not_configured"
	}
}

func (a *API) providerStatuses(ctx context.Context) map[string]providerStatus {
	result := map[string]providerStatus{}
	if a.Store == nil {
		return result
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return result
	}

	spotifyConfigured := false
	spotifyConnected := false
	spotifyActive := false
	if a.SpotifyAuth != nil {
		spotifyConfigured = strings.TrimSpace(a.SpotifyAuth.ClientID()) != "" || a.SpotifyAuth.Connected()
	}
	if _, keyOK, keyErr := a.Store.LoadSpotifySoloistAPIKey(); keyErr == nil && keyOK {
		spotifyConfigured = true
	}
	if a.Spotify != nil {
		status := a.Spotify.Status()
		spotifyConnected = status.Connected
		spotifyActive = status.Connected && (status.Playing() || status.Paused || status.Buffering)
	}
	spotify := providerStatus{
		Enabled: settings.Providers.Spotify.Enabled, Configured: spotifyConfigured,
		Connected: spotifyConnected, Active: spotifyActive,
		Backend: settings.Providers.Spotify.PlaybackBackend,
	}
	spotify.State = providerState(spotify.Enabled, spotify.Configured, spotify.Connected)
	result["spotify"] = spotify

	for _, provider := range []string{"music-assistant", "jellyfin"} {
		cfg, token, cfgErr := a.externalProviderConfig(provider)
		if cfgErr != nil {
			result[provider] = providerStatus{State: "unavailable", Error: cfgErr.Error()}
			continue
		}
		configured := strings.TrimSpace(cfg.ServerURL) != "" && strings.TrimSpace(token) != ""
		state := providerStatus{Enabled: cfg.Enabled, Configured: configured}
		if cfg.Enabled && configured {
			probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			probe, probeErr := a.externalProviderStatus(probeCtx, provider)
			cancel()
			if probeErr != nil {
				state.Error = probeErr.Error()
			} else {
				state.Connected, _ = probe["connected"].(bool)
				if msg, _ := probe["error"].(string); msg != "" {
					state.Error = msg
				}
			}
		}
		state.State = providerState(state.Enabled, state.Configured, state.Connected)
		result[provider] = state
	}

	audibleConfigured := a.audibleHelperAvailable()
	audible := providerStatus{Enabled: settings.Providers.Audible.Enabled, Configured: audibleConfigured}
	if audible.Enabled && audibleConfigured {
		audible.Connected, audible.Error = a.audibleProbe(ctx)
	}
	audible.State = providerState(audible.Enabled, audible.Configured, audible.Connected)
	result["audible"] = audible

	sendspinInstalled := false
	if _, statErr := os.Stat("/opt/mupibox-release/current/bin/sendspin-player"); statErr == nil {
		sendspinInstalled = true
	}
	sendspinActive := strings.TrimSpace(commandText(ctx, "systemctl", "is-active", "mupibox-sendspin.service")) == "active"
	sendspin := providerStatus{
		Enabled: settings.Services.Sendspin.Enabled, Configured: sendspinInstalled,
		Connected: sendspinActive, Active: sendspinActive,
	}
	sendspin.State = providerState(sendspin.Enabled, sendspin.Configured, sendspin.Connected)
	result["sendspin"] = sendspin

	return result
}

func (a *API) registerHomeAssistantRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/system/metrics", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, collectSystemMetrics())
	})

	mux.HandleFunc("POST /api/message", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Title      string `json:"title,omitempty"`
			Message    string `json:"message"`
			DurationMS int    `json:"duration_ms,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if strings.TrimSpace(input.Message) == "" {
			problem(w, http.StatusBadRequest, errors.New("message is required"))
			return
		}
		state := a.setUIMessage(input.Title, input.Message, input.DurationMS)
		jsonResponse(w, http.StatusAccepted, state)
	})

	mux.HandleFunc("GET /api/providers/status", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, a.providerStatuses(ctx))
	})
}

// audibleProbeTTL bounds how long the Audible helper's "connected" answer is
// reused for GET /api/providers/status. Every probe starts a Python process
// (~0.9 s of CPU on a Pi 4), and external clients such as Home Assistant poll
// this endpoint every ~20 s, so the TTL has to outlast the poll interval.
// Login completion and disconnect drop the cached answer at once.
const audibleProbeTTL = 60 * time.Second

func (a *API) audibleProbe(ctx context.Context) (bool, string) {
	a.audibleProbeMu.Lock()
	if !a.audibleProbeAt.IsZero() && time.Since(a.audibleProbeAt) < audibleProbeTTL {
		connected, message := a.audibleProbeConnected, a.audibleProbeErr
		a.audibleProbeMu.Unlock()
		return connected, message
	}
	a.audibleProbeMu.Unlock()

	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	probe, err := a.runAudibleHelper(probeCtx, "status")
	cancel()
	connected, message := false, ""
	if err != nil {
		message = err.Error()
	} else {
		connected, _ = probe["connected"].(bool)
	}
	a.audibleProbeMu.Lock()
	a.audibleProbeAt, a.audibleProbeConnected, a.audibleProbeErr = time.Now(), connected, message
	a.audibleProbeMu.Unlock()
	return connected, message
}

func (a *API) invalidateAudibleProbe() {
	a.audibleProbeMu.Lock()
	a.audibleProbeAt = time.Time{}
	a.audibleProbeMu.Unlock()
}
