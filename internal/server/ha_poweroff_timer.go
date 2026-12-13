package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"net/http"
	"time"

	"mupibox/internal/store"
)

const haPoweroffTimerMaxMinutes = 720

// haPoweroffTimerStatus is shared by read-only /state and the POST response.
// The countdown is based on the persisted UTC deadline, not a server timer.
type haPoweroffTimerStatus struct {
	Active     bool    `json:"active"`
	EndsAt     *string `json:"ends_at"`
	RemainingS int64   `json:"remaining_s"`
}

func (a *API) haPoweroffTimerStatusAt(now time.Time) (haPoweroffTimerStatus, error) {
	inactive := haPoweroffTimerStatus{}
	if a.Store == nil {
		return inactive, errors.New("timer store unavailable")
	}
	a.haPoweroffTimerMu.Lock()
	defer a.haPoweroffTimerMu.Unlock()
	state, err := a.Store.LoadPoweroffTimer()
	if err != nil {
		return inactive, err
	}
	if state.EndsAt == "" {
		return inactive, nil
	}
	end, err := time.Parse(time.RFC3339, state.EndsAt)
	if err != nil {
		return inactive, err
	}
	return haPoweroffTimerStatus{
		Active: true, EndsAt: &state.EndsAt,
		RemainingS: max(0, int64(math.Ceil(end.Sub(now).Seconds()))),
	}, nil
}

func (a *API) haSetPoweroffTimer(minutes int, now time.Time) (haPoweroffTimerStatus, error) {
	if minutes < 0 || minutes > haPoweroffTimerMaxMinutes {
		return haPoweroffTimerStatus{}, errors.New("minutes must be 0..720")
	}
	if a.Store == nil || a.Connectivity == nil {
		return haPoweroffTimerStatus{}, errors.New("timer service unavailable")
	}
	a.haPoweroffTimerMu.Lock()
	state := store.PoweroffTimerState{}
	if minutes > 0 {
		// Revision prevents a replaced timer with an identical RFC3339
		// deadline (same second) from triggering an obsolete shutdown.
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			a.haPoweroffTimerMu.Unlock()
			return haPoweroffTimerStatus{}, err
		}
		state.Revision = hex.EncodeToString(nonce[:])
		state.EndsAt = now.UTC().Add(time.Duration(minutes) * time.Minute).Format(time.RFC3339)
	}
	err := a.Store.SavePoweroffTimer(state)
	a.haPoweroffTimerMu.Unlock()
	if err != nil {
		return haPoweroffTimerStatus{}, err
	}
	return a.haPoweroffTimerStatusAt(now)
}

// The timer survives a restart of the Go backend. Re-read after shutdown
// sound: an authorized client may have canceled or replaced it meanwhile.
func (a *API) StartHAPoweroffTimerMonitor(ctx context.Context) {
	if a.Store == nil {
		return
	}
	go func() {
		ticker := time.NewTicker(2 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				a.haPoweroffTimerMu.Lock()
				state, err := a.Store.LoadPoweroffTimer()
				if err != nil {
					a.haPoweroffTimerMu.Unlock()
					log.Printf("HA poweroff timer: cannot read state: %v", err)
					continue
				}
				end, err := time.Parse(time.RFC3339, state.EndsAt)
				if state.EndsAt == "" || err != nil || end.After(now) || a.haPoweroffTimerFiring {
					a.haPoweroffTimerMu.Unlock()
					continue
				}
				a.haPoweroffTimerFiring = true
				a.haPoweroffTimerMu.Unlock()
				go a.fireHAPoweroffTimer(state.EndsAt, state.Revision)
			}
		}
	}()
}

func (a *API) fireHAPoweroffTimer(expectedEnd, expectedRevision string) {
	defer func() {
		a.haPoweroffTimerMu.Lock()
		a.haPoweroffTimerFiring = false
		a.haPoweroffTimerMu.Unlock()
	}()
	if a.Connectivity == nil {
		log.Printf("HA poweroff timer: system agent unavailable; discarding the expired timer")
		a.discardExpiredHAPoweroffTimer(expectedEnd, expectedRevision)
		return
	}
	if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
		log.Printf("HA poweroff timer: shutdown sound failed: %v", err)
	}
	a.haPoweroffTimerMu.Lock()
	defer a.haPoweroffTimerMu.Unlock()
	state, err := a.Store.LoadPoweroffTimer()
	if err != nil || state.EndsAt != expectedEnd || state.Revision != expectedRevision {
		a.resetShutdownSoundGuard()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := a.schedulePowerWithReason(ctx, "poweroff", "timer"); err != nil {
		// Keeping the expired deadline made the monitor fire again every
		// few seconds, replaying the shutdown sound without end. Drop it;
		// /state then reports the timer as inactive and HA can re-arm it.
		log.Printf("HA poweroff timer: cannot schedule poweroff, discarding the timer: %v", err)
		a.resetShutdownSoundGuard()
		if err := a.Store.SavePoweroffTimer(store.PoweroffTimerState{}); err != nil {
			log.Printf("HA poweroff timer: cannot clear failed timer: %v", err)
		}
		return
	}
	// Do not repeat the completed countdown after the next boot.
	if err := a.Store.SavePoweroffTimer(store.PoweroffTimerState{}); err != nil {
		log.Printf("HA poweroff timer: cannot clear completed timer: %v", err)
	}
}

// discardExpiredHAPoweroffTimer clears the timer unless it was replaced
// meanwhile.
func (a *API) discardExpiredHAPoweroffTimer(expectedEnd, expectedRevision string) {
	a.haPoweroffTimerMu.Lock()
	defer a.haPoweroffTimerMu.Unlock()
	state, err := a.Store.LoadPoweroffTimer()
	if err != nil || state.EndsAt != expectedEnd || state.Revision != expectedRevision {
		return
	}
	if err := a.Store.SavePoweroffTimer(store.PoweroffTimerState{}); err != nil {
		log.Printf("HA poweroff timer: cannot clear expired timer: %v", err)
	}
}

func (a *API) registerHAPoweroffTimerRoute(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/ha/v1/sleep_timer", func(w http.ResponseWriter, r *http.Request) {
		if !a.haV1Check(w, r, "power") {
			return
		}
		a.smartHomeSleepTimer(w, r)
	})
}

func (a *API) smartHomeSleepTimer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Minutes *int `json:"minutes"`
	}
	if !haV1Parse(w, r, &input) {
		return
	}
	if input.Minutes == nil || *input.Minutes < 0 || *input.Minutes > haPoweroffTimerMaxMinutes {
		haV1Error(w, http.StatusBadRequest, "invalid_value", "minutes must be an integer from 0 to 720")
		return
	}
	status, err := a.haSetPoweroffTimer(*input.Minutes, time.Now())
	if err != nil {
		haV1Error(w, http.StatusServiceUnavailable, "temporarily_unavailable", "Cannot persist poweroff timer")
		return
	}
	jsonResponse(w, http.StatusOK, map[string]any{"success": true, "sleep_timer": status})
}
