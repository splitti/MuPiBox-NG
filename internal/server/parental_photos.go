package server

import (
	"errors"
	"fmt"
	"mime"
	"mupibox/internal/store"
	"net/http"
	"time"
)

type photoStatus struct {
	Target      string `json:"target,omitempty"`
	Allowed     bool   `json:"allowed"`
	Independent bool   `json:"independent"`
	Shared      bool   `json:"shared"`
	Limited     bool   `json:"limited"`
	Reason      string `json:"reason,omitempty"`
	Used        int64  `json:"used_seconds_today"`
	Remaining   int64  `json:"remaining_seconds"`
	Limit       int    `json:"limit_minutes"`
	Extension   int    `json:"extension_minutes"`
	Free        bool   `json:"free_today"`
}

func budgetPhotoStatus(b store.PhotoBudget, now time.Time) photoStatus {
	day := parentalDayKey(now)
	limit := b.Limits[parentalWeekdayKey(now)]
	s := photoStatus{Allowed: true, Independent: b.Independent, Shared: b.Shared && !b.Independent, Used: b.Seconds[day], Limit: limit, Extension: b.Extensions[day], Free: b.Free[day]}
	s.Limited = b.Independent && limit > 0 && !s.Free
	if s.Limited {
		s.Remaining = max(0, int64(limit+s.Extension)*60-s.Used)
		s.Allowed = s.Remaining > 0
		if !s.Allowed {
			s.Reason = "photo_daily_limit"
		}
	}
	return s
}
func photoPolicy(s store.ParentalControlSettings, r store.ParentalRuntimeState, now time.Time) photoStatus {
	global := budgetPhotoStatus(r.Photos, now)
	profile, hasProfile := r.CurrentProfile()
	individual := budgetPhotoStatus(profile.Photos, now)
	out := global
	if hasProfile && individual.Independent && (!global.Independent || !global.Limited || individual.Limited && individual.Remaining < global.Remaining) {
		out = individual
	}
	out.Independent = global.Independent || hasProfile && individual.Independent
	out.Shared = global.Shared || hasProfile && individual.Shared
	if !s.Enabled {
		out.Allowed = true
		out.Limited = false
		out.Reason = ""
		return out
	}
	globalSettings := s
	if global.Independent {
		globalSettings.DailyLimitsEnabled = false
	}
	reason, _ := parentalGlobalLockReason(globalSettings, r, now)
	if reason != "" {
		out.Allowed = false
		out.Reason = reason
		return out
	}
	if parentalProviderBlocked(s, "gallery") {
		out.Allowed = false
		out.Reason = "gallery_blocked"
		return out
	}
	if r.ActiveProfile != "" && !hasProfile {
		out.Allowed = false
		out.Reason = "profile_unavailable"
		return out
	}
	if hasProfile && !individual.Independent {
		if _, override := parentalTimeAfter(r.AllowUntil, now); !override {
			limit, used, ext := profileListeningLimit(r, now)
			if limit > 0 && used >= int64(limit+ext)*60 {
				out.Allowed = false
				out.Reason = "daily_limit"
				return out
			}
		}
	}
	// The same listening counter is used for audio and shared photo time.
	// The display shows the strictest applicable countdown, not a second quota.
	consider := func(limit, extension int, used int64) {
		if limit <= 0 {
			return
		}
		remaining := max(0, int64(limit+extension)*60-used)
		if !out.Limited || remaining < out.Remaining {
			out.Limited = true
			out.Limit = limit
			out.Extension = extension
			out.Remaining = remaining
		}
	}
	if _, override := parentalTimeAfter(r.AllowUntil, now); !override {
		day, weekday := parentalDayKey(now), parentalWeekdayKey(now)
		if global.Shared && s.DailyLimitsEnabled {
			consider(s.DailyLimitsMinutes[weekday], r.DailyExtensionMinutes[day], r.ListeningSeconds[day])
		}
		if hasProfile && individual.Shared {
			limit, used, extension := profileListeningLimit(r, now)
			consider(limit, extension, used)
		}
	}
	if !global.Allowed || hasProfile && !individual.Allowed {
		out.Allowed = false
		out.Reason = "photo_daily_limit"
	}
	return out
}
func (a *API) photoStatusAt(now time.Time) photoStatus {
	return photoPolicy(a.parentalSettings(), a.parentalRuntimeSnapshot(), now)
}

