package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/store"
)

func TestSnowEffectSettingsRoundtrip(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"}))
	if err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db, Player: testPlayer(t)}).Handler()
	var cfg store.BoxSettings
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	if w.Code != 200 {
		t.Fatalf("GET: %d", w.Code)
	}
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Display.SnowEffect != "off" {
		t.Fatal("snow must be opt-in")
	}
	for _, mode := range []string{"december", "always", "off", "invalid"} {
		cfg.Display.SnowEffect = mode
		body, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		w := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(body))
		if mode == "invalid" {
			if w.Code != 400 {
				t.Fatalf("invalid mode accepted: %d", w.Code)
			}
			continue
		}
		if w.Code != 200 {
			t.Fatalf("PUT: %d %s", w.Code, w.Body.String())
		}
		stored, _, err := db.LoadBoxSettings()
		if err != nil || stored.Display.SnowEffect != mode {
			t.Fatalf("saved mode: %s (%v)", stored.Display.SnowEffect, err)
		}
		w = ttsRequest(t, handler, http.MethodGet, "/api/info", "")
		var info struct {
			Display store.DisplaySettings `json:"display"`
		}
		if w.Code != 200 {
			t.Fatalf("info: %d", w.Code)
		}
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		if info.Display.SnowEffect != mode {
			t.Fatalf("info mode: %s", info.Display.SnowEffect)
		}
	}
}
