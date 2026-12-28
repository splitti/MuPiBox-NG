package server

import (
	"errors"
	"mupibox/internal/store"
	"net/http"
	"sort"
	"strings"
	"time"
)

type parentProfileView struct {
	AudibleSharedProgress bool                        `json:"audible_shared_progress"`
	SpotifyRestricted     bool                        `json:"spotify_restricted"`
	SpotifyItems          []string                    `json:"spotify_items,omitempty"`
	Appearance            store.ProfileAppearance     `json:"appearance"`
	PINSet                bool                        `json:"pin_set"`
	QuietWindows          []store.ParentalQuietWindow `json:"quiet_windows"`
	LibraryRestricted     bool                        `json:"library_restricted"`
	LibraryRows           []string                    `json:"library_rows"`
	ID                    string                      `json:"id"`
	Name                  string                      `json:"name"`
	ListeningLimits       map[string]int              `json:"listening_limits"`
	GameLimits            map[string]int              `json:"game_limits"`
	Photos                store.PhotoBudget           `json:"photos"`
}
type parentProfileList struct {
	MaxProfiles   int                 `json:"max_profiles"`
	VolumeWarning bool                `json:"volume_warning,omitempty"`
	TouchMode     string              `json:"touch_mode"`
	BoxPhotos     store.PhotoBudget   `json:"box_photos"`
	Active        string              `json:"active"`
	Profiles      []parentProfileView `json:"profiles"`
}

func profileList(runtime store.ParentalRuntimeState) parentProfileList {
	out := parentProfileList{MaxProfiles: store.MaxParentalProfiles, TouchMode: runtime.TouchProfileSwitch, BoxPhotos: runtime.Photos.Clone(), Active: runtime.ActiveProfile, Profiles: []parentProfileView{}}
	for id, p := range runtime.Profiles {
		p = store.CloneParentalProfile(p)
		out.Profiles = append(out.Profiles, parentProfileView{AudibleSharedProgress: p.AudibleSharedProgress, SpotifyRestricted: p.SpotifyRestricted, SpotifyItems: p.SpotifyItems, Appearance: p.Appearance, PINSet: p.PINHash != "", QuietWindows: p.QuietWindows, ID: id, Name: p.Name, ListeningLimits: p.ListeningLimits, GameLimits: p.GameLimits, Photos: p.Photos, LibraryRestricted: p.LibraryRestricted, LibraryRows: p.LibraryRows})
	}
	sort.Slice(out.Profiles, func(i, j int) bool { return out.Profiles[i].ID < out.Profiles[j].ID })
	return out
}

type parentProfileInput struct {
	AudibleSharedProgress *bool                        `json:"audible_shared_progress,omitempty"`
	SpotifyRestricted     *bool                        `json:"spotify_restricted,omitempty"`
	SpotifyItems          []string                     `json:"spotify_items,omitempty"`
	Appearance            *store.ProfileAppearance     `json:"appearance,omitempty"`
	PIN                   *string                      `json:"pin,omitempty"`
	TouchMode             string                       `json:"touch_mode,omitempty"`
	QuietWindows          *[]store.ParentalQuietWindow `json:"quiet_windows,omitempty"`
	Start                 string                       `json:"start,omitempty"`
	End                   string                       `json:"end,omitempty"`
	LibraryRestricted     *bool                        `json:"library_restricted,omitempty"`
	LibraryRows           []string                     `json:"library_rows,omitempty"`
	Action                string                       `json:"action"`
	ID                    string                       `json:"id,omitempty"`
	Name                  string                       `json:"name,omitempty"`
	Weekday               string                       `json:"weekday,omitempty"`
	Minutes               *int                         `json:"minutes,omitempty"`
	Game                  bool                         `json:"game,omitempty"`
}

