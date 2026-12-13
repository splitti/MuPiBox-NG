package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestKnisterschutzSettingSavedAndValidated(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	for _, tc := range []struct {
		payload string
		status  int
		mode    string
		allowed bool
	}{
		{`{"mode":"auto","disable_on_battery":true}`, 200, "auto", false},
		{`{"mode":"always","disable_on_battery":false}`, 200, "always", true},
		{`{"mode":"garbage","disable_on_battery":false}`, 400, "always", true},
		{`{"mode":"off","disable_on_battery":true}`, 200, "off", false},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/knisterschutz", strings.NewReader(tc.payload))
		req.Header.Set("Content-Type", "application/json")
		api.Handler().ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("payload=%s status=%d body=%s", tc.payload, rec.Code, rec.Body.String())
		}
		saved, ok, err := db.LoadBoxSettings()
		if err != nil || !ok || saved.Audio.KnisterschutzMode != tc.mode ||
			saved.Audio.KnisterschutzAllowBattery != tc.allowed {
			t.Fatalf("payload=%s saved=%#v ok=%t err=%v", tc.payload, saved.Audio, ok, err)
		}
	}
}
