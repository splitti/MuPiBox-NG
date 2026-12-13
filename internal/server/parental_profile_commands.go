package server

import (
	"errors"
	"fmt"
	"mupibox/internal/store"
	"net/http"
	"strings"
	"time"
)

func resolveProfileID(r store.ParentalRuntimeState, ref string, allowBox bool) (string, error) {
	ref = strings.TrimSpace(ref)
	if id, explicit := explicitSmartProfileID(ref); explicit {
		if !store.ValidParentalProfileID(id) {
			return "", errors.New("invalid profile ID")
		}
		if _, ok := r.Profiles[id]; !ok {
			return "", errors.New("unknown profile")
		}
		return id, nil
	}
	if ref == "" {
		ref = r.ActiveProfile
	}
	if ref == "box" || ref == "" {
		if allowBox {
			return "", nil
		}
		return "", errors.New("select a profile or supply a profile name")
	}
	if _, ok := r.Profiles[ref]; ok {
		return ref, nil
	}
	for id, p := range r.Profiles {
		if strings.EqualFold(p.Name, ref) {
			return id, nil
		}
	}
	return "", errors.New("unknown profile")
}

type profileBudgetView struct {
	ID        string                `json:"id"`
	Name      string                `json:"name"`
	Active    bool                  `json:"active"`
	History   []ParentalHistoryDay  `json:"history"`
	Today     ParentalHistoryDay    `json:"today"`
	Photos    photoStatus           `json:"photos"`
	Effective ParentalControlStatus `json:"effective"`
}

func profileBudgetStatus(settings store.ParentalControlSettings, r store.ParentalRuntimeState, id string, now time.Time) profileBudgetView {
	v := profileBudgetView{ID: id, Active: r.ActiveProfile == id, History: []ParentalHistoryDay{}}
	p := r.Profiles[id]
	if id == "" {
		v.Name = "Box"
		v.Photos = budgetPhotoStatus(r.Photos, now)
	} else {
		v.Name = p.Name
		v.Photos = budgetPhotoStatus(p.Photos, now)
	}
	for i := 6; i >= 0; i-- {
		when := now.AddDate(0, 0, -i)
		day, weekday := parentalDayKey(when), parentalWeekdayKey(when)
		d := ParentalHistoryDay{Date: day}
		if id == "" {
			d.ListeningSeconds = r.ListeningSeconds[day]
			d.GameSeconds = r.GameSeconds[day]
			d.ExtensionMinutes = r.DailyExtensionMinutes[day]
			d.GameExtensionMinutes = r.GameExtensionMinutes[day]
			if settings.DailyLimitsEnabled {
				d.LimitMinutes = settings.DailyLimitsMinutes[weekday]
			}
			if settings.GameLimitsEnabled {
				d.GameLimitMinutes = settings.GameLimitsMinutes[weekday]
			}
		} else {
			d.ListeningSeconds = p.ListeningSeconds[day]
			d.GameSeconds = p.GameSeconds[day]
			d.ExtensionMinutes = p.ListeningExtensions[day]
			d.GameExtensionMinutes = p.GameExtensions[day]
			d.LimitMinutes = p.ListeningLimits[weekday]
			d.GameLimitMinutes = p.GameLimits[weekday]
		}
		v.History = append(v.History, d)
		if i == 0 {
			v.Today = d
		}
	}
	r.ActiveProfile = id
	v.Effective = parentalPolicyStatus(settings, r, now)
	return v
}
func (a *API) smartProfileStatus(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Profiles unavailable")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if !haV1Parse(w, r, &in) {
		return
	}
	snapshot := a.parentalRuntimeSnapshot()
	id, err := resolveProfileID(snapshot, in.ID, true)
	if err != nil {
		haV1Error(w, 404, "unknown_profile", err.Error())
		return
	}
	jsonResponse(w, 200, profileBudgetStatus(a.parentalSettings(), snapshot, id, time.Now()))
}

type profileBudgetInput struct {
	ID      string `json:"id"`
	Action  string `json:"action"`
	Minutes int    `json:"minutes,omitempty"`
	Game    bool   `json:"game,omitempty"`
}

