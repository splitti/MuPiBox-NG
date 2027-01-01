package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strings"
	"time"

	"mupibox/internal/core"
)

const sendspinProbeCacheDuration = 2 * time.Second

// Allow one complete scheduled probe (including queue verification) after resume.
const sendspinResumeGrace = 3 * sendspinProbeCacheDuration
const sendspinPauseGrace = 2 * sendspinProbeCacheDuration

// At the end of a title the next one is due at any moment: look more often, so
// the old title does not stand at its end. Bounded, because the length a server
// reports can be too short.
const (
	sendspinTitleEndProbe  = 500 * time.Millisecond
	sendspinTitleEndWindow = 10 * time.Second
)

// A running stream is no proof of sound. Without an answer from Music Assistant
// the position stops soon and the title goes a little later.
const (
	sendspinOutageRuns  = 6 * time.Second
	sendspinOutageKeeps = 30 * time.Second
)

// sendspinOutageMeta is the title to show while Music Assistant does not answer
// but its stream still runs. The caller holds sendspinProbeMu.
func (a *API) sendspinOutageMeta(now time.Time) map[string]any {
	last := strings.ToLower(maText(a.sendspinProbeMeta["state"]))
	silent := now.Sub(a.sendspinAnsweredAt)
	if (last != "playing" && last != "buffering") || silent > sendspinOutageKeeps {
		return nil
	}
	if _, runs := a.sendspinProbeMeta["position_at"]; !runs || silent <= sendspinOutageRuns {
		return a.sendspinProbeMeta
	}
	meta := make(map[string]any, len(a.sendspinProbeMeta))
	for key, value := range a.sendspinProbeMeta {
		meta[key] = value
	}
	meta["elapsed_time"], _ = sendspinTiming(meta, a.sendspinAnsweredAt.Add(sendspinOutageRuns))
	delete(meta, "position_at")
	return meta
}

// sendspinProbeMaxAge is how long the last look at the player counts. The
// caller holds sendspinProbeMu.
func (a *API) sendspinProbeMaxAge(now time.Time) time.Duration {
	position, duration := sendspinTiming(a.sendspinProbeMeta, now)
	if !a.sendspinProbePlaying || duration <= 0 || position < duration ||
		!strings.EqualFold(maText(a.sendspinProbeMeta["state"]), "playing") {
		a.sendspinTitleEndSince = time.Time{}
		return sendspinProbeCacheDuration
	}
	if a.sendspinTitleEndSince.IsZero() {
		a.sendspinTitleEndSince = now
	}
	if now.Sub(a.sendspinTitleEndSince) >= sendspinTitleEndWindow {
		return sendspinProbeCacheDuration
	}
	return sendspinTitleEndProbe
}

// Inspect the actual local PipeWire audio graph: a connected Sendspin
// daemon is not evidence of playback, but a running output stream is.
func pipewireSendspinStreamRunning(raw []byte) (bool, error) {
	var nodes []struct {
		Type string `json:"type"`
		Info struct {
			State string         `json:"state"`
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal(raw, &nodes); err != nil {
		return false, err
	}
	for _, node := range nodes {
		if !strings.HasSuffix(node.Type, ":Node") || !strings.EqualFold(node.Info.State, "running") {
			continue
		}
		if cls, _ := node.Info.Props["media.class"].(string); cls != "" && cls != "Stream/Output/Audio" {
			continue
		}
		for _, key := range []string{"application.process.binary", "application.name", "node.name"} {
			value, _ := node.Info.Props[key].(string)
			if strings.Contains(strings.ToLower(value), "sendspin") {
				return true, nil
			}
		}
	}
	return false, nil
}

var probeSendspinPipewire = func(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond)
	defer cancel()
	output, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return false, fmt.Errorf("inspect local Sendspin audio: %w", err)
	}
	return pipewireSendspinStreamRunning(output)
}

// sendspinUnitCgroupEvents is the cgroup v2 status file of the Sendspin
// service. Standby freezes that service (cmd/mupibox-system-agent/standby.go).
var sendspinUnitCgroupEvents = "/sys/fs/cgroup/system.slice/mupibox-sendspin.service/cgroup.events"

