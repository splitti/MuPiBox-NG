package server

import (
	"errors"
	"net/http"
	"time"

	"mupibox/internal/timers"
)

// timerView collects every running timer. Nothing is stored or decided here;
// each source keeps its own rules. appProfile limits app timers to one profile,
// nil lists all of them.
func (a *API) timerView(now time.Time, appProfile *string) []timers.Timer {
	status := a.parentalStatusAt(now)
	list := []timers.Timer{}
	var next int64
	if at, err := time.Parse(time.RFC3339, status.NextChange); err == nil && at.After(now) {
		next = secondsUntil(at, now)
	}
	switch {
	case status.Locked:
		list = append(list, timers.Timer{Kind: timers.ParentalLock, Reason: status.Reason, RemainingSeconds: next, EndsAt: status.NextChange})
	// The sleep timer locks at its end; that moment is listed as the timer.
	case next > 0 && status.NextChange != status.SleepTimerEndsAt:
		list = append(list, timers.Timer{Kind: timers.QuietTime, RemainingSeconds: next, EndsAt: status.NextChange})
	}
	if status.Enabled && status.DailyLimitsEnabled && status.DailyLimitMinutes > 0 {
		list = append(list, timers.Timer{Kind: timers.MediaTime, RemainingSeconds: status.RemainingSecondsToday})
	}
	pin := status.TouchSleepPINRequired
	if off, err := a.nextTimerPoweroffAt(now); err == nil && off.Active && off.EndsAt != nil {
		list = append(list, timers.Timer{Kind: timers.PowerOff, RemainingSeconds: off.RemainingS, EndsAt: *off.EndsAt, Cancellable: true, PINRequired: pin})
	}
	if status.SleepTimerRemaining > 0 {
		list = append(list, timers.Timer{Kind: timers.Sleep, RemainingSeconds: status.SleepTimerRemaining, EndsAt: status.SleepTimerEndsAt, Action: status.SleepTimerAction, Cancellable: true, PINRequired: pin})
	}
	for key, t := range a.pluginTimers.pending() {
		if appProfile != nil && key.Profile != *appProfile || !t.DueAt.After(now) {
			continue
		}
		list = append(list, timers.Timer{Kind: timers.App, AppID: key.AppID, Slot: key.Slot, RemainingSeconds: secondsUntil(t.DueAt, now), EndsAt: t.DueAt.UTC().Format(time.RFC3339)})
	}
	if entry, ok := a.alarmTimer(now); ok {
		list = append(list, entry)
	}
	timers.Order(list)
	return list
}

func secondsUntil(at, now time.Time) int64 {
	return int64((at.Sub(now) + time.Second - 1) / time.Second)
}

func (a *API) registerTimerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/timers", func(w http.ResponseWriter, r *http.Request) {
		var profile *string
		switch {
		case a.parentActionAuthorized(r):
		case trustedTouchSleepRequest(r):
			// The display shows only the app timers of who is using it.
			active := a.activeProgressProfile()
			profile = &active
		default:
			problem(w, http.StatusForbidden, errors.New("parent scope or local display required"))
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		jsonResponse(w, http.StatusOK, map[string]any{"timers": a.timerView(time.Now(), profile)})
	})
}