func (a *API) changeProfileBudget(in profileBudgetInput, now time.Time) (string, error) {
	if a.Store == nil {
		return "", errors.New("store unavailable")
	}
	if in.Action != "extend" && in.Action != "reset" {
		return "", errors.New("invalid budget action")
	}
	if in.Action == "extend" && (in.Minutes < 1 || in.Minutes > 240) {
		return "", errors.New("minutes must be 1..240")
	}
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	id, err := resolveProfileID(r, in.ID, true)
	if err != nil {
		return "", err
	}
	day := parentalDayKey(now)
	if id == "" {
		if in.Game {
			if in.Action == "reset" {
				delete(r.GameSeconds, day)
				delete(r.GameExtensionMinutes, day)
			} else {
				r.GameExtensionMinutes[day] = min(1440, r.GameExtensionMinutes[day]+in.Minutes)
			}
		} else {
			if in.Action == "reset" {
				delete(r.ListeningSeconds, day)
				delete(r.DailyExtensionMinutes, day)
			} else {
				r.DailyExtensionMinutes[day] = min(1440, r.DailyExtensionMinutes[day]+in.Minutes)
			}
		}
	} else {
		p := r.Profiles[id]
		if in.Game {
			if in.Action == "reset" {
				delete(p.GameSeconds, day)
				delete(p.GameExtensions, day)
			} else {
				p.GameExtensions[day] = min(1440, p.GameExtensions[day]+in.Minutes)
			}
		} else {
			if in.Action == "reset" {
				delete(p.ListeningSeconds, day)
				delete(p.ListeningExtensions, day)
			} else {
				p.ListeningExtensions[day] = min(1440, p.ListeningExtensions[day]+in.Minutes)
			}
		}
		r.Profiles[id] = p
	}
	if err = a.Store.SaveParentalRuntime(r); err != nil {
		return "", errors.New("could not save profile budget")
	}
	a.parentalRuntime = r
	return id, nil
}
func (a *API) smartProfileBudget(w http.ResponseWriter, r *http.Request) {
	var in profileBudgetInput
	if !haV1Parse(w, r, &in) {
		return
	}
	now := time.Now()
	id, err := a.changeProfileBudget(in, now)
	if err != nil {
		haV1Error(w, 400, "invalid_profile_action", err.Error())
		return
	}
	snapshot := a.parentalRuntimeSnapshot()
	jsonResponse(w, 200, profileBudgetStatus(a.parentalSettings(), snapshot, id, now))
}
func formatProfileBudget(v profileBudgetView, de, week bool) string {
	lines := []string{smartLocalized(de, "Profile: ", "Profil: ") + v.Name}
	if v.Active {
		lines[0] += " (active)"
		if de {
			lines[0] = strings.TrimSuffix(lines[0], " (active)") + " (aktiv)"
		}
	}
	if week {
		lines = append(lines, smartLocalized(de, "Last seven days: listening / games", "Letzte sieben Tage: Hörzeit / Spielzeit"))
		for _, d := range v.History {
			lines = append(lines, fmt.Sprintf("%s: %d / %d min", d.Date, d.ListeningSeconds/60, d.GameSeconds/60))
		}
	} else {
		d := v.Today
		for _, entry := range []struct {
			name       string
			used       int64
			limit, ext int
		}{{smartLocalized(de, "Listening today", "Hörzeit heute"), d.ListeningSeconds, d.LimitMinutes, d.ExtensionMinutes}, {smartLocalized(de, "Games today", "Spielzeit heute"), d.GameSeconds, d.GameLimitMinutes, d.GameExtensionMinutes}} {
			line := fmt.Sprintf("%s: %d min", entry.name, entry.used/60)
			if entry.limit > 0 {
				line += fmt.Sprintf(" / %d min", entry.limit+entry.ext)
			}
			lines = append(lines, line)
		}
		lines = append(lines, formatPhotoStatus(v.Photos, de))
		if v.Effective.Locked {
			lines = append(lines, smartLocalized(de, "Effective playback lock: ", "Wirksame Wiedergabesperre: ")+v.Effective.Reason)
		}
		if v.Effective.DailyLimitsEnabled && v.Effective.DailyLimitMinutes > 0 {
			lines = append(lines, fmt.Sprintf("%s: %d min", smartLocalized(de, "Effective listening time remaining", "Effektiv verbleibende Hörzeit"), v.Effective.RemainingSecondsToday/60))
		}
	}
	return strings.Join(lines, "\n")
}
