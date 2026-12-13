package server

import (
	"errors"
	"net/http"
	"time"

	"mupibox/internal/store"
)

// Shared by the admin and the scoped HA v1 endpoint.
func (a *API) applyParentalAppTimeAction(action string, minutes int, now time.Time) error {
	day := parentalDayKey(now)
	switch action {
	case "extend_games_today":
		if minutes < 1 || minutes > 240 {
			return errors.New("game extension minutes must be 1..240")
		}
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			if !profileChangeBudget(runtime, day, minutes, true, false) {
				runtime.GameExtensionMinutes[day] += minutes
			}
		})
	case "reset_games_today":
		a.mutateParentalRuntime(true, func(runtime *store.ParentalRuntimeState) {
			if !profileChangeBudget(runtime, day, 0, true, true) {
				delete(runtime.GameSeconds, day)
				delete(runtime.GameExtensionMinutes, day)
			}
		})
	default:
		return errors.New("unsupported app time action")
	}
	return nil
}

// Generation-neutral HA contract: zero configured minutes means unlimited.
func haAppTimeState(status ParentalControlStatus) map[string]any {
	active := status.Enabled && status.GameLimitsEnabled && status.GameLimitMinutes > 0
	var remaining any
	if active {
		remaining = status.GameRemainingSeconds
	}
	return map[string]any{
		"limit_active":            active,
		"used_seconds_today":      status.GameSecondsToday,
		"remaining_seconds_today": remaining,
		"limit_minutes":           status.GameLimitMinutes,
		"extension_minutes":       status.GameExtensionMinutes,
	}
}

func haAppTimeSettings(settings store.ParentalControlSettings) map[string]any {
	limits := make(map[string]int, len(parentalWeekdayKeys))
	for _, day := range parentalWeekdayKeys {
		limits[day] = settings.GameLimitsMinutes[day]
	}
	return map[string]any{"limits_minutes": limits}
}

func (a *API) registerHAAppTimeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ha/v1/parental/app-time/settings", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "parental_settings") {
			return
		}
		if a.Store == nil {
			haV1Error(w, 503, "temporarily_unavailable", "App time settings unavailable")
			return
		}
		var request struct {
			Weekday string `json:"weekday"`
			Minutes *int   `json:"minutes"`
		}
		if !haV1Parse(w, r, &request) {
			return
		}
		if !store.ValidParentalWeekdays[request.Weekday] || request.Minutes == nil || *request.Minutes < 0 || *request.Minutes > 1440 {
			haV1Error(w, 400, "invalid_value", "Expected weekday and whole minutes (0..1440)")
			return
		}
		if err := a.Store.SetGameLimitWeekday(request.Weekday, *request.Minutes); err != nil {
			haV1Error(w, 503, "temporarily_unavailable", "Could not save app time settings")
			return
		}
		jsonResponse(w, 200, map[string]any{"success": true})
	})
	mux.HandleFunc("POST /api/ha/v1/parental/app-time/action", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "parental_control") {
			return
		}
		a.smartHomeParentalAction(w, r)
	})
}

func (a *API) smartHomeParentalAction(w http.ResponseWriter, r *http.Request) {
	if a.Store == nil {
		haV1Error(w, 503, "temporarily_unavailable", "App time unavailable")
		return
	}
	var request struct {
		Action  string `json:"action"`
		Minutes int    `json:"minutes,omitempty"`
	}
	if !haV1Parse(w, r, &request) {
		return
	}
	if request.Action == "reset_games_today" && request.Minutes != 0 {
		haV1Error(w, 400, "invalid_value", "reset requires zero minutes")
		return
	}
	now := time.Now()
	if err := a.applyParentalAppTimeAction(request.Action, request.Minutes, now); err != nil {
		haV1Error(w, 400, "invalid_value", err.Error())
		return
	}
	jsonResponse(w, 200, haAppTimeState(a.parentalStatusAt(now)))
}
