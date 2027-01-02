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
)

// A page or a line of a plan at a time, as an app reads it out. The voice can
// be a paid cloud service, so a paired browser cannot ask without limit.
const sharedSpeechPerMinute = 30

var sharedSpeechBudget = pluginSpeechPrepareBudget{calls: make(map[string][]time.Time), limit: sharedSpeechPerMinute}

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
	// Every new text stays in the voice cache.
	if err := ensureFreeSpace(a.CurrentTTSManager().CacheRoot(), 8<<20); err != nil {
		problem(w, http.StatusInsufficientStorage, errors.New("not enough free storage for speech"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	path, err := a.CurrentTTSManager().ResolveSpeech(ctx, "plugin", id, input.Text)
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
