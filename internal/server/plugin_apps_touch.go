package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

// The Qt touchscreen is a local, unprivileged client. A touch session may
// only be obtained over the *real loopback* backend address. It is short-lived,
// bound to exactly one installed app, and NEVER shared with the untrusted
// sandboxed iframe. It cannot grant admin access or change box settings.
type pluginTouchSession struct {
	appID          string
	expires        time.Time
	rendererClosed chan struct{}
	renewable      bool
	view           string // the display's name for the opened page
}
type touchTokenStore struct {
	mu     sync.Mutex
	tokens map[string]pluginTouchSession
}

var pluginTouchTokens = touchTokenStore{tokens: map[string]pluginTouchSession{}}

const touchTokenTTL = 2 * time.Hour
const touchRenewGrace = 24 * time.Hour

var touchSessionRestartLabels = map[string]string{
	"de": "App-Sitzung beendet. App neu öffnen",
	"en": "App session ended. Reopen the app",
	"es": "Sesión de la aplicación finalizada. Volver a abrir la aplicación",
	"fr": "Session de l’application terminée. Rouvrir l’application",
	"it": "Sessione dell’app terminata. Riapri l’app",
	"nl": "Appsessie beëindigd. App opnieuw openen",
	"sv": "Appsessionen har avslutats. Öppna appen igen",
}

func pluginNoteEffectiveVolume(requested, startup, maximum int) int {
	if requested <= 0 || startup <= 0 {
		return 0
	}
	if startup > 100 {
		startup = 100
	}
	if maximum <= 0 || maximum > 100 {
		maximum = 100
	}
	if requested > startup {
		requested = startup
	}
	return (requested*maximum + 50) / 100
}

// New apps may choose a 0..100% local volume slider relative to the user's
// configured startup and maximum audio limits. Legacy absolute note-volume
// calls keep their existing behavior for backwards compatibility.
func pluginNoteRelativeVolume(slider, startup, maximum int) int {
	if slider <= 0 || startup <= 0 {
		return 0
	}
	if slider > 100 {
		slider = 100
	}
	if startup > 100 {
		startup = 100
	}
	if maximum <= 0 || maximum > 100 {
		maximum = 100
	}
	return (slider*startup*maximum + 5000) / 10000
}

const minPluginNoteInterval = 75 * time.Millisecond

type pluginNoteLimiter struct {
	mu   sync.Mutex
	last map[string]time.Time
}

var pluginAudioNotes = pluginNoteLimiter{last: make(map[string]time.Time)}

func (s *pluginNoteLimiter) allow(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.last[id]) < minPluginNoteInterval {
		return false
	}
	if len(s.last) > 64 {
		for key, ts := range s.last {
			if now.Sub(ts) > time.Minute {
				delete(s.last, key)
			}
		}
	}
	s.last[id] = now
	return true
}

func touchRequestIsLocal(r *http.Request) bool {
	// Protect against reverse proxies which forward LAN requests from loopback
	// but preserve the remote Host header; the UI only uses this fixed address.
	return requestIsLoopback(r) && (r.Host == "127.0.0.1:8090" || r.Host == "localhost:8090" || r.Host == "127.0.0.1:8080" || r.Host == "localhost:8080")
}
func (s *touchTokenStore) new(id string) (string, error) { return s.issue(id, false) }
func (s *touchTokenStore) issue(id string, renewable bool) (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	token := hex.EncodeToString(bytes)
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for key, session := range s.tokens {
		if now.After(session.expires) && (!session.renewable || now.After(session.expires.Add(touchRenewGrace))) {
			s.revokeLocked(key)
		}
	}
	// Bound memory even if a user leaves/reopens apps repeatedly.
	if len(s.tokens) >= 32 {
		for key := range s.tokens {
			s.revokeLocked(key)
			if len(s.tokens) < 32 {
				break
			}
		}
	}
	s.tokens[token] = pluginTouchSession{appID: id, expires: now.Add(touchTokenTTL), renewable: renewable}
	return token, nil
}
func (s *touchTokenStore) valid(id, token string) bool {
	if len(token) != 64 {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session, found := s.tokens[token]
	if !found || time.Now().After(session.expires) {
		if found && session.renewable && time.Now().Before(session.expires.Add(touchRenewGrace)) {
			s.stopResourcesLocked(token)
		} else {
			s.revokeLocked(token)
		}
		return false
	}
	return subtle.ConstantTimeCompare([]byte(session.appID), []byte(id)) == 1
}

// A renewable web token is never valid after expiry. Only the trusted host
// can rotate it within a bounded grace period. Revoked or native tokens
// cannot be renewed, and the previous token is destroyed before issuing one.
func (s *touchTokenStore) canRenew(id, token string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.tokens[token]
	return ok && session.renewable && session.appID == id && !now.Before(session.expires) && now.Before(session.expires.Add(touchRenewGrace))
}
func (s *touchTokenStore) renew(id, token string, now time.Time) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	next := hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	session, ok := s.tokens[token]
	if !ok || !session.renewable || session.appID != id || now.Before(session.expires) || !now.Before(session.expires.Add(touchRenewGrace)) {
		return "", errors.New("touch session not renewable")
	}
	s.revokeLocked(token)
	s.tokens[next] = pluginTouchSession{appID: id, expires: now.Add(touchTokenTTL), renewable: true, view: session.view}
	return next, nil
}

