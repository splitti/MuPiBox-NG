package server

import (
	"context"
	"errors"
	"log"
	"mime"
	"mupibox/internal/core"
	"mupibox/internal/store"
	"net/http"
	"sort"
	"strings"
	"time"
)

var errProfilePIN = errors.New("incorrect profile PIN")
var errProfileCooldown = errors.New("profile selection temporarily locked")

func validProfilePIN(pin string) bool {
	if len(pin) != 4 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
func validTouchSwitchMode(mode string) bool { return mode == "off" || mode == "tap" || mode == "hold" }

type touchProfile struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	PINRequired bool   `json:"pin_required"`
	Color       string `json:"color,omitempty"`
}
type touchProfileState struct {
	Mode     string         `json:"mode"`
	Active   string         `json:"active"`
	Profiles []touchProfile `json:"profiles"`
	// Asked: this child's button was pressed, the display asks for the PIN.
	Asked *touchProfile `json:"asked,omitempty"`
	// Color is the dot of the child listening now, also without switching.
	Color string `json:"color,omitempty"`
}

func touchProfileView(r store.ParentalRuntimeState) touchProfileState {
	out := touchProfileState{Mode: r.TouchProfileSwitch, Active: r.ActiveProfile, Profiles: []touchProfile{}}
	if out.Mode != "tap" && out.Mode != "hold" {
		out.Mode = "off"
		return out
	}
	for id, p := range r.Profiles {
		out.Profiles = append(out.Profiles, touchProfile{ID: id, Name: p.Name, PINRequired: p.PINHash != ""})
	}
	sort.Slice(out.Profiles, func(i, j int) bool { return out.Profiles[i].ID < out.Profiles[j].ID })
	return out
}
func (a *API) touchProfileState() touchProfileState {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := a.loadParentalRuntimeLocked()
	out := touchProfileView(r)
	colors := map[string]string{}
	if len(r.Profiles) > 0 {
		libs, err := a.childLibraries()
		if err != nil {
			log.Printf("libraries of the children: %v", err)
		}
		colors = childColors(r.Profiles, libs)
		out.Color = colors[r.ActiveProfile]
		for i := range out.Profiles {
			out.Profiles[i].Color = colors[out.Profiles[i].ID]
		}
	}
	if id := a.askedProfile(time.Now()); id != "" {
		if p, ok := r.Profiles[id]; ok {
			out.Asked = &touchProfile{ID: id, Name: p.Name, PINRequired: p.PINHash != "", Color: colors[id]}
		}
	}
	return out
}
func (a *API) verifyTouchProfile(id, pin string, now time.Time) error {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := a.loadParentalRuntimeLocked()
	if r.TouchProfileSwitch != "tap" && r.TouchProfileSwitch != "hold" && (id == "" || a.askedProfile(now) != id) {
		return errors.New("display profile switching disabled")
	}
	p, ok := r.Profiles[id]
	if !ok || id == "" {
		return errors.New("unknown profile")
	}
	if now.Before(a.profilePINBlockedUntil) {
		return errProfileCooldown
	}
	if p.PINHash == "" {
		return nil
	}
	if !validProfilePIN(pin) || !verifyAdminPassword(p.PINHash, "profile-pin:"+pin) {
		a.profilePINFailures++
		if a.profilePINFailures >= 5 {
			a.profilePINFailures = 0
			a.profilePINBlockedUntil = now.Add(time.Minute)
		}
		return errProfilePIN
	}
	a.profilePINFailures = 0
	return nil
}
func (a *API) pauseBeforeProfileSwitch(ctx context.Context, id string) error {
	if a.touchProfileState().Active == id {
		return nil
	}
	a.phoneStream().Yield()
	return a.pauseBoxPlayers(ctx)
}

