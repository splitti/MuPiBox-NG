package server

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/store"
	"mupibox/internal/wled"
)

func fakeWLED(t *testing.T, delay time.Duration) (string, func() []string) {
	t.Helper()
	old := wled.Allowed
	wled.Allowed = func(net.IP) bool { return true }
	var mu sync.Mutex
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/state" {
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			got = append(got, string(body))
			mu.Unlock()
			select {
			case <-time.After(delay):
			case <-r.Context().Done():
			}
			return
		}
		io.WriteString(w, `{"state":{"on":true},"info":{"brand":"WLED","name":"x","mac":"secretmac","ver":"1"}}`)
	}))
	t.Cleanup(func() { srv.Close(); wled.Allowed = old })
	return strings.TrimPrefix(srv.URL, "http://"), func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), got...) }
}

func wledTestAPI(t *testing.T, cfg store.WLEDConfig) *API {
	t.Helper()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = db.SaveWLED(cfg); err != nil {
		t.Fatal(err)
	}
	return &API{Store: db}
}

func TestWLEDBridgeOnlyShowsAllowedDevicesAndNoAddress(t *testing.T) {
	address, sent := fakeWLED(t, 0)
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{
		{ID: "shelf", Name: "Shelf", Address: address, Child: true},
		{ID: "parents", Name: "Parents", Address: address},
	}})
	call := func(method, payload string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		a.wledBridge(w, httptest.NewRequest("POST", "/", nil), method, json.RawMessage(payload))
		return w
	}
	list := call("wled.list", `{}`)
	if list.Code != 200 || !strings.Contains(list.Body.String(), "shelf") || strings.Contains(list.Body.String(), "parents") ||
		strings.Contains(list.Body.String(), address) || strings.Contains(list.Body.String(), "secretmac") {
		t.Fatal(list.Code, list.Body.String())
	}
	if code := call("wled.command", `{"id":"parents","on":true}`).Code; code != 404 {
		t.Fatal("hidden device controlled", code)
	}
	if code := call("wled.command", `{"id":"shelf","color":"red"}`).Code; code != 400 {
		t.Fatal(code)
	}
	if code := call("wled.command", `{"id":"shelf","color":"#ff0010"}`).Code; code != 200 {
		t.Fatal(code)
	}
	if code := call("wled.command", `{"id":"shelf","on":false}`).Code; code != 429 {
		t.Fatal("no rate limit", code)
	}
	if got := sent(); len(got) != 1 || got[0] != `{"seg":{"col":[[255,0,16]]}}` {
		t.Fatal(got)
	}
}

func TestWLEDRoutesNeedAdmin(t *testing.T) {
	a := wledTestAPI(t, store.WLEDConfig{})
	if _, err := a.Store.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	a.registerWLEDRoutes(mux)
	for _, route := range []string{"GET /api/admin/wled", "PUT /api/admin/wled", "POST /api/admin/wled/probe", "POST /api/admin/wled/discover", "POST /api/admin/wled/command"} {
		method, path, _ := strings.Cut(route, " ")
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader("{}")))
		if w.Code < 400 {
			t.Fatal(route, w.Code)
		}
	}
}

func TestWLEDHangingDeviceDoesNotHoldUpShutdown(t *testing.T) {
	address, sent := fakeWLED(t, 5*time.Second)
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: address,
		Events: map[string]wled.Action{wled.EventShutdown: {Type: "off"}}}}})
	stopping := wledSystemStopping
	wledSystemStopping = func() bool { return true }
	defer func() { wledSystemStopping = stopping }()
	useIntegration(t, a, "wled")
	a.StartWLED(context.Background())
	started := time.Now()
	a.Shutdown()
	if took := time.Since(started); took > 3*time.Second {
		t.Fatal("shutdown held up", took)
	}
	if got := sent(); len(got) != 1 || got[0] != `{"on":false}` {
		t.Fatal(got)
	}
}

