package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"mupibox/internal/core"

	"mupibox/internal/store"
)

// Community-app SDK capabilities are deliberately NOT an HTTP proxy.
// In particular, admin, network configuration, credentials, updates, shutdown,
// filesystem, and raw audio endpoints must never be reachable through it.
// New platform methods require an explicit capability and authorization review.
type pluginSDKCapability struct {
	Method     string `json:"method"`
	Permission string `json:"permission,omitempty"`
	Also       string `json:"also,omitempty"` // a second permission the method needs
	TouchOnly  bool   `json:"touchOnly,omitempty"`
}

// Keep this inventory in sync with pluginAppRunnerScript's method allowlist.
// The repository check in scripts/check_plugin_sdk_methods.py guards parity.
var pluginSDKCapabilities = []pluginSDKCapability{
	{Method: "host.context"}, {Method: "host.capabilities"}, {Method: "app.status"}, {Method: "app.exit"},
	{Method: "storage.get", Permission: "storage"}, {Method: "storage.set", Permission: "storage"},
	{Method: "config.get", Permission: "storage"},
	{Method: "timer.set", Permission: "timers", TouchOnly: true}, {Method: "timer.list", Permission: "timers", TouchOnly: true}, {Method: "timer.cancel", Permission: "timers", TouchOnly: true},
	{Method: "statusbar.set", TouchOnly: true}, {Method: "statusbar.clear", TouchOnly: true},
	{Method: "audio.note", Permission: "audio"}, {Method: "audio.chord", Permission: "audio"},
	{Method: "audio.clip", Permission: "audio"}, {Method: "audio.sample.prepare", Permission: "audio"},
	{Method: "audio.sample.play", Permission: "audio"}, {Method: "audio.sample.stop", Permission: "audio"},
	{Method: "audio.sample.volume", Permission: "audio"}, {Method: "audio.music.play", Permission: "audio"},
	{Method: "audio.music.prepare", Permission: "audio"},
	{Method: "audio.music.pause", Permission: "audio"}, {Method: "audio.music.resume", Permission: "audio"},
	{Method: "audio.music.hold", Permission: "audio"}, {Method: "audio.music.restore", Permission: "audio"},
	{Method: "audio.music.stop", Permission: "audio"}, {Method: "audio.music.volume", Permission: "audio"},
	{Method: "audio.recording.play", Permission: "audio", Also: "shared-assets", TouchOnly: true},
	{Method: "audio.recording.stop", Permission: "audio", Also: "shared-assets", TouchOnly: true},
	{Method: "audio.recording.wait", Permission: "audio", Also: "shared-assets", TouchOnly: true},
	{Method: "audio.recording.status", Permission: "audio", Also: "shared-assets", TouchOnly: true},
	{Method: "tts.status", Permission: "audio"}, {Method: "tts.speak", Permission: "audio"},
	{Method: "tts.stop", Permission: "audio"}, {Method: "tts.wait", Permission: "audio"},
	{Method: "tts.prepare", Permission: "audio"},
	{Method: "camera.list", Permission: "camera", TouchOnly: true},
	{Method: "camera.modes", Permission: "camera", TouchOnly: true},
	{Method: "camera.preview", Permission: "camera", TouchOnly: true},
	{Method: "camera.start", Permission: "camera", TouchOnly: true},
	{Method: "camera.capture", Permission: "camera", TouchOnly: true},
	{Method: "camera.stop", Permission: "camera", TouchOnly: true},
	{Method: "photos.save", Permission: "photo-save", TouchOnly: true},
	{Method: "photos.list", Permission: "photo-save", TouchOnly: true},
	{Method: "photos.get", Permission: "photo-save", TouchOnly: true},
	{Method: "photos.delete", Permission: "photo-save", TouchOnly: true},
	{Method: "photos.album.list", Permission: "photo-import", TouchOnly: true},
	{Method: "photos.album.page", Permission: "photo-import", TouchOnly: true},
	{Method: "photos.album.get", Permission: "photo-import", TouchOnly: true},
	{Method: "photos.album.import", Permission: "photo-import", TouchOnly: true},
	{Method: "shared.list", Permission: "shared-assets", TouchOnly: true},
	{Method: "shared.read", Permission: "shared-assets", TouchOnly: true},
	{Method: "covers.sample", Permission: "cover-art", TouchOnly: true},
	{Method: "coloring.list", Permission: "coloring-pages", TouchOnly: true},
	{Method: "coloring.get", Permission: "coloring-pages", TouchOnly: true},
	{Method: "links.list", Permission: "links"}, {Method: "links.open", Permission: "links"},
	{Method: "weather.forecast", Permission: "weather"},
	{Method: "football.data", Permission: "football"},
	{Method: "homeassistant.list", Permission: "homeassistant"},
	{Method: "homeassistant.command", Permission: "homeassistant"},
	{Method: "wled.list", Permission: "wled"},
	{Method: "wled.command", Permission: "wled"},
	{Method: "audiobookshelf.books", Permission: "audiobookshelf"},
	{Method: "audiobookshelf.cover", Permission: "audiobookshelf"},
	{Method: "audiobookshelf.play", Permission: "audiobookshelf"},
	{Method: "device.info", Permission: "device-status"},
	{Method: "device.system", Permission: "device-status"},
	{Method: "device.display", Permission: "device-status"},
	{Method: "device.audio", Permission: "device-status"},
	{Method: "device.metrics", Permission: "device-status"},
	{Method: "library.folders", Permission: "media-library"},
	{Method: "library.tracks", Permission: "media-library"},
	{Method: "library.play", Permission: "media-library-control"},
	{Method: "playback.status", Permission: "playback"},
	{Method: "playback.queue", Permission: "playback"},
	{Method: "playback.transport", Permission: "playback-control"},
	{Method: "playback.control", Permission: "playback-control"},
	{Method: "playback.seek", Permission: "playback-control"},
	{Method: "playback.volume", Permission: "playback-control"},
	{Method: "playback.select", Permission: "playback-control"},
	{Method: "optical.list", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.disc", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.play", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.status", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.transport", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.seek", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.metadata", Permission: "optical-media", TouchOnly: true},
	{Method: "optical.drive", Permission: "optical-media", TouchOnly: true},
}

