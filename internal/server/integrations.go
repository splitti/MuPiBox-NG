package server

// Integrations are functions of the core that only run for an app: without an
// installed, enabled app holding the permission there are no connections and
// no background work. Home Assistant controlling the box is not one of them.

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"sync"

	"mupibox/internal/core"
	"mupibox/internal/pluginapps"
	"mupibox/internal/store"
)

var errIntegrationInactive = errors.New("no enabled app uses this function")

// integrationActive says whether any app may use the integration now. It never
// replaces the check of the app that is asking.
func (a *API) integrationActive(name string) bool {
	if !a.communityAppsEnabled() {
		return false
	}
	_, active := pluginAppManager().PermissionUse(name)
	return len(active) > 0
}

// integrationConfigured says whether parents have set the integration up.
func (a *API) integrationConfigured(name string) bool {
	switch name {
	case "wled":
		if a.Store == nil {
			return false
		}
		cfg, err := a.Store.LoadWLED()
		return err == nil && len(cfg.Devices) > 0
	case "audiobookshelf":
		return a.audiobookshelfConfigured()
	case "homeassistant":
		cfg, err := loadChildHAConfig()
		return err == nil && cfg.URL != "" && cfg.Token != "" && len(cfg.Entities) > 0
	case "links":
		cfg, err := loadCommunityLinks()
		return err == nil && len(cfg.Favorites) > 0
	case "tidal":
		return a.tidalPlayerReady()
	}
	return true
}

// integrationStored says whether the box keeps anything for the integration,
// complete or not: a token alone is a secret that parents may want gone.
func (a *API) integrationStored(name string) bool {
	switch name {
	case "wled":
		if a.Store == nil {
			return false
		}
		cfg, err := a.Store.LoadWLED()
		return err != nil || len(cfg.Devices) > 0
	case "audiobookshelf":
		if a.Store == nil {
			return false
		}
		cfg, err := a.Store.LoadAudiobookshelf()
		token, tokenErr := a.Store.LoadAudiobookshelfToken()
		return err != nil || tokenErr != nil || token != "" || cfg.ServerURL != "" || len(cfg.Libraries) > 0
	case "homeassistant":
		cfg, err := loadChildHAConfig()
		return err != nil || cfg.URL != "" || cfg.Token != "" || len(cfg.Entities) > 0
	case "links":
		cfg, err := loadCommunityLinks()
		return err != nil || len(cfg.AllowedURLs) > 0 || len(cfg.Favorites) > 0
	case "tidal":
		return a.tidalAppStored()
	}
	return false
}

// integrationsChanged brings running work in line after an app, a permission
// or the switch for all apps changed. Where nothing changed it does nothing.
func (a *API) integrationsChanged() {
	a.syncWLED()
	a.syncTIDALApp()
	if !a.integrationActive(absProvider) {
		a.absStopPlaying()
		a.abs.mu.Lock()
		a.absResetLocked()
		a.abs.mu.Unlock()
	}
}

// absStopPlaying ends a book that is playing; the watcher keeps its position.
func (a *API) absStopPlaying() {
	if a.Player == nil {
		return
	}
	status := a.Player.Status()
	if status.State != "stopped" && status.Index >= 0 && status.Index < len(status.Queue) && status.Queue[status.Index].Provider == absProvider {
		_ = a.Player.Execute(core.Command{Action: "stop"})
	}
}

type integrationStatus struct {
	Installed  bool     `json:"installed"` // the settings are worth showing
	Active     bool     `json:"active"`
	Configured bool     `json:"configured"` // complete enough to work
	Stored     bool     `json:"stored"`     // anything saved, even only a token
	Apps       []string `json:"apps"`
}

func (a *API) registerIntegrationRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	mux.HandleFunc("GET /api/admin/integrations", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		out := map[string]integrationStatus{}
		on := a.communityAppsEnabled()
		for _, name := range pluginapps.IntegrationNames() {
			installed, active := manager.PermissionUse(name)
			if installed == nil {
				installed = []string{}
			}
			out[name] = integrationStatus{Installed: len(installed) > 0, Active: on && len(active) > 0,
				Configured: a.integrationConfigured(name), Stored: a.integrationStored(name), Apps: installed}
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, map[string]any{"integrations": out})
	})
	// Parents remove what the box keeps for an integration, on their own
	// request only: uninstalling an app keeps it.
	mux.HandleFunc("DELETE /api/admin/integrations/{name}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		name := r.PathValue("name")
		if !slices.Contains(pluginapps.IntegrationNames(), name) {
			problem(w, http.StatusNotFound, errors.New("unknown integration"))
			return
		}
		// A disabled app counts too: it still expects its settings.
		if installed, _ := manager.PermissionUse(name); len(installed) > 0 {
			problem(w, http.StatusConflict, errors.New("an installed app uses these settings"))
			return
		}
		if err := a.forgetIntegration(name); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		a.integrationsChanged()
		jsonResponse(w, http.StatusOK, map[string]any{"removed": name})
	})
}

// forgetIntegration deletes address, access and approvals. Listening positions
// belong to the profiles and stay.
func (a *API) forgetIntegration(name string) error {
	remove := func(lock sync.Locker, path string) error {
		lock.Lock()
		defer lock.Unlock()
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	switch name {
	case "wled":
		if a.Store == nil {
			return nil
		}
		return a.Store.SaveWLED(store.WLEDConfig{Devices: []store.WLEDDevice{}})
	case "audiobookshelf":
		if a.Store == nil {
			return nil
		}
		if err := a.Store.SaveAudiobookshelfToken(""); err != nil {
			return err
		}
		return a.Store.SaveAudiobookshelf(store.AudiobookshelfConfig{Libraries: []string{}})
	case "homeassistant":
		return remove(&childHALock, childHAConfigPath())
	case "links":
		return remove(&communityLinkConfigMu, communityLinksPath())
	case "tidal":
		return a.forgetTIDALApp()
	}
	return nil
}