// pauseBoxPlayers pauses everything the box plays itself.
func (a *API) pauseBoxPlayers(ctx context.Context) error {
	if a.Player != nil {
		state, _, _, _, session := a.Player.MediaIdentity()
		if state == "playing" {
			if err := a.Player.Execute(core.Command{Action: "pause", ExpectedSession: &session}); err != nil {
				return errors.New("local playback could not be paused")
			}
		}
	}
	if a.Spotify != nil {
		a.observeSpotifyProgress(a.Spotify.Status(), true)
	}
	if a.Spotify != nil && a.Spotify.Status().Playing() {
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := a.Spotify.Client().Pause(call)
		cancel()
		if err != nil {
			return errors.New("Spotify could not be paused")
		}
	}
	if state, _, active := a.sendspinPlaybackSnapshot(); active && (state == "playing" || state == "buffering") {
		call, cancel := context.WithTimeout(ctx, 4*time.Second)
		err := a.controlLocalMusicAssistant(call, "pause")
		cancel()
		if err != nil {
			return errors.New("Music Assistant could not be paused")
		}
	}
	return nil
}
func (a *API) selectProfileRequest(ctx context.Context, in parentProfileInput, pin *string) (parentProfileList, error) {
	a.profileSwitchMu.Lock()
	defer a.profileSwitchMu.Unlock()
	if a.Store == nil {
		return parentProfileList{}, errors.New("store unavailable")
	}
	if in.Action == "select" {
		id := strings.TrimSpace(in.ID)
		if pin != nil {
			if err := a.verifyTouchProfile(id, *pin, time.Now()); err != nil {
				return parentProfileList{}, err
			}
		} else if id != "" {
			r := a.parentalRuntimeSnapshot()
			resolved, e := resolveProfileID(r, id, true)
			if e != nil {
				return parentProfileList{}, e
			}
			id = resolved
		}
		if id != a.activeProgressProfile() {
			a.cancelMAAlbumStop()
		}
		if err := a.pauseBeforeProfileSwitch(ctx, id); err != nil {
			return parentProfileList{}, err
		}
		in.ID = id
		if a.Player != nil && a.touchProfileState().Active != id {
			var result parentProfileList
			err := a.Player.SwitchProgressProfile(a.progressRepositoryForProfile(id), func() error {
				var e error
				result, e = a.changeParentProfile(in)
				return e
			})
			if err == nil {
				result.VolumeWarning = a.applyProfileVolume(ctx, id) != nil
			}
			return result, err
		}
	}
	result, err := a.changeParentProfile(in)
	if err == nil && in.Action == "appearance" && a.activeProgressProfile() == in.ID {
		result.VolumeWarning = a.applyProfileVolume(ctx, in.ID) != nil
	}
	return result, err
}
func (a *API) registerTouchProfileRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/parental-control/touch-profile", func(w http.ResponseWriter, r *http.Request) {
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		_, remote := remoteAppScope(r.Context())
		if remote || !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || err != nil || media != "application/json" {
			haV1Error(w, 403, "forbidden", "Trusted local UI required")
			return
		}
		var in struct {
			ID  string `json:"id"`
			PIN string `json:"pin"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if !store.ValidParentalProfileID(in.ID) || len(in.PIN) > 4 {
			haV1Error(w, 400, "invalid_profile", "Invalid profile selection")
			return
		}
		_, err = a.selectProfileRequest(r.Context(), parentProfileInput{Action: "select", ID: in.ID}, &in.PIN)
		if err != nil {
			switch {
			case errors.Is(err, errProfilePIN):
				haV1Error(w, 403, "invalid_pin", "Incorrect PIN")
			case errors.Is(err, errProfileCooldown):
				haV1Error(w, 429, "cooldown", "Try again in one minute")
			default:
				haV1Error(w, 409, "unavailable", "Profile selection unavailable")
			}
			return
		}
		a.clearAskedProfile()
		a.enforceParentalControl(r.Context())
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, 200, a.touchProfileState())
	})
}

// InitializeProfileProgress installs the persisted profile before starting playback.
func (a *API) InitializeProfileProgress() {
	if a.Player != nil && a.Store != nil {
		id := a.activeProgressProfile()
		a.Player.SetProgressRepository(a.progressRepositoryForProfile(id))
		_ = a.applyProfileVolume(context.Background(), id)
	}
}
func (a *API) progressRepositoryForProfile(id string) store.ProfileProgressRepository {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	p := a.loadParentalRuntimeLocked().Profiles[id]
	return store.ProfileProgressRepository{Store: a.Store, Profile: id, AudibleShared: p.AudibleSharedProgress}
}

func (a *API) activeProgressPolicy() store.ProfileProgressRepository {
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	state := a.loadParentalRuntimeLocked()
	p, _ := state.CurrentProfile()
	return store.ProfileProgressRepository{Store: a.Store, Profile: state.ActiveProfile, AudibleShared: p.AudibleSharedProgress}
}

func (a *API) activeProgressProfile() string { return a.activeProgressPolicy().Profile }

// A preset is relative to the currently permitted box/output maximum.
// It never changes that maximum and never starts playback.
func (a *API) applyProfileVolume(ctx context.Context, id string) error {
	if a.Player == nil || id == "" {
		return nil
	}
	a.parentalRuntimeMu.Lock()
	p, ok := a.loadParentalRuntimeLocked().Profiles[id]
	a.parentalRuntimeMu.Unlock()
	if !ok || p.Appearance.VolumePercent == nil {
		return nil
	}
	percent := *p.Appearance.VolumePercent
	if percent < 0 || percent > 100 {
		return errors.New("invalid profile volume")
	}
	_, maximum := a.Player.VolumeLevels()
	target := (maximum*percent + 50) / 100
	if err := a.Player.Execute(core.Command{Action: "volume", Value: float64(target)}); err != nil {
		return err
	}
	a.spotifyVolumeHandoff.noteLocalVolume(target)
	if a.spotifyActive() {
		call, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		if err := a.Spotify.Client().SetVolume(call, target); err != nil {
			return err
		}
	}
	if _, _, active := a.sendspinPlaybackSnapshot(); active || a.volumeFollowsMusicAssistant() {
		_, err := a.setSendspinBoxVolume(ctx, target, false)
		return err
	}
	return nil
}