// Hold one local HTTP connection for the lifetime of the trusted renderer.
// Process loss closes TCP even while its GUI thread is busy. Administrative
// revocation closes the stream as well. The absolute token lifetime still applies.
func (s *touchTokenStore) serveRunnerSession(ctx context.Context, w http.ResponseWriter, token string, permissions []string) {
	s.mu.Lock()
	session, ok := s.tokens[token]
	if !ok || session.appID != "community.mupi-run-native" || session.rendererClosed != nil {
		s.mu.Unlock()
		problem(w, 403, errors.New("runner session unavailable"))
		return
	}
	session.rendererClosed = make(chan struct{})
	s.tokens[token] = session
	s.mu.Unlock()
	defer s.revoke(token)
	controller := http.NewResponseController(w)
	jsonResponse(w, 200, map[string]any{"token": token, "permissions": permissions, "expiresSeconds": int(touchTokenTTL.Seconds())})
	if err := controller.Flush(); err != nil {
		return
	}
	expiry := time.NewTimer(time.Until(session.expires))
	defer expiry.Stop()
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-session.rendererClosed:
			return
		case <-expiry.C:
			return
		case <-keepAlive.C:
			if _, err := io.WriteString(w, "\n"); err != nil {
				return
			}
			if err := controller.Flush(); err != nil {
				return
			}
		}
	}
}

// Revoke all active app sessions immediately on disable/remove/update.
// A guest may no longer call APIs or leave a looping audio stream behind.
func (s *touchTokenStore) revokeApp(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, sess := range s.tokens {
		if sess.appID != id {
			continue
		}
		s.revokeLocked(token)
	}
}

// inUse reports whether the app is open: closing it ends its session.
func (s *touchTokenStore) inUse(id string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, session := range s.tokens {
		if session.appID == id && now.Before(session.expires) {
			return true
		}
	}
	return false
}

var touchViewName = regexp.MustCompile(`^[0-9a-z]{8,32}$`)

func (s *touchTokenStore) setView(token, view string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if session, ok := s.tokens[token]; ok && touchViewName.MatchString(view) {
		session.view = view
		s.tokens[token] = session
	}
}

// revokeView ends the sessions of one closed page, never those of a page
// that was opened after it.
func (s *touchTokenStore) revokeView(id, view string) {
	if !touchViewName.MatchString(view) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for token, session := range s.tokens {
		if session.appID == id && session.view == view {
			s.revokeLocked(token)
		}
	}
}

func (s *touchTokenStore) revoke(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revokeLocked(token)
}
func (s *touchTokenStore) revokeLocked(token string) {
	if closed := s.tokens[token].rendererClosed; closed != nil {
		close(closed)
	}
	delete(s.tokens, token)
	s.stopResourcesLocked(token)
}
func (s *touchTokenStore) stopResourcesLocked(token string) {
	touchCameraSessions.revoke(token)
	communitySpeechGate.stop("touch:" + token)
	stopPluginAudioOwner("touch:" + token)
}

// Reuse this tightly scoped bridge both for the Admin browser preview and
// native Qt. Neither caller trusts app-supplied identity or capabilities.
func (a *API) handlePluginAppBridge(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string) {
	a.handlePluginAppBridgeForView(w, r, manager, id, false, nil)
}

