package server

import (
	"context"
	"strings"

	"mupibox/internal/tts"
)

// automaticTTSPreRenderingEnabled is the single policy gate for proactive
// speech generation. The setting applies identically to every engine routed by
// the TTS manager (Piper, Google Translate Classic, Azure and Google Cloud).
//
// Manual cache actions deliberately bypass this gate: turning automatic
// pre-rendering off must not disable an explicit "fill missing" or "rebuild"
// request from the administrator.
func (a *API) automaticTTSPreRenderingEnabled() bool {
	if a == nil || a.Store == nil || a.CurrentTTSManager() == nil {
		return false
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return false
	}
	return settings.TTS.Enabled && settings.TTS.PreRenderingEnabled
}

// automaticTTSManager returns the active manager only while proactive
// pre-rendering is enabled. Callers use it for best-effort LOW/NORMAL work
// caused by content discovery or edits. On-demand speech never uses this gate.
func (a *API) automaticTTSManager() *tts.Manager {
	if !a.automaticTTSPreRenderingEnabled() {
		return nil
	}
	return a.CurrentTTSManager()
}

// autoEnsureTTS registers one proactive cache entry. It is intentionally a
// no-op while pre-rendering is disabled; POST /api/speak and other interactive
// HIGH-priority paths continue to synthesize on demand.
func (a *API) autoEnsureTTS(ctx context.Context, sourceType, sourceRef, text string, priority tts.Priority) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if manager := a.automaticTTSManager(); manager != nil {
		_ = manager.EnsureText(ctx, sourceType, sourceRef, text, priority)
	}
}

// RegisterAutomaticTTSPreRendering performs one complete proactive seed pass.
// The context is cancellable by cancelAutomaticTTSPreRendering, which is what
// lets switching the admin toggle off stop an already-running bulk walk.
//
// RegisterAllSpeakableContent and RegisterDynamicSpeechPhrases themselves stay
// unconditional so explicit admin cache actions can force a full pass even
// when automatic pre-rendering is disabled.
func (a *API) RegisterAutomaticTTSPreRendering(ctx context.Context) {
	if !a.automaticTTSPreRenderingEnabled() || ctx.Err() != nil {
		return
	}
	_ = a.RegisterAllSpeakableContent(ctx)
	if ctx.Err() != nil || !a.automaticTTSPreRenderingEnabled() {
		return
	}
	a.RegisterDynamicSpeechPhrases(ctx)
}

// runAutomaticTTSPreRendering starts a tracked proactive task on a shared
// cancel epoch. All proactive bulk tasks are both part of the server's normal
// background lifecycle and separately waitable, so turning pre-rendering off
// can cancel them and wait for them to stop before pruning their queued jobs.
func (a *API) runAutomaticTTSPreRendering(fn func(context.Context)) {
	a.runTrackedTTSPreRendering(true, fn)
}

// Manual fill/rebuild shares the cancelable lifecycle with automatic scans,
// but must remain usable even when the automatic setting is disabled.
func (a *API) runManualTTSPreRendering(fn func(context.Context)) {
	a.runTrackedTTSPreRendering(false, fn)
}

func (a *API) runTrackedTTSPreRendering(automatic bool, fn func(context.Context)) {
	if automatic && !a.automaticTTSPreRenderingEnabled() {
		return
	}
	a.ttsPreRenderMu.Lock()
	// Automatic registration must not escape a concurrent settings change.
	if automatic && !a.automaticTTSPreRenderingEnabled() {
		a.ttsPreRenderMu.Unlock()
		return
	}
	if a.ttsPreRenderCtx == nil || a.ttsPreRenderCtx.Err() != nil {
		a.ttsPreRenderCtx, a.ttsPreRenderCancel = context.WithCancel(a.backgroundContext())
	}
	ctx := a.ttsPreRenderCtx
	a.ttsPreRenderWG.Add(1)
	a.backgroundWG.Add(1)
	a.ttsPreRenderMu.Unlock()

	go func() {
		defer a.backgroundWG.Done()
		defer a.ttsPreRenderWG.Done()
		fn(ctx)
	}()
}

// ScheduleAutomaticTTSPreRendering queues the standard all-content +
// dynamic-phrases pass. It is used after startup and TTS configuration changes.
func (a *API) ScheduleAutomaticTTSPreRendering() {
	a.runAutomaticTTSPreRendering(func(ctx context.Context) {
		a.RegisterAutomaticTTSPreRendering(ctx)
	})
}

// cancelAutomaticTTSPreRendering stops ongoing automatic AND manually requested
// cache scans; config/cache action handlers serialize using ttsConfigMu.
// This leaves the independent HIGH speech worker untouched.
// It does not stop the synthesis worker itself and therefore does not affect
// HIGH/on-demand speech or an already-running synthesis job.
func (a *API) cancelAutomaticTTSPreRendering() {
	a.ttsPreRenderMu.Lock()
	cancel := a.ttsPreRenderCancel
	a.ttsPreRenderCancel = nil
	a.ttsPreRenderCtx = nil
	if cancel != nil {
		cancel()
	}
	a.ttsPreRenderMu.Unlock()
	a.ttsPreRenderWG.Wait()
}
