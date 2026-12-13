package server

import (
	"context"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParentalPhotoBudgetEnforcement(t *testing.T) {
	now := time.Now()
	day := parentalDayKey(now)
	weekday := parentalWeekdayKey(now)
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, DailyLimitsEnabled: true, DailyLimitsMinutes: map[string]int{weekday: 1}})
	a := &API{Store: db}
	n := 1
	change := func(in photoChange) {
		t.Helper()
		if e := a.changePhotoBudget(in, now); e != nil {
			t.Fatal(e)
		}
	}
	change(photoChange{Action: "limit", ID: "box", Weekday: weekday, Minutes: &n})
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.ListeningSeconds[day] = 60; r.Photos.Seconds[day] = 58 })
	if s := a.photoStatusAt(now); !s.Allowed || s.Remaining != 2 {
		t.Fatalf("independent photo budget: %+v", s)
	}
	a.recordPhotoActivity(true, now)
	if s := a.recordPhotoActivity(true, now.Add(2*time.Second)); s.Allowed || s.Reason != "photo_daily_limit" {
		t.Fatalf("limit not enforced: %+v", s)
	}
	a.recordPhotoActivity(false, now.Add(4*time.Second))
	if got := a.parentalRuntimeSnapshot().Photos.Seconds[day]; got != 60 {
		t.Fatal(got)
	}
	change(photoChange{Action: "free", ID: "box"})
	if s := a.photoStatusAt(now); !s.Allowed || s.Limited {
		t.Fatal(s)
	}
	if s := (&API{Store: db}).photoStatusAt(now); !s.Allowed || !s.Free {
		t.Fatal("not persisted", s)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = true })
	if s := a.photoStatusAt(now); s.Allowed || s.Reason != "quiet_now" {
		t.Fatal("free bypassed quiet", s)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.QuietNow = false })
	if _, e := a.changeParentProfile(parentProfileInput{Action: "upsert", ID: "one", Name: "Kind 1"}); e != nil {
		t.Fatal(e)
	}
	if _, e := a.changeParentProfile(parentProfileInput{Action: "select", ID: "one"}); e != nil {
		t.Fatal(e)
	}
	change(photoChange{Action: "limit", ID: "one", Weekday: weekday, Minutes: &n})
	a.recordPhotoActivity(true, now.Add(5*time.Second))
	a.recordPhotoActivity(true, now.Add(7*time.Second))
	a.recordPhotoActivity(false, now.Add(8*time.Second))
	r := a.parentalRuntimeSnapshot()
	if r.Profiles["one"].Photos.Seconds[day] != 3 || r.Photos.Seconds[day] != 63 {
		t.Fatal("profile accounting", r.Photos, r.Profiles["one"].Photos)
	}
	a.recordPhotoActivity(true, now.Add(10*time.Second))
	a.recordPhotoActivity(false, now.Add(30*time.Second))
	if a.parentalRuntimeSnapshot().Photos.Seconds[day] != 63 {
		t.Fatal("counted missing heartbeat")
	}
	change(photoChange{Action: "reset", ID: "one"})
	r = a.parentalRuntimeSnapshot()
	if r.Profiles["one"].Photos.Seconds[day] != 0 || r.Photos.Seconds[day] != 63 {
		t.Fatal("profile reset affected global budget")
	}
}
func TestParentalPhotoBudgetAccess(t *testing.T) {
	now := time.Now()
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true})
	a := &API{Store: db}
	mux := http.NewServeMux()
	a.registerPhotoBudgetRoutes(mux)
	a.registerAppSmartHomeRoutes(mux)
	call := func(path, body, remote, origin string) int {
		req := httptest.NewRequest("POST", "http://127.0.0.1:8090"+path, strings.NewReader(body))
		req.RemoteAddr = remote
		req.Header.Set("Content-Type", "application/json")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if code := call("/api/parental-control/photo-activity", `{"active":true}`, "192.168.1.5:12345", ""); code != 403 {
		t.Fatal(code)
	}
	if code := call("/api/parental-control/photo-activity", `{"active":true}`, "127.0.0.1:12345", "null"); code != 403 {
		t.Fatal(code)
	}
	if code := call("/api/parental-control/photo-activity", `{}`, "127.0.0.1:12345", ""); code != 400 {
		t.Fatal(code)
	}
	if code := call("/api/admin/parental/photos", `{"action":"free"}`, "127.0.0.1:12345", ""); code != 401 {
		t.Fatal(code)
	}
	if code := call("/api/parental-control/photo-activity", `{"active":true}`, "127.0.0.1:12345", ""); code != 200 {
		t.Fatal(code)
	}
	code, _ := a.executeSmartHomeAction(context.Background(), "photo_settings", []byte(`{"action":"mode","independent":true}`), mqttSettings{Control: true}.allows)
	if code != 403 {
		t.Fatal(code)
	}
	code, _ = a.executeSmartHomeAction(context.Background(), "photo_change", []byte(`{"action":"mode","independent":true}`), mqttSettings{Parental: true}.allows)
	if code != 400 {
		t.Fatal(code)
	}
	n := 1
	if e := a.changePhotoBudget(photoChange{Action: "limit", Weekday: parentalWeekdayKey(now), Minutes: &n}, now); e != nil {
		t.Fatal(e)
	}
	a.mutateParentalRuntime(true, func(r *store.ParentalRuntimeState) { r.Photos.Seconds[parentalDayKey(now)] = 60 })
	if code := call("/api/parental-control/photo-activity", `{"active":true}`, "127.0.0.1:12345", ""); code != 403 {
		t.Fatal(code)
	}
	r := httptest.NewRequest("GET", "/api/gallery/albums", nil)
	w := httptest.NewRecorder()
	if a.parentalRequestAllowed(w, r) || w.Code != 403 {
		t.Fatal("gallery readable after quota expiry", w.Code)
	}
}
