package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"mupibox/internal/pluginapps"
)

// A recording is a voice message that a parent saved through the Admin page
// of an app, such as a book page read aloud. The app plays it on the box with
// the same slot as its speech output: one voice at a time, music pauses
// meanwhile, and everything ends with the app session.
const (
	pluginRecordingKind = "recording"
	// Turning a page may start the next recording at once, but an app cannot
	// start one player after another without a break.
	pluginRecordingGap = 500 * time.Millisecond
	// How often a running recording checks the parental rules and standby.
	pluginRecordingRecheck = time.Second
)

var errPluginRecording = errors.New("recording unavailable")

// pluginRecordingCopy returns a private copy of an approved recording. The
// player never opens the original: the folder is writable over SMB, so the
// file could be swapped for a playlist after it was checked.
func pluginRecordingCopy(manager *pluginapps.Manager, id, name string) (string, error) {
	ext := strings.ToLower(path.Ext(name))
	if ext != ".ogg" && ext != ".webm" { // what the Admin recorder saves
		return "", errPluginRecording
	}
	directories, ok := pluginSharedPolicy(manager, id)
	if !ok {
		return "", errPluginRecording
	}
	data, _, err := pluginSharedRead(id, name, directories)
	if err != nil || adminValidateFileData(name, data) != nil {
		return "", errPluginRecording
	}
	file, err := os.CreateTemp("", "mupibox-recording-*"+ext)
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

// approveSharedRecording lets a paired browser play a recording itself. The
// box stays silent: the browser reads the file through its own session, which
// ends with the pairing.
func (a *API) approveSharedRecording(w http.ResponseWriter, id string, raw json.RawMessage, directories []string, permitted bool) {
	if !permitted || len(directories) == 0 {
		problem(w, http.StatusForbidden, errors.New("recordings not authorized for this session"))
		return
	}
	var input struct {
		Path string `json:"path"`
	}
	if json.Unmarshal(raw, &input) != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid recording request"))
		return
	}
	if ext := strings.ToLower(path.Ext(input.Path)); ext != ".ogg" && ext != ".webm" {
		problem(w, http.StatusNotFound, errPluginRecording)
		return
	}
	if data, _, err := pluginSharedRead(id, input.Path, directories); err != nil || adminValidateFileData(input.Path, data) != nil {
		problem(w, http.StatusNotFound, errPluginRecording)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"output": "browser"})
}

// handlePluginRecording is called for a local display session with the audio
// and shared-assets permissions.
func (a *API) handlePluginRecording(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id, method string, raw json.RawMessage) {
	owner := pluginSpeechOwner(r, id)
	var input struct {
		Path      string `json:"path"`
		RequestID string `json:"request_id"`
	}
	if len(raw) > 0 && json.Unmarshal(raw, &input) != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid recording request"))
		return
	}
	switch method {
	case "audio.recording.status":
		state, requestID := communitySpeechGate.recording(owner)
		jsonResponse(w, http.StatusOK, map[string]any{"state": state, "playing": state == "playing", "request_id": requestID})
	case "audio.recording.stop":
		// With an ID only that recording stops, so a late stop for the last
		// page cannot end the one that is playing now.
		_, current := communitySpeechGate.recording(owner)
		stopped := current != "" && (input.RequestID == "" || input.RequestID == current) && communitySpeechGate.stopRun(owner, current)
		jsonResponse(w, http.StatusOK, map[string]any{"ok": true, "stopped": stopped})
	case "audio.recording.wait":
		if len(input.RequestID) != 24 {
			problem(w, http.StatusBadRequest, errors.New("invalid recording request ID"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		state, done := communitySpeechGate.wait(ctx, owner, input.RequestID)
		jsonResponse(w, http.StatusOK, map[string]any{"state": state, "done": done, "request_id": input.RequestID})
	case "audio.recording.play":
		run, ok := communitySpeechGate.beginKind(owner, a.backgroundContext(), pluginRecordingKind)
		if !ok {
			problem(w, http.StatusTooManyRequests, errors.New("another recording or speech output is active or rate limited"))
			return
		}
		// A session that ended before the slot existed could not stop it.
		if !pluginTouchTokens.valid(id, r.Header.Get("X-MuPiBox-Touch-Session")) {
			communitySpeechGate.finish(owner, run, "stopped")
			problem(w, http.StatusForbidden, errors.New("app session ended"))
			return
		}
		file, err := pluginRecordingCopy(manager, id, input.Path)
		if err != nil {
			communitySpeechGate.finish(owner, run, "error")
			problem(w, http.StatusNotFound, errPluginRecording)
			return
		}
		if !communitySpeechGate.keepTemporaryFile(owner, run, file) {
			_ = os.Remove(file)
			problem(w, http.StatusConflict, errors.New("recording was stopped"))
			return
		}
		if err := a.playPluginSpeech(owner, run, file); err != nil {
			communitySpeechGate.finish(owner, run, "error")
			problem(w, http.StatusBadGateway, errors.New("recording could not be played"))
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"playing": true, "request_id": run.requestID})
	default:
		problem(w, http.StatusBadRequest, errors.New("unsupported recording method"))
	}
}

// recording returns the state of the owner's last recording.
func (g *pluginSpeechGate) recording(key string) (state, requestID string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if run := g.slots[key]; run != nil && run.kind == pluginRecordingKind {
		return run.state, run.requestID
	}
	return "idle", ""
}

// stopRun stops one run if it is still active.
func (g *pluginSpeechGate) stopRun(key, requestID string) bool {
	g.mu.Lock()
	run := g.slots[key]
	active := run != nil && run.busy && run.requestID == requestID
	if active {
		run.started = time.Time{} // the next one may start at once
	}
	g.mu.Unlock()
	if active {
		g.finish(key, run, "stopped")
	}
	return active
}

// keepTemporaryFile hands a file to the run, which deletes it at its end. It
// returns false if the run has already ended.
func (g *pluginSpeechGate) keepTemporaryFile(key string, run *pluginSpeechSlot, file string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.slots[key] != run || !run.busy || run.ctx.Err() != nil {
		return false
	}
	run.temporaryFile = file
	return true
}
