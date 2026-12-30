package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

// spotifyStatusResponse is a small, stable JSON shape for the touch/admin
// UI -- deliberately not spotify.Status verbatim, so the wire format does
// not silently change if go-librespot's own schema grows fields we do not
// use yet.
type spotifyStatusResponse struct {
	Connected   bool                `json:"connected"`
	Playing     bool                `json:"playing"`
	Paused      bool                `json:"paused"`
	Buffering   bool                `json:"buffering"`
	Volume      int                 `json:"volume"`
	VolumeSteps int                 `json:"volume_steps"`
	Track       *spotifyTrackFields `json:"track,omitempty"`
	// ExternallyOriginated (Phase 11 hardware-acceptance FINAL
	// CORRECTNESS round, §4): true when the current Spotify Connect
	// session was started by something other than our own /api/spotify/
	// command calls (see spotify.Status.ExternallyOriginated). QML uses
	// this to clear its "known active content context" (the MuPiBox-
	// initiated album/playlist track list for the Player's title-list
	// subview) the moment a track we did not start becomes active --
	// see §4's "do not invent a list" rule.
	ExternallyOriginated bool   `json:"externally_originated,omitempty"`
	KnownContentURI      string `json:"known_content_uri,omitempty"`
	// ContextURI is what the box started or the player reports: an album,
	// playlist or show. The display's title list follows it, also when a card
	// or a button started it. See spotifyTitleListContext.
	ContextURI string `json:"context_uri,omitempty"`
	// Same names and values as in the box player's status.
	PlayModes bool   `json:"play_modes,omitempty"`
	Shuffle   bool   `json:"shuffle,omitempty"`
	Repeat    string `json:"repeat,omitempty"`
}
type spotifyTrackFields struct {
	Name string `json:"name"`
	// URI is the Spotify track's own stable identifier (e.g.
	// "spotify:track:..."), exposed so the QML Player's context-bar TTS
	// (Phase 11 hardware-acceptance FINAL CORRECTNESS round, §3) can key
	// its speech source on the actual current track, not merely its
	// displayed name -- a track change always changes this too, so a
	// long-press can never resolve to a stale, previously-playing track.
	URI        string   `json:"uri,omitempty"`
	Artists    []string `json:"artists"`
	Album      string   `json:"album"`
	Cover      string   `json:"cover,omitempty"`
	PositionMS int64    `json:"position_ms"`
	DurationMS int64    `json:"duration_ms"`
}

func toSpotifyStatusResponse(s spotify.Status) spotifyStatusResponse {
	out := spotifyStatusResponse{
		Connected: s.Connected, Playing: s.Playing(), Paused: s.Paused,
		Buffering: s.Buffering, Volume: s.Volume, VolumeSteps: s.VolumeSteps,
		ExternallyOriginated: s.ExternallyOriginated(),
		PlayModes:            spotifyPlayModes(s), Shuffle: s.ShuffleContext,
		ContextURI: s.ContextURI,
	}
	if mode := s.RepeatMode(); mode != core.RepeatOff {
		out.Repeat = mode
	}
	if s.Track != nil {
		out.Track = &spotifyTrackFields{
			Name: s.Track.Name, URI: s.Track.URI, Artists: s.Track.ArtistNames, Album: s.Track.AlbumName,
			Cover: s.Track.AlbumCoverURL, PositionMS: s.Track.PositionMS, DurationMS: s.Track.DurationMS,
		}
	}
	return out
}

// spotifyTitleListContext names the album, playlist or show whose titles
// belong to a playback the box started. Soloist never reports a context, so
// the one the box asked for counts (NG#157). Only for the display: status
// itself stays what the player said.
func (a *API) spotifyTitleListContext(status spotify.Status) string {
	a.spotifyProgressMu.Lock()
	pending, resolved := a.spotifyProgressPendingContext, a.spotifyProgressContext
	a.spotifyProgressMu.Unlock()
	if pending != "" {
		return pending
	}
	uri := firstText(status.ContextURI, resolved)
	kind, id, ok := spotifyContextParts(uri)
	if !ok || kind != "album" || a.Store == nil || status.Track == nil || status.Track.URI == "" || status.Track.AlbumURI == uri {
		return uri
	}
	contains, known, err := a.Store.SpotifyCachedAlbumContainsTrack(id, status.Track.URI)
	if err != nil || !known || contains {
		return uri
	}
	// Spotify went on to something else. Only content that was chosen for the
	// box may be listed; for anything else the display shows no list.
	return firstText(a.spotifyExternalContent(status), status.Track.URI)
}

