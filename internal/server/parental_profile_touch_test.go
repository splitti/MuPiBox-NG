package server

import (
	"context"
	"encoding/json"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTouchProfileSelectionPermissionsAndPIN(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	for _, id := range []string{"one", "two"} {
		if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: id, Name: id}); e != nil {
			t.Fatal(e)
		}
	}
	mux := http.NewServeMux()
	a.registerParentProfileRoutes(mux)
	call := func(id, pin, remote, origin string) int {
		body, _ := json.Marshal(map[string]string{"id": id, "pin": pin})
		req := httptest.NewRequest("POST", "http://127.0.0.1:8090/api/parental-control/touch-profile", strings.NewReader(string(body)))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if code := call("one", "", "127.0.0.1:1234", ""); code != 409 {
		t.Fatal("enabled by default", code)
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "touch_mode", TouchMode: "tap"}); e != nil {
		t.Fatal(e)
	}
	// Synthetic test PIN; no live credentials or real user data.
	pin := "2468"
	if _, e := a.changeParentProfile(parentProfileInput{Action: "pin", ID: "two", PIN: &pin}); e != nil {
		t.Fatal(e)
	}
	if code := call("one", "", "192.168.1.5:1234", ""); code != 403 {
		t.Fatal("network switch allowed", code)
	}
	if code := call("one", "", "127.0.0.1:1234", "null"); code != 403 {
		t.Fatal("browser switch allowed", code)
	}
	if code := call("one", "", "127.0.0.1:1234", ""); code != 200 {
		t.Fatal("local switch failed", code)
	}
	for i := 0; i < 5; i++ {
		if code := call("two", "0000", "127.0.0.1:1234", ""); code != 403 {
			t.Fatal("wrong PIN allowed", code)
		}
	}
	if code := call("two", pin, "127.0.0.1:1234", ""); code != 429 {
		t.Fatal("cooldown ignored", code)
	}
	a.parentalRuntimeMu.Lock()
	a.profilePINBlockedUntil = time.Now().Add(-time.Second)
	a.parentalRuntimeMu.Unlock()
	if code := call("two", pin, "127.0.0.1:1234", ""); code != 200 {
		t.Fatal("correct PIN failed", code)
	}
	fresh := &API{Store: db}
	r := fresh.parentalRuntimeSnapshot()
	if r.ActiveProfile != "two" || r.Profiles["two"].PINHash == "" || strings.Contains(r.Profiles["two"].PINHash, pin) {
		t.Fatal("profile state or hash invalid")
	}
	raw, _ := json.Marshal(profileList(r))
	if strings.Contains(string(raw), "pin_hash") || strings.Contains(string(raw), r.Profiles["two"].PINHash) {
		t.Fatal("PIN hash exposed")
	}
	status, _ := a.executeSmartHomeAction(context.Background(), "profile_change", []byte(`{"action":"touch_mode","touch_mode":"off"}`), telegramSettings{Parental: true}.allows)
	if status != 403 {
		t.Fatal("remote mode change allowed", status)
	}
}
func TestProfileSelectionPausesCurrentPlayback(t *testing.T) {
	a, folder := localTestAPI(t)
	a.Store = parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: "one", Name: "one"}); e != nil {
		t.Fatal(e)
	}
	if e := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder}); e != nil {
		t.Fatal(e)
	}
	if _, e := a.selectProfileRequest(context.Background(), parentProfileInput{Action: "select", ID: "one"}, nil); e != nil {
		t.Fatal(e)
	}
	if a.Player.Status().State != "stopped" || len(a.Player.Status().Queue) != 0 {
		t.Fatal("previous profile playback not cleared")
	}
}
