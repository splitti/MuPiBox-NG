package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestTouchSleepTimerAuthorizationAndPersistence(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()
	post := func(addr, host, origin, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/parental-control/touch-sleep", strings.NewReader(body))
		r.RemoteAddr = addr
		r.Header.Set("Content-Type", "application/json")
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	local := func(body string) *httptest.ResponseRecorder {
		return post("127.0.0.1:1234", "127.0.0.1:8090", "", body)
	}
	for _, w := range []*httptest.ResponseRecorder{
		post("192.0.2.10:1234", "127.0.0.1:8090", "", "{\"minutes\":30,\"pin\":\"1234\"}"),
		post("127.0.0.1:1234", "box.example", "", "{\"minutes\":30,\"pin\":\"1234\"}"),
		post("127.0.0.1:1234", "127.0.0.1:8090", "http://localhost", "{\"minutes\":30,\"pin\":\"1234\"}"),
	} {
		if w.Code != 403 {
			t.Fatalf("untrusted request: %d %s", w.Code, w.Body)
		}
	}
	if w := local("{\"minutes\":30,\"pin\":\"1234\"}"); w.Code != 200 || strings.Contains(w.Body.String(), hash) {
		t.Fatalf("start: %d %s", w.Code, w.Body)
	}
	persisted, err := db.LoadParentalRuntime()
	if err != nil || persisted.SleepTimerEndsAt == "" {
		t.Fatal("not persisted", err)
	}
	for i := 0; i < 5; i++ {
		if w := local("{\"minutes\":0,\"pin\":\"9999\"}"); w.Code != 403 {
			t.Fatalf("bad pin: %d", w.Code)
		}
	}
	if w := local("{\"minutes\":0,\"pin\":\"1234\"}"); w.Code != 429 {
		t.Fatalf("cooldown: %d", w.Code)
	}
	if got := api.parentalRuntimeSnapshot(); got.SleepTimerEndsAt != persisted.SleepTimerEndsAt {
		t.Fatal("unauthorized mutation")
	}
	api.touchSleepBlockedUntil = time.Now().Add(-time.Second)
	if w := local("{\"minutes\":0,\"pin\":\"1234\"}"); w.Code != 200 {
		t.Fatalf("cancel: %d %s", w.Code, w.Body)
	}
	if got, err := db.LoadParentalRuntime(); err != nil || got.SleepTimerEndsAt != "" {
		t.Fatal("cancel not persisted", err)
	}
	api.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	if w := local("{\"minutes\":30,\"pin\":\"1234\"}"); w.Code != 409 {
		t.Fatalf("lock bypass: %d %s", w.Code, w.Body)
	}
}

func TestTouchSleepTimerDisabledAndOptionalPIN(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	api := &API{Store: db}
	h := api.Handler()
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8090/api/parental-control/touch-sleep", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := post(`{"minutes":30}`); w.Code != 403 {
		t.Fatalf("disabled: %d", w.Code)
	}
	if err := db.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if w := post(`{"minutes":721}`); w.Code != 400 {
		t.Fatalf("range: %d", w.Code)
	}
	if w := post(`{"minutes":30}`); w.Code != 200 {
		t.Fatalf("no PIN: %d %s", w.Code, w.Body)
	}
}

func TestTouchPINCheck(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	h := (&API{Store: db}).Handler()
	post := func(body, host string) int {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/api/parental-control/touch-pin", strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:1234"
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	api := &API{Store: db}
	if code := post(`{"pin":""}`, "127.0.0.1:8090"); code != 409 || api.parentalStatusAt(time.Now()).TouchPINSet {
		t.Fatal("without a PIN nothing may be released", code)
	}
	hash, err := hashAdminPassword("sleep-pin:1234")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveTouchSleepConfig(store.TouchSleepConfig{Enabled: true, PINHash: hash}); err != nil {
		t.Fatal(err)
	}
	// No timer runs here: starting one is free, switching off still is not.
	if status := api.parentalStatusAt(time.Now()); !status.TouchPINSet || status.TouchSleepPINRequired {
		t.Fatal("PIN state without a timer", status.TouchPINSet, status.TouchSleepPINRequired)
	}
	if code := post(`{"pin":"1234"}`, "127.0.0.1:8090"); code != 200 {
		t.Fatal("right PIN", code)
	}
	if code := post(`{"pin":"1234"}`, "box.local"); code != 403 {
		t.Fatal("from outside", code)
	}
	for i := 0; i < 5; i++ {
		if code := post(`{"pin":"0000"}`, "127.0.0.1:8090"); code != 403 {
			t.Fatal("wrong PIN", code)
		}
	}
	if code := post(`{"pin":"1234"}`, "127.0.0.1:8090"); code != 429 {
		t.Fatal("no pause after five guesses", code)
	}
}