// Only trusted local Qt sends these heartbeats. Use elapsed server time,
// not a duration submitted by the client. Never charge idle/screensaver time.
func (a *API) recordPhotoActivity(active bool, now time.Time) photoStatus {
	a.photoActivityMu.Lock()
	defer a.photoActivityMu.Unlock()
	settings := a.parentalSettings()
	elapsed := now.Sub(a.photoActivityAt)
	if settings.Enabled && a.photoActivityActive && elapsed > 0 && elapsed <= 5*time.Second {
		total := elapsed + a.photoActivityFraction
		seconds := int64(total / time.Second)
		a.photoActivityFraction = total % time.Second
		if seconds > 0 {
			a.mutateParentalRuntime(false, func(r *store.ParentalRuntimeState) {
				from := now.Add(-time.Duration(seconds) * time.Second)
				for from.Before(now) {
					end := time.Date(from.Year(), from.Month(), from.Day()+1, 0, 0, 0, 0, from.Location())
					if end.After(now) {
						end = now
					}
					n := int64(end.Sub(from) / time.Second)
					if n > 0 {
						day := parentalDayKey(from)
						r.Photos.Seconds[day] += n
						if p, ok := r.CurrentProfile(); ok {
							p.Photos.Seconds[day] += n
							r.Profiles[r.ActiveProfile] = p
						}
						from = from.Add(time.Duration(n) * time.Second)
					} else {
						from = end
					}
				}
			})
			a.photoActivityDirty = true
		}
	} else {
		a.photoActivityFraction = 0
	}
	status := a.photoStatusAt(now)
	a.photoActivityActive = active && status.Allowed
	a.photoActivityAt = now
	if !a.photoActivityActive {
		a.photoActivityFraction = 0
		if a.photoActivityDirty {
			a.flushParentalRuntime()
			a.photoActivityDirty = false
		}
	}
	return status
}

type photoChange struct {
	Action      string `json:"action"`
	ID          string `json:"id,omitempty"` // box, active (default), or exact profile ID
	Weekday     string `json:"weekday,omitempty"`
	Minutes     *int   `json:"minutes,omitempty"`
	Independent *bool  `json:"independent,omitempty"`
	Shared      *bool  `json:"shared,omitempty"`
}

func (a *API) changePhotoBudget(in photoChange, now time.Time) error {
	if a.Store == nil {
		return errors.New("store unavailable")
	}
	a.photoActivityMu.Lock()
	defer a.photoActivityMu.Unlock()
	a.parentalRuntimeMu.Lock()
	defer a.parentalRuntimeMu.Unlock()
	r := parentalRuntimeClone(a.loadParentalRuntimeLocked())
	id, err := resolveProfileID(r, in.ID, true)
	if err != nil {
		return err
	}
	b := r.Photos
	if id != "" {
		p, ok := r.Profiles[id]
		if !ok {
			return errors.New("unknown profile")
		}
		b = p.Photos
	}
	day := parentalDayKey(now)
	switch in.Action {
	case "mode":
		if in.Independent == nil {
			return errors.New("missing mode")
		}
		b.Independent = *in.Independent
		b.Shared = in.Shared != nil && *in.Shared && !b.Independent
		if in.Shared != nil && *in.Shared && b.Independent {
			return errors.New("photo modes are mutually exclusive")
		}
	case "limit":
		if !store.ValidParentalWeekdays[in.Weekday] || in.Minutes == nil || *in.Minutes < 0 || *in.Minutes > 1440 {
			return errors.New("invalid photo limit")
		}
		b.Independent = true
		b.Shared = false
		b.Limits[in.Weekday] = *in.Minutes
	case "extend":
		if !b.Independent || in.Minutes == nil || *in.Minutes < 1 || *in.Minutes > 240 {
			return errors.New("independent photo time and 1–240 minutes required")
		}
		b.Extensions[day] = min(1440, b.Extensions[day]+*in.Minutes)
	case "free":
		if !b.Independent {
			return errors.New("independent photo time required")
		}
		b.Free[day] = true
	case "reset":
		delete(b.Seconds, day)
		delete(b.Extensions, day)
		delete(b.Free, day)
	default:
		return errors.New("invalid photo action")
	}
	if id == "" {
		r.Photos = b
	} else {
		p := r.Profiles[id]
		p.Photos = b
		r.Profiles[id] = p
	}
	if err := a.Store.SaveParentalRuntime(r); err != nil {
		return errors.New("could not save photo budget")
	}
	a.parentalRuntime = r
	return nil
}
func (a *API) smartPhotoStatus(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "unavailable", "Photo time unavailable")
		return
	}
	jsonResponse(w, 200, a.photoStatusAt(time.Now()))
}
func (a *API) smartPhotoChange(w http.ResponseWriter, r *http.Request) {
	var in photoChange
	if !haV1Parse(w, r, &in) {
		return
	}
	if in.Action != "extend" && in.Action != "free" && in.Action != "reset" {
		haV1Error(w, 400, "invalid_photo_action", "Temporary photo action required")
		return
	}
	a.applyPhotoChange(w, in)
}
func (a *API) registerPhotoBudgetRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/parental-control/photo-activity", func(w http.ResponseWriter, r *http.Request) {
		mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if !touchRequestIsLocal(r) || r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" || err != nil || mt != "application/json" {
			haV1Error(w, 403, "forbidden", "Trusted local Qt UI required")
			return
		}
		var in struct {
			Active *bool `json:"active"`
		}
		if !haV1Parse(w, r, &in) {
			return
		}
		if in.Active == nil {
			haV1Error(w, 400, "invalid_value", "Expected active")
			return
		}
		status := a.recordPhotoActivity(*in.Active, time.Now())
		w.Header().Set("Cache-Control", "no-store")
		code := 200
		if *in.Active && !status.Allowed {
			code = 403
		}
		jsonResponse(w, code, status)
	})
	mux.HandleFunc("POST /api/admin/parental/photos", func(w http.ResponseWriter, r *http.Request) {
		if !a.adminAuthenticated(r) {
			haV1Error(w, 401, "unauthorized", "Admin authentication required")
			return
		}
		var in photoChange
		if !haV1Parse(w, r, &in) {
			return
		}
		a.applyPhotoChange(w, in)
	})
}

