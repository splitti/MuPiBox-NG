package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mupibox/internal/audio"
	"mupibox/internal/pluginapps"
	"mupibox/internal/tts"
)

// Community speech uses the owner's global voice and the existing audio grant.
// Unlike system announcements, playback belongs to one concrete app session.
const (
	maxPluginSpeechRunes = 600
	pluginSpeechCooldown = 3 * time.Second
)

type pluginSpeechSlot struct {
	requestID     string
	kind          string
	started       time.Time
	state         string
	busy          bool
	ctx           context.Context
	cancel        context.CancelFunc
	backend       audio.Backend
	pollMu        sync.Mutex // serializes playback polling with backend close
	temporaryFile string
	interruption  *ttsPlaybackInterruption
	done          chan struct{}
	once          sync.Once
}

type pluginSpeechGate struct {
	mu      sync.Mutex
	slots   map[string]*pluginSpeechSlot
	pending map[string]*ttsPlaybackInterruption // resume handoff between consecutive pages
}

var communitySpeechGate = pluginSpeechGate{
	slots:   make(map[string]*pluginSpeechSlot),
	pending: make(map[string]*ttsPlaybackInterruption),
}

func pluginSpeechOwner(r *http.Request, id string) string {
	// Only the trusted, descriptor-bound Qt guest broker can supply this
	// context value. Do not expose it as a guest-controlled HTTP header.
	if owner, ok := r.Context().Value(qtGuestOwnerContextKey{}).(string); ok && strings.HasPrefix(owner, "qml-guest:") {
		return owner
	}
	if token := r.Header.Get("X-MuPiBox-Touch-Session"); token != "" {
		return "touch:" + token
	}
	// Admin preview bridge is separately admin-authenticated.
	return "preview:" + id
}

func (g *pluginSpeechGate) begin(key string, parent context.Context) (*pluginSpeechSlot, bool) {
	return g.beginKind(key, parent, "tts")
}

// One brief app-owned sound may follow a completed TTS utterance
// without hitting the cooldown. A clip cannot itself chain another clip.
func (g *pluginSpeechGate) beginClip(key string, parent context.Context) (*pluginSpeechSlot, bool) {
	return g.beginKind(key, parent, "clip")
}

func (g *pluginSpeechGate) beginKind(key string, parent context.Context, kind string) (*pluginSpeechSlot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	if prev := g.slots[key]; prev != nil {
		followedByClip := kind == "clip" && prev.kind == "tts" && prev.state == "completed"
		cooldown := pluginSpeechCooldown
		if kind == pluginRecordingKind {
			cooldown = pluginRecordingGap
		}
		if prev.busy || (now.Sub(prev.started) < cooldown && !followedByClip) {
			return nil, false
		}
	}
	if len(g.slots) > 96 {
		for k, s := range g.slots {
			if !s.busy && now.Sub(s.started) > time.Minute {
				delete(g.slots, k)
			}
		}
	}
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return nil, false
	}
	ctx, cancel := context.WithCancel(parent)
	run := &pluginSpeechSlot{
		requestID: hex.EncodeToString(buf), kind: kind, started: now, state: "preparing",
		busy: true, ctx: ctx, cancel: cancel, done: make(chan struct{}),
	}
	g.slots[key] = run
	return run, true
}

// A completed page holds its media-pause token for one second. The next page
// can inherit it, avoiding a music resume in the middle of continuous reading.
func (g *pluginSpeechGate) resumePending(key string, interruption *ttsPlaybackInterruption) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pending[key] != interruption {
		return
	}
	delete(g.pending, key)
	// Serialize the final resume with the next clip's acquisition of the
	// token. Otherwise a new voice could start between the check and resume.
	interruption.resumeAfter(0)
}

func (g *pluginSpeechGate) finish(key string, run *pluginSpeechSlot, state string) {
	run.once.Do(func() {
		g.mu.Lock()
		backend, interruption := run.backend, run.interruption
		temporaryFile := run.temporaryFile
		g.mu.Unlock()
		run.cancel()
		if backend != nil {
			run.pollMu.Lock()
			_ = backend.Close()
			run.pollMu.Unlock()
		}
		if temporaryFile != "" {
			_ = os.Remove(temporaryFile)
		}
		g.mu.Lock()
		if g.slots[key] == run {
			run.state = state
			run.busy = false
			if state == "completed" && interruption != nil {
				g.pending[key] = interruption
			}
		}
		close(run.done) // only after backend is closed and the handoff is registered
		g.mu.Unlock()
		if interruption != nil {
			if state == "completed" {
				time.AfterFunc(announcementResumeGap, func() { g.resumePending(key, interruption) })
			} else {
				interruption.resumeAfter(0)
			}
		}
	})
}

func (g *pluginSpeechGate) stop(key string) {
	g.mu.Lock()
	run := g.slots[key]
	active := run != nil && run.busy
	if run != nil {
		run.started = time.Time{}
	} // allow an immediate page restart
	g.mu.Unlock()
	if active {
		g.finish(key, run, "stopped")
	}
}

