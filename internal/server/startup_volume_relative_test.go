package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestAdminRelativeStartupVolumePersistsAndChangesWithMax(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	})
	if err = db.SaveBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	player, err := core.NewWithInitialVolume(&library.Library{}, &audio.Simulated{}, 60, 30)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	api := &API{Player: player, Store: db, Library: &library.Library{}}
	handler := api.Handler()
	put := func(cfg store.BoxSettings) map[string]any {
		payload, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(string(payload)))
		req.Header.Set("Content-Type", "application/json")
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != 200 {
			t.Fatalf("settings rejected %d: %s", res.Code, res.Body.String())
		}
		var reply map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
	v, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	v.Audio.MaxVolume = 50
	v.Audio.StartupVolumeRelative = true
	v.Audio.StartupVolumePercent = 50
	reply := put(v)
	saved, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Audio.StartupVolume != 25 || saved.Audio.StartupVolumePercent != 50 || !saved.Audio.StartupVolumeRelative {
		t.Fatalf("unexpected startup policy %#v", saved.Audio)
	}
	if player.Status().MaxVolume != 50 {
		t.Fatalf("live maximum not applied: %+v", player.Status())
	}
	wanted := false
	if list, ok := reply["restart_required"].([]any); ok {
		for _, key := range list {
			if key == "audio.startup_volume" {
				wanted = true
			}
		}
	}
	if !wanted {
		t.Fatalf("missing next-start hint for changed startup: %+v", reply)
	}
	v = saved
	v.Audio.MaxVolume = 40
	put(v)
	saved, _, err = db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Audio.StartupVolume != 20 || saved.Audio.StartupVolumePercent != 50 ||
		player.Status().MaxVolume != 40 {
		t.Fatalf("relative level not preserved after lowering max: %#v player=%+v", saved.Audio, player.Status())
	}
}
