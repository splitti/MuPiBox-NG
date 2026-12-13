package server

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"mupibox/internal/tts"
)

func TestStopTTSCacheWithoutRebootAndManualResume(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 200 * time.Millisecond})
	installTestVoice(t, db, "de-voice", "de-DE")
	gen := enableTTSDirectly(t, api, db, "de-DE", "de-voice")
	api.TTSManager.Start()
	for i := 0; i < 5; i++ {
		if err := api.TTSManager.EnsureText(context.Background(), "media", fmt.Sprint(i), fmt.Sprintf("Hintergrund %d", i), tts.PriorityLow); err != nil {
			t.Fatal(err)
		}
	}
	session := adminSessionForTest(t, api.Handler())
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/stop", ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("stop must require admin authentication: %d %s", w.Code, w.Body.String())
	}

	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/stop", "", session); w.Code != http.StatusAccepted {
		t.Fatalf("stop failed: %d %s", w.Code, w.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || settings.TTS.PreRenderingEnabled {
		t.Fatalf("stop must persist pre-rendering OFF: %#v ok=%v err=%v", settings.TTS, ok, err)
	}
	if !api.TTSManager.BackgroundPaused() || !api.TTSManager.Running() {
		t.Fatal("only background rendering must stop, not the HIGH speech worker")
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil || counts.LowPending != 0 || counts.NormalPending != 0 {
		t.Fatalf("stop must discard pending LOW/NORMAL jobs: %#v err=%v", counts, err)
	}
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/stop", "", session); w.Code != http.StatusAccepted {
		t.Fatalf("stop must be repeatable: %d %s", w.Code, w.Body.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := api.TTSManager.EnsureText(ctx, "system", "high", "Sprachausgabe funktioniert", tts.PriorityHigh); err != nil {
		t.Fatalf("HIGH/on-demand speech must remain usable: %v", err)
	}

	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/fill-missing", "", session); w.Code != http.StatusAccepted {
		t.Fatalf("manual fill must remain possible after stop: %d %s", w.Code, w.Body.String())
	}
	if api.TTSManager.BackgroundPaused() {
		t.Fatal("manual fill must resume background processing")
	}
	// An explicit manual operation does not re-enable automatic pre-rendering.
	settings, _, err = db.LoadBoxSettings()
	if err != nil || settings.TTS.PreRenderingEnabled {
		t.Fatalf("manual fill must not re-enable automatic pre-rendering: %v %#v", err, settings.TTS)
	}
}
