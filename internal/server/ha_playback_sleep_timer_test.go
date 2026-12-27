package server

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestPlaybackSleepTimerStopsWithoutTouchingPower(t *testing.T) {
	b := newSleepBox(t, nil)
	if _, err := b.haSetPoweroffTimer(120, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := b.haSetPlaybackSleepTimer(20, time.Now(), false); err != nil {
		t.Fatal(err)
	}
	got := b.haPlaybackSleepTimerAt(time.Now())
	if !got.Available || !got.Active || got.RemainingS < 19*60 || b.parentalRuntimeSnapshot().SleepTimerAction != "" {
		t.Fatalf("%+v", got)
	}
	if err := b.haSetPlaybackSleepTimer(0, time.Now(), false); err != nil {
		t.Fatal(err)
	}
	if b.haPlaybackSleepTimerAt(time.Now()).Active {
		t.Fatal("still active")
	}
	if off, err := b.haPoweroffTimerStatusAt(time.Now()); err != nil || !off.Active {
		t.Fatalf("the power-off timer was cancelled without the power scope: %+v %v", off, err)
	}
}

func TestPlaybackSleepTimerCannotLiftALock(t *testing.T) {
	b := newSleepBox(t, nil)
	b.start(t, 1, sleepActionStop)
	past := time.Now().Add(-time.Minute).Format(time.RFC3339)
	b.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) {
		r.SleepTimerEndsAt, r.SleepTimerBoundTo, r.SleepTimerBootID, r.SleepTimerBootClockEndNs = past, past, "", 0
		r.SleepReleaseAt = ""
	})
	if !b.parentalStatusAt(time.Now()).Locked {
		t.Fatal("test setup: not locked")
	}
	for _, minutes := range []int{0, 30} {
		if err := b.haSetPlaybackSleepTimer(minutes, time.Now(), false); !errors.Is(err, errTouchSleepLocked) {
			t.Fatalf("%d minutes: %v", minutes, err)
		}
	}
	// Neither can the display, where starting needs no PIN.
	if err := b.changeParentalSleepTimer("sleep_timer", 30, nil, "", time.Now(), true); !errors.Is(err, errTouchSleepLocked) {
		t.Fatalf("display: %v", err)
	}
	if !b.parentalStatusAt(time.Now()).Locked {
		t.Fatal("the lock is gone")
	}
}

func TestPlaybackSleepTimerNeedsParentalControl(t *testing.T) {
	b := newSleepBox(t, func(s *store.BoxSettings) { s.ParentalControl.Enabled = false })
	if err := b.haSetPlaybackSleepTimer(10, time.Now(), false); !errors.Is(err, errParentalControlOff) {
		t.Fatal(err)
	}
	if b.haPlaybackSleepTimerAt(time.Now()).Available {
		t.Fatal("reported as available")
	}
}

func TestPlaybackSleepTimerRouteNeedsPairing(t *testing.T) {
	b := newSleepBox(t, nil)
	mux := http.NewServeMux()
	b.registerHAPlaybackSleepTimerRoute(mux)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/ha/v1/playback_sleep_timer", bytes.NewBufferString(`{"minutes":5}`))
	r.Header.Set("Content-Type", "application/json")
	mux.ServeHTTP(w, r)
	if w.Code == http.StatusOK || !strings.Contains(w.Body.String(), `"success":false`) || b.parentalRuntimeSnapshot().SleepTimerEndsAt != "" {
		t.Fatalf("unpaired: %d %s", w.Code, w.Body)
	}
}

func TestPlaybackSleepTimerDoesNotGetAroundThePIN(t *testing.T) {
	b := newSleepBox(t, nil)
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	b.start(t, 10, sleepActionPoweroff)
	for _, minutes := range []int{0, 720} {
		if err := b.haSetPlaybackSleepTimer(minutes, time.Now(), false); !errors.Is(err, errParentalScopeNeeded) {
			t.Fatalf("%d with control only: %v", minutes, err)
		}
	}
	if b.parentalRuntimeSnapshot().SleepTimerAction != sleepActionPoweroff {
		t.Fatal("the running timer changed")
	}
	if err := b.haSetPlaybackSleepTimer(0, time.Now(), true); err != nil {
		t.Fatal(err)
	}
	if err := b.haSetPlaybackSleepTimer(10, time.Now(), false); err != nil {
		t.Fatalf("starting a new one: %v", err)
	}
}
