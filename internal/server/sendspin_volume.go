package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"mupibox/internal/core"
	"mupibox/internal/store"
	"net/http"
	"time"
)

const sendspinVolumeRefreshInterval = 4 * time.Second

// maStartGrace bounds how long an accepted start may stay unreported. MA
// answers play_media before the stream runs, and the activity probe reads
// its state only every two seconds.
const maStartGrace = 10 * time.Second

// maStartCommandWait is how long pause, next and the like wait for that
// report. Hardware buttons allow five seconds for the whole command.
var maStartCommandWait = 3 * time.Second

// beginMusicAssistantStart makes volume commands follow the local MA player
// while a start is in flight. Without it they would still reach the previous
// player, and the new title would keep the old volume.
func (a *API) beginMusicAssistantStart() func(accepted bool) {
	a.maVolumeMu.Lock()
	a.maStarts++
	a.maVolumeMu.Unlock()
	return func(accepted bool) {
		a.maVolumeMu.Lock()
		defer a.maVolumeMu.Unlock()
		a.maStarts--
		if accepted {
			a.maStartUntil = time.Now().Add(maStartGrace)
		}
	}
}

// volumeFollowsMusicAssistant is the one decision all volume controls share.
func (a *API) volumeFollowsMusicAssistant() bool {
	now := a.nowPlaying()
	return now.Source == "music-assistant" || a.musicAssistantStartPending(now)
}

// musicAssistantStartPending reports a start of the local MA player that has
// not become the active source yet.
func (a *API) musicAssistantStartPending(now nowPlayingResponse) bool {
	if now.Source == "music-assistant" || now.State == "playing" {
		return false
	}
	a.maVolumeMu.Lock()
	defer a.maVolumeMu.Unlock()
	return a.maStarts > 0 || time.Now().Before(a.maStartUntil)
}

