package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"mupibox/internal/pluginapps"
	"mupibox/internal/tts"
)

// A page or a line of a plan at a time, as an app reads it out. The voice can
// be a paid cloud service, so a paired browser cannot ask without limit.
const (
	sharedSpeechPerMinute = 30
	sharedSpeechTimeout   = 45 * time.Second
)

var sharedSpeechBudget = pluginSpeechPrepareBudget{calls: make(map[string][]time.Time), limit: sharedSpeechPerMinute}

// One text of all paired browsers at a time. Turning pages quickly leaves many
// requests behind, and they must not pile up before the box's own voice.
var sharedSpeechSlot = make(chan struct{}, 1)

// resolveSharedSpeech keeps the slot until the voice is done, also when the
// browser has gone: a queued text cannot be taken back.
func resolveSharedSpeech(ctx context.Context, manager *tts.Manager, id, text string) (string, error) {
	select {
	case sharedSpeechSlot <- struct{}{}:
	case <-ctx.Done():
		return "", ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		<-sharedSpeechSlot
		return "", err
	}
	type result struct {
		path string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		defer func() { <-sharedSpeechSlot }()
		voice, cancel := context.WithTimeout(context.WithoutCancel(ctx), sharedSpeechTimeout)
		defer cancel()
		path, err := manager.ResolveSpeech(voice, "plugin", id, text)
		done <- result{path, err}
	}()
	select {
	case r := <-done:
		return r.path, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// sharedAppMaySpeak: the same permission as for speech on the box. No other
// approval is needed, a browser gets nothing but the text it sent, spoken.
func sharedAppMaySpeak(manager *pluginapps.Manager, id string) bool {
	permissions, err := manager.EffectivePermissions(id)
	return err == nil && slices.Contains(permissions, "audio")
}

func (a *API) speechReady() bool {
	settings, err := a.currentSettings()
	if err != nil || !settings.TTS.Enabled || a.CurrentTTSManager() == nil || a.Store == nil {
		return false
	}
	_, found, err := a.Store.CurrentTTSGeneration()
	return err == nil && found
}

// serveSharedSpeech hands the spoken text to a paired browser, which plays it
// itself. The box stays silent and its playback is not touched. The caller has
// checked the session and the app; active reports whether they still hold once
// the speech is ready.
func (a *API) serveSharedSpeech(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, session string, active func() bool) {
	if !sharedAppMaySpeak(manager, id) {
		problem(w, http.StatusForbidden, errors.New("audio permission not granted"))
		return
	}
	var input struct {
		Text string `json:"text"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := decode(w, r, &input); err != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid speech request"))
		return
	}
	input.Text = strings.TrimSpace(input.Text)
	if input.Text == "" || utf8.RuneCountInString(input.Text) > maxPluginSpeechRunes || strings.ContainsRune(input.Text, '\x00') {
		problem(w, http.StatusBadRequest, errors.New("text must contain 1..600 characters and no NUL bytes"))
		return
	}
	if !a.speechReady() {
		problem(w, http.StatusServiceUnavailable, errors.New("text-to-speech is not enabled or available"))
		return
	}
	digest := sha256.Sum256([]byte(session))
	if !sharedSpeechBudget.allow(hex.EncodeToString(digest[:])) {
		problem(w, http.StatusTooManyRequests, errors.New("too many speech requests"))
		return
	}
	// Every new text stays in the voice cache, which the first one creates.
	cache := a.CurrentTTSManager().CacheRoot()
	if err := os.MkdirAll(cache, 0750); err != nil {
		problem(w, http.StatusBadGateway, errors.New("speech could not be created"))
		return
	}
	if err := ensureFreeSpace(cache, 8<<20); err != nil {
		problem(w, http.StatusInsufficientStorage, errors.New("not enough free storage for speech"))
		return
	}
	communityAppActivity.record(id, "tts.speak")
	ctx, cancel := context.WithTimeout(r.Context(), sharedSpeechTimeout)
	defer cancel()
	path, err := resolveSharedSpeech(ctx, a.CurrentTTSManager(), id, input.Text)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("speech could not be created"))
		return
	}
	if !active() || !sharedAppMaySpeak(manager, id) {
		problem(w, http.StatusForbidden, errors.New("community app session expired or revoked"))
		return
	}
	audio, err := os.ReadFile(path)
	if err != nil {
		problem(w, http.StatusBadGateway, errors.New("speech could not be read"))
		return
	}
	kind := http.DetectContentType(audio)
	if kind == "audio/wave" {
		kind = "audio/wav"
	}
	w.Header().Set("Content-Type", kind)
	_, _ = w.Write(audio)
}
