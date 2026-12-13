package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"mupibox/internal/store"
)

func TestPlayerModeRoundTripsThroughInfoAndAdminSettings(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	initial := store.NormalizeBoxSettings(store.BoxSettings{
		Language:      "de",
		AdminLanguage: "de",
		Audio:         store.AudioSettings{StartupVolume: 20, MaxVolume: 60},
		Display:       store.DisplaySettings{Brightness: 80},
		Theme:         "modern-dark",
	})
	if _, err = db.EnsureBoxSettings(initial); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db, Player: testPlayer(t)}
	handler := api.Handler()

	infoW := ttsRequest(t, handler, http.MethodGet, "/api/info", "")
	if infoW.Code != http.StatusOK {
		t.Fatalf("GET /api/info status=%d body=%s", infoW.Code, infoW.Body.String())
	}
	var info struct {
		Player store.PlayerSettings `json:"player"`
	}
	if err = json.Unmarshal(infoW.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if info.Player.Mode != "dedicated" || info.Player.SeekStepSeconds != 10 || info.Player.SeekButtons != "on" || info.Player.VisualizerStyle != "off" || info.Player.VisualizerIntensity != "normal" || info.Player.VisualizerPlacement != "cover" {
		t.Fatalf("normalized /api/info player=%+v", info.Player)
	}

	getW := ttsRequest(t, handler, http.MethodGet, "/api/admin/settings", "")
	if getW.Code != http.StatusOK {
		t.Fatalf("GET settings status=%d body=%s", getW.Code, getW.Body.String())
	}
	var settings store.BoxSettings
	if err = json.Unmarshal(getW.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	settings.Player.Mode = "persistent"
	settings.Player.MiniPlayerSize = "slim"
	settings.Player.SeekButtons = "off"
	settings.Player.SeekStepSeconds = 15
	settings.Player.VisualizerStyle = "wave"
	settings.Player.VisualizerIntensity = "lively"
	settings.Player.VisualizerPlacement = "full"
	raw, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	putW := ttsRequest(t, handler, http.MethodPut, "/api/admin/settings", string(raw))
	if putW.Code != http.StatusOK {
		t.Fatalf("PUT settings status=%d body=%s", putW.Code, putW.Body.String())
	}

	stored, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("LoadBoxSettings ok=%v err=%v", ok, err)
	}
	if stored.Player.Mode != "persistent" || stored.Player.SeekStepSeconds != 15 || stored.Player.SeekButtons != "off" || stored.Player.VisualizerStyle != "wave" || stored.Player.VisualizerIntensity != "lively" || stored.Player.VisualizerPlacement != "full" {
		t.Fatalf("stored player=%+v", stored.Player)
	}
}