// Spotify reports raw Connect volume, but NG has one accepted box volume.
// Never expose a rejected activation-volume echo as a UI volume jump.
func (a *API) spotifyStatusResponse(status spotify.Status) spotifyStatusResponse {
	response := toSpotifyStatusResponse(status)
	if status.ExternallyOriginated() {
		response.KnownContentURI = a.spotifyExternalContent(status)
	} else if a != nil {
		response.ContextURI = a.spotifyTitleListContext(status)
	}
	if a != nil && a.Player != nil {
		response.Volume = a.currentBoxVolume()
		response.VolumeSteps = 100
	}
	return response
}

// spotifyVolumeSync is the single path that pushes the box volume to Spotify
// for corrections; requests coalesce (see spotifyVolumeEnforcer).
func (a *API) spotifyVolumeSync() *spotifyVolumeEnforcer {
	a.spotifyVolumeEnforcerInit.Do(func() {
		a.spotifyVolumeEnforcer.send = func(ctx context.Context, volume int) error {
			if a.Spotify == nil || !a.spotifyUseAllowed() {
				return nil
			}
			return a.Spotify.Client().SetVolume(ctx, volume)
		}
	})
	return &a.spotifyVolumeEnforcer
}

// updateSpotifyVolumeGate keeps Soloist's stream muted while Spotify is
// paused or louder than the box volume (see spotifyStreamGate).
func (a *API) updateSpotifyVolumeGate(eventType string, active bool, status spotify.Status, decision spotifyVolumeDecision) {
	if eventType == "poll" || eventType == "position_sync" {
		return // periodic snapshots never change the gate
	}
	gate := &a.spotifyStreamGate
	switch {
	case !active || !status.Playing():
		gate.set(true, false, false)
	case status.Volume > decision.volume:
		// A correction to the box volume is on its way (enforce): hold the
		// sound back until Soloist confirms it, at most one second.
		gate.set(true, true, false)
	default:
		gate.set(false, false, decision.transition)
	}
}

// holdSpotifyGateForStart closes the volume gate before the box itself
// starts or resumes a Spotify that is not playing: the first play after a
// boot got its stream at Spotify Connect's stored 100 % (measured on .110)
// before the box's correction landed. The gate opens once Soloist reports
// the box volume, at the latest spotifyGateMaxClosed after the stream was
// muted.
func (a *API) holdSpotifyGateForStart() {
	if a == nil || a.Spotify == nil || a.Spotify.Status().Playing() {
		return
	}
	a.spotifyStreamGate.set(true, true, true)
}

// pushBoxVolumeToSpotify makes a connected Spotify session take the current
// box volume, also while it is paused: otherwise a later resume from the
// phone would start at Soloist's old value.
func (a *API) pushBoxVolumeToSpotify(reason string) {
	if a == nil || a.Spotify == nil || a.Player == nil {
		return
	}
	status := a.Spotify.Status()
	if !status.Connected {
		return
	}
	box := a.currentBoxVolume()
	if status.Volume == box {
		return
	}
	a.spotifyVolumeHandoff.noteLocalVolume(box)
	log.Printf("spotify: following box volume %d (was %d, %s)", box, status.Volume, reason)
	a.spotifyVolumeSync().request(box)
}

