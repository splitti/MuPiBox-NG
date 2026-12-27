package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/timers"
)

func alarmBox(t *testing.T) (*sleepBox, *bool) {
	t.Helper()
	box := newSleepBox(t, nil)
	synced := true
	box.alarms.location = func() *time.Location { return time.UTC }
	box.alarms.clockSynced = func() bool { return synced }
	return box, &synced
}

var sevenOClock = time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)

func TestAlarmRingsAndSurvivesRestart(t *testing.T) {
	box, _ := alarmBox(t)
	if err := box.replaceAlarms([]timers.Alarm{{ID: "school", Time: "07:00", Enabled: true}}, sevenOClock.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := box.stepAlarms(sevenOClock.Add(-time.Second)); got != "" {
		t.Fatalf("early: %q", got)
	}
	if got := box.stepAlarms(sevenOClock); got != "school" {
		t.Fatalf("ringing %q", got)
	}
	stored, err := box.Store.LoadAlarms()
	if err != nil || stored[0].Enabled {
		t.Fatalf("one-time alarm not used up: %+v %v", stored, err)
	}
	box.alarms.loaded = false // the backend restarts
	if got := box.stepAlarms(sevenOClock.Add(time.Minute)); got != "school" {
		t.Fatalf("after restart: %q", got)
	}
}

func TestAlarmWaitsForASetClock(t *testing.T) {
	box, synced := alarmBox(t)
	*synced = false
	if err := box.replaceAlarms([]timers.Alarm{{ID: "a", Time: "07:00", Enabled: true}}, sevenOClock.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := box.stepAlarms(sevenOClock); got != "" {
		t.Fatalf("rang on an unset clock: %q", got)
	}
	view, err := box.alarmViewAt(sevenOClock)
	if err != nil || view.ClockTrusted {
		t.Fatalf("%+v %v", view, err)
	}
	*synced = true
	if got := box.stepAlarms(sevenOClock.Add(time.Minute)); got != "a" {
		t.Fatalf("after the clock was set: %q", got)
	}
	*synced = false // the time service stopped again
	if got := box.stepAlarms(sevenOClock.Add(2 * time.Minute)); got != "a" {
		t.Fatalf("trust must hold until restart: %q", got)
	}
}

func TestChangedAlarmIsArmedAgain(t *testing.T) {
	box, _ := alarmBox(t)
	alarm := timers.Alarm{ID: "a", Time: "07:00", Days: []string{"thu"}, Enabled: true}
	armed := sevenOClock.Add(-48 * time.Hour)
	if err := box.replaceAlarms([]timers.Alarm{alarm}, armed); err != nil {
		t.Fatal(err)
	}
	alarm.Label = "School"
	if err := box.replaceAlarms([]timers.Alarm{alarm}, sevenOClock.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if stored, _ := box.Store.LoadAlarms(); !stored[0].ArmedAt.Equal(armed) {
		t.Fatal("renaming armed the alarm again")
	}
	alarm.Time = "07:01"
	if err := box.replaceAlarms([]timers.Alarm{alarm}, sevenOClock.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := box.stepAlarms(sevenOClock.Add(2 * time.Minute)); got != "" {
		t.Fatalf("rang for a time before it was entered: %q", got)
	}
}

func TestAlarmRoutesNeedParents(t *testing.T) {
	box, _ := alarmBox(t)
	mux := http.NewServeMux()
	box.registerAlarmRoutes(mux)
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		r := httptest.NewRequest(method, "http://127.0.0.1:8090/api/admin/alarms", strings.NewReader(`{"alarms":[]}`))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s without parent rights: %d %v", method, w.Code, body)
		}
	}
}

func TestSetClockIsRememberedForTheBoot(t *testing.T) {
	box, synced := alarmBox(t)
	box.stepAlarms(sevenOClock.Add(-2 * time.Hour)) // synced, no alarm yet
	*synced = false                                 // the time service ends
	restart := func() {
		box.alarms.loaded, box.alarms.trusted = false, false
	}
	restart()
	view, err := box.alarmViewAt(sevenOClock)
	if err != nil || !view.ClockTrusted {
		t.Fatalf("same boot: %+v %v", view, err)
	}
	box.haBootID = bootedAs("boot-b")
	restart()
	if view, err = box.alarmViewAt(sevenOClock); err != nil || view.ClockTrusted {
		t.Fatalf("new boot: %+v %v", view, err)
	}
}

func TestAlarmIsInTheCommonViewAndReachableThroughTheHandler(t *testing.T) {
	box, _ := alarmBox(t)
	hash, err := hashAdminPassword("a-long-admin-password-42")
	if err != nil {
		t.Fatal(err)
	}
	if err := box.Store.SaveAdminPasswordHash(hash); err != nil {
		t.Fatal(err)
	}
	if err := box.replaceAlarms([]timers.Alarm{{ID: "a", Time: time.Now().UTC().Add(time.Hour).Format("15:04"), Enabled: true}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	handler := box.Handler()
	call := func(method, path string) (int, string) {
		r := httptest.NewRequest(method, "http://127.0.0.1:8090"+path, strings.NewReader("{}"))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	if code, body := call(http.MethodGet, "/api/timers"); code != 200 || !strings.Contains(body, `"kind":"alarm"`) || !strings.Contains(body, `"scheduled"`) {
		t.Fatalf("timers: %d %s", code, body)
	}
	for _, path := range []string{"/api/alarms/stop", "/api/alarms/snooze"} {
		if code, body := call(http.MethodPost, path); code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
	}
}

func TestAlarmsOnTheDisplayNeedTheParentsAndThePIN(t *testing.T) {
	box, _ := alarmBox(t)
	handler := box.Handler()
	local := func(method, body string) int {
		r := httptest.NewRequest(method, "http://127.0.0.1:8090/api/alarms", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:5000"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}
	put := func(pin string) string {
		return `{"pin":"` + pin + `","alarms":[{"id":"a","time":"07:00","enabled":true}]}`
	}
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := box.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	if local(http.MethodGet, "") != 403 || local(http.MethodPut, put("1234")) != 403 {
		t.Fatal("open although parents did not allow it")
	}
	if err := box.setAlarmTouch(true); err != nil {
		t.Fatal(err)
	}
	for _, pin := range []string{"", "0000"} {
		if code := local(http.MethodPut, put(pin)); code != 403 {
			t.Fatalf("pin %q: %d", pin, code)
		}
	}
	if view, _ := box.alarmViewAt(time.Now()); len(view.Alarms) != 0 {
		t.Fatal("stored without the PIN")
	}
	if local(http.MethodGet, "") != 200 || local(http.MethodPut, put("1234")) != 200 {
		t.Fatal("refused with the PIN")
	}
	for range 5 {
		local(http.MethodPut, put("0000"))
	}
	if code := local(http.MethodPut, put("1234")); code != 429 {
		t.Fatalf("no cooldown: %d", code)
	}
	if err := box.Store.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if local(http.MethodGet, "") != 403 {
		t.Fatal("open without any PIN")
	}
}
