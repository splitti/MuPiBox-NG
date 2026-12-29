package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/core"
)

func (a *API) haV1Check(w http.ResponseWriter, r *http.Request, scope string) bool {
	if r.TLS == nil {
		haV1Error(w, 426, "https_required", "Verified HTTPS required")
		return false
	}
	if a.HAV1 == nil {
		haV1Error(w, 503, "temporarily_unavailable", "Pairing not configured")
		return false
	}
	token := haV1Bearer(r)
	if !a.HAV1.authorized(token, scope) {
		if token != "" && a.HAV1.tokenExists(token) {
			haV1Error(w, 403, "insufficient_scope", "Required scope: "+scope)
		} else {
			haV1Error(w, 401, "unauthorized", "Missing or invalid token")
		}
		return false
	}
	return true
}

func haV1Parse(w http.ResponseWriter, r *http.Request, v any) bool {
	return haV1ParseLimit(w, r, v, 4096)
}
func haV1ParseLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		haV1Error(w, 400, "invalid_request", "Content-Type must be application/json")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		haV1Error(w, 400, "invalid_request", "Invalid JSON request")
		return false
	}
	var rest any
	if err := d.Decode(&rest); err != io.EOF {
		haV1Error(w, 400, "invalid_request", "Unexpected trailing data")
		return false
	}
	return true
}

// Pairing messages intentionally outlive normal transient UI notices.
// The five-minute lifetime matches the six-digit pairing-code validity.
func (a *API) haV1DisplayMessage(title, message string, ttl time.Duration) {
	a.smartCaptureEpoch.Add(1)
	a.uiMessageMu.Lock()
	defer a.uiMessageMu.Unlock()
	a.haPairingDisplay = uiMessageState{
		ID: a.uiMessageID.Add(1), Title: title, Message: message,
		DurationMS: int(ttl.Milliseconds()), ExpiresAtMS: time.Now().Add(ttl).UnixMilli(),
	}
}

// Clear immediately on successful confirmation; do not wait for the PIN TTL.
func (a *API) haV1ClearDisplay() {
	a.uiMessageMu.Lock()
	a.haPairingDisplay = uiMessageState{}
	a.uiMessageMu.Unlock()
}

func (a *API) haV1CurrentDisplay() *uiMessageState {
	a.uiMessageMu.RLock()
	defer a.uiMessageMu.RUnlock()
	v := a.haPairingDisplay
	if v.ID == 0 || time.Now().UnixMilli() >= v.ExpiresAtMS {
		return nil
	}
	return &v
}