func (g *pluginSpeechGate) status(key string) (string, string, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s := g.slots[key]; s != nil {
		return s.state, s.requestID, s.busy
	}
	return "idle", "", false
}

func (g *pluginSpeechGate) wait(ctx context.Context, key, requestID string) (string, bool) {
	g.mu.Lock()
	run := g.slots[key]
	if run == nil || run.requestID != requestID {
		g.mu.Unlock()
		return "stopped", true // superseded by a newer page/clip
	}
	done, state := run.done, run.state
	g.mu.Unlock()
	if state == "completed" || state == "stopped" || state == "error" {
		return state, true
	}
	select {
	case <-done:
	case <-ctx.Done():
		return "playing", false
	}
	g.mu.Lock()
	state = run.state
	g.mu.Unlock()
	return state, true
}

func (a *API) playPluginSpeech(key string, run *pluginSpeechSlot, path string) error {
	if a.NewAudioBackend == nil {
		return errors.New("audio backend unavailable")
	}
	backend := a.NewAudioBackend()
	communitySpeechGate.mu.Lock()
	if communitySpeechGate.slots[key] != run || !run.busy || run.ctx.Err() != nil {
		communitySpeechGate.mu.Unlock()
		_ = backend.Close()
		return context.Canceled
	}
	// Install the handle before loading, so stop() also cancels an in-flight Load.
	run.backend = backend
	if inherited := communitySpeechGate.pending[key]; inherited != nil {
		run.interruption = inherited
		delete(communitySpeechGate.pending, key)
	} else {
		interruption := a.interruptPlaybackForTTS()
		run.interruption = &interruption
	}
	communitySpeechGate.mu.Unlock()
	volume := a.currentBoxVolume()
	if err := backend.Load(run.ctx, path, volume); err != nil {
		communitySpeechGate.finish(key, run, "error")
		return err
	}
	communitySpeechGate.mu.Lock()
	if communitySpeechGate.slots[key] != run || !run.busy || run.ctx.Err() != nil {
		communitySpeechGate.mu.Unlock()
		return context.Canceled
	}
	run.state = "playing"
	communitySpeechGate.mu.Unlock()
	// A brief, quiet tail in Piper's cached WAV would otherwise delay
	// app reactions after the final word. A 50 ms status poll only applies
	// to community speech; other clips keep their existing 150 ms interval.
	tailSkip := 0.0
	pollEvery := 150 * time.Millisecond
	if run.kind == "tts" {
		tailSkip = pluginTTSTrailingSilenceSeconds(path)
		pollEvery = 50 * time.Millisecond
	}
	go func() {
		deadline := time.NewTimer(180 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(pollEvery)
		defer ticker.Stop()
		checked := time.Now()
		for {
			select {
			case <-run.ctx.Done():
				communitySpeechGate.finish(key, run, "stopped")
				return
			case <-deadline.C:
				communitySpeechGate.finish(key, run, "error")
				return
			case <-ticker.C:
				// A recording can last minutes, long enough for bedtime to begin.
				if run.kind == pluginRecordingKind && time.Since(checked) >= pluginRecordingRecheck {
					checked = time.Now()
					if a.StandbyActive() || a.parentalPlaybackAllowed("games") != nil {
						communitySpeechGate.finish(key, run, "stopped")
						return
					}
				}
				run.pollMu.Lock()
				if run.ctx.Err() != nil {
					run.pollMu.Unlock()
					communitySpeechGate.finish(key, run, "stopped")
					return
				}
				snap, err := backend.Snapshot()
				finished := snap.Duration > 0 && snap.Position >= snap.Duration-0.05-tailSkip
				if run.kind != "clip" && a.Player != nil && err == nil && !snap.Ended && !finished {
					target := a.currentBoxVolume()
					if target != volume && backend.Volume(target) == nil {
						volume = target
					}
				}
				run.pollMu.Unlock()
				if err != nil {
					communitySpeechGate.finish(key, run, "error")
					return
				}
				if snap.Ended || finished {
					communitySpeechGate.finish(key, run, "completed")
					return
				}
			}
		}
	}()
	return nil
}

// A bounded on-demand prefetch budget prevents untrusted apps from queuing an
// entire SMB library or generating unbounded paid cloud-TTS work.
type pluginSpeechPrepareBudget struct {
	mu    sync.Mutex
	calls map[string][]time.Time
}

var communitySpeechPrepare = pluginSpeechPrepareBudget{calls: make(map[string][]time.Time)}

func (b *pluginSpeechPrepareBudget) allow(owner string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	if len(b.calls) > 96 {
		for key, times := range b.calls {
			if len(times) == 0 || now.Sub(times[len(times)-1]) > time.Minute {
				delete(b.calls, key)
			}
		}
	}
	recent := make([]time.Time, 0, 10)
	for _, when := range b.calls[owner] {
		if now.Sub(when) < time.Minute {
			recent = append(recent, when)
		}
	}
	if len(recent) >= 10 {
		b.calls[owner] = recent
		return false
	}
	b.calls[owner] = append(recent, now)
	return true
}

func (a *API) handlePluginTTSSpeech(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, method string, payload json.RawMessage) {
	owner := pluginSpeechOwner(r, id)
	if method == "tts.stop" {
		communitySpeechGate.stop(owner)
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "state": "stopped"})
		return
	}
	if method == "tts.wait" {
		var p struct {
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal(payload, &p); err != nil || len(p.RequestID) != 24 {
			problem(w, http.StatusBadRequest, errors.New("invalid speech request ID"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		state, done := communitySpeechGate.wait(ctx, owner, p.RequestID)
		jsonResponse(w, http.StatusOK, map[string]any{"state": state, "done": done, "request_id": p.RequestID})
		return
	}
	settings, err := a.currentSettings()
	if err != nil {
		problem(w, http.StatusServiceUnavailable, errors.New("TTS configuration unavailable"))
		return
	}
	ready := settings.TTS.Enabled && a.CurrentTTSManager() != nil && a.Store != nil
	if ready {
		_, found, e := a.Store.CurrentTTSGeneration()
		ready = e == nil && found
	}
	if method == "tts.status" {
		state, requestID, busy := communitySpeechGate.status(owner)
		jsonResponse(w, http.StatusOK, map[string]any{
			"enabled": settings.TTS.Enabled, "available": ready, "language": settings.TTS.Language,
			"state": state, "speaking": busy && state == "playing",
			"canPause": false, "request_id": requestID,
			"preRenderingEnabled": settings.TTS.PreRenderingEnabled,
		})
		return
	}
	if !ready {
		problem(w, http.StatusServiceUnavailable, errors.New("text-to-speech is not enabled or available"))
		return
	}
	var input struct {
		Text      string `json:"text"`
		AfterClip string `json:"after_clip,omitempty"`
	}
	if err := json.Unmarshal(payload, &input); err != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid speech request"))
		return
	}
	input.Text = strings.TrimSpace(input.Text)
	if input.Text == "" || utf8.RuneCountInString(input.Text) > maxPluginSpeechRunes || strings.ContainsRune(input.Text, '\x00') {
		problem(w, http.StatusBadRequest, errors.New("text must contain 1..600 characters and no NUL bytes"))
		return
	}
	if method == "tts.prepare" {
		if !settings.TTS.PreRenderingEnabled {
			problem(w, http.StatusConflict, errors.New("automatic TTS pre-rendering is disabled"))
			return
		}
		if !communitySpeechPrepare.allow(owner) {
			problem(w, http.StatusTooManyRequests, errors.New("speech prefetch budget exceeded"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if err := a.CurrentTTSManager().EnsureText(ctx, "plugin", id, input.Text, tts.PriorityLow); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"queued": true})
		return
	}
	if method != "tts.speak" {
		problem(w, http.StatusBadRequest, errors.New("unsupported TTS method"))
		return
	}
	var clipFile string
	if input.AfterClip != "" {
		if err := pluginClipAssetPath(input.AfterClip); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		file, err := manager.File(id, input.AfterClip)
		if err != nil {
			problem(w, http.StatusNotFound, err)
			return
		}
		clipFile = file
	}
	run, ok := communitySpeechGate.begin(owner, a.backgroundContext())
	if !ok {
		problem(w, http.StatusTooManyRequests, errors.New("another speech request is active or rate limited"))
		return
	}
	ctx, cancel := context.WithTimeout(run.ctx, 45*time.Second)
	defer cancel()
	path, err := a.CurrentTTSManager().ResolveSpeech(ctx, "plugin", id, input.Text)
	if err != nil {
		communitySpeechGate.finish(owner, run, "error")
		problem(w, http.StatusBadGateway, err)
		return
	}
	// Append a short effect to the same mpv playback. On unsupported WAV
	// formats preserve compatibility with the app's original clip fallback.
	queued := false
	if clipFile != "" && run.ctx.Err() == nil {
		if composed, composeErr := composePluginSpeechAndClip(path, clipFile); composeErr == nil {
			communitySpeechGate.mu.Lock()
			if communitySpeechGate.slots[owner] == run && run.busy && run.ctx.Err() == nil {
				run.temporaryFile = composed
				path = composed
				queued = true
			} else {
				_ = os.Remove(composed)
			}
			communitySpeechGate.mu.Unlock()
		}
	}
	if err := a.playPluginSpeech(owner, run, path); err != nil {
		communitySpeechGate.finish(owner, run, "error")
		problem(w, http.StatusBadGateway, err)
		return
	}
	// Completion now includes the appended clip when queued.
	jsonResponse(w, http.StatusOK, map[string]any{"speaking": true, "request_id": run.requestID, "after_clip_queued": queued})
}
