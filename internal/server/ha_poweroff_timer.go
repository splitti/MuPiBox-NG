package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"net/http"
	"os"
	"strings"
	"time"

	"mupibox/internal/store"
)

const haPoweroffTimerMaxMinutes = 720

// haPoweroffTimerStatus is shared by read-only /state and the POST response.
// The countdown is based on the persisted deadline, not on a server timer.
type haPoweroffTimerStatus struct {
	Active     bool    `json:"active"`
	EndsAt     *string `json:"ends_at"`
	RemainingS int64   `json:"remaining_s"`
}

// haEndsAtTolerance: a stored wall-clock deadline that differs from the one
// the countdown actually reaches by more than this is reported as the
// latter; the wall clock was set since the timer was armed.
const haEndsAtTolerance = 2 * time.Second

func (a *API) haBootClockAt(wall time.Time) (time.Duration, error) {
	if a.haBootClock != nil {
		return a.haBootClock(wall)
	}
	return kernelBootClock()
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
	// A timer from an earlier boot, or one without boot binding or
	// boot-clock deadline, never runs; the monitor drops it on its next
	// step.
	if bootID, _ := a.currentHABootID(); state.BootID == "" || state.BootID != bootID || state.BootClockEndNs <= 0 {
		return inactive, nil
	}
	endsAt := state.EndsAt
	remaining := end.Sub(now)
	if bootNow, err := a.haBootClockAt(now); err == nil {
		remaining = time.Duration(state.BootClockEndNs) - bootNow
		if actual := now.Add(remaining); actual.Sub(end) > haEndsAtTolerance || end.Sub(actual) > haEndsAtTolerance {
			endsAt = actual.UTC().Round(time.Second).Format(time.RFC3339)
		}
	}
	return haPoweroffTimerStatus{
		Active: true, EndsAt: &endsAt,
		RemainingS: max(0, int64(math.Ceil(remaining.Seconds()))),
	}, nil
}

