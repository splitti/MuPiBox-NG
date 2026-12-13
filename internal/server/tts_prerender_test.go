package server

import (
	"net/http"
	"testing"
	"time"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

func TestAutomaticTTSPreRenderingPolicyAppliesToAllProviders(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load settings: ok=%v err=%v", ok, err)
	}

	for _, provider := range []string{"piper", "google-translate", "azure", "google-cloud"} {
		t.Run(provider, func(t *testing.T) {
			cfg := settings
			cfg.TTS = store.TTSSettings{
				Enabled:              true,
				Language:             "de-DE",
				Provider:             provider,
				BackgroundCPUPercent: 30,
				PreRenderingEnabled:  false,
			}
			if provider == "azure" {
				cfg.TTS.ProviderRegion = "westeurope"
			}
			if err := db.SaveBoxSettings(cfg); err != nil {
				t.Fatal(err)
			}
			if api.automaticTTSPreRenderingEnabled() {
				t.Fatalf("%s must respect pre_rendering_enabled=false", provider)
			}

			cfg.TTS.PreRenderingEnabled = true
			if err := db.SaveBoxSettings(cfg); err != nil {
				t.Fatal(err)
			}
			if !api.automaticTTSPreRenderingEnabled() {
				t.Fatalf("%s must respect pre_rendering_enabled=true", provider)
			}
		})
	}
}

func TestPreRenderingOffStaysLazyAndManualFillStillWorks(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{{ID: "lazy-folder", Name: "Lazy Folder"}}})
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "stories", Labels: map[string]string{"de": "Hörspiele"},
		Rows: []store.Row{{ID: "row-1", Labels: map[string]string{"de": "Abenteuer"}, Provider: "local-library"}},
	}}}); err != nil {
		t.Fatal(err)
	}

	body := `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":false}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", body); w.Code != http.StatusOK {
		t.Fatalf("enable TTS with pre-rendering off failed: %d %s", w.Code, w.Body.String())
	}
	gen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("current generation: ok=%v err=%v", ok, err)
	}

	// SwitchLanguage may prepare the tiny fixed HIGH-priority system set, but
	// proactive NORMAL/LOW content must stay absent while the switch is off.
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.HighPending == 0 && c.HighRunning == 0
	})
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.NormalPending+counts.NormalRunning+counts.LowPending+counts.LowRunning != 0 {
		t.Fatalf("pre-rendering off queued proactive jobs: %#v", counts)
	}

	// Content changes must remain lazy as well.
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/navigation",
		`{"categories":[{"id":"stories","labels":{"de":"Neue Hörspiele"},"rows":[]}]}`); w.Code != http.StatusOK {
		t.Fatalf("navigation save failed: %d %s", w.Code, w.Body.String())
	}
	time.Sleep(100 * time.Millisecond)
	afterChange, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterChange.NormalPending+afterChange.NormalRunning+afterChange.LowPending+afterChange.LowRunning != 0 {
		t.Fatalf("content edit queued proactive jobs with pre-rendering off: %#v", afterChange)
	}

	// An explicit admin action intentionally bypasses the automatic gate.
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/cache/fill-missing", ""); w.Code != http.StatusAccepted {
		t.Fatalf("fill-missing failed: %d %s", w.Code, w.Body.String())
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.Done > counts.Done
	})

}

func TestTurningPreRenderingOnStartsAutomaticPassWithoutRebuild(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	installTestVoice(t, db, "de-voice", "de-DE")
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{{ID: "auto-folder", Name: "Auto Folder"}}})
	if err := db.SaveNavigation(store.Navigation{Categories: []store.Category{{
		ID: "stories", Labels: map[string]string{"de": "Hörspiele"},
	}}}); err != nil {
		t.Fatal(err)
	}

	off := `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":false}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", off); w.Code != http.StatusOK {
		t.Fatalf("enable TTS failed: %d %s", w.Code, w.Body.String())
	}
	gen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("current generation: ok=%v err=%v", ok, err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.HighPending == 0 && c.HighRunning == 0
	})
	base, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	baseTotal := base.Done + base.Error + base.HighPending + base.HighRunning + base.NormalPending + base.NormalRunning + base.LowPending + base.LowRunning

	on := `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", on); w.Code != http.StatusOK {
		t.Fatalf("enable pre-rendering failed: %d %s", w.Code, w.Body.String())
	}
	afterGen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok || afterGen.ID != gen.ID {
		t.Fatalf("pre-render toggle must not rebuild generation: before=%d after=%#v ok=%v err=%v", gen.ID, afterGen, ok, err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(afterGen.ID)
		if err != nil {
			return false
		}
		total := c.Done + c.Error + c.HighPending + c.HighRunning + c.NormalPending + c.NormalRunning + c.LowPending + c.LowRunning
		return total > baseTotal
	})
}

func TestTurningPreRenderingOffCancelsQueuedBackgroundJobs(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{delay: 250 * time.Millisecond})
	installTestVoice(t, db, "de-voice", "de-DE")
	setTestLibrary(api, &library.Library{Root: "/media", Folders: []library.Folder{
		{ID: "f1", Name: "Ordner Eins"}, {ID: "f2", Name: "Ordner Zwei"},
	}})

	on := `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":true}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", on); w.Code != http.StatusOK {
		t.Fatalf("enable pre-rendering failed: %d %s", w.Code, w.Body.String())
	}
	gen, ok, err := db.CurrentTTSGeneration()
	if err != nil || !ok {
		t.Fatalf("current generation: ok=%v err=%v", ok, err)
	}
	waitForCondition(t, 2*time.Second, func() bool {
		c, err := db.CountTTSJobs(gen.ID)
		return err == nil && c.LowPending+c.NormalPending > 10
	})

	off := `{"enabled":true,"language":"de-DE","voice_id":"de-voice","background_cpu_percent":30,"pre_rendering_enabled":false}`
	if w := ttsRequest(t, api.Handler(), http.MethodPut, "/api/admin/tts/config", off); w.Code != http.StatusOK {
		t.Fatalf("disable pre-rendering failed: %d %s", w.Code, w.Body.String())
	}
	counts, err := db.CountTTSJobs(gen.ID)
	if err != nil {
		t.Fatal(err)
	}
	if counts.NormalPending != 0 || counts.LowPending != 0 {
		t.Fatalf("queued proactive jobs must be cancelled immediately: %#v", counts)
	}
}