// sendspinUnitFrozen reports whether the Sendspin service is frozen. A frozen
// player cannot play, but PipeWire keeps its open output stream in the running
// state for as long as it stays frozen.
var sendspinUnitFrozen = func() (bool, error) {
	raw, err := os.ReadFile(sendspinUnitCgroupEvents)
	if err != nil {
		return false, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), " "); ok && key == "frozen" {
			return value == "1", nil
		}
	}
	return false, errors.New("cgroup.events has no frozen state")
}

// Recognize the actual local player state from Music Assistant as well as the
// PipeWire graph. Several Sendspin builds expose streams under a generic ALSA
// client name, so the old "sendspin" process-name check missed them.
func (a *API) musicAssistantLocalPlayback(ctx context.Context) (string, map[string]any, error) {
	if a == nil || a.Store == nil {
		return "", nil, errors.New("store missing")
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !settings.Providers.MusicAssistant.Enabled || !settings.Services.Sendspin.Enabled {
		return "", nil, errors.New("local Music Assistant disabled")
	}
	players, err := a.musicAssistantPlayers(ctx)
	if err != nil {
		return "", nil, err
	}
	for _, p := range players {
		if local, _ := p["local"].(bool); !local {
			continue
		}
		state, _ := p["state"].(string)
		state = strings.ToLower(strings.TrimSpace(state))
		// Media metadata may remain populated long after Sendspin has
		// stopped. A missing transport state is never evidence of playback.
		if state == "" || state == "unavailable" {
			state = "idle"
		}
		if available, known := p["available"].(bool); known && !available {
			state = "idle"
		}
		a.noteMusicAssistantPosition(state, p)
		return state, p, nil

	}
	return "", nil, errors.New("local Music Assistant player unavailable")
}

func (a *API) pauseMusicAssistantForLocalPlayback() error {
	if a != nil {
		a.cancelMAAlbumStop()
	}
	if a == nil || a.Store == nil {
		return nil
	}
	s, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !s.Services.Sendspin.Enabled || !s.Providers.MusicAssistant.Enabled {
		return nil
	}
	// Finish any in-flight incoming arbitration before authorizing a new
	// local start. The handoff generation then fences older snapshots.
	a.sendspinProbeRefreshMu.Lock()
	defer a.sendspinProbeRefreshMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	state, player, err := a.musicAssistantLocalPlayback(ctx)
	if err != nil {
		// If the local audio graph still has a Sendspin stream, do not let
		// another engine start merely because the MA server is unreachable.
		// If MA is unreachable, a failed PipeWire probe is NOT proof of
		// silence. In particular, never start mpv on top of unknown audio.
		pwCtx, pwCancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
		pwPlaying, pwErr := probeSendspinPipewire(pwCtx)
		pwCancel()
		if pwErr != nil || pwPlaying {
			return fmt.Errorf("cannot verify Music Assistant playback before starting local audio: %w (PipeWire: %v)", err, pwErr)
		}
		a.markSendspinLocalHandoff(nil)
		return nil
	}
	if state == "playing" || state == "buffering" {
		cfg, token, err := a.externalProviderConfig("music-assistant")
		if err != nil {
			return err
		}
		id, _ := player["id"].(string)
		if id == "" {
			return errors.New("cannot pause local Music Assistant: missing player ID")
		}
		if err := maCall(ctx, cfg.ServerURL, token, "player_queues/pause", map[string]any{"queue_id": id}, nil); err != nil {
			return fmt.Errorf("pause local Music Assistant before playback: %w", err)
		}
		// MA accepts commands asynchronously. Confirm actual pause so the
		// local mpv stream cannot overlap an external Sendspin track.
		confirmed := false
		for n := 0; n < 5; n++ {
			checkState, _, checkErr := a.musicAssistantLocalPlayback(ctx)
			if checkErr == nil && checkState != "playing" && checkState != "buffering" {
				confirmed = true
				break
			}
			select {
			case <-ctx.Done():
				break
			case <-time.After(100 * time.Millisecond):
			}
		}
		if !confirmed {
			return errors.New("Music Assistant did not confirm pause; local playback was not started")
		}
	}
	// Even after a confirmed pause, MA may re-emit the old 'playing'
	// snapshot with the last title and frozen elapsed_time. Fence that
	// session until a real new playback is observed.
	a.markSendspinLocalHandoff(player)
	return nil
}

func sendspinMetadata(data map[string]any) (string, string, string, string) {
	if data == nil {
		return "", "", "", ""
	}
	state, _ := data["state"].(string)
	title, _ := data["media_title"].(string)
	artist, _ := data["media_artist"].(string)
	art, _ := data["media_image_url"].(string)
	if media, ok := data["current_media"].(map[string]any); ok {
		if title == "" {
			title, _ = media["title"].(string)
		}
		if artist == "" {
			artist, _ = media["artist"].(string)
		}
		if art == "" {
			art, _ = media["image_url"].(string)
		}
	}
	if title == "" {
		title = "Music Assistant"
	}
	return title, artist, art, state
}

// sendspinMediaIdentity is intentionally metadata-only. It is NOT a
// playing signal: we use it solely to distinguish an old handoff from a
// genuinely different external MA track.
func sendspinMediaIdentity(p map[string]any) string {
	if media, ok := p["current_media"].(map[string]any); ok {
		for _, key := range []string{"uri", "item_id", "title"} {
			if value := maText(media[key]); value != "" {
				return value
			}
		}
	}
	return maText(p["media_title"])
}

func (a *API) markSendspinLocalHandoff(player map[string]any) {
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	a.sendspinProbeGeneration++
	a.sendspinHandoffBlocked = true
	a.sendspinHandoffSawIdle = false
	a.sendspinHandoffMedia = sendspinMediaIdentity(player)
	a.sendspinProbeAt = time.Now()
	a.sendspinProbePlaying = false
	a.sendspinProbeAudible = false
	a.sendspinProbeUnknown = false
	a.sendspinProbeMeta = nil
	a.sendspinPauseIntent = nil
	a.sendspinPauseUntil = time.Time{}
	a.sendspinResumeUntil = time.Time{}
	a.sendspinSkipPending = false
}

// A successful explicit box-initiated MA command is new user intent, not
// a stale response from an earlier MA session.
//
// A status that already shows Music Assistant on this box stays valid until the
// next check, which is due at once. Without it the display would show the
// paused local title in between, with its cover.
func (a *API) releaseSendspinLocalHandoff(localTarget bool) {
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	a.sendspinProbeGeneration++
	keep := localTarget && !a.sendspinHandoffBlocked && a.sendspinProbePlaying && a.sendspinProbeMeta != nil &&
		time.Since(a.sendspinProbeAt) < 3*sendspinProbeCacheDuration
	a.sendspinHandoffBlocked = false
	a.sendspinHandoffSawIdle = false
	a.sendspinHandoffMedia = ""
	if keep {
		a.sendspinProbeAt = time.Now().Add(-sendspinProbeCacheDuration)
	} else {
		a.sendspinProbeAt = time.Time{}
		a.sendspinProbePlaying = false
		a.sendspinProbeAudible = false
		a.sendspinProbeMeta = nil
	}
	a.sendspinProbeUnknown = false
	a.sendspinPauseIntent = nil
	a.sendspinPauseUntil = time.Time{}
	a.sendspinResumeUntil = time.Time{}
	a.sendspinSkipPending = false
}

// A Sendspin stream can end on PAUSE. Preserve the explicitly paused queue,
// not arbitrary metadata from a stopped player. A later source handoff,
// actual queue end, different item or disconnected player invalidates it.
func (a *API) noteSendspinPause(player map[string]any) {
	meta := make(map[string]any, len(player))
	for k, v := range player {
		meta[k] = v
	}
	meta["state"] = "paused"
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	a.sendspinProbeGeneration++
	a.sendspinPauseIntent = meta
	a.sendspinPauseUntil = time.Now().Add(sendspinPauseGrace)
	a.sendspinResumeUntil = time.Time{}
	a.sendspinSkipPending = false
	a.sendspinProbeMeta = meta
	a.sendspinProbePlaying = true
	a.sendspinProbeAt = time.Now()
	a.sendspinProbeUnknown = false
}

// An accepted resume belongs to the existing MA queue, not the parked local
// queue. Keep that identity while MA starts its asynchronous Sendspin stream.
func (a *API) noteSendspinResume(player map[string]any) {
	a.noteSendspinTransition(player, false)
}

func (a *API) noteSendspinTransition(player map[string]any, skip bool) {
	meta := make(map[string]any, len(player))
	for k, v := range player {
		meta[k] = v
	}
	meta["state"] = "buffering"
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	a.sendspinProbeGeneration++
	a.sendspinHandoffBlocked = false
	a.sendspinHandoffSawIdle = false
	a.sendspinHandoffMedia = ""
	a.sendspinProbeAt = time.Now()
	a.sendspinProbePlaying = true
	a.sendspinProbeUnknown = false
	a.sendspinProbeMeta = meta
	a.sendspinPauseIntent = meta
	a.sendspinPauseUntil = time.Time{}
	a.sendspinResumeUntil = a.sendspinProbeAt.Add(sendspinResumeGrace)
	a.sendspinSkipPending = skip
}

func (a *API) pausedSendspinPlayer(state string, player map[string]any) (map[string]any, bool) {
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	if !a.sendspinResumeUntil.IsZero() && !time.Now().Before(a.sendspinResumeUntil) {
		return nil, false
	}
	return pausedSendspinMetadata(a.sendspinPauseIntent, state, player)
}

func pausedSendspinMetadata(intent map[string]any, state string, player map[string]any) (map[string]any, bool) {
	if intent == nil || player == nil || (state != "idle" && state != "stopped" && state != "paused") {
		return nil, false
	}
	if maText(intent["id"]) == "" || maText(intent["id"]) != maText(player["id"]) {
		return nil, false
	}
	if available, known := player["available"].(bool); known && !available {
		return nil, false
	}
	if identity := sendspinMediaIdentity(player); identity != "" && identity != sendspinMediaIdentity(intent) {
		return nil, false
	}
	meta := make(map[string]any, len(intent))
	for k, v := range intent {
		meta[k] = v
	}
	return meta, true
}

// sendspinPlaybackSnapshot is the cached MA state of this physical box only.
// The web player polls frequently: it must never make an MA network request
// synchronously just to render its status or block on PipeWire inspection.
func (a *API) sendspinPlaybackSnapshot() (string, map[string]any, bool) {
	state, meta, _, active := a.sendspinTimedPlaybackSnapshot()
	return state, meta, active
}

// The media and timestamp must come from the same cached snapshot.
func (a *API) sendspinTimedPlaybackSnapshot() (string, map[string]any, time.Time, bool) {
	if !a.sendspinSessionActive(false) {
		return "", nil, time.Time{}, false
	}
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	// An in-flight source handoff may have invalidated the cached snapshot.
	if !a.sendspinProbePlaying {
		return "", nil, time.Time{}, false
	}
	meta := make(map[string]any, len(a.sendspinProbeMeta))
	for key, value := range a.sendspinProbeMeta {
		meta[key] = value
	}
	state := strings.ToLower(maText(meta["state"]))
	switch state {
	case "playing", "buffering", "paused":
		return state, meta, a.sendspinProbeAt, true
	default:
		// PipeWire can report audible audio before MA returns metadata.
		return "playing", meta, a.sendspinProbeAt, true
	}
}

func (a *API) sendspinSessionActive(fresh bool) bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !settings.Services.Sendspin.Enabled || !settings.Providers.MusicAssistant.Enabled {
		return false
	}
	if fresh {
		return a.refreshSendspinActivity()
	}
	now := time.Now()
	a.sendspinProbeMu.Lock()
	// The handler reads an immutable snapshot immediately. All network and
	// pw-dump probes run outside the state mutex, including on a refresh.
	resumeExpired := !a.sendspinResumeUntil.IsZero() && !now.Before(a.sendspinResumeUntil)
	if (resumeExpired || a.sendspinProbeAt.IsZero() || now.Sub(a.sendspinProbeAt) >= a.sendspinProbeMaxAge(now)) && !a.sendspinProbeUpdating && !a.sendspinControlPending {
		a.sendspinProbeUpdating = true
		go func() {
			defer func() {
				a.sendspinProbeMu.Lock()
				a.sendspinProbeUpdating = false
				a.sendspinProbeMu.Unlock()
			}()
			a.refreshSendspinActivity()
		}()
	}
	active := a.sendspinProbePlaying && (a.sendspinControlPending || (!resumeExpired && !a.sendspinProbeAt.IsZero() && now.Sub(a.sendspinProbeAt) < 3*sendspinProbeCacheDuration))
	a.sendspinProbeMu.Unlock()
	return active
}

