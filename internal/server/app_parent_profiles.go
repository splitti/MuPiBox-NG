package server

import (
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"mupibox/internal/store"
)

type appProfileSummary struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type appProfileDetail struct {
	PolicyRevision   string                      `json:"policy_revision,omitempty"`
	ScheduleEnabled  bool                        `json:"schedule_enabled"`
	AllowedStart     string                      `json:"allowed_start,omitempty"`
	AllowedEnd       string                      `json:"allowed_end,omitempty"`
	ID               string                      `json:"id"`
	Name             string                      `json:"name"`
	Active           bool                        `json:"active"`
	Enabled          bool                        `json:"enabled"`
	ListeningLimits  map[string]int              `json:"listening_limits"`
	GameLimits       map[string]int              `json:"game_limits"`
	ListeningEnabled bool                        `json:"listening_enabled"`
	GameEnabled      bool                        `json:"game_enabled"`
	PhotoLimits      map[string]int              `json:"photo_limits"`
	PhotoMode        string                      `json:"photo_mode"`
	PhotoToday       photoStatus                 `json:"photo_today"`
	QuietWindows     []store.ParentalQuietWindow `json:"quiet_windows"`
	History          []ParentalHistoryDay        `json:"history"`
}

// Only the existing parent pairing scope can read the structured view.
// No PIN hashes, credentials, library IDs or unrelated Admin settings.
func (a *API) registerAppParentProfileRoutes(mux *http.ServeMux) {
	authorized := func(w http.ResponseWriter, r *http.Request) bool {
		scope, ok := a.appBearerScope(r)
		if !ok {
			haV1Error(w, 401, "unauthorized", "App pairing required")
			return false
		}
		if scope != "parent" {
			haV1Error(w, 403, "forbidden", "Parent pairing required")
			return false
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Profiles unavailable")
			return false
		}
		w.Header().Set("Cache-Control", "no-store")
		return true
	}
	mux.HandleFunc("GET /api/app/parent/profiles", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		rt := a.parentalRuntimeSnapshot()
		rows := []appProfileSummary{}
		for id, p := range rt.Profiles {
			rows = append(rows, appProfileSummary{ID: id, Name: p.Name})
		}
		sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
		active := rt.ActiveProfile
		if active == "" {
			active = "box"
		}
		jsonResponse(w, 200, map[string]any{"active": active, "profiles": rows, "max_profiles": store.MaxParentalProfiles})
	})
	mux.HandleFunc("POST /api/app/parent/profile", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var in struct {
			ID string `json:"id"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		rt := a.parentalRuntimeSnapshot()
		// Explicit ID only; a deleted profile must not resolve to a different
		// profile by its display name. "box" selects the global account.
		id := in.ID
		if id == "box" {
			id = ""
		} else if !store.ValidParentalProfileID(id) {
			haV1Error(w, 400, "invalid_profile", "Invalid profile ID")
			return
		}
		p, found := rt.Profiles[id]
		if id != "" && !found {
			haV1Error(w, 404, "unknown_profile", "Profile no longer exists")
			return
		}
		cfg, configured, e := a.Store.LoadBoxSettings()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Parent settings unavailable")
			return
		}
		s := cfg.ParentalControl
		budget := profileBudgetStatus(s, rt, id, time.Now())
		d := appProfileDetail{ID: in.ID, Name: budget.Name, Active: budget.Active, Enabled: s.Enabled, History: budget.History, PhotoToday: budget.Photos, PhotoMode: "off"}
		photos := rt.Photos
		if id == "" {
			if configured {
				d.PolicyRevision = store.ParentAppPolicyRevision(s)
			}
			d.ScheduleEnabled = s.ScheduleEnabled
			d.AllowedStart = s.AllowedStart
			d.AllowedEnd = s.AllowedEnd
			d.ListeningLimits = s.DailyLimitsMinutes
			d.GameLimits = s.GameLimitsMinutes
			d.ListeningEnabled = s.DailyLimitsEnabled
			d.GameEnabled = s.GameLimitsEnabled
			d.QuietWindows = s.QuietWindows
		} else {
			d.ListeningLimits = p.ListeningLimits
			d.GameLimits = p.GameLimits
			d.ListeningEnabled = true
			d.GameEnabled = true
			d.QuietWindows = p.QuietWindows
			photos = p.Photos
		}
		d.PhotoLimits = photos.Limits
		if photos.Independent {
			d.PhotoMode = "on"
		} else if photos.Shared {
			d.PhotoMode = "shared"
		}
		jsonResponse(w, 200, d)
	})
	mux.HandleFunc("POST /api/app/parent/policy", func(w http.ResponseWriter, r *http.Request) {
		if !authorized(w, r) {
			return
		}
		var in store.ParentAppPolicyChange
		if !haV1Parse(w, r, &in) {
			return
		}
		if e := a.Store.ChangeParentAppPolicy(in); e != nil {
			if errors.Is(e, store.ErrParentAppPolicyChanged) {
				haV1Error(w, 409, "stale_policy", "Policy changed; refresh first")
				return
			}
			haV1Error(w, 400, "invalid_policy", "Could not apply parent policy")
			return
		}
		a.enforceParentalControl(r.Context())
		jsonResponse(w, 200, map[string]bool{"saved": true})
	})
}

// A typed "id:" reference is accepted by the existing commands. This
// makes a stale UI selection fail instead of falling back to another
// user's coincidentally matching display name.
func explicitSmartProfileID(ref string) (string, bool) { return strings.CutPrefix(ref, "id:") }
