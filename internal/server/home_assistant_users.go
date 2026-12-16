package server

import (
	"net/http"
	"sort"

	"mupibox/internal/store"
)

const haBoxProfileID = "box"

type haUserProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type haUserProfileState struct {
	Enabled bool            `json:"enabled"`
	Current *string         `json:"current"`
	Users   []haUserProfile `json:"users"`
}

// Only public profile IDs and display names cross the HA API. The box-wide
// mode is represented explicitly, so a client never has to guess a profile.
func (a *API) haUserProfiles() haUserProfileState {
	out := haUserProfileState{Users: []haUserProfile{}}
	if a.Store == nil {
		return out
	}
	// No reward ledger or full profile copies are needed for this read.
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	state := a.loadParentalRuntimeLocked()
	if len(state.Profiles) == 0 {
		return out
	}
	out.Enabled = true
	out.Users = append(out.Users, haUserProfile{ID: haBoxProfileID, Name: "Box"})
	for id, p := range state.Profiles {
		out.Users = append(out.Users, haUserProfile{ID: id, Name: p.Name})
	}
	sort.Slice(out.Users, func(i, j int) bool { return out.Users[i].ID < out.Users[j].ID })
	current := state.ActiveProfile
	if _, ok := state.Profiles[current]; !ok || current == "" {
		current = haBoxProfileID
	}
	out.Current = &current
	return out
}

func haActiveUser(state haUserProfileState) *haUserProfile {
	if state.Current != nil {
		for _, user := range state.Users {
			if user.ID == *state.Current {
				return &user
			}
		}
	}
	return nil
}

func (a *API) registerHAUserProfileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/ha/v1/users", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "read") {
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Profiles unavailable")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, a.haUserProfiles())
	})
	mux.HandleFunc("POST /api/ha/v1/users/select", func(w http.ResponseWriter, r *http.Request) {
		// This explicitly paired parent permission is separate from playback
		// and parental-time grants. It is not the child touchscreen PIN path.
		if !a.haV1Check(w, r, "user_profile_control") {
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "temporarily_unavailable", "Profiles unavailable")
			return
		}
		var request struct {
			ID string `json:"user_id"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		if !store.ValidParentalProfileID(request.ID) {
			haV1Error(w, 400, "invalid_value", "Invalid profile ID")
			return
		}
		id := request.ID
		profiles := a.haUserProfiles()
		found := false
		for _, user := range profiles.Users {
			if user.ID == id {
				found = true
				break
			}
		}
		if !found {
			haV1Error(w, 400, "invalid_value", "Unknown profile ID")
			return
		}
		// Explicit ID resolution prevents fallback to a profile's display name.
		if id != haBoxProfileID {
			id = "id:" + id
		}
		if _, err := a.selectProfileRequest(r.Context(), parentProfileInput{Action: "select", ID: id}, nil); err != nil {
			haV1Error(w, 409, "profile_switch_failed", "Profile could not be selected")
			return
		}
		a.enforceParentalControl(r.Context())
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"success": true})
	})
}