// WireSpotifyArbitration is the Spotify-becomes-active-so-local-yields half
// of the audio arbitration (see pauseSpotifyIfPlaying in server.go for the
// other direction). Only reacts to playback genuinely started elsewhere
// (status.ExternallyOriginated(), i.e. the Spotify app or another Connect
// controller picked this box) -- never to the state changes our own pause/
// resume calls produce, which would risk a feedback loop.
func (a *API) WireSpotifyArbitration() {
	if a.Spotify == nil {
		return
	}
	// A backend that stopped during a first-play mute must not leave the
	// whole box silent (see spotify_start_mute.go).
	go a.spotifyStartMute.recoverExistingBus()
	a.Spotify.OnEvent(func(eventType string, status spotify.Status) {
		if !a.spotifyUseAllowed() {
			return
		}
		// Persist provider-neutral progress on every meaningful state change
		// and at most every ten seconds while position updates stream in.
		// "poll"/"position_sync" are periodic position refreshes; all other
		// events (pause, seek, track change, disconnect) force an immediate
		// save so an abrupt power-off loses as little progress as possible.
		a.observeSpotifyProgress(status, eventType != "poll" && eventType != "position_sync")
		a.spotifyStartMute.observe(status)
		if status.Buffering {
			// Waiting for audio may mean the internet is gone: check now
			// instead of at the next periodic check.
			a.RequestInternetCheck()
		}
		if a.Player == nil {
			return
		}
		// The box volume rules; Spotify follows it (see spotifyVolumeHandoff).
		playerStatus := a.Player.Status()
		active := status.Connected && !status.Stopped
		decision := a.spotifyVolumeHandoff.evaluate(time.Now(), eventType, active, status.Playing(),
			status.Volume, playerStatus.Volume, playerStatus.MaxVolume)
		if active {
			if decision.enforce {
				if decision.adopt {
					log.Printf("spotify: limiting volume report %d to %d (box %d, event=%s)",
						status.Volume, decision.volume, playerStatus.Volume, eventType)
				} else {
					log.Printf("spotify: keeping box volume %d instead of reported %d (event=%s, transition=%v)",
						decision.volume, status.Volume, eventType, decision.armed)
				}
				// Never block the Soloist event reader with a command.
				a.spotifyVolumeSync().request(decision.volume)
			}
			if decision.adopt && decision.volume != playerStatus.Volume {
				_ = a.Player.Execute(core.Command{Action: "volume", Value: float64(decision.volume)})
			}
		}
		a.updateSpotifyVolumeGate(eventType, active, status, decision)
		if !status.Playing() || !status.ExternallyOriginated() {
			return
		}
		if a.Player.Status().State == "playing" {
			// A useful forensic marker for reports that an audiobook paused
			// "by itself": identify an external Spotify takeover in the journal.
			// Never log access tokens or album URLs.
			log.Printf("playback arbitration: pausing local for external Spotify event=%s origin=%s", eventType, status.PlayOrigin)
			_ = a.Player.Execute(core.Command{Action: "pause"})
		}
	})
}

const (
	spotifyActivationDeviceAttempts      = 4
	spotifyActivationPollInterval        = 350 * time.Millisecond
	spotifyActivationSessionAttempts     = 10
	spotifyActivationSessionPollInterval = 150 * time.Millisecond
)

