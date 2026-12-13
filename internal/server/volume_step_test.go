package server

import (
	"context"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// Changes to audio settings take effect on all transport controls without reboot.
func TestVolumeStepFollowsSavedAudioPolicy(t *testing.T) {
	a, _ := localTestAPI(t)
	db, err := store.Open(filepath.Join(t.TempDir(), "volume.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defaults := store.BoxSettings{
		Language: "de", AdminLanguage: "en",
		Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Theme: "modern-dark", Display: store.DisplaySettings{Brightness: 100}, SmartHome: store.SmartHomeSettings{HomeAssistantDiscovery: "disabled"},
		TTS: store.TTSSettings{Language: "de"},
	}
	settings, err := db.EnsureBoxSettings(defaults)
	if err != nil {
		t.Fatal(err)
	}
	a.Store = db
	for _, tc := range []struct{ percent, step int }{{5, 3}, {10, 6}, {2, 1}, {1, 1}} {
		settings.Audio.VolumeStepPercent = tc.percent
		if err := db.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		if got := a.transportVolumeStep(); got != tc.step {
			t.Fatalf("step for %d%% of 60: got %d want %d", tc.percent, got, tc.step)
		}
		before := a.Player.Status().Volume
		if err := a.ExecuteTransport(context.Background(), CommandVolumeUp); err != nil {
			t.Fatal(err)
		}
		if got := a.Player.Status().Volume; got != before+tc.step {
			t.Fatalf("step for %d%%: %d -> %d, want +%d", tc.percent, before, got, tc.step)
		}
		if err := a.ExecuteTransport(context.Background(), CommandVolumeDown); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/api/info", strings.NewReader(""))
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("info status %d: %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "volume_step_percent") {
		t.Fatalf("info missed saved volume step: %s", w.Body.String())
	}
}