// awaitMusicAssistantStart holds a transport command back until MA reports a
// start that is under way. The command would otherwise reach the previous
// player, and "pause" would bring the previous title back. It returns true
// if it waited and the command now belongs to the new title.
func (a *API) awaitMusicAssistantStart(ctx context.Context) (bool, error) {
	if !a.musicAssistantStartPending(a.nowPlaying()) {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, maStartCommandWait)
	defer cancel()
	for {
		a.sendspinSessionActive(true)
		now := a.nowPlaying()
		if now.Source == "music-assistant" {
			return true, nil
		}
		if !a.musicAssistantStartPending(now) {
			return false, nil // refused, or something else was started meanwhile
		}
		select {
		case <-ctx.Done():
			return false, errors.New("Music Assistant is still starting the title")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// takeMusicAssistantVolumeTurn serializes volume changes of the local MA
// player. Each one reads a level and writes another over the network, so two
// at once could lose a step or bring back an older, louder value.
func (a *API) takeMusicAssistantVolumeTurn(ctx context.Context) (func(), error) {
	a.maVolumeTurnInit.Do(func() { a.maVolumeTurn = make(chan struct{}, 1) })
	select {
	case a.maVolumeTurn <- struct{}{}:
		return func() { <-a.maVolumeTurn }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("Music Assistant volume is busy: %w", ctx.Err())
	}
}

// applyMusicAssistantStartVolume moves the local MA player to the box volume
// before a start and returns the level it requested.
func (a *API) applyMusicAssistantStartVolume(ctx context.Context, playerID string) (int, error) {
	done, err := a.takeMusicAssistantVolumeTurn(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	volume := min(a.currentBoxVolume(), a.maMaxVolume())
	if _, err := a.setLocalMusicAssistantVolume(ctx, playerID, volume); err != nil {
		return 0, fmt.Errorf("set safe Music Assistant start volume: %w", err)
	}
	// A successful volume_set RPC does not prove that the local
	// player applied zero. Do not start a muted session on an
	// unconfirmed volume report.
	if volume == 0 {
		return 0, a.confirmLocalMAMute(ctx, playerID)
	}
	return volume, nil
}

// reconcileMusicAssistantStartVolume passes on a box volume that changed
// during the start without reaching MA, such as an output switch. The start
// itself has succeeded, so a failure here is only logged.
func (a *API) reconcileMusicAssistantStartVolume(ctx context.Context, playerID string, applied int) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	done, err := a.takeMusicAssistantVolumeTurn(ctx)
	if err == nil {
		defer done()
		volume := min(a.currentBoxVolume(), a.maMaxVolume())
		a.maVolumeMu.Lock()
		current := a.maVolumeKnown && a.maVolumeValue == volume
		a.maVolumeMu.Unlock()
		if volume == applied || current {
			return
		}
		_, err = a.setLocalMusicAssistantVolume(ctx, playerID, volume)
	}
	if err != nil {
		log.Printf("Music Assistant start: box volume not applied: %v", err)
	}
}

// MA controls the Sendspin player separately from mpv. Locate only the
// Sendspin identity that physically belongs to this box. A remote target
// selected in MA must never have its volume changed by local +/- controls.
func (a *API) localMusicAssistantVolume(ctx context.Context) (string, int, error) {
	if a.Store == nil {
		return "", 0, errors.New("settings unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return "", 0, err
	}
	if !ok || !settings.Services.Sendspin.Enabled || !settings.Providers.MusicAssistant.Enabled {
		return "", 0, errors.New("local Sendspin player is disabled")
	}
	players, err := a.musicAssistantPlayers(ctx)
	if err != nil {
		return "", 0, err
	}
	for _, p := range players {
		local, _ := p["local"].(bool)
		id, _ := p["id"].(string)
		if !local || id == "" {
			continue
		}
		if available, ok := p["available"].(bool); ok && !available {
			continue
		}
		vol, ok := p["volume_level"].(float64)
		if !ok {
			return "", 0, errors.New("Music Assistant did not report local Sendspin volume")
		}
		return id, clampVolumePercent(int(vol + 0.5)), nil
	}
	return "", 0, errors.New("local Music Assistant Sendspin player is not available")
}

func (a *API) maMaxVolume() int {
	settings, err := a.currentSettings()
	if err != nil {
		return 60
	}
	if settings.Audio.MaxVolume > 0 {
		return store.EffectiveOutputMaxVolume(settings)
	}
	return 60
}

func (a *API) setLocalMusicAssistantVolume(ctx context.Context, id string, vol int) (int, error) {
	if id == "" {
		return 0, errors.New("local Sendspin player is not selected")
	}
	vol = min(clampVolumePercent(vol), a.maMaxVolume())
	if a.cppLabSelected() {
		// Local controls must never change MA group volume.
		currentID, err := a.resolveLocalMusicAssistantPlayerID(ctx)
		if err != nil || currentID != id {
			return 0, errors.New("C++ local receiver identity changed")
		}
		// Respect the currently acknowledged ceiling, including a temporary
		// zero cap during an output transition. Do not raise policy here.
		before, err := readCppLabStatus(ctx)
		if err != nil {
			return 0, err
		}
		if before.Cap >= 0 {
			vol = min(vol, before.Cap)
		}
		if vol == 0 {
			if _, err := cppLabCommand(ctx, "player-mute", "on"); err != nil {
				return 0, err
			}
		}
		if _, err := cppLabCommand(ctx, "player-vol", fmt.Sprint(vol)); err != nil {
			return 0, err
		}
		if vol != 0 {
			if _, err := cppLabCommand(ctx, "player-mute", "off"); err != nil {
				return 0, err
			}
		}
		status, err := readCppLabStatus(ctx)
		if err != nil || !status.Connected || !status.Paired || cppEffectiveVolume(status) != vol {
			return 0, errors.New("C++ local volume readback mismatch")
		}
		a.maVolumeMu.Lock()
		a.maVolumeUpdated, a.maVolumeValue, a.maVolumeKnown = time.Now(), vol, true
		a.maVolumeMu.Unlock()
		return vol, nil
	}
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return 0, err
	}
	if err = maCall(ctx, cfg.ServerURL, token, "players/cmd/volume_set", map[string]any{
		"player_id": id, "volume_level": vol,
	}, nil); err != nil {
		return 0, err
	}
	a.maVolumeMu.Lock()
	a.maVolumeUpdated = time.Now()
	a.maVolumeValue = vol
	a.maVolumeKnown = true
	a.maVolumeMu.Unlock()
	return vol, nil
}

// Verify actual MA readback, not the optimistic volume-set cache.
func (a *API) confirmLocalMAMute(ctx context.Context, expectedID string) error {
	ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	for {
		id, volume, err := a.localMusicAssistantVolume(ctx)
		if err == nil && id == expectedID && volume == 0 {
			return nil
		}
		if err == nil && id != expectedID {
			return errors.New("Music Assistant local player changed during mute confirmation")
		}
		select {
		case <-ctx.Done():
			return errors.New("Music Assistant did not confirm zero volume; playback not started")
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// lowerMusicAssistantVolume brings the running local MA player down to the
// safe level of another output. It never raises it: the MA app may have set
// a quieter level than the box volume says.
func (a *API) lowerMusicAssistantVolume(level int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done, err := a.takeMusicAssistantVolumeTurn(ctx)
	if err != nil {
		return err
	}
	defer done()
	id, current, err := a.localMusicAssistantVolume(ctx)
	if err != nil || current <= level {
		return err
	}
	_, err = a.setLocalMusicAssistantVolume(ctx, id, level)
	return err
}

func (a *API) musicAssistantAdjustVolume(ctx context.Context, step int) error {
	_, err := a.setSendspinBoxVolume(ctx, step, true)
	return err
}

// setSendspinBoxVolume moves the real local Sendspin output and the shared
// MuPiBox volume together. Never control the configured MA remote player.
func (a *API) setSendspinBoxVolume(ctx context.Context, requested int, relative bool) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	done, err := a.takeMusicAssistantVolumeTurn(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	id, current, err := a.localMusicAssistantVolume(ctx)
	if err != nil {
		return 0, err
	}
	target := requested
	if relative {
		target = current + requested
	}
	target = min(clampVolumePercent(target), a.maMaxVolume())
	if a.Player != nil {
		target = a.clampBoxVolume(target)
	}
	volume, err := a.setLocalMusicAssistantVolume(ctx, id, target)
	if err != nil {
		return 0, err
	}
	if a.Player != nil {
		if err := a.Player.Execute(core.Command{Action: "volume", Value: float64(volume)}); err != nil {
			return volume, fmt.Errorf("Music Assistant volume changed but box volume sync failed: %w", err)
		}
	}
	return volume, nil
}

func (a *API) controlSendspinPlayback(ctx context.Context, command TransportCommand) error {
	action := map[TransportCommand]string{CommandNext: "next", CommandPrevious: "previous", CommandStop: "stop"}[command]
	if command == CommandPlayPause {
		state, _, active := a.sendspinPlaybackSnapshot()
		if !active {
			return errors.New("no active local Music Assistant queue")
		}
		action = "pause"
		if state == "paused" {
			action = "play"
		}
	}
	return a.controlLocalMusicAssistant(ctx, action)
}

// All local MA controls share the same pause intent and source validation.
func (a *API) controlLocalMusicAssistant(ctx context.Context, action string) error {
	if action == "stop" || action == "next" || action == "previous" {
		a.cancelMAAlbumStop()
	}
	command := map[string]string{"pause": "player_queues/pause", "play": "player_queues/play", "stop": "player_queues/stop", "next": "player_queues/next", "previous": "player_queues/previous"}[action]
	if command == "" {
		return errors.New("unsupported Music Assistant control")
	}
	if action != "pause" && action != "stop" {
		if err := a.parentalPlaybackAllowed("music-assistant"); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	// Serialize transport with the shared probe and local source handoff.
	// Readers never take the refresh mutex, so UI polling stays responsive.
	a.sendspinProbeRefreshMu.Lock()
	defer a.sendspinProbeRefreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	a.sendspinProbeMu.Lock()
	a.sendspinControlPending = a.sendspinProbePlaying && !a.sendspinProbeAt.IsZero() &&
		time.Since(a.sendspinProbeAt) < 3*sendspinProbeCacheDuration
	a.sendspinProbeMu.Unlock()
	defer func() {
		a.sendspinProbeMu.Lock()
		a.sendspinControlPending = false
		a.sendspinProbeMu.Unlock()
	}()
	state, player, err := a.musicAssistantLocalPlayback(ctx)
	if err != nil {
		return err
	}
	if paused, ok := a.pausedSendspinPlayer(state, player); ok {
		state, player = maText(paused["state"]), paused
	}
	id := maText(player["id"])
	if id == "" || (state != "playing" && state != "paused" && state != "buffering") {
		return errors.New("no active local Music Assistant queue to control")
	}
	if action == "pause" && state == "paused" {
		a.noteSendspinPause(player)
		return nil
	}
	if action == "play" && state == "playing" {
		// A stale playing response can arrive after a successful pause.
		// Honor the explicit resume of the verified same paused queue.
		if _, paused := a.pausedSendspinPlayer("paused", player); !paused {
			return nil
		}
	}
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err != nil {
		return err
	}
	// Music Assistant accepts "next" on the last title and does nothing. Then
	// there is no change to wait for, and the title simply plays on.
	stays := action == "next" && state == "playing" && a.maQueueAtLastItem(ctx, id)
	if err = maCall(ctx, cfg.ServerURL, token, command, map[string]any{"queue_id": id}, nil); err != nil {
		return err
	}
	if stays {
		return nil
	}
	switch action {
	case "pause":
		a.noteSendspinPause(player)
	case "stop":
		// The RPC acknowledgment is not a stopped stream. Keep the current
		// source visible until this physical queue confirms termination.
		// The open audio stream says nothing here: the player keeps its
		// device for 10 s after the last sound. Two reports in a row rule
		// out a single stale one.
		for stopped := 0; ; {
			stopState, stoppedPlayer, stopErr := a.musicAssistantLocalPlayback(ctx)
			if stopErr == nil && maText(stoppedPlayer["id"]) == id && sendspinStopped(stopState) {
				if stopped++; stopped == 2 {
					a.markSendspinLocalHandoff(player)
					break
				}
			} else {
				stopped = 0
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("Music Assistant did not confirm stop: %w", ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	case "play":
		a.noteSendspinResume(player)
	case "next", "previous":
		a.noteSendspinTransition(player, true)
	}
	return nil
}

func (a *API) refreshSendspinVolume() {
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	id, volume, err := a.localMusicAssistantVolume(ctx)
	maxVolume := a.maMaxVolume()
	if err == nil && volume > maxVolume {
		// Read again in turn: a command may have lowered it meanwhile, and
		// the ceiling would be louder than that.
		var done func()
		if done, err = a.takeMusicAssistantVolumeTurn(ctx); err == nil {
			if id, volume, err = a.localMusicAssistantVolume(ctx); err == nil && volume > maxVolume {
				volume, err = a.setLocalMusicAssistantVolume(ctx, id, maxVolume)
			}
			done()
		}
	}
	a.maVolumeMu.Lock()
	defer a.maVolumeMu.Unlock()
	// A UI command may have changed the volume while an older poll was in
	// progress. Never restore its stale result over the newer command.
	if !a.maVolumeUpdated.After(started) {
		if err == nil {
			a.maVolumeValue = volume
			a.maVolumeKnown = true
		} else {
			a.maVolumeKnown = false
		}
		a.maVolumeUpdated = time.Now()
	}
	a.maVolumeFetching = false
}

func (a *API) sendspinVolumeSnapshot() (int, bool) {
	now := time.Now()
	a.maVolumeMu.Lock()
	if !a.maVolumeFetching && now.Sub(a.maVolumeUpdated) >= sendspinVolumeRefreshInterval {
		a.maVolumeFetching = true
		go a.refreshSendspinVolume()
	}
	volume, known := a.maVolumeValue, a.maVolumeKnown
	a.maVolumeMu.Unlock()
	return volume, known
}

// Called by the local Sendspin systemd unit after every process start.
// sendspin-go v1.8.x does not expose a player.yaml startup volume, and
// announces 100% on reconnect. Apply the current box volume, which
// initially is the startup value but may subsequently have been muted.
func (a *API) applySendspinStartupVolume(ctx context.Context) (int, error) {
	if a.Store == nil {
		return 0, errors.New("settings unavailable")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil {
		return 0, err
	}
	if !ok || !settings.Services.Sendspin.Enabled || !settings.Providers.MusicAssistant.Enabled {
		return 0, errors.New("local Sendspin is disabled")
	}
	done, err := a.takeMusicAssistantVolumeTurn(ctx)
	if err != nil {
		return 0, err
	}
	defer done()
	playerID, current, err := a.localMusicAssistantVolume(ctx)
	if err != nil {
		return 0, err
	}
	// On a full NG boot, the Controller already holds startup volume.
	// On a Sendspin-only restart it holds the user's latest volume instead.
	// Do not turn a muted box up to its configured boot level on reconnect.
	target := min(store.EffectiveOutputMaxVolume(settings), a.currentBoxVolume())
	if current != target {
		if _, err := a.setLocalMusicAssistantVolume(ctx, playerID, target); err != nil {
			return 0, err
		}
	}
	if target == 0 {
		if err := a.confirmLocalMAMute(ctx, playerID); err != nil {
			return 0, err
		}
	}
	return target, nil
}

func (a *API) registerLocalSendspinVolumeRoute(mux *http.ServeMux) {
	// Must remain loopback-only: neither a browser nor a remote HA client
	// may reset the player's volume behind the box user's back.
	mux.HandleFunc("POST /api/ui/sendspin-startup-volume", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("local service only"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		volume, err := a.applySendspinStartupVolume(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]int{"volume": volume})
	})
	mux.HandleFunc("POST /api/ui/music-assistant-control", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("local UI only"))
			return
		}
		if !a.sendspinSessionActive(false) && !a.sendspinSessionActive(true) {
			problem(w, http.StatusConflict, errors.New("no local Music Assistant session"))
			return
		}
		var input struct {
			Action string `json:"action"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if err := a.controlLocalMusicAssistant(r.Context(), input.Action); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true})
	})
	mux.HandleFunc("POST /api/ui/music-assistant-volume", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("local UI only"))
			return
		}
		if !a.sendspinSessionActive(true) {
			problem(w, http.StatusConflict, errors.New("no local Sendspin audio session is active"))
			return
		}
		var input struct {
			Volume int `json:"volume"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		volume, err := a.setSendspinBoxVolume(ctx, input.Volume, false)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]int{"volume": volume})
	})
}

// Suppress stale volume when the Sendspin service is disabled (e.g. changed
// output target). No music is started by these controls.
func (a *API) sendspinVolumeSummary() string {
	vol, ok := a.sendspinVolumeSnapshot()
	if !ok {
		return "unavailable"
	}
	return fmt.Sprintf("%d%%", vol)
}