// activateSpotifyPlaybackSession recovers the one state go-librespot cannot
// recover locally after a reboot: the daemon is visible as a Spotify Connect
// device, but GET /status still answers 204 until a controller selects it.
//
// This is intentionally called only after an explicit MuPiBox play tap already
// proved that no session exists. Nothing runs at boot, so restarting a box can
// never steal playback from somebody's phone or another Connect speaker.
func (a *API) activateSpotifyPlaybackSession(ctx context.Context, client spotify.PlaybackClient) error {
	a.spotifyActivationMu.Lock()
	defer a.spotifyActivationMu.Unlock()

	// Another near-simultaneous tap may have completed recovery while this
	// request waited for the lock.
	if status, err := client.FetchStatus(ctx); err == nil && status.Connected {
		return nil
	}
	if a.SpotifyWebAPI == nil {
		return errors.New("Spotify Web API is unavailable")
	}
	deviceName := strings.TrimSpace(a.SpotifyDeviceName)
	if deviceName == "" {
		return errors.New("Spotify device name is unavailable")
	}

	var deviceID string
	for attempt := 0; attempt < spotifyActivationDeviceAttempts; attempt++ {
		devices, err := a.SpotifyWebAPI.PlaybackDevices(ctx)
		if err != nil {
			return fmt.Errorf("list Spotify Connect devices: %w", err)
		}
		for _, device := range devices {
			if device.ID != "" && !device.IsRestricted && strings.EqualFold(strings.TrimSpace(device.Name), deviceName) {
				deviceID = device.ID
				break
			}
		}
		if deviceID != "" {
			break
		}
		if attempt+1 < spotifyActivationDeviceAttempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(spotifyActivationPollInterval):
			}
		}
	}
	if deviceID == "" {
		return fmt.Errorf("Spotify Connect device %q did not appear after reboot", deviceName)
	}
	if err := a.SpotifyWebAPI.TransferPlayback(ctx, deviceID, false); err != nil {
		return fmt.Errorf("activate Spotify Connect device %q: %w", deviceName, err)
	}

	// Transfer is asynchronous from go-librespot's point of view. Do not send
	// the retry until its local API actually reports the newly-established
	// session; otherwise we recreate the exact first-play race we are fixing.
	for attempt := 0; attempt < spotifyActivationSessionAttempts; attempt++ {
		status, err := client.FetchStatus(ctx)
		if err == nil && status.Connected {
			return nil
		}
		if attempt+1 < spotifyActivationSessionAttempts {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(spotifyActivationSessionPollInterval):
			}
		}
	}
	return fmt.Errorf("Spotify Connect device %q did not establish a local session", deviceName)
}