func (a *API) changeParentProfile(in parentProfileInput) (parentProfileList, error) {
	if a.Store == nil {
		return parentProfileList{}, errors.New("store unavailable")
	}
	removed := ""
	if in.Action == "delete" {
		removed = a.removedAt(time.Now())
	}
	a.photoActivityMu.Lock()
	defer a.photoActivityMu.Unlock()
	a.gameActivityMu.Lock()
	defer a.gameActivityMu.Unlock()
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	state := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	saved, err := a.childLibraries()
	if err != nil {
		return parentProfileList{}, errors.New("could not read the libraries of the children")
	}
	libs := saved.Clone()
	id := strings.TrimSpace(in.ID)
	switch in.Action {
	case "select":
		// Selection by ID or exact case-insensitive name; empty ID means box-wide mode.
		if id != "" {
			if _, ok := state.Profiles[id]; !ok {
				found := ""
				for key, p := range state.Profiles {
					if strings.EqualFold(p.Name, id) {
						found = key
						break
					}
				}
				if found == "" {
					return parentProfileList{}, errors.New("unknown profile")
				}
				id = found
			}
		}
		state.ActiveProfile = id
	case "upsert", "create", "rename":
		if id == "box" || strings.EqualFold(in.Name, "box") || !store.ValidParentalProfileID(id) || !store.ValidParentalProfileName(in.Name) {
			return parentProfileList{}, errors.New("invalid profile ID or name")
		}
		p, ok := state.Profiles[id]
		if in.Action == "create" && ok {
			return parentProfileList{}, errors.New("profile already exists")
		}
		if in.Action == "rename" && !ok {
			return parentProfileList{}, errors.New("unknown profile")
		}
		if _, binned := libs.Bin[id]; binned && !ok {
			return parentProfileList{}, errors.New("a removed profile with this ID is still in the bin")
		}
		if !ok && len(state.Profiles) >= store.MaxParentalProfiles {
			return parentProfileList{}, errors.New("profile limit reached")
		}
		for key, existing := range state.Profiles {
			if key != id && strings.EqualFold(existing.Name, in.Name) {
				return parentProfileList{}, errors.New("duplicate profile name")
			}
		}
		if !ok {
			// An older release may have removed a child without its library.
			delete(libs.Children, id)
			libs.Children[id] = store.ChildLibrary{Color: freeColor(childColors(state.Profiles, libs))}
		}
		p = store.NormalizeParentalProfile(p)
		p.Name = in.Name
		state.Profiles[id] = p
	case "delete":
		if _, ok := state.Profiles[id]; !ok {
			return parentProfileList{}, errors.New("unknown profile")
		}
		if state.ActiveProfile == id {
			return parentProfileList{}, errors.New("select another profile before deleting")
		}
		if err := a.pluginTimers.clearProfile(id); err != nil {
			return parentProfileList{}, errors.New("could not persist timer removal")
		}
		// Kept for 30 days with progress and history, see purgeChildBin.
		libs.Bin[id] = store.BinnedChild{Profile: state.Profiles[id], Library: libs.Children[id], Removed: removed}
		delete(libs.Children, id)
		delete(state.Profiles, id)
	case "limit":
		resolved, err := resolveProfileID(state, id, false)
		if err != nil {
			return parentProfileList{}, err
		}
		id = resolved
		p, ok := state.Profiles[id]
		if !ok || !store.ValidParentalWeekdays[in.Weekday] || in.Minutes == nil || *in.Minutes < 0 || *in.Minutes > 1440 {
			return parentProfileList{}, errors.New("invalid profile limit")
		}
		p = store.NormalizeParentalProfile(p)
		if in.Game {
			p.GameLimits[in.Weekday] = *in.Minutes
		} else {
			p.ListeningLimits[in.Weekday] = *in.Minutes
		}
		state.Profiles[id] = p
	case "touch_mode":
		if !validTouchSwitchMode(in.TouchMode) {
			return parentProfileList{}, errors.New("invalid display selection mode")
		}
		state.TouchProfileSwitch = in.TouchMode
	case "pin":
		p, ok := state.Profiles[id]
		if !ok || in.PIN == nil {
			return parentProfileList{}, errors.New("unknown profile or missing PIN")
		}
		if *in.PIN == "" {
			p.PINHash = ""
		} else {
			if !validProfilePIN(*in.PIN) {
				return parentProfileList{}, errors.New("PIN must contain exactly four digits")
			}
			hash, err := hashAdminPassword("profile-pin:" + *in.PIN)
			if err != nil {
				return parentProfileList{}, errors.New("could not save PIN")
			}
			p.PINHash = hash
		}
		state.Profiles[id] = p

	case "quiet_windows", "quiet_day":
		resolved, err := resolveProfileID(state, id, false)
		if err != nil {
			return parentProfileList{}, err
		}
		id = resolved
		p := state.Profiles[id]
		if in.Action == "quiet_windows" {
			if in.QuietWindows == nil {
				return parentProfileList{}, errors.New("missing quiet windows")
			}
			p.QuietWindows = store.CloneProfileQuietWindows(*in.QuietWindows)
		} else {
			if !store.ValidParentalWeekdays[in.Weekday] {
				return parentProfileList{}, errors.New("invalid weekday")
			}
			// Replace just the selected weekday, preserving other days and windows.
			windows := []store.ParentalQuietWindow{}
			for _, w := range p.QuietWindows {
				days := []string{}
				for _, d := range w.Weekdays {
					if d != in.Weekday {
						days = append(days, d)
					}
				}
				if len(days) > 0 {
					w.Weekdays = days
					windows = append(windows, w)
				}
			}
			if in.Start != "" || in.End != "" {
				windows = append(windows, store.ParentalQuietWindow{Name: "Profile " + in.Weekday, Enabled: true, Weekdays: []string{in.Weekday}, Start: in.Start, End: in.End})
			}
			p.QuietWindows = windows
		}
		if err := store.ValidateProfileQuietWindows(p.QuietWindows); err != nil {
			return parentProfileList{}, err
		}
		state.Profiles[id] = p

	case "appearance":
		p, ok := state.Profiles[id]
		if !ok || in.Appearance == nil {
			return parentProfileList{}, errors.New("invalid profile appearance")
		}
		if err := in.Appearance.Validate(); err != nil {
			return parentProfileList{}, err
		}
		if strings.Contains(in.Appearance.Theme, ".") {
			if _, err := themePackManager().Lookup(in.Appearance.Theme); err != nil {
				return parentProfileList{}, errors.New("theme not installed")
			}
		}
		p.Appearance = *in.Appearance
		state.Profiles[id] = p
	case "audible_progress":
		p, ok := state.Profiles[id]
		if !ok || in.AudibleSharedProgress == nil {
			return parentProfileList{}, errors.New("unknown profile or missing Audible progress mode")
		}
		// Never change a live playback repository. The next profile selection
		// installs the new namespace after the previous playback is paused.
		if id == state.ActiveProfile {
			return parentProfileList{}, errors.New("select a different profile before changing Audible progress mode")
		}
		p.AudibleSharedProgress = *in.AudibleSharedProgress
		state.Profiles[id] = p
	case "spotify_library":
		resolved, err := resolveProfileID(state, id, false)
		if err != nil {
			return parentProfileList{}, err
		}
		id = resolved
		if in.SpotifyRestricted == nil {
			return parentProfileList{}, errors.New("missing Spotify subscription mode")
		}
		ids, err := a.validateProfileSpotifyItems(in.SpotifyItems, state.Profiles[id].SpotifyItems)
		if err != nil {
			return parentProfileList{}, err
		}
		p := state.Profiles[id]
		p.SpotifyRestricted = *in.SpotifyRestricted
		p.SpotifyItems = ids
		state.Profiles[id] = p
	case "library":
		resolved, err := resolveProfileID(state, id, false)
		if err != nil {
			return parentProfileList{}, err
		}
		id = resolved
		if in.LibraryRestricted == nil {
			return parentProfileList{}, errors.New("missing library mode")
		}
		nav, err := a.Store.LoadNavigation()
		if err != nil {
			return parentProfileList{}, errors.New("cannot read shared media library")
		}
		rows, err := validateProfileLibraryRows(nav, in.LibraryRows, state.Profiles[id].LibraryRows)
		if err != nil {
			return parentProfileList{}, err
		}
		p := state.Profiles[id]
		p.LibraryRestricted = *in.LibraryRestricted
		p.LibraryRows = rows
		state.Profiles[id] = p

	default:
		return parentProfileList{}, errors.New("invalid profile action")
	}
	var saveErr error
	if in.Action == "delete" || len(state.Profiles) > len(a.parentalRuntime.Profiles) {
		saveErr = a.saveChildren(state, libs)
	} else {
		saveErr = a.Store.SaveParentalRuntime(state)
	}
	if saveErr != nil {
		return parentProfileList{}, errors.New("could not save profile")
	}
	// Discard the fractional game-accounting period spanning a profile switch;
	// never attribute the previous child's interval to the newly selected child.
	if a.parentalRuntime.ActiveProfile != state.ActiveProfile {
		a.photoActivityActive = false
		a.photoActivityAt = time.Time{}
		a.photoActivityFraction = 0
		a.gameActivityAt = time.Time{}
		a.gameActivityFraction = 0
	}
	a.parentalRuntime = state

	return profileList(state), nil
}
func (a *API) smartHomeProfiles(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Profiles unavailable")
		return
	}
	jsonResponse(w, 200, remoteProfileList(profileList(a.parentalRuntimeSnapshot())))
}
func (a *API) smartHomeProfileChange(w http.ResponseWriter, r *http.Request) {
	a.handleProfileChange(w, r, false)
}
func (a *API) handleProfileChange(w http.ResponseWriter, r *http.Request, admin bool) {
	var in parentProfileInput
	limit := int64(4096)
	if admin {
		limit = 384 * 1024
	}
	if !haV1ParseLimit(w, r, &in, limit) {
		return
	}
	if !admin && (in.Action == "pin" || in.Action == "touch_mode" || in.Action == "appearance" || in.Action == "spotify_library" || in.Action == "audible_progress" || in.AudibleSharedProgress != nil || in.PIN != nil) {
		haV1Error(w, 403, "forbidden", "Admin required for display profile security")
		return
	}
	if admin && in.Action == "audible_progress" {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if !sameOriginBrowserTerminal(r) {
			haV1Error(w, 403, "forbidden", "Same-origin administrator request required")
			return
		}
	}
	list, err := a.selectProfileRequest(r.Context(), in, nil)
	if err != nil {
		haV1Error(w, 400, "invalid_profile", err.Error())
		return
	}
	// A switch never clears global rules. Enforce an already exhausted profile
	// immediately, before replying to the parent.
	a.enforceParentalControl(r.Context())
	if !admin {
		list = remoteProfileList(list)
	}
	jsonResponse(w, 200, list)
}
func remoteProfileList(list parentProfileList) parentProfileList {
	for i := range list.Profiles {
		list.Profiles[i].SpotifyItems = nil
	}
	return list
}
func (a *API) registerParentProfileRoutes(mux *http.ServeMux) {
	a.registerProfileArchiveRoutes(mux)
	a.registerChildLibraryRoutes(mux)
	mux.HandleFunc("GET /api/admin/parental/profiles", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Profiles unavailable")
			return
		}
		jsonResponse(w, 200, profileList(a.parentalRuntimeSnapshot()))
	})
	mux.HandleFunc("POST /api/admin/parental/profiles", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		a.handleProfileChange(w, r, true)
	})
	mux.HandleFunc("GET /api/admin/parental/spotify-items", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "unavailable", "Store unavailable")
			return
		}
		items, e := a.Store.ListAllSpotifyContentItems()
		if e != nil {
			haV1Error(w, 503, "unavailable", "Spotify catalog unavailable")
			return
		}
		if len(items) > 5000 {
			haV1Error(w, 409, "catalog_limit", "Catalog exceeds selection limit")
			return
		}
		type choice struct {
			ID    string `json:"id"`
			Title string `json:"title"`
			Row   string `json:"row"`
			Kind  string `json:"kind"`
		}
		result := make([]choice, 0, len(items))
		for _, it := range items {
			result = append(result, choice{it.ID, it.DisplayName, it.RowID, it.ProviderType})
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, map[string]any{"items": result})
	})
	a.registerTouchProfileRoutes(mux)
}
func profileListeningLimit(r store.ParentalRuntimeState, now time.Time) (int, int64, int) {
	p, ok := r.CurrentProfile()
	if !ok {
		return 0, 0, 0
	}
	day := parentalDayKey(now)
	return p.ListeningLimits[parentalWeekdayKey(now)], p.ListeningSeconds[day], p.ListeningExtensions[day]
}
func profileGameLimit(r store.ParentalRuntimeState, now time.Time) (int, int64, int) {
	p, ok := r.CurrentProfile()
	if !ok {
		return 0, 0, 0
	}
	day := parentalDayKey(now)
	return p.GameLimits[parentalWeekdayKey(now)], p.GameSeconds[day], p.GameExtensions[day]
}
func profileGameConfigured(r store.ParentalRuntimeState) bool {
	p, ok := r.CurrentProfile()
	if !ok {
		return false
	}
	for _, n := range p.GameLimits {
		if n > 0 {
			return true
		}
	}
	return false
}
func profileAddSeconds(r *store.ParentalRuntimeState, day string, seconds int64, game bool) {
	p, ok := r.CurrentProfile()
	if !ok {
		return
	}
	p = store.NormalizeParentalProfile(p)
	if game {
		p.GameSeconds[day] += seconds
	} else {
		p.ListeningSeconds[day] += seconds
	}
	r.Profiles[r.ActiveProfile] = p
}
func profileChangeBudget(r *store.ParentalRuntimeState, day string, minutes int, game, reset bool) bool {
	p, ok := r.CurrentProfile()
	if !ok {
		return false
	}
	p = store.NormalizeParentalProfile(p)
	if game {
		if reset {
			delete(p.GameSeconds, day)
			delete(p.GameExtensions, day)
		} else {
			p.GameExtensions[day] += minutes
		}
	} else {
		if reset {
			delete(p.ListeningSeconds, day)
			delete(p.ListeningExtensions, day)
		} else {
			p.ListeningExtensions[day] += minutes
		}
	}
	r.Profiles[r.ActiveProfile] = p
	return true
}
func applyProfileStatus(status *ParentalControlStatus, settings store.ParentalControlSettings, r store.ParentalRuntimeState, now time.Time) {
	p, ok := r.CurrentProfile()
	if !ok {
		return
	}
	status.ProfileActive = true
	status.ProfileListeningSecondsToday = p.ListeningSeconds[parentalDayKey(now)]
	status.ProfileGameSecondsToday = p.GameSeconds[parentalDayKey(now)]
	l, used, ext := profileListeningLimit(r, now)
	status.ProfileListeningLimitMinutes = l
	if l > 0 {
		rem := max(int64(0), int64(l+ext)*60-used)
		status.ProfileListeningRemainingSeconds = rem
		if !status.DailyLimitsEnabled || status.DailyLimitMinutes <= 0 || rem < status.RemainingSecondsToday {
			status.DailyLimitsEnabled = true
			status.DailyLimitMinutes = l
			status.ListeningSecondsToday = used
			status.DailyExtensionMinutes = ext
			status.RemainingSecondsToday = rem
		}
	}
	g, used, ext := profileGameLimit(r, now)
	status.ProfileGameLimitMinutes = g
	if g > 0 {
		rem := max(int64(0), int64(g+ext)*60-used)
		status.ProfileGameRemainingSeconds = rem
		if !status.GameLimitsEnabled || status.GameLimitMinutes <= 0 || rem < status.GameRemainingSeconds {
			status.GameLimitsEnabled = true
			status.GameLimitMinutes = g
			status.GameSecondsToday = used
			status.GameExtensionMinutes = ext
			status.GameRemainingSeconds = rem
		}
	}
}

func (a *API) parentalHasActiveProfile() bool {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	return a.loadParentalRuntimeLocked().ActiveProfile != ""
}

// Apply profile preferences to the public UI response only, preserving box
// configuration and the night-time brightness ceiling.
func (a *API) profileAppearance(settings store.BoxSettings, now time.Time) store.BoxSettings {
	a.parentalRuntimeMu.Lock()
	r := a.loadParentalRuntimeLocked()
	p, ok := r.Profiles[r.ActiveProfile]
	a.parentalRuntimeMu.Unlock()
	if !ok {
		return settings
	}
	v := p.Appearance
	if v.Theme != "" {
		settings.Theme = v.Theme
	}
	if v.Brightness > 0 && v.Brightness <= 100 {
		settings.Display.Brightness = v.Brightness
		settings.Display.NightBrightness = min(settings.Display.NightBrightness, v.Brightness)
	}
	if v.ClockFormat == "12h" || v.ClockFormat == "24h" {
		settings.Display.ClockFormat = v.ClockFormat
	}
	return settings
}