func sendspinStopped(state string) bool {
	return state == "idle" || state == "stopped" || state == "off"
}

func (a *API) refreshSendspinActivity() bool {
	// Serialize probes, but never serialize ordinary HTTP readers behind
	// up to 2.4 seconds of remote I/O.
	a.sendspinProbeRefreshMu.Lock()
	defer a.sendspinProbeRefreshMu.Unlock()
	a.sendspinProbeMu.Lock()
	generation := a.sendspinProbeGeneration
	pauseIntent := a.sendspinPauseIntent
	pauseUntil := a.sendspinPauseUntil
	resumeUntil := a.sendspinResumeUntil
	skipPending := a.sendspinSkipPending
	a.sendspinProbeMu.Unlock()
	if !resumeUntil.IsZero() && !time.Now().Before(resumeUntil) {
		pauseIntent = nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
	state, meta, maErr := a.musicAssistantLocalPlayback(ctx)
	cancel()
	// Reading the audio graph starts a program. A player that Music Assistant
	// reports as stopped counts as stopped whatever the graph says, so the
	// graph is only read when it can change the result.
	pwRunning, pwErr := false, error(nil)
	if maErr != nil || pauseIntent != nil || !sendspinStopped(state) {
		ctx, cancel = context.WithTimeout(context.Background(), 1200*time.Millisecond)
		pwRunning, pwErr = probeSendspinPipewire(ctx)
		cancel()
	}
	// Standby freezes the player. Its stream stays running in the graph, but
	// nothing can play. Without a readable freezer state the stream counts.
	if pwErr == nil && pwRunning {
		if frozen, err := sendspinUnitFrozen(); err == nil && frozen {
			pwRunning = false
		}
	}

	// Verify that an explicitly paused queue has not ended or been emptied.
	// Only query the queue for a stopped/idle player with matching pause intent.
	// Older MA versions may not expose queue details: the explicit successful
	// pause is still evidence, unlike a bare retained media_title.
	retainedPause := false
	if maErr == nil {
		// A successful PAUSE is asynchronous: some MA builds briefly report
		// playing again after closing the stream. Preserve only this same
		// queue, for a bounded interval and only when audio is verified silent.
		pausing := !pauseUntil.IsZero() && time.Now().Before(pauseUntil)
		pauseState := state
		if pausing && pwErr == nil && !pwRunning && (state == "playing" || state == "buffering") &&
			sendspinMediaIdentity(meta) != "" && sendspinMediaIdentity(meta) == sendspinMediaIdentity(pauseIntent) {
			pauseState = "paused"
		}
		paused, retain := pausedSendspinMetadata(pauseIntent, pauseState, meta)
		// Keep the acknowledged queue during stale track echoes, but never
		// retain an unavailable or different player, or a confirmed new item.
		if skipPending && pauseIntent != nil && maText(pauseIntent["id"]) != "" &&
			maText(pauseIntent["id"]) == maText(meta["id"]) {
			available, known := meta["available"].(bool)
			identity := sendspinMediaIdentity(meta)
			changed := identity != "" && identity != sendspinMediaIdentity(pauseIntent)
			activeState := state == "playing" || state == "buffering" || state == "paused"
			if (!known || available) && (activeState || state == "idle" || state == "stopped") {
				if changed && activeState {
					retain = false
				} else {
					paused = make(map[string]any, len(pauseIntent))
					for key, value := range pauseIntent {
						paused[key] = value
					}
					retain = true
				}
			}
		}
		if retain {
			retainedPause = true
			if state != "paused" {
				var queue map[string]any
				qctx, qcancel := context.WithTimeout(context.Background(), 1200*time.Millisecond)
				cfg, token, err := a.externalProviderConfig("music-assistant")
				if err == nil {
					err = maCall(qctx, cfg.ServerURL, token, "player_queues/get", map[string]any{"queue_id": meta["id"]}, &queue)
				}
				qcancel()
				if err == nil {
					ended, _ := queue["ended"].(bool)
					if ended || (queue["current_item"] == nil && !pausing) {
						retainedPause = false
					}
				}
			}
			if retainedPause && !resumeUntil.IsZero() && !time.Now().Before(resumeUntil) {
				retainedPause = false
			}
			if retainedPause {
				state, meta = "paused", paused
				if !resumeUntil.IsZero() {
					state = "buffering"
					meta["state"] = state
				}
			}
		}
	}

	// Only a verified audio stream or explicit MA playing/paused state
	// counts. Old current_media, media_title, and elapsed_time by themselves
	// are never playback evidence.
	maActive := maErr == nil && (state == "playing" || state == "buffering" || state == "paused")
	active := maActive || (pwErr == nil && pwRunning)
	unknown := maErr != nil && pwErr != nil
	if maErr == nil && sendspinStopped(state) {
		active = false // authoritative stop, regardless of retained title
	}
	if !maActive {
		meta = nil // never surface another title from a stopped MA session
	}
	a.sendspinProbeMu.Lock()
	if generation != a.sendspinProbeGeneration {
		active := a.sendspinProbePlaying
		a.sendspinProbeMu.Unlock()
		return active
	}
	if !retainedPause && (!resumeUntil.IsZero() || (maErr == nil && (state == "idle" || state == "stopped" || state == "off" || state == "playing" || state == "buffering"))) {
		a.sendspinPauseIntent = nil
		a.sendspinPauseUntil = time.Time{}
		a.sendspinResumeUntil = time.Time{}
		a.sendspinSkipPending = false
	}
	if a.sendspinHandoffBlocked {
		if maErr == nil && (state == "idle" || state == "stopped" || state == "off") {
			a.sendspinHandoffSawIdle = true
		}
		// MA has been known to report the *previous* title as 'playing'
		// again, with a frozen position, after an actual Sendspin stop.
		// Require an independently observable new session before letting
		// that stale state take control of the box again.
		newMedia := sendspinMediaIdentity(meta)
		reactivated := (active && pwErr == nil && pwRunning && state != "paused") ||
			((state == "playing" || state == "buffering") &&
				(a.sendspinHandoffSawIdle || (newMedia != "" && newMedia != a.sendspinHandoffMedia)))
		if reactivated {
			a.sendspinHandoffBlocked = false
		} else {
			active, meta = false, nil
		}
	}
	// Only confirmed playing/buffering or a real running stream qualifies.
	incoming := active && (state == "playing" || (state == "buffering" && !retainedPause) ||
		(pwErr == nil && pwRunning && state != "paused"))
	a.sendspinProbeMu.Unlock()
	if incoming {
		allowed := a.arbitrateIncomingSendspin(generation, meta)
		if !allowed {
			active, meta = false, nil
		}
	} else if active && state == "paused" && ((a.Player != nil && a.Player.Status().State == "playing") ||
		(a.Spotify != nil && a.Spotify.Status().Playing())) {
		active, meta = false, nil
	}
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	if generation != a.sendspinProbeGeneration {
		return a.sendspinProbePlaying
	}
	now := time.Now()
	if maErr == nil {
		a.sendspinAnsweredAt = now
	} else if active && meta == nil {
		meta = a.sendspinOutageMeta(now)
	}
	a.sendspinProbeAt = now
	a.sendspinProbePlaying = active
	a.sendspinProbeAudible = pwErr == nil && pwRunning
	a.sendspinProbeUnknown = unknown
	a.sendspinProbeMeta = meta
	return active
}

// An unavailable MA endpoint AND a failed PipeWire inspection do not
// prove the speaker is silent. Protect idle shutdown without falsely
// telling the player UI that the last MA title is playing.
func (a *API) sendspinActivityUncertain() bool {
	if a == nil || a.Store == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !settings.Services.Sendspin.Enabled || !settings.Providers.MusicAssistant.Enabled {
		return false
	}
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	return a.sendspinProbeUnknown
}

// StartSendspinActivityMonitor reuses the bounded shared probe cache so
// external playback is handled even on headless boxes or without UI requests.
func (a *API) StartSendspinActivityMonitor(ctx context.Context) {
	if a == nil || a.Store == nil {
		return
	}
	a.runBackground(func(background context.Context) {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-background.Done():
				return
			case <-ticker.C:
				a.monitorSendspinTick()
			}
		}
	})
}