func (a *API) handlePluginAppBridgeForView(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, shared bool, sharedAssets []string) {
	if !a.communityAppsEnabled() {
		problem(w, http.StatusForbidden, errors.New("community apps disabled"))
		return
	}
	if err := a.parentalPlaybackAllowed("games"); err != nil {
		problem(w, http.StatusForbidden, err)
		return
	}

	app, err := manager.Lookup(id)
	if err != nil {
		problem(w, 404, err)
		return
	}
	if !app.Enabled || parentalLegacyAppProviderBlocked(a.parentalSettings(), id) {
		problem(w, 403, errors.New("app disabled or blocked"))
		return
	}
	var input struct {
		Method  string          `json:"method"`
		Payload json.RawMessage `json:"payload"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		problem(w, 400, err)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		problem(w, 400, errors.New("unexpected trailing bridge request"))
		return
	}
	if shared {
		switch input.Method {
		case "host.context", "host.capabilities", "app.status", "config.get", "storage.get", "storage.set":
		case "shared.list":
			if len(sharedAssets) == 0 {
				problem(w, 403, errors.New("shared files not authorized for this session"))
				return
			}
			raw, err := json.Marshal(input)
			if err != nil {
				problem(w, 400, err)
				return
			}
			a.servePluginSharedList(w, id, raw, sharedAssets)
			return
		case "audio.recording.play": // approved below, played by the browser
		case "tts.status": // the browser fetches the speech and adds what it is playing
		case "weather.forecast", "football.data": // read-only; place and club come from the saved settings
		default:
			problem(w, 403, errors.New("method not available in a shared app session"))
			return
		}
	}
	effectivePermissions, grantsErr := manager.EffectivePermissions(id)
	if grantsErr != nil {
		problem(w, http.StatusForbidden, errors.New("app permissions unavailable"))
		return
	}
	communityAppActivity.record(id, input.Method)
	allowed := func(permission string) bool {
		for _, p := range effectivePermissions {
			if p == permission {
				return true
			}
		}
		return false
	}
	if shared && input.Method == "audio.recording.play" {
		a.approveSharedRecording(w, id, input.Payload, sharedAssets, allowed("audio") && allowed("shared-assets"))
		return
	}
	switch input.Method {
	case "app.status":
		// Says nothing but whether this very app is shown on the box.
		jsonResponse(w, 200, map[string]any{"running": a.communityAppRunning(id, time.Now())})
	case "host.context":
		if shared {
			jsonResponse(w, 200, map[string]any{"apiVersion": "1", "sdkRevision": "1.2", "appId": id, "language": a.boxLanguage(), "preview": false, "shared": true})
			return
		}
		jsonResponse(w, 200, map[string]any{"apiVersion": "1", "sdkRevision": "1.2", "appId": id, "language": a.boxLanguage(), "preview": false, "audioSamples": true, "audioSamplePreload": true, "audioMusic": true, "audioMusicPreload": true, "audioMusicPauseResume": true, "audioMusicHoldRestore": true, "audioVolumeControl": true})
	case "host.capabilities":
		if shared {
			var permissions []string
			if allowed("storage") {
				permissions = []string{"storage"}
				if id == "community.mupi-weather" && allowed("weather") {
					permissions = append(permissions, "weather")
				}
				if id == "community.mupi-football" && allowed("football") {
					permissions = append(permissions, "football")
				}
			}
			caps := pluginSDKCapabilityList(permissions, false)
			caps["libraryTrackReferences"] = false
			files := len(sharedAssets) > 0 && allowed("shared-assets")
			if methods, ok := caps["methods"].([]map[string]any); ok {
				for _, method := range methods {
					name, _ := method["method"].(string)
					if files && (name == "shared.list" || name == "shared.read" || allowed("audio") && strings.HasPrefix(name, "audio.recording.")) ||
						allowed("audio") && strings.HasPrefix(name, "tts.") && name != "tts.prepare" {
						method["granted"], method["available"], method["touchOnly"] = true, true, false
					}
				}
			}
			jsonResponse(w, 200, caps)
			return
		}
		touchSession := touchRequestIsLocal(r) && pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session"))
		jsonResponse(w, 200, pluginSDKCapabilityList(effectivePermissions, touchSession))
	case "device.info", "device.system", "device.display", "device.audio", "device.metrics", "playback.status", "playback.queue", "playback.transport", "playback.control", "playback.seek", "playback.volume", "playback.select":
		permission := "device-status"
		if input.Method == "playback.status" || input.Method == "playback.queue" {
			permission = "playback"
		} else if input.Method == "playback.transport" || input.Method == "playback.control" || input.Method == "playback.seek" || input.Method == "playback.volume" || input.Method == "playback.select" {
			permission = "playback-control"
		}
		if !allowed(permission) {
			problem(w, http.StatusForbidden, errors.New(permission+" permission not granted"))
			return
		}
		a.handlePluginSDKPlatform(w, r, input.Method, input.Payload)
	case "library.folders", "library.tracks", "library.play":
		permission := "media-library"
		if input.Method == "library.play" {
			permission = "media-library-control"
		}
		if !allowed(permission) {
			problem(w, 403, errors.New(permission+" permission not granted"))
			return
		}
		a.handlePluginSDKLibrary(w, r, input.Method, input.Payload)
	case "coloring.list", "coloring.get":
		if !allowed("coloring-pages") || !touchRequestIsLocal(r) || !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			problem(w, http.StatusForbidden, errors.New("coloring-pages permission and local touch session required"))
			return
		}
		a.pluginColoringPages(w, r, input.Method, input.Payload)
	case "covers.sample":
		if !allowed("cover-art") || !touchRequestIsLocal(r) || !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			problem(w, http.StatusForbidden, errors.New("cover-art permission and local touch session required"))
			return
		}
		a.pluginCoverSample(w, r)
	case "optical.list", "optical.disc", "optical.play", "optical.status", "optical.transport", "optical.seek", "optical.metadata", "optical.drive":
		// Only a locally paired touch session can control an optical drive.
		// Permission revocation is evaluated on every request.
		if !allowed("optical-media") || !touchRequestIsLocal(r) ||
			!pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			problem(w, http.StatusForbidden, errors.New("USB CD requires approved optical-media and a local touch session"))
			return
		}
		a.handlePluginOpticalBridge(w, r, input.Method, input.Payload)
	case "links.list", "links.open":
		if !allowed("links") {
			problem(w, 403, errors.New("links permission not granted"))
			return
		}
		a.pluginCommunityLinks(w, input.Method, input.Payload)
	case "football.data":
		if id != "community.mupi-football" || !allowed("football") || !allowed("storage") {
			problem(w, 403, errors.New("football permission not granted"))
			return
		}
		a.handlePluginFootball(w, r, manager, id, input.Payload)
	case "weather.forecast":
		if id != "community.mupi-weather" || !allowed("weather") || !allowed("storage") {
			problem(w, 403, errors.New("weather permission not granted"))
			return
		}
		a.handlePluginWeather(w, r, manager, id, input.Payload)
	case "wled.list", "wled.command":
		if !allowed("wled") {
			problem(w, 403, errors.New("wled permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		a.wledBridge(w, r, input.Method, input.Payload)
	case "audiobookshelf.books", "audiobookshelf.cover", "audiobookshelf.play":
		if !allowed("audiobookshelf") {
			problem(w, 403, errors.New("audiobookshelf permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		a.audiobookshelfBridge(w, r, input.Method, input.Payload)
	case "tidal.tiles", "tidal.browse", "tidal.cover", "tidal.play":
		if !allowed("tidal") {
			problem(w, 403, errors.New("tidal permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		a.tidalAppBridge(w, r, input.Method, input.Payload)
	case "homeassistant.list", "homeassistant.command":
		if !allowed("homeassistant") {
			problem(w, 403, errors.New("homeassistant permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		a.pluginChildHA(w, r, input.Method, input.Payload)
	case "audio.note":
		// Browser WebAudio is not connected to the appliance's dedicated
		// PipeWire server. Explicitly audio-capable plugins play through the
		// same bounded musicbox stream as the native games instead.
		if !allowed("audio") {
			problem(w, 403, errors.New("audio permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		var payload struct {
			Note       string `json:"note"`
			Instrument string `json:"instrument"`
			Volume     int    `json:"volume"`
			Relative   bool   `json:"relative"`
		}
		if err := json.Unmarshal(input.Payload, &payload); err != nil {
			problem(w, 400, errors.New("invalid audio note payload"))
			return
		}
		payload.Note = strings.ToUpper(strings.TrimSpace(payload.Note))
		payload.Instrument = strings.ToLower(strings.TrimSpace(payload.Instrument))
		if payload.Instrument == "" {
			payload.Instrument = "musicbox"
		}
		if _, ok := pianoNoteMIDI[payload.Note]; !ok || !pianoInstruments[payload.Instrument] || payload.Volume < 0 || payload.Volume > 100 {
			problem(w, 400, errors.New("unsupported note, instrument or volume"))
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		// Both settings are 0..100 percentages: StartupVolume is relative
		// to MaxVolume, NOT an independent absolute amplitude. Apply the
		// maximum once (like the native note API) to prevent loud plugins.
		// pluginAudioGain also applies the effective output maximum (wired
		// headphones) and never exceeds box music at that maximum.
		gain := pluginAudioGain(payload.Volume, payload.Relative, settings)
		if gain <= 0 {
			jsonResponse(w, 200, map[string]bool{"ok": true})
			return
		}
		// Bound note rate per app to prevent an untrusted plugin from
		// flooding the audio stream and disrupting other playback.
		if !pluginAudioNotes.allow(id) {
			problem(w, 429, errors.New("audio note rate limit"))
			return
		}
		if err := a.pianoPlayer().playGain(payload.Note, payload.Instrument, gain); err != nil {
			problem(w, 502, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	case "audio.chord":
		// One host call schedules a bounded set of simultaneous notes. This
		// makes 4-track loopboxes practical without lifting the 75ms API
		// flood barrier or exposing raw PCM/filesystem/volume controls.
		if !allowed("audio") {
			problem(w, 403, errors.New("audio permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return
		}
		var payload struct {
			Notes []struct {
				Note       string `json:"note"`
				Instrument string `json:"instrument"`
			} `json:"notes"`
			Volume   int  `json:"volume"`
			Relative bool `json:"relative"`
		}
		if err := json.Unmarshal(input.Payload, &payload); err != nil || len(payload.Notes) < 1 || len(payload.Notes) > 4 || payload.Volume < 0 || payload.Volume > 100 {
			problem(w, 400, errors.New("invalid audio chord"))
			return
		}
		for i := range payload.Notes {
			n := &payload.Notes[i]
			n.Note = strings.ToUpper(strings.TrimSpace(n.Note))
			n.Instrument = strings.ToLower(strings.TrimSpace(n.Instrument))
			if n.Instrument == "" {
				n.Instrument = "musicbox"
			}
			if _, ok := pianoNoteMIDI[n.Note]; !ok || !pianoInstruments[n.Instrument] {
				problem(w, 400, errors.New("unsupported chord note/instrument"))
				return
			}
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, 500, err)
			return
		}
		gain := pluginAudioGain(payload.Volume, payload.Relative, settings)
		if gain <= 0 {
			jsonResponse(w, 200, map[string]bool{"ok": true})
			return
		}
		if !pluginAudioNotes.allow(id) {
			problem(w, 429, errors.New("audio chord rate limit"))
			return
		}
		for _, n := range payload.Notes {
			if err := a.pianoPlayer().playGain(n.Note, n.Instrument, gain); err != nil {
				problem(w, 502, err)
				return
			}
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	case "audio.sample.prepare", "audio.music.prepare", "audio.sample.play", "audio.sample.stop", "audio.sample.volume", "audio.music.play", "audio.music.pause", "audio.music.resume", "audio.music.hold", "audio.music.restore", "audio.music.stop", "audio.music.volume":
		if !allowed("audio") {
			problem(w, http.StatusForbidden, errors.New("audio permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, http.StatusForbidden, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		a.handlePluginAudioSample(w, r, manager, id, input.Method, input.Payload)
	case "audio.clip":
		// Only bundled media owned by the installed app; audio permission
		// and parental checks apply; arbitrary file paths are never allowed.
		if !allowed("audio") {
			problem(w, http.StatusForbidden, errors.New("audio permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, http.StatusForbidden, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		a.handlePluginAudioClip(w, r, manager, id, input.Payload)
	case "audio.recording.play", "audio.recording.stop", "audio.recording.wait", "audio.recording.status":
		if !allowed("audio") || !allowed("shared-assets") || !touchRequestIsLocal(r) || !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			problem(w, http.StatusForbidden, errors.New("audio and shared-assets permissions and a local touch session required"))
			return
		}
		a.handlePluginRecording(w, r, manager, id, input.Method, input.Payload)
	case "tts.status", "tts.speak", "tts.stop", "tts.wait", "tts.prepare":
		// The existing audio grant includes speech output. The installed
		// app does not get a separate voice/provider configuration or any
		// credentials; the owner chooses the global voice in Admin > TTS.
		if !allowed("audio") {
			problem(w, http.StatusForbidden, errors.New("audio permission not granted"))
			return
		}
		if !a.communityAppsEnabled() {
			problem(w, http.StatusForbidden, errors.New("community apps disabled"))
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		a.handlePluginTTSSpeech(w, r, manager, id, input.Method, input.Payload)
	case "config.get":
		// App receives only its own administrator-defined, nonsecret JSON
		// settings. The application cannot modify them via any SDK method.
		if !allowed("storage") {
			problem(w, http.StatusForbidden, errors.New("storage permission not granted"))
			return
		}
		value, revision, err := manager.AppAdminSettingsGet(id)
		if err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"value": value, "revision": revision})
	case "statusbar.set", "statusbar.clear":
		a.handlePluginStatusBar(w, manager, id, input.Method, input.Payload)
	case "timer.set", "timer.list", "timer.cancel":
		if !allowed("timers") {
			problem(w, 403, errors.New("timer permission not granted"))
			return
		}
		a.handlePluginTimer(w, r, manager, id, input.Method, input.Payload)
	case "storage.get":
		if !allowed("storage") {
			problem(w, 403, errors.New("storage permission not granted"))
			return
		}
		var payload struct {
			Key string `json:"key"`
		}
		if err := json.Unmarshal(input.Payload, &payload); err != nil {
			problem(w, 400, err)
			return
		}
		value, err := manager.StorageGet(id, payload.Key)
		if err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]any{"value": value})
	case "storage.set":
		if !allowed("storage") {
			problem(w, 403, errors.New("storage permission not granted"))
			return
		}
		var payload struct {
			Key   string          `json:"key"`
			Value json.RawMessage `json:"value"`
		}
		if err := json.Unmarshal(input.Payload, &payload); err != nil {
			problem(w, 400, err)
			return
		}
		if err := manager.StorageSet(id, payload.Key, payload.Value); err != nil {
			problem(w, 400, err)
			return
		}
		jsonResponse(w, 200, map[string]bool{"ok": true})
	default:
		problem(w, 400, errors.New("unsupported plugin bridge method"))
	}
}

func (a *API) registerPluginAppsTouchRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	a.registerStatusBarRoutes(mux, manager)
	a.registerLinksGuestRoutes(mux, manager)
	permit := func(w http.ResponseWriter, r *http.Request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !touchRequestIsLocal(r) {
			problem(w, 403, errors.New("touch plugin API is local-only"))
			return false
		}
		if !a.communityAppsEnabled() {
			problem(w, 403, errors.New("community apps disabled"))
			return false
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, 403, err)
			return false
		}
		return true
	}
	session := func(w http.ResponseWriter, r *http.Request, id string) bool {
		if !permit(w, r) {
			return false
		}
		if !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			if pluginTouchTokens.canRenew(id, r.Header.Get("X-MuPiBox-Touch-Session"), time.Now()) {
				// This header is emitted only before any bridge operation runs.
				w.Header().Set("X-MuPiBox-Touch-Renew", "1")
			}
			problem(w, 403, errors.New("invalid or expired touch session"))
			return false
		}
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled {
			problem(w, 403, errors.New("plugin disabled or uninstalled"))
			return false
		}
		if err := a.parentalGameAllowed(id); err != nil {
			problem(w, http.StatusForbidden, err)
			return false
		}
		return true
	}
	mux.HandleFunc("GET /api/plugin-apps/touch/apps", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		apps, err := manager.List()
		if err != nil {
			problem(w, 500, err)
			return
		}
		visible := make([]map[string]any, 0, len(apps))
		for _, app := range apps {
			if !app.Enabled || parentalLegacyAppProviderBlocked(a.parentalSettings(), app.ID) || (app.Runtime == pluginapps.NotesRuntime && !qtguest.Available()) {
				continue
			}
			visible = append(visible, map[string]any{"id": app.ID, "name": app.Name, "version": app.Version, "entry": app.Entry, "runtime": touchRuntime(app), "category": app.Settings.Category, "presentation": app.Settings, "display": app.Display, "icon": app.Icon, "cover": app.Cover})
		}
		jsonResponse(w, 200, map[string]any{"apps": visible})
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/official.mupi-lost-notes/qt-guest", func(w http.ResponseWriter, r *http.Request) {
		a.serveNotesGuest(w, r, manager)
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/guests/close", a.serveGuestClose)
	// Only the trusted, already-running native Qt touch UI uses this route.
	// A short-lived per-app session is mandatory for the shared permissioned
	// SDK bridge. Neither a downloaded JSON scene nor a LAN client gets it.
	// POST + application/json avoids simple cross-site form requests that
	// could otherwise mint a local token from an untrusted browser page.
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/native-session", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		mediaType, _, typeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if typeErr != nil || mediaType != "application/json" || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
			problem(w, 403, errors.New("native session requires trusted local Qt request"))
			return
		}
		id := r.PathValue("id")
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled || app.Runtime != "qtquick-scene" {
			problem(w, 404, errors.New("native scene unavailable"))
			return
		}
		if err := a.parentalGameAllowed(id); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		token, err := pluginTouchTokens.new(id)
		if err != nil {
			problem(w, 500, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if id == "community.mupi-run-native" {
			effective, grantErr := manager.EffectivePermissions(id)
			if grantErr != nil {
				problem(w, 403, grantErr)
				return
			}
			pluginTouchTokens.serveRunnerSession(r.Context(), w, token, effective)
			return
		}
		effective, grantErr := manager.EffectivePermissions(id)
		if grantErr != nil {
			problem(w, 403, grantErr)
			return
		}
		jsonResponse(w, 200, map[string]any{"token": token, "permissions": effective, "expiresSeconds": int(touchTokenTTL.Seconds())})
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/renew", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		// The opaque sandbox cannot send this same-origin authenticated request.
		// No CORS, native client, admin preview or paired-browser renewal.
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.Header.Get("Origin") != "http://"+r.Host || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			problem(w, 403, errors.New("trusted touch host required"))
			return
		}
		id := r.PathValue("id")
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled || app.Runtime != "web" || a.parentalGameAllowed(id) != nil {
			problem(w, 403, errors.New("touch app unavailable"))
			return
		}
		token, err := pluginTouchTokens.renew(id, r.Header.Get("X-MuPiBox-Touch-Session"), time.Now())
		if err != nil {
			problem(w, 403, err)
			return
		}
		jsonResponse(w, 200, map[string]string{"token": token})
	})
	mux.HandleFunc("GET /plugin-apps/touch", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		id := r.URL.Query().Get("id")
		app, err := manager.Lookup(id)
		if err != nil || !app.Enabled {
			problem(w, 404, os.ErrNotExist)
			return
		}
		if app.Runtime != "web" {
			problem(w, http.StatusUnsupportedMediaType, errors.New("Qt Quick scenes launch natively from the touchscreen, not via WebEngine"))
			return
		}
		if err := a.parentalGameAllowed(id); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		token, err := pluginTouchTokens.issue(id, true)
		if err != nil {
			problem(w, 500, err)
			return
		}
		pluginTouchTokens.setView(token, r.URL.Query().Get("view"))
		controller := "false"
		effective, grantErr := manager.EffectivePermissions(id)
		if grantErr != nil {
			problem(w, 403, grantErr)
			return
		}
		for _, p := range effective {
			if p == "controller" {
				controller = "true"
			}
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; img-src 'self'; frame-src 'self'; connect-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'")
		renderPluginHostPage(w, pluginTouchHostTemplate, pluginHostPageData{AppID: app.ID, Entry: app.Entry, Controller: controller, CameraAuto: map[bool]string{true: "true", false: "false"}[a.parentalCameraApproved(id)], Background: app.Settings.Background, TouchToken: token, SessionRestart: resolveLabel(touchSessionRestartLabels, a.boxLanguage())})
	})
	mux.HandleFunc("GET /plugin-apps/touch/runner.js", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = io.WriteString(w, pluginAppRunnerScript)
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/bridge", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !session(w, r, id) {
			return
		}
		// Camera methods are available ONLY via a fresh local touchscreen
		// session, not the remote Admin preview bridge. Inspect a bounded
		// request and forward every non-camera method unchanged.
		body, err := io.ReadAll(io.LimitReader(r.Body, (128<<10)+1))
		if err != nil || len(body) > 128<<10 {
			problem(w, 400, errors.New("bridge request too large"))
			return
		}
		var request struct {
			Method string `json:"method"`
		}
		if err := json.Unmarshal(body, &request); err != nil {
			problem(w, 400, err)
			return
		}
		if request.Method == "shared.list" {
			a.handlePluginSharedList(w, r, manager, id, body)
			return
		}
		if strings.HasPrefix(request.Method, "camera.") {
			a.handlePluginCameraBridge(w, r, manager, id, body)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		a.handlePluginAppBridge(w, r, manager, id)
	})
	// The trusted runner reads SMB-imported files with a private session.
	// No user-provided host path is accepted; the per-app root is fixed.
	mux.HandleFunc("GET /api/plugin-apps/touch/{id}/shared/{asset...}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginSharedRead(w, manager, id, r.PathValue("asset"))
		}
	})
	// Only the trusted local runner has the short-lived token needed for
	// binary photo writes and reads; untrusted iframes cannot call these URLs.
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/gallery", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginGallery(w, r, manager, id)
		}
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/photos", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginPhotos(w, r, manager, id)
		}
	})
	mux.HandleFunc("GET /api/plugin-apps/touch/{id}/photos", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginPhotos(w, r, manager, id)
		}
	})
	mux.HandleFunc("GET /api/plugin-apps/touch/{id}/photos/{photo}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginPhotoItem(w, r, manager, id, r.PathValue("photo"))
		}
	})
	mux.HandleFunc("DELETE /api/plugin-apps/touch/{id}/photos/{photo}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if session(w, r, id) {
			a.handlePluginPhotoItem(w, r, manager, id, r.PathValue("photo"))
		}
	})
	mux.HandleFunc("GET /api/plugin-apps/touch/{id}/controller", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !session(w, r, id) {
			return
		}
		_, err := manager.Lookup(id)
		if err != nil {
			problem(w, 404, err)
			return
		}
		enabled := false
		effective, grantErr := manager.EffectivePermissions(id)
		if grantErr != nil {
			problem(w, 403, grantErr)
			return
		}
		for _, p := range effective {
			if p == "controller" {
				enabled = true
			}
		}
		if !enabled {
			problem(w, 403, errors.New("controller not permitted"))
			return
		}
		jsonResponse(w, 200, localGamepad.snapshot())
	})
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/exit", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !session(w, r, id) {
			return
		}
		pluginTouchTokens.revoke(r.Header.Get("X-MuPiBox-Touch-Session"))
		w.WriteHeader(204)
	})
	// Sent by the display itself when it takes the page down: the page often
	// cannot say goodbye any more. Closing always works, also while parental
	// rules just stopped the app.
	mux.HandleFunc("POST /api/plugin-apps/touch/{id}/closed", func(w http.ResponseWriter, r *http.Request) {
		if !touchRequestIsLocal(r) {
			problem(w, 403, errors.New("touch plugin API is local-only"))
			return
		}
		pluginTouchTokens.revokeView(r.PathValue("id"), r.URL.Query().Get("view"))
		w.WriteHeader(204)
	})
	mux.HandleFunc("GET /plugin-apps/touch-exit", func(w http.ResponseWriter, r *http.Request) {
		if !permit(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "Close the app using the back button on the MuPiBox touchscreen.")
	})
}

// The browser page is trusted but the game iframe is not: allow-scripts ONLY,
// no same-origin, navigation, popups, forms or privileged Admin permissions.
// A local QML back button works even when a web game hangs.
const pluginTouchRunnerPage = `<!doctype html><html lang="de" data-background="{{.Background}}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1,maximum-scale=1,user-scalable=no"><title>MuPiBox Community App</title><style>html,body{margin:0;width:100%;height:100%;background:#101e36;color:white;font-family:system-ui}body{overflow:hidden}html[data-background="system"],body[data-background="system"]{background:transparent}#theme-wallpaper{position:absolute;inset:0;pointer-events:none;background-size:cover;background-position:center;background-repeat:no-repeat}iframe{position:relative;width:100%;height:100%;border:0;background:transparent}#close,#status{display:none}#session-restart{position:absolute;z-index:18;bottom:16px;left:50%;transform:translateX(-50%);max-width:90%;min-height:44px;background:#203652;color:white;border:2px solid #a9ccef;border-radius:10px;padding:8px 16px;font-size:17px}[hidden]{display:none!important}#camera-live{position:absolute;z-index:19;top:6px;right:8px;background:#702d38;color:white;border:2px solid #ff9a9a;border-radius:9px;font-size:15px;font-weight:bold;padding:7px 11px}#camera-consent{position:absolute;z-index:20;inset:0;background:#061528ed;display:flex;justify-content:center;align-items:center}#camera-consent section{background:#203652;border:2px solid #a9ccef;border-radius:16px;padding:20px;max-width:90%;font-size:19px;text-align:center}#camera-consent button{font-size:19px;border-radius:10px;border:2px solid #a1c9ef;padding:10px 16px;background:#285a89;color:white;margin:12px 5px 0}#camera-consent p{font-size:15px;color:#d5e6f5}</style></head><body data-touch="true" data-token="{{.TouchToken}}" data-app-id="{{.AppID}}" data-entry="{{.Entry}}" data-controller="{{.Controller}}" data-camera-auto="{{.CameraAuto}}" data-background="{{.Background}}"><div id="theme-wallpaper" aria-hidden="true" hidden></div><span id="status"></span><button id="close" type="button">Close</button><button id="session-restart" type="button" hidden>{{.SessionRestart}}</button><button id="camera-live" type="button" hidden>● Kamera aktiv · Stop</button><div id="camera-consent" hidden><section><strong>USB-Kamera einschalten?</strong><p>Diese App möchte Bilder der angeschlossenen Kamera anzeigen. Die Aufnahmen bleiben lokal auf der MuPiBox.</p><button id="camera-deny" type="button">Abbrechen</button><button id="camera-allow" type="button">Kamera erlauben</button></section></div><iframe id="game" title="MuPiBox Community Game" sandbox="allow-scripts"></iframe><script src="/plugin-apps/touch/runner.js"></script></body></html>`