func (a *API) haSetPoweroffTimer(minutes int, now time.Time) (haPoweroffTimerStatus, error) {
	if minutes < 0 || minutes > haPoweroffTimerMaxMinutes {
		return haPoweroffTimerStatus{}, errors.New("minutes must be 0..720")
	}
	if a.Store == nil || a.Connectivity == nil {
		return haPoweroffTimerStatus{}, errors.New("timer service unavailable")
	}
	state := store.PoweroffTimerState{}
	if minutes > 0 {
		// The timer ends with the boot it was set in and counts down on
		// that boot's monotonic clock. Without either it could never be
		// executed, so refuse it instead of accepting it.
		bootID, err := a.currentHABootID()
		if err != nil {
			return haPoweroffTimerStatus{}, err
		}
		bootNow, err := a.haBootClockAt(now)
		if err != nil {
			return haPoweroffTimerStatus{}, err
		}
		state.BootID = bootID
		state.BootClockEndNs = int64(bootNow + time.Duration(minutes)*time.Minute)
	}
	a.haPoweroffTimerMu.Lock()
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

// haPoweroffTimerCatchUp bounds how late a deadline that elapsed while the
// Go backend was restarting (service restart, crash, live update) is still
// honored. It only applies within the boot the timer was set in: the box was
// running at that moment, so the requested shutdown is still owed. Five
// minutes matches the community-timer grace window and covers a slow backend
// start.
const haPoweroffTimerCatchUp = 5 * time.Minute

type haPoweroffTimerDecision int

const (
	haPoweroffTimerWait haPoweroffTimerDecision = iota
	haPoweroffTimerFire
	haPoweroffTimerDiscard
)

// decideHAPoweroffTimer classifies an armed timer. A timer belongs to the
// boot it was set in: restarting the box ends it, even on a Pi without RTC
// whose clock still shows the time before the restart, while a restart of
// only the Go backend keeps it. It counts down on CLOCK_BOOTTIME (endBoot,
// nowBoot), so setting the wall clock never makes it fire early or late.
//
// timerBoot is empty for an entry written by a version without boot
// binding, endBoot is zero for an entry without boot-clock deadline,
// currentBoot is empty when the boot ID cannot be read and clockOK is false
// when CLOCK_BOOTTIME cannot be read. None of these ever powers the box off.
// reason explains a discard.
func decideHAPoweroffTimer(timerBoot, currentBoot string, endBoot, nowBoot time.Duration, clockOK bool) (decision haPoweroffTimerDecision, reason string) {
	switch {
	case timerBoot == "":
		return haPoweroffTimerDiscard, "it was stored without boot binding by an older version"
	case endBoot <= 0:
		return haPoweroffTimerDiscard, "it was stored without a boot-clock deadline"
	case currentBoot != "" && timerBoot != currentBoot:
		return haPoweroffTimerDiscard, "it was set before the box was restarted"
	case !clockOK:
		return haPoweroffTimerWait, ""
	case currentBoot == "" && nowBoot < endBoot:
		return haPoweroffTimerWait, ""
	case currentBoot == "":
		return haPoweroffTimerDiscard, "the boot ID cannot be read, so the timer cannot be matched to this boot"
	case nowBoot < endBoot:
		return haPoweroffTimerWait, ""
	case nowBoot-endBoot > haPoweroffTimerCatchUp:
		return haPoweroffTimerDiscard, "its deadline ended " + (nowBoot - endBoot).Round(time.Second).String() + " ago, beyond the " + haPoweroffTimerCatchUp.String() + " catch-up window"
	default:
		return haPoweroffTimerFire, ""
	}
}

// haKernelBootIDPath changes with every boot of the kernel.
const haKernelBootIDPath = "/proc/sys/kernel/random/boot_id"

func (a *API) currentHABootID() (string, error) {
	if a.haBootID != nil {
		return a.haBootID()
	}
	raw, err := os.ReadFile(haKernelBootIDPath)
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(raw))
	if id == "" {
		return "", errors.New("empty kernel boot ID")
	}
	return id, nil
}

// The timer survives a restart of the Go backend within the same boot.
// Re-read after shutdown sound: an authorized client may have canceled or
// replaced it meanwhile.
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
				a.checkHAPoweroffTimer(now)
			}
		}
	}()
}

// checkHAPoweroffTimer runs one monitor step.
func (a *API) checkHAPoweroffTimer(now time.Time) haPoweroffTimerDecision {
	a.haPoweroffTimerMu.Lock()
	state, err := a.Store.LoadPoweroffTimer()
	if err != nil {
		a.haPoweroffTimerMu.Unlock()
		log.Printf("HA poweroff timer: cannot read state: %v", err)
		return haPoweroffTimerWait
	}
	_, err = time.Parse(time.RFC3339, state.EndsAt)
	if state.EndsAt == "" || err != nil || a.haPoweroffTimerFiring {
		a.haPoweroffTimerMu.Unlock()
		return haPoweroffTimerWait
	}
	bootID, _ := a.currentHABootID()
	bootNow, clockErr := a.haBootClockAt(now)
	decision, reason := decideHAPoweroffTimer(state.BootID, bootID, time.Duration(state.BootClockEndNs), bootNow, clockErr == nil)
	switch decision {
	case haPoweroffTimerWait:
		a.haPoweroffTimerMu.Unlock()
	case haPoweroffTimerDiscard:
		err := a.Store.SavePoweroffTimer(store.PoweroffTimerState{})
		a.haPoweroffTimerMu.Unlock()
		if err != nil {
			log.Printf("HA poweroff timer: cannot clear stale timer: %v", err)
		} else {
			log.Printf("HA poweroff timer: discarded the timer because %s; not powering off", reason)
		}
	case haPoweroffTimerFire:
		a.haPoweroffTimerFiring = true
		a.haPoweroffTimerMu.Unlock()
		go a.fireHAPoweroffTimer(state.EndsAt, state.Revision)
	}
	return decision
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
