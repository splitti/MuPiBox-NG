package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"mupibox/internal/pluginapps"
)

// Apps in the status bar. An app declares symbols and actions in its manifest,
// parents approve them, and a running app only chooses one of the symbols and a
// short text. The box keeps that state in memory until it expires; every action
// is carried out here with the checks that apply at the moment of the tap.

const (
	statusBarTextLimit  = 8
	statusBarMinPause   = time.Second
	statusBarDefaultTTL = time.Hour
	statusBarMaxTTL     = 24 * time.Hour
)

type statusBarState struct {
	icon, text    string
	block         string // declaration the state belongs to
	expires, last time.Time
}

type statusBarRuntime struct {
	mu       sync.Mutex
	revision uint64
	profile  string
	apps     map[string]statusBarState
}

// statusBarChanged makes the display fetch the symbols again.
func (a *API) statusBarChanged() {
	s := &a.statusBar
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision++
}

func (a *API) statusBarForget(id string) {
	s := &a.statusBar
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.apps, id)
	s.revision++
}

// statusBarRevisionAt is cheap: it runs with every state poll of the display.
func (a *API) statusBarRevisionAt(now time.Time) uint64 {
	profile := a.parentalRuntimeSnapshot().ActiveProfile
	s := &a.statusBar
	s.mu.Lock()
	defer s.mu.Unlock()
	if profile != s.profile {
		s.profile = profile
		s.revision++
	}
	for id, state := range s.apps {
		// The empty state stays behind for the pause between two changes.
		if (state.icon != "" || state.text != "") && !now.Before(state.expires) {
			state.icon, state.text = "", ""
			s.apps[id] = state
			s.revision++
		}
	}
	return s.revision + 1 // never zero, so that the field is always sent
}

var errStatusBarTooFast = errors.New("status bar changes are limited to one a second")

func (a *API) statusBarSet(app pluginapps.App, icon, text string, ttl time.Duration, now time.Time) error {
	if app.StatusBar == nil {
		return errors.New("the app declares no status bar symbol")
	}
	if icon != "" && !slices.ContainsFunc(app.StatusBar.Icons, func(i pluginapps.StatusBarIcon) bool { return i.ID == icon }) {
		return errors.New("unknown status bar icon")
	}
	if !pluginapps.PlainStatusText(text, statusBarTextLimit) {
		return errors.New("status bar text is too long or not plain")
	}
	if ttl <= 0 {
		ttl = statusBarDefaultTTL
	}
	ttl = min(ttl, statusBarMaxTTL)
	s := &a.statusBar
	s.mu.Lock()
	defer s.mu.Unlock()
	old, block := s.apps[app.ID], app.StatusBar.Fingerprint()
	next := statusBarState{icon: icon, text: text, block: block, expires: now.Add(ttl), last: old.last}
	changed := old.icon != icon || old.text != text || old.block != block
	if changed {
		if now.Sub(old.last) < statusBarMinPause {
			return errStatusBarTooFast
		}
		next.last = now
		s.revision++
	}
	if s.apps == nil {
		s.apps = map[string]statusBarState{}
	}
	s.apps[app.ID] = next
	return nil
}

func (a *API) handlePluginStatusBar(w http.ResponseWriter, manager *pluginapps.Manager, id, method string, payload json.RawMessage) {
	app, err := manager.Lookup(id)
	if err != nil || !app.Enabled {
		problem(w, http.StatusForbidden, errors.New("app is not active"))
		return
	}
	var in struct {
		Icon       string `json:"icon"`
		Text       string `json:"text"`
		TTLSeconds int    `json:"ttlSeconds"`
	}
	if method == "statusbar.set" {
		if err := json.Unmarshal(payload, &in); err != nil || in.TTLSeconds < 0 || in.TTLSeconds > int(statusBarMaxTTL/time.Second) {
			problem(w, http.StatusBadRequest, errors.New("invalid status bar value"))
			return
		}
	}
	if err := a.statusBarSet(app, in.Icon, in.Text, time.Duration(in.TTLSeconds)*time.Second, time.Now()); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, errStatusBarTooFast) {
			status = http.StatusTooManyRequests
		}
		problem(w, status, err)
		return
	}
	_, approved := manager.StatusBarGrantFor(app)
	jsonResponse(w, http.StatusOK, map[string]bool{"ok": true, "approved": approved})
}

type statusBarItem struct {
	ID     string `json:"id"`
	Symbol string `json:"symbol"`
	Label  string `json:"label"`
	Text   string `json:"text,omitempty"`
	Tap    bool   `json:"tap"`
	Long   bool   `json:"long"`
}