func (a *API) sendspinGenerationCurrent(generation uint64) bool {
	a.sendspinProbeMu.Lock()
	defer a.sendspinProbeMu.Unlock()
	return a.sendspinProbeGeneration == generation
}

// Never issue a command to the configured remote output: arbitration is
// solely about the physical player identified by musicAssistantLocalPlayback.
func (a *API) rejectIncomingSendspin(generation uint64, player map[string]any) bool {
	id := maText(player["id"])
	if id == "" || !a.sendspinGenerationCurrent(generation) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cfg, token, err := a.externalProviderConfig("music-assistant")
	if err == nil {
		err = maCall(ctx, cfg.ServerURL, token, "player_queues/pause", map[string]any{"queue_id": id}, nil)
	}
	if err != nil {
		log.Printf("playback arbitration: could not pause incoming local Sendspin")
		return false
	}
	// Confirm that the actual local queue stopped before hiding it.
	state, confirmed, err := a.musicAssistantLocalPlayback(ctx)
	if err != nil || maText(confirmed["id"]) != id || state == "playing" || state == "buffering" {
		return false
	}
	a.sendspinProbeMu.Lock()
	if a.sendspinProbeGeneration != generation {
		a.sendspinProbeMu.Unlock()
		return false
	}
	a.sendspinHandoffBlocked = true
	a.sendspinHandoffSawIdle = false
	a.sendspinHandoffMedia = sendspinMediaIdentity(player)
	a.sendspinPauseIntent = nil
	a.sendspinPauseUntil = time.Time{}
	a.sendspinResumeUntil = time.Time{}
	a.sendspinSkipPending = false
	a.sendspinProbeMu.Unlock()
	log.Printf("playback arbitration: rejected incoming local Sendspin")
	return true
}

