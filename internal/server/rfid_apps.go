package server

import (
	"errors"
	"mime"
	"net/http"
	"time"

	"mupibox/internal/pluginapps"
	"mupibox/internal/qtguest"
)

func rfidEnabledApp(id string) (pluginapps.App, error) {
	if !pluginapps.CheckID(id) {
		return pluginapps.App{}, errors.New("invalid community app ID")
	}
	app, err := pluginAppManager().Lookup(id)
	if err != nil || !app.Enabled {
		return pluginapps.App{}, errors.New("community app disabled or uninstalled")
	}
	return app, nil
}

func (a *API) rfidLaunchableApp(id string) (pluginapps.App, error) {
	app, err := rfidEnabledApp(id)
	if err != nil {
		return app, err
	}
	if !a.communityAppsEnabled() {
		return app, errors.New("community apps disabled")
	}
	if err = a.parentalPlaybackAllowed("games"); err != nil {
		return app, err
	}
	if err = a.parentalGameAllowed(id); err != nil {
		return app, err
	}
	if app.Runtime == pluginapps.NotesRuntime {
		manager := pluginAppManager()
		grants, grantErr := manager.EffectivePermissions(id)
		if !qtguest.Available() || manager.Root != pluginapps.NotesAppsDir || !manager.QtRuntimeApproved(id) || grantErr != nil || !pluginapps.SamePermissions(grants, app.Permissions) {
			return app, errors.New("native community app unavailable or not approved")
		}
	}
	return app, nil
}

func (a *API) queueRFIDApp(id string, now time.Time) {
	state := a.rfidLazyInit()
	state.mu.Lock()
	state.appLaunchID = ""
	state.mu.Unlock()
	if _, err := a.rfidLaunchableApp(id); err != nil {
		a.rfidRewardDisplay("RFID", "Community-App nicht verfügbar / Community app unavailable")
		return
	}
	state.mu.Lock()
	state.appLaunchID, state.appLaunchUntil = id, now.Add(8*time.Second)
	state.mu.Unlock()
}

func (a *API) hasRFIDAppLaunch() bool {
	state := a.rfidLazyInit()
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.appLaunchID != "" && time.Now().Before(state.appLaunchUntil)
}

func (a *API) claimRFIDApp(w http.ResponseWriter, r *http.Request) {
	// Only the local native Qt host may consume the one-shot request.
	_, remote := remoteAppScope(r.Context())
	// Qt XMLHttpRequest may append charset=UTF-8 to application/json.
	// Parse the media type, as for the other native touch endpoints; keep
	// the loopback and browser-origin restrictions unchanged.
	mediaType, _, typeErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if remote || !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || typeErr != nil || mediaType != "application/json" {
		problem(w, 403, errors.New("local native UI required"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	state := a.rfidLazyInit()
	state.mu.Lock()
	id, until := state.appLaunchID, state.appLaunchUntil
	state.appLaunchID = ""
	state.mu.Unlock()
	if id == "" || !time.Now().Before(until) {
		jsonResponse(w, 200, map[string]any{})
		return
	}
	app, err := a.rfidLaunchableApp(id)
	if err != nil {
		a.rfidRewardDisplay("RFID", "Community-App nicht verfügbar / Community app unavailable")
		problem(w, 403, err)
		return
	}
	jsonResponse(w, 200, map[string]any{"app": map[string]any{"id": app.ID, "name": app.Name, "version": app.Version, "entry": app.Entry, "runtime": touchRuntime(app), "category": app.Settings.Category, "presentation": app.Settings, "display": app.Display, "icon": app.Icon, "cover": app.Cover}})
}
