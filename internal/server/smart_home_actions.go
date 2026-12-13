package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
)

type smartHomeAction struct {
	scope   string
	method  string
	handler func(http.ResponseWriter, *http.Request)
}

func (a *API) smartHomeActionFor(name string) (smartHomeAction, bool) {
	var action smartHomeAction
	switch name {
	case "control":
		action = smartHomeAction{"control", "POST", a.smartHomeControl}
	case "power":
		action = smartHomeAction{"power", "POST", a.smartHomePower}
	case "finish_album":
		action = smartHomeAction{"power", "POST", a.smartHomeFinishAlbum}
	case "sleep_timer":
		action = smartHomeAction{"power", "POST", a.smartHomeSleepTimer}
	case "message":
		action = smartHomeAction{"notify", "POST", a.smartHomeMessage}
	case "speak":
		action = smartHomeAction{"notify", "POST", a.smartHomeSpeak}
	case "outputs":
		action = smartHomeAction{"read", "GET", a.smartHomeOutputs}
	case "select_output":
		action = smartHomeAction{"control", "POST", a.smartHomeSelectOutput}
	case "state":
		action = smartHomeAction{"read", "GET", a.smartHomeState}
	case "profiles":
		action = smartHomeAction{"parental_control", "GET", a.smartHomeProfiles}
	case "profile_change":
		action = smartHomeAction{"parental_settings", "POST", a.smartHomeProfileChange}
	case "photo_status":
		action = smartHomeAction{"parental_control", "GET", a.smartPhotoStatus}
	case "photo_change":
		action = smartHomeAction{"parental_control", "POST", a.smartPhotoChange}
	case "photo_settings":
		action = smartHomeAction{"parental_settings", "POST", a.smartPhotoSettings}
	case "profile_status":
		action = smartHomeAction{"parental_control", "POST", a.smartProfileStatus}
	case "profile_budget":
		action = smartHomeAction{"parental_control", "POST", a.smartProfileBudget}
	case "tiles":
		action = smartHomeAction{"parental_control", "POST", a.smartTiles}
	case "tile_change":
		action = smartHomeAction{"parental_control", "POST", a.smartTileChange}
	case "tile_settings":
		action = smartHomeAction{"parental_settings", "POST", a.smartTileSettings}
	case "parent_status":
		action = smartHomeAction{"parental_control", "GET", a.smartHomeParentStatus}
	case "parent_action":
		action = smartHomeAction{"parental_control", "POST", a.smartHomeParentAction}
	case "parent_limit":
		action = smartHomeAction{"parental_settings", "POST", a.smartHomeParentLimit}
	case "parent_login":
		action = smartHomeAction{"parental_control", "GET", a.smartHomeParentLogin}
	case "spotify_account_status":
		action = smartHomeAction{"account", "GET", a.smartHomeSpotifyAccountStatus}
	case "spotify_connect":
		action = smartHomeAction{"account", "GET", a.smartHomeSpotifyConnect}
	case "spotify_disconnect":
		action = smartHomeAction{"account", "POST", a.smartHomeSpotifyDisconnect}
	case "spotify_preload":
		action = smartHomeAction{"maintenance", "POST", a.smartHomeSpotifyPreload}
	case "spotify_preload_status":
		action = smartHomeAction{"maintenance", "GET", a.smartHomeSpotifyPreloadStatus}
	case "spotify_playlists":
		action = smartHomeAction{"maintenance", "GET", a.smartHomeSpotifyPlaylists}
	case "refresh_library":
		action = smartHomeAction{"maintenance", "POST", a.smartHomeRefreshLibrary}
	case "parental_action":
		action = smartHomeAction{"parental_control", "POST", a.smartHomeParentalAction}
	case "screenshot":
		action = smartHomeAction{"screenshot", "GET", a.smartHomeScreenshot}
	default:
		return action, false
	}
	return action, true
}

// In-process response capture: no listener, no forged admin credentials and
// no arbitrary URLs. Only explicit registered handlers can be called.
type smartHomeResponse struct {
	header http.Header
	body   bytes.Buffer
	status int
}

func (r *smartHomeResponse) Header() http.Header { return r.header }
func (r *smartHomeResponse) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
}
func (r *smartHomeResponse) Write(p []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if len(p)+r.body.Len() > 8*1024*1024 {
		return 0, errors.New("response too large")
	}
	return r.body.Write(p)
}
func (a *API) executeSmartHomeAction(ctx context.Context, name string, payload []byte, allowed func(string) bool) (int, []byte) {
	action, ok := a.smartHomeActionFor(name)
	if !ok {
		return 422, nil
	}
	if action.handler == nil || allowed == nil || !allowed(action.scope) {
		return 403, nil
	}
	if len(payload) > 4096 || ctx.Err() != nil {
		return 400, nil
	}
	// Pairing messages contain a one-time code, not suitable for forwarding.
	if name == "screenshot" && a.haV1CurrentDisplay() != nil {
		return 409, nil
	}
	if action.method == "GET" && len(bytes.TrimSpace(payload)) != 0 && !bytes.Equal(bytes.TrimSpace(payload), []byte("{}")) {
		return 400, nil
	}
	req, err := http.NewRequestWithContext(ctx, action.method, "/internal/smart-home", bytes.NewReader(payload))
	if err != nil {
		return 400, nil
	}
	req.Header.Set("Content-Type", "application/json")
	res := &smartHomeResponse{header: make(http.Header)}
	action.handler(res, req)
	if res.status < 200 || res.status >= 300 {
		return res.status, nil
	} // never export raw errors/URLs
	data := res.body.Bytes()
	if name != "screenshot" && !json.Valid(data) {
		return 502, nil
	}
	return res.status, data
}