func pluginSDKCapabilityList(permissions []string, touchSession bool) map[string]any {
	granted := make(map[string]bool, len(permissions))
	for _, permission := range permissions {
		granted[permission] = true
	}
	methods := make([]map[string]any, 0, len(pluginSDKCapabilities))
	for _, cap := range pluginSDKCapabilities {
		allowed := (cap.Permission == "" || granted[cap.Permission]) && (cap.Also == "" || granted[cap.Also])
		methods = append(methods, map[string]any{
			"method": cap.Method, "permission": cap.Permission,
			"granted":   allowed,
			"touchOnly": cap.TouchOnly,
			"available": allowed && (!cap.TouchOnly || touchSession),
		})
	}
	return map[string]any{"apiVersion": "1", "sdkRevision": "1.2", "libraryTrackReferences": true, "touchSession": touchSession, "methods": methods}
}

// handlePluginSDKPlatform serves a bounded, redacted view of selected core
// capabilities. Authorization is done by handlePluginAppBridge *before* entry.
// Never expose the full /api/info, /api/system or /api/status JSON objects,
// which may include internal settings, identifiers, addresses and media paths.
func (a *API) handlePluginSDKPlatform(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	switch method {
	case "device.metrics":
		jsonResponse(w, 200, pluginSDKMetrics())
	case "device.info":
		jsonResponse(w, 200, map[string]any{
			"version": a.Version, "language": a.boxLanguage(),
			"apiVersion": "1", "sdkRevision": "1.2",
		})
	case "device.system":
		s := a.currentSystemStatus()
		jsonResponse(w, 200, map[string]any{
			"online": s.Online, "internet": s.Internet,
			"wifi": map[string]any{
				"connected": s.WiFi.Connected, "signalDbm": s.WiFi.SignalDBM,
				"qualityPercent": s.WiFi.QualityPercent,
			},
			"battery": s.Battery,
		})
	case "device.display":
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 503, err)
			return
		}
		brightness, night := store.EffectiveDisplayBrightnessAt(settings.Display, time.Now())
		jsonResponse(w, 200, map[string]any{
			"brightness": brightness, "nightActive": night,
			"configuredRotation": settings.Display.NativeUIRotation,
			"rotationConfigured": settings.Display.NativeUIRotationConfigured,
		})
	case "device.audio":
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 503, err)
			return
		}
		out := map[string]any{
			"startupVolume": settings.Audio.StartupVolume,
			"maxVolume":     settings.Audio.MaxVolume,
		}
		if a.Player != nil {
			player := a.Player.Status()
			out["volume"] = player.Volume
		}
		jsonResponse(w, 200, out)
	case "playback.status":
		jsonResponse(w, 200, a.nowPlaying())
	case "playback.queue":
		now := a.nowPlaying()
		status, ok := a.webPlayerTrackQueue(now)
		if !ok {
			jsonResponse(w, 200, map[string]any{"available": false, "tracks": []any{}})
			return
		}
		limit := len(status.Queue)
		if limit > 100 {
			limit = 100
		}
		tracks := make([]map[string]any, 0, limit)
		for i := 0; i < limit; i++ {
			item := status.Queue[i]
			tracks = append(tracks, map[string]any{"index": i, "title": firstText(item.Metadata.Title, item.Title)})
		}
		jsonResponse(w, 200, map[string]any{
			"available": true, "session": status.PlaybackSession,
			"index": status.Index, "tracks": tracks, "truncated": len(status.Queue) > limit,
		})
	case "playback.control", "playback.seek", "playback.volume", "playback.select":
		a.handlePluginSDKPlayback(w, r, method, payload)
	case "playback.transport":
		if len(payload) == 0 || len(payload) > 128 {
			problem(w, 400, errors.New("invalid playback transport payload"))
			return
		}
		var request struct {
			Action TransportCommand `json:"action"`
		}
		decoder := json.NewDecoder(bytes.NewReader(payload))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			problem(w, 400, errors.New("invalid playback transport payload"))
			return
		}
		var extra any
		if err := decoder.Decode(&extra); err != io.EOF {
			problem(w, 400, errors.New("invalid playback transport payload"))
			return
		}
		switch request.Action {
		case CommandPlayPause, CommandNext, CommandPrevious, CommandVolumeUp, CommandVolumeDown:
		default:
			problem(w, 400, errors.New("unsupported playback transport action"))
			return
		}
		if err := a.ExecuteTransport(r.Context(), request.Action); err != nil {
			problem(w, 409, err)
			return
		}
		jsonResponse(w, 200, a.nowPlaying())
	default:
		problem(w, 400, errors.New("unsupported SDK platform method"))
	}
}

