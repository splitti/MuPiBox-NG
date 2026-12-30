package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestNightPlace(t *testing.T) {
	a, db := externalMediaTestAPI(t)
	player, err := core.New(&library.Library{}, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	a.Player = player
	mux := http.NewServeMux()
	a.registerNightPlaceRoutes(mux)
	call := func(method, path, body string) (int, string) {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	if code, body := call("GET", "/api/admin/display/night-place", ""); code != 200 || !strings.Contains(body, `"place":null`) {
		t.Fatalf("no place yet: %d %s", code, body)
	}
	// A German postcode is found on the box itself.
	code, body := call("POST", "/api/admin/display/night-place/search", `{"place":" 10115 "}`)
	if code != 200 || !strings.Contains(body, `"latitude":52.5`) || !strings.Contains(body, "Berlin") || strings.Contains(body, `"sunset":""`) {
		t.Fatalf("postcode: %d %s", code, body)
	}
	for _, bad := range []string{`{"place":""}`, `{"place":"<b>"}`, `{`} {
		if code, _ := call("POST", "/api/admin/display/night-place/search", bad); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
	// The place needs a sign-in; the open box information must not have it.
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Display.NightPlace = &store.NightPlace{Name: "Musterstadt", Latitude: 51.2, Longitude: 7.3}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, body := call("GET", "/api/admin/display/night-place", ""); !strings.Contains(body, "Musterstadt") {
		t.Fatalf("saved place: %s", body)
	}
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/api/info", nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "Musterstadt") || strings.Contains(w.Body.String(), "night_place") {
		t.Fatalf("/api/info: %d, contains the place: %v", w.Code, strings.Contains(w.Body.String(), "night_place"))
	}
}