func (a *API) registerHomeAssistantV1Routes(mux *http.ServeMux) {
	// The one-time code is available only to the local QML process, never to
	// network peers or the public UI-state/notification API.
	mux.HandleFunc("GET /api/ha/v1/pair/display", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			haV1Error(w, http.StatusForbidden, "unauthorized", "Local display only")
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"message": a.haV1CurrentDisplay()})
	})

	a.registerHAPoweroffTimerRoute(mux)
	a.registerHAPlaybackSleepTimerRoute(mux)
	a.registerHAFavoritesRoutes(mux)
	a.registerHAAppTimeRoutes(mux)
	a.registerHAUserProfileRoutes(mux)
	a.registerHAMediaRoutes(mux)
	a.registerHAMaintenanceRoutes(mux)
	mux.HandleFunc("GET /api/ha/v1/health", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, 200, map[string]any{"ok": true, "api_version": 1})
	})
	mux.HandleFunc("POST /api/ha/v1/pair/enable", func(w http.ResponseWriter, r *http.Request) {
		if a.HAV1 == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Pairing unavailable")
			return
		}
		if !a.adminAuthenticated(r) {
			haV1Error(w, 403, "pairing_not_enabled", "Local approval required")
			return
		}
		active := a.HAV1.arm()
		if !active {
			a.haV1DisplayMessage("Home Assistant: Warte auf Kopplung", "Bitte in Home Assistant die sichere Kopplung starten", 60*time.Second)
		}
		jsonResponse(w, 200, map[string]any{"success": true, "expires_in": 60, "pairing_in_progress": active, "spki_sha256": a.HAV1.SPKIFingerprint})
	})
	mux.HandleFunc("POST /api/ha/v1/pair/start", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			haV1Error(w, 426, "https_required", "Verified HTTPS required")
			return
		}
		if a.HAV1 == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Pairing not configured")
			return
		}
		var request struct {
			ClientName      string   `json:"client_name"`
			ClientID        string   `json:"client_id"`
			RequestedScopes []string `json:"requested_scopes"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		if len(request.ClientID) < 8 || len(request.ClientID) > 128 || len(request.ClientName) == 0 || len(request.ClientName) > 80 || len(request.RequestedScopes) == 0 {
			haV1Error(w, 400, "invalid_value", "Invalid client identity or requested scopes")
			return
		}
		for _, scope := range request.RequestedScopes {
			if scope != "read" && scope != "control" && scope != "power" && scope != "notify" && scope != "parental_control" && scope != "parental_settings" && scope != "library_refresh" && scope != "ui_restart" && scope != "user_profile_control" {
				haV1Error(w, 400, "invalid_value", "Unsupported scope")
				return
			}
		}
		id, code, err := a.HAV1.start(request.ClientID, request.ClientName, request.RequestedScopes)
		if err != nil {
			log.Printf("home assistant v1 pairing start rejected: %s", err.Error())
			switch err.Error() {
			case "pairing_not_enabled":
				haV1Error(w, 403, err.Error(), "Start pairing on box first")
			case "pairing_in_progress":
				haV1Error(w, 409, err.Error(), "Pairing already in progress")
			case "rate_limited":
				haV1Error(w, 429, err.Error(), "Too many pairing requests")
			default:
				haV1Error(w, 500, "internal_error", "Cannot start pairing")
			}
			return
		}
		log.Printf("home assistant v1 pairing start accepted; code shown on local display")
		// Reading the code locally and entering it in HA approves exactly the displayed permissions.
		scopeLabels := map[string]string{"read": "Status lesen", "control": "Wiedergabe steuern", "power": "Ein/Ausschalten", "notify": "Nachrichten", "parental_control": "App-Spielzeit verlängern/zurücksetzen", "parental_settings": "Dauerhafte App-Spielzeitlimits ändern", "library_refresh": "Medienbibliothek aktualisieren", "ui_restart": "Oberfläche neu starten", "user_profile_control": "Benutzerprofile wechseln"}
		var permissions []string
		for _, scope := range request.RequestedScopes {
			permissions = append(permissions, scopeLabels[scope])
		}
		message := fmt.Sprintf("Code: %s (5 Minuten)\nFreigabe: %s", code, strings.Join(permissions, ", "))
		a.haV1DisplayMessage("Home Assistant koppeln", message, 5*time.Minute)
		jsonResponse(w, 200, map[string]any{"pairing_id": id, "expires_in": 300, "code_length": 6, "confirmation": "display_code"})
	})
	mux.HandleFunc("POST /api/ha/v1/pair/confirm", func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil {
			haV1Error(w, 426, "https_required", "Verified HTTPS required")
			return
		}
		if a.HAV1 == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Pairing unavailable")
			return
		}
		var request struct {
			PairingID string `json:"pairing_id"`
			ClientID  string `json:"client_id"`
			Code      string `json:"code"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		token, scopes, err := a.HAV1.confirm(request.PairingID, request.ClientID, request.Code)
		if err != nil {
			status := 403
			if err.Error() == "pairing_expired" {
				status = 410
			}
			haV1Error(w, status, err.Error(), "Pairing unsuccessful")
			return
		}
		a.haV1ClearDisplay()
		deviceID := ""
		if a.Store != nil {
			deviceID, _ = a.Store.GetOrCreateBoxID()
		}
		jsonResponse(w, 200, map[string]any{"success": true, "access_token": token, "token_type": "Bearer", "scopes": scopes, "device_id": deviceID})
	})
	mux.HandleFunc("POST /api/ha/v1/pair/revoke", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		var request struct {
			ClientID string `json:"client_id"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		if !a.HAV1.ownedBy(haV1Bearer(r), request.ClientID) {
			haV1Error(w, 403, "insufficient_scope", "Cannot revoke another client")
			return
		}
		if err := a.HAV1.revoke(haV1Bearer(r)); err != nil {
			haV1Error(w, 500, "internal_error", "Cannot persist revocation")
			return
		}
		jsonResponse(w, 200, map[string]any{"success": true})
	})
	mux.HandleFunc("GET /api/ha/v1/info", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		id := ""
		if a.Store != nil {
			id, _ = a.Store.GetOrCreateBoxID()
		}
		name := "MuPiBox NG"
		if hostname, err := os.Hostname(); err == nil && strings.TrimSpace(hostname) != "" {
			name = strings.TrimSpace(hostname) // the box name shown in the admin
		}
		capabilities := []string{"play", "pause", "stop", "next", "previous", "set_volume", "seek", "media_metadata", "favorites", "system_diagnostics", "ui_restart"}
		if a.Store != nil && a.Connectivity != nil {
			capabilities = append(capabilities, "sleep_timer")
		}
		if a.Store != nil {
			capabilities = append(capabilities, "parental_app_time", "parental_app_time_settings", "media_browser", "provider_status", "users", "users_select", "playback_sleep_timer")
		}
		if a.librarySnapshot() != nil {
			capabilities = append(capabilities, "library_refresh")
		}
		providers := []string{"spotify", "music-assistant", "jellyfin", "audible", "sendspin"}
		if tidalExperimentalBuildAllowed() {
			providers = append(providers, "tidal")
		}
		jsonResponse(w, 200, map[string]any{"provider_status_providers": providers, "api_version": 1, "device_id": id, "name": name, "web_url": haV1WebURL(r.Host), "product": "mupibox", "generation": "ng", "software_version": a.Version, "manufacturer": "MuPiBox", "model": "MuPiBox NG", "capabilities": capabilities})
	})
	mux.HandleFunc("GET /api/ha/v1/state", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		a.smartHomeState(w, r)
	})
	mux.HandleFunc("GET /api/ha/v1/update", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		// Reuse the existing signed-release channel check; no update is installed.
		a.updateCheck(w, r)
	})
	mux.HandleFunc("POST /api/ha/v1/power", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "power") {
			return
		}
		a.smartHomePower(w, r)
	})
	mux.HandleFunc("POST /api/ha/v1/message", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "notify") {
			return
		}
		a.smartHomeMessage(w, r)
	})
	mux.HandleFunc("POST /api/ha/v1/speak", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "notify") {
			return
		}
		a.smartHomeSpeak(w, r)
	})
	mux.HandleFunc("GET /api/ha/v1/outputs", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		a.smartHomeOutputs(w, r)
	})
	mux.HandleFunc("POST /api/ha/v1/outputs/select", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "control") {
			return
		}
		a.smartHomeSelectOutput(w, r)
	})
	mux.HandleFunc("GET /api/ha/v1/screenshot", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		// A read-only client must never obtain a valid local pairing PIN.
		// Check both sides of the capture; pairing may start while it runs.
		if a.haV1CurrentDisplay() != nil || a.HAV1.pairingPending() {
			haV1Error(w, 409, "provider_unavailable", "Screenshot unavailable during pairing")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		data, err := a.captureTouchscreenScreenshot(ctx)
		if a.haV1CurrentDisplay() != nil || a.HAV1.pairingPending() {
			haV1Error(w, 409, "provider_unavailable", "Screenshot unavailable during pairing")
			return
		}
		if err != nil {
			haV1Error(w, 503, "temporarily_unavailable", "Screenshot unavailable")
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("POST /api/ha/v1/control", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "control") {
			return
		}
		a.smartHomeControl(w, r)
	})
}

// haV1WebURL points Home Assistant's "Visit" link at the admin UI on port
// 8090, using the host name or address the integration already reaches.
func haV1WebURL(requestHost string) string {
	host := requestHost
	if h, _, err := net.SplitHostPort(requestHost); err == nil {
		host = h
	}
	host = strings.Trim(strings.TrimSpace(host), "[]")
	if host == "" {
		return ""
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return "http://" + host + ":8090/"
}

func (a *API) smartHomeState(w http.ResponseWriter, r *http.Request) {
	if a.Player == nil {
		haV1Error(w, 503, "temporarily_unavailable", "Player unavailable")
		return
	}
	st := haV1PlayerState(a.Player.Status())
	now := a.nowPlaying()
	if now.Source == "music-assistant" {
		st.State, st.Provider = now.State, now.Provider
		st.MediaID, st.CoverURL = nil, nil
		st.Title, st.Artist, st.Album = &now.Title, &now.Artist, &now.Album
		st.Duration, st.Position = nil, nil
		if now.DurationMS > 0 {
			d, p := float64(now.DurationMS)/1000, float64(now.PositionMS)/1000
			st.Duration, st.Position = &d, &p
		}
		if volume, known := a.sendspinVolumeSnapshot(); known {
			v := haVolumePercent(volume, a.maMaxVolume())
			st.Volume = &v
		}
	} else if now.Source == phoneProvider {
		st.State, st.Provider = now.State, now.Provider
		st.MediaID, st.CoverURL, st.Duration, st.Position = nil, nil, nil, nil
		st.Title, st.Artist, st.Album = &now.Title, &now.Artist, &now.Album
	} else if now.Source == "spotify" && a.spotifyActive() {
		spotifyStatus := a.Spotify.Status()
		st.Provider = "spotify"
		if spotifyStatus.Buffering {
			st.State = "buffering"
		} else if spotifyStatus.Paused {
			st.State = "paused"
		} else if spotifyStatus.Playing() {
			st.State = "playing"
		}
		if spotifyStatus.Track != nil {
			track := spotifyStatus.Track
			if track.Name != "" {
				v := track.Name
				st.Title = &v
			}
			if track.URI != "" {
				v := track.URI
				st.MediaID = &v
			}
			if track.AlbumName != "" {
				v := track.AlbumName
				st.Album = &v
			}
			if len(track.ArtistNames) > 0 {
				v := strings.Join(track.ArtistNames, ", ")
				st.Artist = &v
			}
			if track.DurationMS > 0 {
				v := float64(track.DurationMS) / 1000
				st.Duration = &v
			}
			if track.PositionMS >= 0 {
				v := float64(track.PositionMS) / 1000
				st.Position = &v
			}
			if track.AlbumCoverURL != "" {
				v := track.AlbumCoverURL
				st.CoverURL = &v
			}
		}
		if spotifyStatus.VolumeSteps > 0 {
			v := spotifyStatus.Volume * 100 / spotifyStatus.VolumeSteps
			st.Volume = &v
		}
	}
	system := a.currentSystemStatus()
	device := map[string]any{"battery_percent": nil, "charging": nil, "wifi_signal_dbm": nil, "ip_address": nil, "uptime_seconds": nil}
	if system.Battery.Available {
		device["battery_percent"] = system.Battery.Percent
		device["charging"] = system.Battery.Charging
	}
	if system.WiFi.Connected {
		device["wifi_signal_dbm"] = system.WiFi.SignalDBM
		if system.WiFi.IPv4 != "" {
			device["ip_address"] = system.WiFi.IPv4
		}
	}
	if a.Store != nil {
		hat := a.MuPiHATStatus(r.Context())
		if hat.HardwareAvailable && hat.BatteryPresent && hat.BatteryPercent != nil {
			device["battery_percent"] = *hat.BatteryPercent
			device["charging"] = hat.Charging
		}
		// MuPiHAT telemetry for Home Assistant history graphs. Optional
		// fields: absent when the HAT is missing, the discharge current
		// only when the charger actually measures it.
		if hat.HardwareAvailable {
			device["external_power"] = hat.ExternalPower
			if hat.BatteryPresent && hat.BatteryVoltageMV > 0 {
				device["battery_voltage_mv"] = hat.BatteryVoltageMV
			}
			if hat.BatteryPresent && (hat.BatteryDischargeSensing || hat.Charging) {
				device["battery_current_ma"] = hat.BatteryCurrentMA
			}
			if hat.TemperatureC != nil && !math.IsNaN(*hat.TemperatureC) {
				device["mupihat_temperature_c"] = *hat.TemperatureC
			}
		}
	}
	if state := a.currentPowerState(); state != "" {
		device["power_state"] = state
	}
	if device["ip_address"] == nil {
		interfaces, _ := net.Interfaces()
		for _, iface := range interfaces {
			if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
				continue
			}
			addresses, err := iface.Addrs()
			if err == nil {
				if address := firstIPv4Address(addresses); address != "" {
					device["ip_address"] = address
					break
				}
			}
		}
	}
	if bytes, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(bytes))
		if len(fields) > 0 {
			if uptime, err := strconv.ParseFloat(fields[0], 64); err == nil {
				device["uptime_seconds"] = int64(uptime)
			}
		}
	}

	payload := map[string]any{"playback": st, "device": device, "metrics": collectSystemMetrics(), "maintenance": a.haMaintenance.snapshot(), "finish_album_active": a.smartAlbumStopActive()}
	if a.Store != nil {
		timer, err := a.nextTimerPoweroffAt(time.Now())
		if err != nil {
			haV1Error(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Poweroff timer unavailable")
			return
		}
		payload["sleep_timer"] = timer
		payload["playback_sleep_timer"] = a.haPlaybackSleepTimerAt(time.Now())
		payload["parental_app_time"] = haAppTimeState(a.parentalStatusAt(time.Now()))
		payload["user"] = haActiveUser(a.haUserProfiles())
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			payload["parental_app_time_settings"] = haAppTimeSettings(settings.ParentalControl)
		}
	}
	jsonResponse(w, 200, payload)
}

func (a *API) smartHomeControl(w http.ResponseWriter, r *http.Request) {
	var request struct {
		Command  string   `json:"command"`
		Value    *float64 `json:"value"`
		Position *float64 `json:"position"`
	}
	if !haV1Parse(w, r, &request) {
		return
	}
	if a.Player == nil {
		haV1Error(w, 503, "temporarily_unavailable", "Player unavailable")
		return
	}
	cmd := core.Command{Action: request.Command}
	switch request.Command {
	case "play", "pause", "stop", "next", "previous":
	case "set_volume":
		if request.Value == nil || *request.Value < 0 || *request.Value > 100 {
			haV1Error(w, 400, "invalid_value", "Volume must be between 0 and 100")
			return
		}
		cmd.Action = "volume"
		cmd.Value = float64(haVolumeFromPercent(*request.Value, a.Player.Status().MaxVolume))
	case "seek":
		if request.Position == nil || *request.Position < 0 {
			haV1Error(w, 400, "invalid_value", "Position must be nonnegative seconds")
			return
		}
		cmd.Value = *request.Position
	default:
		haV1Error(w, 422, "unsupported_command", "Command is not available")
		return
	}
	if (request.Value != nil && (math.IsNaN(*request.Value) || math.IsInf(*request.Value, 0))) || (request.Position != nil && (math.IsNaN(*request.Position) || math.IsInf(*request.Position, 0))) {
		haV1Error(w, 400, "invalid_value", "Invalid numeric value")
		return
	}
	if request.Command != "set_volume" && request.Command != "seek" {
		if _, err := a.awaitMusicAssistantStart(r.Context()); err != nil {
			haV1Error(w, 409, "provider_unavailable", "Music Assistant is still starting the title")
			return
		}
	}
	if request.Command == "play" || request.Command == "next" || request.Command == "previous" {
		if err := a.checkCurrentTiles(); err != nil {
			haV1Error(w, 403, "insufficient_scope", "Media tile limit reached")
			return
		}
	}
	source := a.nowPlaying().Source
	if source == "music-assistant" || (request.Command == "set_volume" && a.volumeFollowsMusicAssistant()) {
		var err error
		switch request.Command {
		case "play", "pause", "stop", "next", "previous":
			err = a.controlLocalMusicAssistant(r.Context(), request.Command)
		case "set_volume":
			_, err = a.setSendspinBoxVolume(r.Context(), haVolumeFromPercent(*request.Value, a.maMaxVolume()), false)
		default:
			haV1Error(w, 422, "unsupported_command", "Command is not available for Music Assistant")
			return
		}
		if err != nil {
			haV1Error(w, 409, "provider_unavailable", "Music Assistant could not execute command")
			return
		}
		jsonResponse(w, 200, map[string]any{"success": true})
		return
	}
	if source == phoneProvider && request.Command != "set_volume" {
		var err error
		switch request.Command {
		case "play", "pause", "stop", "next", "previous":
			if err = a.parentalPlaybackAllowed(phoneProvider); err != nil && request.Command != "pause" && request.Command != "stop" {
				haV1Error(w, 403, "insufficient_scope", "Playback blocked by parental controls")
				return
			}
			err = a.phoneStream().Command(r.Context(), request.Command)
		default:
			haV1Error(w, 422, "unsupported_command", "Command is not available for a phone")
			return
		}
		if err != nil {
			haV1Error(w, 409, "provider_unavailable", "The phone could not execute the command")
			return
		}
		jsonResponse(w, 200, map[string]any{"success": true})
		return
	}
	if source == "spotify" && a.spotifyActive() {
		settings := a.parentalSettings()
		if settings.Enabled && (a.parentalStatusAt(time.Now()).Locked || parentalProviderBlocked(settings, "spotify")) && request.Command != "pause" && request.Command != "stop" && request.Command != "set_volume" {
			haV1Error(w, 403, "insufficient_scope", "Playback blocked by parental controls")
			return
		}
		client := a.Spotify.Client()
		var err error
		switch request.Command {
		case "play":
			defer a.beginSpotifyStartMute()()
			err = client.Resume(r.Context())
		case "pause", "stop":
			err = client.Pause(r.Context())
		case "next":
			err = client.Next(r.Context())
		case "previous":
			err = client.Previous(r.Context())
		case "seek":
			err = client.Seek(r.Context(), int64(*request.Position*1000))
		case "set_volume":
			target := a.clampBoxVolume(int(*request.Value))
			a.spotifyVolumeHandoff.noteLocalVolume(target)
			err = client.SetVolume(r.Context(), target)
		}
		if err != nil {
			haV1Error(w, 409, "provider_unavailable", "Spotify could not execute command")
			return
		}
		jsonResponse(w, 200, map[string]any{"success": true})
		return
	}
	settings := a.parentalSettings()
	if settings.Enabled && (a.parentalStatusAt(time.Now()).Locked || parentalProviderBlocked(settings, a.currentLocalProvider())) && request.Command != "pause" && request.Command != "stop" && request.Command != "set_volume" {
		haV1Error(w, 403, "insufficient_scope", "Playback blocked by parental controls")
		return
	}
	if err := a.Player.Execute(cmd); err != nil {
		haV1Error(w, 409, "provider_unavailable", "Cannot execute command")
		return
	}
	jsonResponse(w, 200, map[string]any{"success": true})
}

func (a *API) smartHomePower(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action string `json:"action"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if input.Action != "reboot" && input.Action != "poweroff" {
		haV1Error(w, 400, "invalid_value", "Expected reboot or poweroff")
		return
	}
	if a.Connectivity == nil {
		haV1Error(w, 503, "temporarily_unavailable", "System agent unavailable")
		return
	}
	// Shared shutdown sound behavior for all power paths.
	if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
		log.Printf("HA power sound unavailable: %v", err)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, input.Action, "remote"); err != nil {
		a.resetShutdownSoundGuard()
		haV1Error(w, 503, "temporarily_unavailable", "Power action unavailable")
		return
	}
	jsonResponse(w, http.StatusAccepted, map[string]any{"success": true, "accepted": true})
}