func (a *API) arbitrateIncomingSendspin(generation uint64, player map[string]any) bool {
	if !a.sendspinGenerationCurrent(generation) {
		return false
	}
	if err := a.parentalPlaybackAllowed("music-assistant"); err != nil {
		return !a.rejectIncomingSendspin(generation, player)
	}
	if a.Player != nil {
		local := a.Player.Status()
		if local.State == "playing" {
			if !a.sendspinGenerationCurrent(generation) {
				return false
			}
			log.Printf("playback arbitration: pausing local for incoming Sendspin")
			if err := a.Player.Execute(core.Command{Action: "pause", ExpectedSession: &local.PlaybackSession}); err != nil {
				log.Printf("playback arbitration: local pause for Sendspin failed: %v", err)
				return !a.rejectIncomingSendspin(generation, player)
			}
		}
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		if !a.sendspinGenerationCurrent(generation) {
			return false
		}
		log.Printf("playback arbitration: pausing Spotify for incoming Sendspin")
		if err := a.pauseSpotifyForOtherPlayback(); err != nil {
			log.Printf("playback arbitration: Spotify pause for Sendspin failed: %v", err)
			return !a.rejectIncomingSendspin(generation, player)
		}
	}
	return true
}

func (a *API) monitorSendspinTick() {
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok || !settings.Services.Sendspin.Enabled || !settings.Providers.MusicAssistant.Enabled {
		return
	}
	a.sendspinProbeMu.Lock()
	if a.sendspinControlPending || a.sendspinProbeUpdating || (!a.sendspinProbeAt.IsZero() && time.Since(a.sendspinProbeAt) < a.sendspinProbeMaxAge(time.Now())) {
		a.sendspinProbeMu.Unlock()
		return
	}
	a.sendspinProbeUpdating = true
	a.sendspinProbeMu.Unlock()
	defer func() {
		a.sendspinProbeMu.Lock()
		a.sendspinProbeUpdating = false
		a.sendspinProbeMu.Unlock()
	}()
	a.refreshSendspinActivity()
}
