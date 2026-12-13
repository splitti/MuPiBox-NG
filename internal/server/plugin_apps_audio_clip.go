package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"mupibox/internal/pluginapps"
)

// A bounded audio asset belongs to the installed app, not the host filesystem.
func (a *API) handlePluginAudioClip(w http.ResponseWriter, r *http.Request, manager *pluginapps.Manager, id string, payload json.RawMessage) {
	var input map[string]string
	if err := json.Unmarshal(payload, &input); err != nil {
		problem(w, http.StatusBadRequest, errors.New("invalid audio clip request"))
		return
	}
	asset := input["asset"]
	if len(asset) > 180 || !strings.HasPrefix(asset, "assets/") {
		problem(w, http.StatusBadRequest, errors.New("audio clip must be an app asset"))
		return
	}
	ext := strings.ToLower(filepath.Ext(asset))
	if ext != ".mp3" && ext != ".ogg" && ext != ".wav" {
		problem(w, http.StatusBadRequest, errors.New("unsupported audio clip format"))
		return
	}
	file, err := manager.File(id, asset)
	if err != nil {
		problem(w, http.StatusNotFound, err)
		return
	}
	stat, err := os.Stat(file)
	if err != nil || !stat.Mode().IsRegular() || stat.Size() < 1 || stat.Size() > 2<<20 {
		problem(w, http.StatusBadRequest, errors.New("invalid audio clip size"))
		return
	}
	owner := pluginSpeechOwner(r, id)
	run, ok := communitySpeechGate.beginClip(owner, a.backgroundContext())
	if !ok {
		problem(w, http.StatusTooManyRequests, errors.New("another audio clip is active or rate limited"))
		return
	}
	if err := a.playPluginSpeech(owner, run, file); err != nil {
		communitySpeechGate.finish(owner, run, "error")
		problem(w, http.StatusBadGateway, err)
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"playing": true, "request_id": run.requestID})
}