// Decode only the narrowly scoped schema for each command; no arbitrary HTTP or core command payload.
func decodeSDKPlayback(payload json.RawMessage, dst any) error {
	if len(payload) == 0 || len(payload) > 256 {
		return errors.New("invalid playback payload")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return errors.New("invalid playback payload")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return errors.New("invalid playback payload")
	}
	return nil
}

func (a *API) handlePluginSDKPlayback(w http.ResponseWriter, r *http.Request, method string, payload json.RawMessage) {
	ctx := r.Context()
	if method == "playback.control" {
		if _, err := a.awaitMusicAssistantStart(ctx); err != nil {
			problem(w, 409, err)
			return
		}
	}
	now := a.nowPlaying()
	var err error
	invalid := func() { problem(w, 400, errors.New("invalid playback payload")) }
	denied := func(provider string) bool {
		if err := a.pluginSDKParentalAllowed(provider); err != nil {
			problem(w, 403, err)
			return true
		}
		return false
	}
	provider := now.Provider
	if now.Source == "local" {
		switch provider {
		case "", "local":
			provider = "local-library"
		case "nas":
			provider = "nas-library"
		case "usb":
			provider = usbProvider
		case "optical":
			provider = "local-library"
		}
	}
	switch method {
	case "playback.control":
		var input struct {
			Action string `json:"action"`
		}
		if decodeSDKPlayback(payload, &input) != nil || (input.Action != "play" && input.Action != "pause" && input.Action != "stop") {
			invalid()
			return
		}
		if input.Action == "play" && denied(provider) {
			return
		}
		switch now.Source {
		case "music-assistant":
			err = a.controlLocalMusicAssistant(ctx, input.Action)
		case phoneProvider:
			err = a.phoneStream().Command(ctx, input.Action)
		case "spotify":
			if a.Spotify == nil {
				err = errors.New("Spotify unavailable")
				break
			}
			switch input.Action {
			case "play":
				if now.State != "playing" {
					defer a.beginSpotifyStartMute()()
					err = a.Spotify.Client().Resume(ctx)
				}
			case "pause":
				if now.State != "paused" {
					err = a.Spotify.Client().Pause(ctx)
				}
			default:
				err = errors.New("Spotify does not support stop; use pause")
			}
		case "local":
			if a.Player == nil {
				err = errors.New("player unavailable")
				break
			}
			if input.Action == "play" && now.State == "playing" || input.Action == "pause" && now.State == "paused" {
				break
			}
			if input.Action == "play" {
				if err = a.pauseSpotifyIfPlaying("play"); err != nil {
					break
				}
			}
			err = a.Player.Execute(core.Command{Action: input.Action})
		default:
			err = errors.New("no active playback source")
		}
	case "playback.seek":
		var input struct {
			PositionMS *int64 `json:"position_ms"`
		}
		if decodeSDKPlayback(payload, &input) != nil || input.PositionMS == nil || *input.PositionMS < 0 {
			invalid()
			return
		}
		if denied(provider) {
			return
		}
		if now.Live || now.DurationMS <= 0 {
			problem(w, 409, errors.New("active track cannot be seeked"))
			return
		}
		pos := min(*input.PositionMS, now.DurationMS)
		switch now.Source {
		case "spotify":
			if a.Spotify == nil {
				err = errors.New("Spotify unavailable")
			} else {
				err = a.Spotify.Client().Seek(ctx, pos)
			}
		case "local":
			if a.Player == nil {
				err = errors.New("player unavailable")
			} else {
				err = a.Player.Execute(core.Command{Action: "seek", Value: float64(pos) / 1000})
			}
		default:
			err = errors.New("playback source cannot be seeked")
		}
	case "playback.volume":
		var input struct {
			Value    *int `json:"value"`
			Relative bool `json:"relative"`
		}
		if decodeSDKPlayback(payload, &input) != nil || input.Value == nil || *input.Value > 100 || *input.Value < -100 || (!input.Relative && *input.Value < 0) {
			invalid()
			return
		}
		if a.Player == nil {
			problem(w, 409, errors.New("player unavailable"))
			return
		}
		if a.volumeFollowsMusicAssistant() {
			_, err = a.setSendspinBoxVolume(ctx, *input.Value, input.Relative)
		} else {
			action := "volume"
			if input.Relative {
				action = "volume_delta"
			}
			// The controller serializes and clamps both absolute and relative volume.
			err = a.Player.Execute(core.Command{Action: action, Value: float64(*input.Value)})
			if err == nil {
				a.pushBoxVolumeToSpotify("community SDK volume")
			}
		}
	case "playback.select":
		var input struct {
			Session *uint64 `json:"session"`
			Index   *int    `json:"index"`
		}
		if decodeSDKPlayback(payload, &input) != nil || input.Session == nil || input.Index == nil || *input.Index < 0 || *input.Index >= 100 {
			invalid()
			return
		}
		if denied(provider) {
			return
		}
		status, ok := a.webPlayerTrackQueue(now)
		if !ok || status.PlaybackSession != *input.Session || *input.Index >= len(status.Queue) {
			problem(w, 409, errors.New("title list is no longer current"))
			return
		}
		cmd := core.Command{Action: "select_track", FolderID: status.FolderID, ItemIndex: *input.Index, ExpectedSession: input.Session}
		if err := a.parentalCommandAllowed(cmd); err != nil {
			problem(w, 403, err)
			return
		}
		if err = a.pauseSpotifyIfPlaying(cmd.Action); err == nil {
			err = a.Player.Execute(cmd)
		}
	}
	if err != nil {
		problem(w, 409, errors.New("playback operation unavailable"))
		return
	}
	jsonResponse(w, 200, a.nowPlaying())
}

// Only publish aggregate health metrics; sample at most every five seconds
// across all apps to keep CPU, memory and filesystem work bounded.
var pluginSDKMetricsCache struct {
	sync.Mutex
	at    time.Time
	value systemMetrics
}

func pluginSDKMetrics() map[string]any {
	pluginSDKMetricsCache.Lock()
	defer pluginSDKMetricsCache.Unlock()
	if time.Since(pluginSDKMetricsCache.at) >= 5*time.Second {
		pluginSDKMetricsCache.value = collectSystemMetrics()
		pluginSDKMetricsCache.at = time.Now()
	}
	v := pluginSDKMetricsCache.value
	return map[string]any{"cpuPercent": v.CPUPercent, "ramPercent": v.RAMPercent, "diskPercent": v.DiskPercent, "temperatureC": v.TemperatureC, "collectedAt": v.CollectedAt}
}

func (a *API) pluginSDKParentalAllowed(provider string) error {
	if provider == usbProvider && !a.usbMediaVisible() {
		return errors.New("USB media are not available to this profile")
	}
	if provider == "nas-library" {
		if err := a.parentalPlaybackAllowed("local-library"); err != nil {
			return err
		}
	}
	return a.parentalPlaybackAllowed(provider)
}
