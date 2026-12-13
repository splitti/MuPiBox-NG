package server

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestSeasonalEffectSettingsRoundtrip(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}))
	if err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db, Player: testPlayer(t)}).Handler()
	w := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	var cfg store.BoxSettings
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	if err = json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Display.EffectsMode != "off" || cfg.Display.EffectsIntensity != "low" {
		t.Fatal("not opt-in/subtle")
	}
	for _, mode := range []string{"auto", "snow", "snow-december", "confetti", "bubbles", "leaves", "fireflies", "fireworks", "halloween", "ghosts", "birthday", "off"} {
		for _, intensity := range []string{"low", "normal", "high"} {
			cfg.Display.EffectsMode = mode
			cfg.Display.EffectsIntensity = intensity
			raw, _ := json.Marshal(cfg)
			w = ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw))
			if w.Code != 200 {
				t.Fatalf("PUT %s/%s: %d %s", mode, intensity, w.Code, w.Body.String())
			}
			w = ttsRequest(t, handler, http.MethodGet, "/api/info", "")
			var info struct {
				Display store.DisplaySettings `json:"display"`
			}
			if err = json.Unmarshal(w.Body.Bytes(), &info); err != nil || w.Code != 200 {
				t.Fatalf("info: %v %d", err, w.Code)
			}
			if info.Display.EffectsMode != mode || info.Display.EffectsIntensity != intensity || info.Display.Brightness != 80 {
				t.Fatalf("info: %+v", info.Display)
			}
		}
	}
	for _, invalid := range [][2]string{{"snow,confetti", "low"}, {"snow", "extreme"}, {"unknown", "normal"}} {
		cfg.Display.EffectsMode = invalid[0]
		cfg.Display.EffectsIntensity = invalid[1]
		raw, _ := json.Marshal(cfg)
		if w = ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw)); w.Code != 400 {
			t.Fatalf("invalid settings accepted: %v (%d)", invalid, w.Code)
		}
	}
	stored, _, err := db.LoadBoxSettings()
	if err != nil || stored.Display.EffectsMode != "off" || stored.Display.EffectsIntensity != "high" {
		t.Fatalf("invalid update changed settings: %+v %v", stored.Display, err)
	}
}

func TestSeasonalEffectLegacyMigration(t *testing.T) {
	for old, want := range map[string]string{"": "off", "off": "off", "always": "snow", "december": "snow-december"} {
		cfg := store.NormalizeBoxSettings(store.BoxSettings{Display: store.DisplaySettings{SnowEffect: old}})
		if cfg.Display.EffectsMode != want || cfg.Display.EffectsIntensity != "low" {
			t.Fatalf("legacy %q: %+v", old, cfg.Display)
		}
	}
}

func TestSelectiveSeasonalEffects(t *testing.T) {
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Theme: "modern-dark", Display: store.DisplaySettings{Brightness: 80, EffectsMode: "auto", EffectsSeasons: []string{"ghosts", "newyear", "birthday"}, EffectsBirthdays: []string{"02-29", "12-25"}}})
	if err := store.ValidateBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	got, _, err := db.LoadBoxSettings()
	if err != nil || len(got.Display.EffectsSeasons) != 3 || len(got.Display.EffectsBirthdays) != 2 {
		t.Fatalf("roundtrip: %+v %v", got.Display, err)
	}
	cfg.Display.EffectsSeasons = []string{}
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	got, _, err = db.LoadBoxSettings()
	if err != nil || got.Display.EffectsSeasons == nil || len(got.Display.EffectsSeasons) != 0 {
		t.Fatal("empty selection lost")
	}
	for _, invalid := range []string{"02-30", "13-01", "1-01", "invalid"} {
		cfg.Display.EffectsBirthdays = []string{invalid}
		if err = store.ValidateBoxSettings(cfg); err == nil {
			t.Fatalf("accepted %s", invalid)
		}
	}
	cfg.Display.EffectsBirthdays = nil
	cfg.Display.EffectsSeasons = []string{"halloween", "ghosts"}
	if err = store.ValidateBoxSettings(cfg); err == nil {
		t.Fatal("accepted both Halloween variants")
	}
}

func TestPublicInfoHidesBirthdayCalendar(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	today := time.Now().Format("01-02")
	cfg := store.NormalizeBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Theme: "modern-dark", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80, EffectsMode: "auto", EffectsSeasons: []string{"birthday"}, EffectsBirthdays: []string{today}}})
	if err = db.SaveBoxSettings(cfg); err != nil {
		t.Fatal(err)
	}
	handler := (&API{Store: db, Player: testPlayer(t)}).Handler()
	w := ttsRequest(t, handler, http.MethodGet, "/api/info", "")
	var info struct {
		Display store.DisplaySettings `json:"display"`
		Today   string                `json:"effects_birthday_today"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &info); err != nil || w.Code != 200 || len(info.Display.EffectsBirthdays) != 0 || info.Today != today {
		t.Fatalf("info: %+v %v %d", info, err, w.Code)
	}
	w = ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	var stored store.BoxSettings
	if err = json.Unmarshal(w.Body.Bytes(), &stored); err != nil || w.Code != 200 || len(stored.Display.EffectsBirthdays) != 1 {
		t.Fatalf("admin birthday: %v %d", err, w.Code)
	}
}
