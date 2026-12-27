package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/timers"
)

func TestTimerViewListsRunningTimersInOrder(t *testing.T) {
	box := newSleepBox(t, func(s *store.BoxSettings) {
		s.ParentalControl.DailyLimitsEnabled = true
		s.ParentalControl.DailyLimitsMinutes = map[string]int{parentalWeekdayKey(time.Now()): 60}
	})
	if err := box.pluginTimers.initialize(box.Store); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, key := range []pluginTimerKey{{AppID: "community.timer", Profile: "", Slot: 1}, {AppID: "community.timer", Profile: "other", Slot: 1}} {
		if err := box.pluginTimers.set(key, "1", time.Minute, now); err != nil {
			t.Fatal(err)
		}
	}
	box.start(t, 30, sleepActionPoweroff)

	kinds := func(list []timers.Timer) (out string) {
		for _, entry := range list {
			out += string(entry.Kind) + " "
		}
		return out
	}
	own := ""
	if got, want := kinds(box.timerView(now, &own)), "media_time poweroff sleep app "; got != want {
		t.Fatalf("display: %q, want %q", got, want)
	}
	if got, want := kinds(box.timerView(now, nil)), "media_time poweroff sleep app app "; got != want {
		t.Fatalf("parents: %q, want %q", got, want)
	}
	for _, entry := range box.timerView(now, nil) {
		if entry.RemainingSeconds <= 0 {
			t.Fatalf("%s without time left", entry.Kind)
		}
		if entry.Kind == timers.Sleep && (entry.Action != sleepActionPoweroff || !entry.Cancellable) {
			t.Fatalf("sleep entry %+v", entry)
		}
	}
}

func TestTimerRouteNeedsLocalDisplayOrParent(t *testing.T) {
	box := newSleepBox(t, nil)
	mux := http.NewServeMux()
	box.registerTimerRoutes(mux)
	call := func(remoteAddr, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8090/api/timers", nil)
		r.RemoteAddr = remoteAddr
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := call("127.0.0.1:5000", "")
	var body struct {
		Timers []timers.Timer `json:"timers"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Timers == nil {
		t.Fatalf("display: %d %s", w.Code, w.Body.String())
	}
	if w := call("192.0.2.7:5000", ""); w.Code != http.StatusForbidden {
		t.Fatalf("network client: %d", w.Code)
	}
	if w := call("127.0.0.1:5000", "http://evil.example"); w.Code != http.StatusForbidden {
		t.Fatalf("browser origin: %d", w.Code)
	}
}