// statusBarItemFor is the one place that decides whether an app is shown.
func (a *API) statusBarItemFor(manager *pluginapps.Manager, app pluginapps.App) (statusBarItem, bool) {
	grant, approved := manager.StatusBarGrantFor(app)
	if !approved || !app.Enabled || !a.communityAppsEnabled() {
		return statusBarItem{}, false
	}
	if len(grant.Profiles) > 0 && !slices.Contains(grant.Profiles, a.parentalRuntimeSnapshot().ActiveProfile) {
		return statusBarItem{}, false
	}
	bar := app.StatusBar
	item := statusBarItem{ID: app.ID, Symbol: bar.Icons[0].Symbol, Label: bar.Icons[0].Label, Tap: bar.Tap != nil, Long: bar.LongPress != nil}
	s := &a.statusBar
	s.mu.Lock()
	state := s.apps[app.ID]
	s.mu.Unlock()
	if state.block == bar.Fingerprint() && time.Now().Before(state.expires) {
		item.Text = state.text
		for _, icon := range bar.Icons {
			if icon.ID == state.icon {
				item.Symbol, item.Label = icon.Symbol, icon.Label
			}
		}
	}
	return item, true
}

func (a *API) registerStatusBarRoutes(mux *http.ServeMux, manager *pluginapps.Manager) {
	mux.HandleFunc("GET /api/statusbar", func(w http.ResponseWriter, r *http.Request) {
		if !trustedTouchSleepRequest(r) {
			problem(w, http.StatusForbidden, errors.New("the display only"))
			return
		}
		items := []statusBarItem{}
		apps, err := manager.List()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, errors.New("apps unavailable"))
			return
		}
		for _, app := range apps {
			if item, ok := a.statusBarItemFor(manager, app); ok {
				items = append(items, item)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("POST /api/statusbar/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !trustedTouchSleepRequest(r) {
			problem(w, http.StatusForbidden, errors.New("the display only"))
			return
		}
		var in struct {
			Press string `json:"press"`
		}
		if err := decode(w, r, &in); err != nil || in.Press != "tap" && in.Press != "long" {
			problem(w, http.StatusBadRequest, errors.New("press must be tap or long"))
			return
		}
		app, err := manager.Lookup(r.PathValue("id"))
		if err != nil {
			problem(w, http.StatusNotFound, errors.New("app not found"))
			return
		}
		item, shown := a.statusBarItemFor(manager, app)
		if !shown {
			problem(w, http.StatusForbidden, errors.New("not approved for the status bar"))
			return
		}
		action := app.StatusBar.Tap
		if in.Press == "long" {
			action = app.StatusBar.LongPress
		}
		if action == nil {
			problem(w, http.StatusNotFound, errors.New("no action"))
			return
		}
		if action.Type == "info" {
			jsonResponse(w, http.StatusOK, map[string]any{"do": "info", "label": item.Label, "text": item.Text})
			return
		}
		if err := a.parentalPlaybackAllowed("games"); err != nil {
			problem(w, http.StatusForbidden, err)
			return
		}
		if parentalLegacyAppProviderBlocked(a.parentalSettings(), app.ID) {
			problem(w, http.StatusForbidden, errors.New("app blocked"))
			return
		}
		switch action.Type {
		case "open":
			jsonResponse(w, http.StatusOK, map[string]any{"do": "open", "id": app.ID})
		case "homeassistant":
			// What parents granted now, not what the manifest asks for.
			granted, err := manager.EffectivePermissions(app.ID)
			if err != nil || !slices.Contains(granted, "homeassistant") {
				problem(w, http.StatusForbidden, errors.New("homeassistant permission not granted"))
				return
			}
			// The same allowlist as for the running app decides.
			payload, _ := json.Marshal(map[string]string{"entity_id": action.Target, "action": action.Command})
			a.pluginChildHA(w, r, "homeassistant.command", payload)
		default:
			problem(w, http.StatusBadRequest, errors.New("unsupported action"))
		}
	})

	type adminEntry struct {
		ID       string                `json:"id"`
		Name     string                `json:"name"`
		Block    string                `json:"block"`
		Bar      *pluginapps.StatusBar `json:"statusBar"`
		Approved bool                  `json:"approved"`
		Profiles []string              `json:"profiles,omitempty"`
	}
	mux.HandleFunc("GET /api/admin/statusbar", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		apps, err := manager.List()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, errors.New("apps unavailable"))
			return
		}
		entries := []adminEntry{}
		for _, app := range apps {
			if app.StatusBar == nil {
				continue
			}
			grant, approved := manager.StatusBarGrantFor(app)
			entries = append(entries, adminEntry{app.ID, app.Name, app.StatusBar.Fingerprint(), app.StatusBar, approved, grant.Profiles})
		}
		jsonResponse(w, http.StatusOK, map[string]any{"apps": entries})
	})
	mux.HandleFunc("PUT /api/admin/statusbar/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		var in struct {
			Enabled  *bool    `json:"enabled"`
			Block    string   `json:"block"`
			Profiles []string `json:"profiles"`
		}
		if err := decode(w, r, &in); err != nil || in.Enabled == nil {
			problem(w, http.StatusBadRequest, errors.New("enabled is required"))
			return
		}
		if err := manager.SetStatusBarGrant(r.PathValue("id"), in.Block, *in.Enabled, in.Profiles); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		a.statusBarChanged()
		jsonResponse(w, http.StatusOK, map[string]bool{"ok": true})
	})
}