func TestWLEDSettingsAreValidated(t *testing.T) {
	good := store.WLEDDevice{ID: "a", Name: "A", Address: "192.168.1.9"}
	c, err := validateWLED(store.WLEDConfig{Devices: []store.WLEDDevice{good}})
	if err != nil || c.Devices[0].Address != "192.168.1.9:80" {
		t.Fatal(c, err)
	}
	for _, bad := range []store.WLEDDevice{
		{ID: "a", Name: "A", Address: "8.8.8.8"},
		{ID: "a b", Name: "A", Address: "192.168.1.9"},
		{ID: "a", Name: " ", Address: "192.168.1.9"},
		{ID: "a", Name: "A", Address: "192.168.1.9", Events: map[string]wled.Action{"volume": {Type: "off"}}},
		{ID: "a", Name: "A", Address: "192.168.1.9", Events: map[string]wled.Action{wled.EventPlay: {Type: "preset"}}},
	} {
		if _, err = validateWLED(store.WLEDConfig{Devices: []store.WLEDDevice{bad}}); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

func TestWLEDSleepTimerEndIsNotACancel(t *testing.T) {
	now := time.Date(2026, 12, 24, 20, 0, 0, 0, time.UTC)
	running := ParentalControlStatus{SleepTimerEndsAt: now.Add(time.Minute).Format(time.RFC3339)}
	timer := &wledTimer{}
	if timer.ended(running, now) || timer.ended(ParentalControlStatus{}, now.Add(time.Second)) || timer.ended(ParentalControlStatus{QuietNow: true}, now.Add(2*time.Minute)) {
		t.Fatal("cancelled timer reported as ended")
	}
	timer.ended(running, now)
	if !timer.ended(ParentalControlStatus{QuietNow: true}, now.Add(2*time.Minute)) {
		t.Fatal("end missed")
	}
}

// The real loop: a start during quiet hours, a dead device beside a live one,
// a real sleep timer and no shutdown action on a mere service restart.
func TestWLEDLoop(t *testing.T) {
	address, sent := fakeWLED(t, 0)
	poll, stopping := wledPoll, wledSystemStopping
	wledPoll, wledSystemStopping = 20*time.Millisecond, func() bool { return false }
	defer func() { wledPoll, wledSystemStopping = poll, stopping }()
	events := map[string]wled.Action{
		wled.EventStart: {Type: "preset", Preset: 1}, wled.EventQuiet: {Type: "preset", Preset: 2},
		wled.EventShutdown: {Type: "off"},
	}
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{
		{ID: "live", Name: "Live", Address: address, Events: events},
		{ID: "dead", Name: "Dead", Address: "127.0.0.1:1", Events: events},
	}})
	if err := a.Store.SaveParentalRuntime(store.ParentalRuntimeState{QuietNow: true}); err != nil {
		t.Fatal(err)
	}
	useIntegration(t, a, "wled")
	a.StartWLED(context.Background())
	waitFor(t, "start and quiet", 3*time.Second, func() bool { return len(sent()) >= 2 })
	time.Sleep(200 * time.Millisecond)
	a.Shutdown()
	got := strings.Join(sent(), " ")
	if got != `{"on":true,"ps":1} {"on":true,"ps":2}` {
		t.Fatal(got)
	}
}

func TestWLEDRealSleepTimer(t *testing.T) {
	for _, parental := range []bool{false, true} {
		a := wledTestAPI(t, store.WLEDConfig{})
		control := store.ParentalControlSettings{}
		if parental {
			control = store.ParentalControlSettings{Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59"}
		}
		a.Store = parentalTestSettings(t, control)
		now := time.Now()
		if err := a.changeParentalSleepTimer("sleep_timer", 1, nil, "", now, false); err != nil {
			t.Fatal(err)
		}
		timer := &wledTimer{}
		if a.wledSituation(timer, now).TimerEnded {
			t.Fatal("ended at once")
		}
		if !a.wledSituation(timer, now.Add(2*time.Minute)).TimerEnded {
			t.Fatal("end of a real timer missed, parental control:", parental, a.parentalStatusAt(now.Add(2*time.Minute)))
		}
	}
}

func TestWLEDRecoversWhenPowerOffFails(t *testing.T) {
	address, sent := fakeWLED(t, 0)
	poll := wledPoll
	wledPoll = 20 * time.Millisecond
	defer func() { wledPoll = poll }()
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: address,
		Events: map[string]wled.Action{wled.EventShutdown: {Type: "off"}}}}})
	useIntegration(t, a, "wled")
	a.StartWLED(context.Background())
	for range 2 {
		a.wledPoweroff()
		a.wledPowerFailed()
	}
	if got := sent(); len(got) != 2 {
		t.Fatal("the second power off stayed silent", got)
	}
	a.wled.mu.Lock()
	running := a.wled.cancel != nil
	a.wled.mu.Unlock()
	if !running {
		t.Fatal("events stopped for good")
	}
	a.restartWLED(false)
	a.Shutdown()
}

// A device that was not reachable at first gets the latest event later.
func TestWLEDRepeatsTheLatestEvent(t *testing.T) {
	old := wled.Allowed
	wled.Allowed = func(net.IP) bool { return true }
	defer func() { wled.Allowed = old }()
	poll := wledPoll
	wledPoll = 20 * time.Millisecond
	defer func() { wledPoll = poll }()
	var mu sync.Mutex
	var got []string
	// The first two requests fail, however long the setup takes: the start
	// event and the first try of the quiet one.
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		if asked++; asked <= 2 {
			mu.Unlock()
			w.WriteHeader(503)
			return
		}
		got = append(got, string(body))
		mu.Unlock()
	}))
	defer srv.Close()
	a := wledTestAPI(t, store.WLEDConfig{Devices: []store.WLEDDevice{{ID: "a", Name: "A", Address: strings.TrimPrefix(srv.URL, "http://"),
		Events: map[string]wled.Action{wled.EventStart: {Type: "preset", Preset: 1}, wled.EventQuiet: {Type: "preset", Preset: 2}}}}})
	if err := a.Store.SaveParentalRuntime(store.ParentalRuntimeState{QuietNow: true}); err != nil {
		t.Fatal(err)
	}
	useIntegration(t, a, "wled")
	a.StartWLED(context.Background())
	waitFor(t, "repeated event", 3*time.Second, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) > 0 })
	a.Shutdown()
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 1 || got[0] != `{"on":true,"ps":2}` {
		t.Fatal(got)
	}
}