func (a *API) smartPhotoSettings(w http.ResponseWriter, r *http.Request) {
	var in photoChange
	if !haV1Parse(w, r, &in) {
		return
	}
	if in.Action != "limit" && in.Action != "mode" {
		haV1Error(w, 400, "invalid_photo_action", "Photo settings action required")
		return
	}
	a.applyPhotoChange(w, in)
}
func (a *API) applyPhotoChange(w http.ResponseWriter, in photoChange) {
	if err := a.changePhotoBudget(in, time.Now()); err != nil {
		haV1Error(w, 400, "invalid_photo_action", err.Error())
		return
	}
	now := time.Now()
	if in.ID != "" {
		r := a.parentalRuntimeSnapshot()
		var v photoStatus
		id, err := resolveProfileID(r, in.ID, true)
		if err != nil {
			haV1Error(w, 404, "unknown_profile", err.Error())
			return
		}
		if id == "" {
			v = budgetPhotoStatus(r.Photos, now)
			v.Target = "box"
		} else if p, ok := r.Profiles[id]; ok {
			v = budgetPhotoStatus(p.Photos, now)
			v.Target = p.Name
		} else {
			haV1Error(w, 404, "unknown_profile", "Profile no longer exists")
			return
		}
		jsonResponse(w, 200, v)
		return
	}
	jsonResponse(w, 200, a.photoStatusAt(now))
}
func formatPhotoStatus(v photoStatus, de bool) string {
	text := fmt.Sprintf("%s: %d min", smartLocalized(de, "Photo time today", "Bildzeit heute"), v.Used/60)
	if v.Target != "" {
		text = v.Target + ": " + text
	}
	if v.Limited && v.Shared {
		text += fmt.Sprintf(" (%s: %d min)", smartLocalized(de, "effective time remaining", "wirksame Restzeit"), v.Remaining/60)
	} else if v.Limited {
		text += fmt.Sprintf(" / %d min (%s: %d min)", v.Limit+v.Extension, smartLocalized(de, "remaining", "übrig"), v.Remaining/60)
	} else if v.Free {
		text += " – " + smartLocalized(de, "free today", "heute frei")
	}
	if !v.Allowed {
		text += " – " + smartLocalized(de, "locked", "gesperrt") + ": " + v.Reason
	}
	return text
}