func (a *API) smartHomeMessage(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title      string `json:"title"`
		Message    string `json:"message"`
		DurationMS int    `json:"duration_ms"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if len(input.Message) == 0 || len(input.Message) > 1000 || len(input.Title) > 120 || input.DurationMS < 0 || input.DurationMS > 30000 {
		haV1Error(w, 400, "invalid_value", "Invalid display message")
		return
	}
	a.setUIMessage(input.Title, input.Message, input.DurationMS)
	jsonResponse(w, 200, map[string]any{"success": true})
}

func (a *API) smartHomeSpeak(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Text string `json:"text"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if len(strings.TrimSpace(input.Text)) == 0 || len(input.Text) > 1000 {
		haV1Error(w, 400, "invalid_value", "Invalid speech text")
		return
	}
	if a.CurrentTTSManager() == nil {
		haV1Error(w, 503, "temporarily_unavailable", "TTS unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	file, err := a.CurrentTTSManager().ResolveSpeech(ctx, "home-assistant", "secure-v1", input.Text)
	if err != nil {
		haV1Error(w, 503, "temporarily_unavailable", "TTS generation failed")
		return
	}
	if err = a.playNotificationSpeech(file, func() {}); err != nil {
		haV1Error(w, 503, "temporarily_unavailable", "TTS playback failed")
		return
	}
	jsonResponse(w, 200, map[string]any{"success": true})
}

func (a *API) smartHomeOutputs(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	targets, err := a.outputTargets(ctx)
	if err != nil {
		haV1Error(w, 503, "temporarily_unavailable", "Output discovery unavailable")
		return
	}
	jsonResponse(w, 200, map[string]any{"targets": targets})
}

func (a *API) smartHomeSelectOutput(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TargetID string `json:"target_id"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if len(input.TargetID) == 0 || len(input.TargetID) > 256 {
		haV1Error(w, 400, "invalid_value", "Invalid output ID")
		return
	}
	settings := a.parentalSettings()
	if settings.Enabled && settings.BlockOutputSelection {
		haV1Error(w, 403, "insufficient_scope", "Output selection blocked by parental controls")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
	defer cancel()
	if _, err := a.selectOutputTarget(ctx, input.TargetID); err != nil {
		haV1Error(w, 409, "provider_unavailable", "Output selection failed")
		return
	}
	jsonResponse(w, 200, map[string]any{"success": true})
}