func (a *API) registerSpotifyRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spotify/status", func(w http.ResponseWriter, r *http.Request) {
		if a.Spotify == nil || !a.spotifyUseAllowed() {
			jsonResponse(w, http.StatusOK, spotifyStatusResponse{})
			return
		}
		jsonResponse(w, http.StatusOK, a.spotifyStatusResponse(a.Spotify.Status()))
	})
	mux.HandleFunc("POST /api/spotify/command", func(w http.ResponseWriter, r *http.Request) {
		if a.Spotify == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("spotify unavailable"))
			return
		}
		var input struct {
			Action    string `json:"action"`
			Value     int64  `json:"value,omitempty"`
			Mode      string `json:"mode,omitempty"`
			URI       string `json:"uri,omitempty"`
			SkipToURI string `json:"skip_to_uri,omitempty"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Action != "pause" && input.Action != "volume" && input.Action != "seek" && a.parentalStatusAt(time.Now()).Locked {
			problem(w, http.StatusForbidden, errParentalPlaybackLocked)
			return
		}
		if input.Action == "play" || input.Action == "resume" || input.Action == "next" || input.Action == "previous" || input.Action == "shuffle" || input.Action == "repeat" {
			keys := a.mediaTileKeys("spotify", input.URI, input.SkipToURI)
			if input.URI == "" {
				keys, _ = a.spotifyTileKeys()
			}
			if err := a.checkTileKeys(keys, time.Now()); err != nil {
				problem(w, http.StatusForbidden, err)
				return
			}
		}
		timeout := 8 * time.Second
		if input.Action == "play" && strings.HasPrefix(input.URI, "spotify:playlist:") {
			timeout = 50 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		client := a.Spotify.Client()
		// This call itself starts/resumes Spotify audio, so it is our own
		// half of the audio-arbitration pair (see pauseSpotifyIfPlaying in
		// server.go): the WebSocket-driven arbitration handler only reacts
		// to externally-originated play_origin values and would not catch
		// a play/resume we trigger ourselves through this very endpoint.
		if input.Action == "play" || input.Action == "resume" {
			a.holdSpotifyGateForStart()
			if a.Player != nil {
				playerStatus := a.Player.Status()
				if playerStatus.State == "playing" {
					_ = a.Player.Execute(core.Command{Action: "pause"})
				}
				// Apply the single box volume before Spotify becomes audible so a
				// source switch can never jump to Soloist's previous volume.
				if err := client.SetVolume(ctx, playerStatus.Volume); err != nil {
					problem(w, http.StatusBadGateway, err)
					return
				}
			}
		}
		var err error
		contextSwitchPending := false
		switch input.Action {
		case "pause":
			err = client.Pause(ctx)
		case "play":
			// A uri starts a new context (album/playlist/track from the
			// content browser); without one, "play" is just an alias for
			// resuming whatever was paused, same as "resume".
			if input.URI != "" {
				current := a.Spotify.Status()
				a.observeSpotifyProgress(current, true)
				a.beginSpotifyProgressContextSwitch(input.URI, input.SkipToURI, current)
				contextSwitchPending = true
				defer a.beginSpotifyStartMute()()
				err = a.playSpotifyContext(ctx, client, input.URI, input.SkipToURI)
			} else {
				defer a.beginSpotifyStartMute()()
				err = client.Resume(ctx)
			}
		case "resume":
			defer a.beginSpotifyStartMute()()
			err = client.Resume(ctx)
		case "next":
			err = client.Next(ctx)
		case "previous":
			err = client.Previous(ctx)
		case "seek":
			err = client.Seek(ctx, input.Value)
		case "volume":
			selected := a.clampBoxVolume(int(input.Value))
			a.spotifyVolumeHandoff.noteLocalVolume(selected)
			err = client.SetVolume(ctx, selected)
		case "shuffle":
			err = setSpotifyShuffle(ctx, client, a.Spotify.Status(), input.Value != 0)
		case "repeat":
			if err = a.checkCurrentTiles(); err == nil {
				err = setSpotifyRepeat(ctx, client, a.Spotify.Status(), input.Mode)
			}
		default:
			problem(w, http.StatusBadRequest, errors.New("unknown action"))
			return
		}
		if err != nil {
			if contextSwitchPending {
				a.cancelSpotifyProgressContextSwitch()
			}
			problem(w, http.StatusBadGateway, err)
			return
		}
		// Fetch fresh rather than returning the Manager's cache: that cache
		// only updates asynchronously off the WebSocket event stream, so it
		// would echo back the pre-command state and make the touch/admin UI
		// briefly show the wrong toggle position right after tapping it.
		status, statusErr := client.FetchStatus(ctx)
		if statusErr != nil {
			cached := a.Spotify.Status()
			a.observeSpotifyProgress(cached, true)
			jsonResponse(w, http.StatusOK, a.spotifyStatusResponse(cached))
			return
		}
		// go-librespot answers play with 204 even when no Spotify session
		// exists. This is normally the first play after a reboot: the device
		// is already advertised through Spotify Connect, but nobody has
		// selected it yet. Recover that one missing activation automatically,
		// then repeat the exact title the user tapped.
		if input.Action == "play" && input.URI != "" && !status.Connected {
			if activationErr := a.activateSpotifyPlaybackSession(ctx, client); activationErr != nil {
				if contextSwitchPending {
					a.cancelSpotifyProgressContextSwitch()
				}
				problem(w, http.StatusConflict, fmt.Errorf("spotify device has no active session and automatic activation failed: %w", activationErr))
				return
			}

			// The pre-play volume write above also happened while no session
			// existed and therefore may have been a no-op. Re-apply the single
			// box volume before the retry can become audible.
			if a.Player != nil {
				if volumeErr := client.SetVolume(ctx, a.Player.Status().Volume); volumeErr != nil {
					if contextSwitchPending {
						a.cancelSpotifyProgressContextSwitch()
					}
					problem(w, http.StatusBadGateway, volumeErr)
					return
				}
			}
			if retryErr := a.playSpotifyContext(ctx, client, input.URI, input.SkipToURI); retryErr != nil {
				if contextSwitchPending {
					a.cancelSpotifyProgressContextSwitch()
				}
				problem(w, http.StatusBadGateway, retryErr)
				return
			}
			status, statusErr = client.FetchStatus(ctx)
			if statusErr != nil {
				if contextSwitchPending {
					a.cancelSpotifyProgressContextSwitch()
				}
				problem(w, http.StatusBadGateway, statusErr)
				return
			}
			if !status.Connected {
				if contextSwitchPending {
					a.cancelSpotifyProgressContextSwitch()
				}
				problem(w, http.StatusConflict, errors.New("spotify device did not become active after automatic recovery"))
				return
			}
		}
		a.observeSpotifyProgress(status, true)
		jsonResponse(w, http.StatusOK, a.spotifyStatusResponse(status))
	})
}
