package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/tts"
	"mupibox/internal/tts/manifest"
)

func fakeTTSVoiceSystemAgent(t *testing.T, voicesDir string) *connectivity.Manager {
	t.Helper()
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			connection, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			func() {
				defer connection.Close()
				var req map[string]any
				_ = json.NewDecoder(connection).Decode(&req)
				id, _ := req["voice_id"].(string)
				voices, _ := manifest.Load()
				voice, ok := manifest.FindSelectable(voices, id)
				if !ok {
					_ = json.NewEncoder(connection).Encode(map[string]any{"ok": false, "error": "unknown voice"})
					return
				}
				switch req["action"] {
				case "tts-voice-install":
					_ = os.MkdirAll(voicesDir, 0755)
					_ = os.WriteFile(manifest.ModelPath(voicesDir, voice), []byte("model"), 0644)
					_ = os.WriteFile(manifest.ConfigPath(voicesDir, voice), []byte("{}"), 0644)
					_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "changed": true})
				case "tts-voice-remove":
					_ = os.Remove(manifest.ModelPath(voicesDir, voice))
					_ = os.Remove(manifest.ConfigPath(voicesDir, voice))
					_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "changed": true})
				default:
					_ = json.NewEncoder(connection).Encode(map[string]any{"ok": false, "error": "unexpected action"})
				}
			}()
		}
	}()
	return &connectivity.Manager{AgentSocket: socket}
}

func voiceCatalogEntry(t *testing.T, api *API, language, id string) map[string]any {
	t.Helper()
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/tts/voices?language="+language, "")
	if w.Code != http.StatusOK {
		t.Fatalf("voices status=%d body=%s", w.Code, w.Body.String())
	}
	var resp map[string][]map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	for _, voice := range resp["voices"] {
		if voice["id"] == id {
			return voice
		}
	}
	t.Fatalf("voice %s not found in %#v", id, resp["voices"])
	return nil
}

func TestTTSVoiceCatalogInstallAndRemoveOptionalVoice(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	voicesDir := t.TempDir()
	api.TTSVoicesDir = voicesDir
	api.Connectivity = fakeTTSVoiceSystemAgent(t, voicesDir)
	id := "de-DE-kerstin-low"

	before := voiceCatalogEntry(t, api, "de-DE", id)
	if before["installed"] != false || before["preview_available"] != true || before["tier"] != "optional" {
		t.Fatalf("unexpected pre-install state: %#v", before)
	}
	if size, _ := before["model_size_bytes"].(float64); size < 60_000_000 {
		t.Fatalf("expected catalog download size, got %#v", before["model_size_bytes"])
	}

	w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/voices/"+id+"/install", "")
	if w.Code != http.StatusOK {
		t.Fatalf("install status=%d body=%s", w.Code, w.Body.String())
	}
	afterInstall := voiceCatalogEntry(t, api, "de-DE", id)
	if afterInstall["installed"] != true || afterInstall["available"] != true || afterInstall["removable"] != true {
		t.Fatalf("unexpected installed state: %#v", afterInstall)
	}

	w = ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/tts/voices/"+id, "")
	if w.Code != http.StatusOK {
		t.Fatalf("remove status=%d body=%s", w.Code, w.Body.String())
	}
	afterRemove := voiceCatalogEntry(t, api, "de-DE", id)
	if afterRemove["installed"] != false || afterRemove["available"] != false {
		t.Fatalf("unexpected removed state: %#v", afterRemove)
	}
}

func TestTTSVoiceCatalogProtectsMandatoryVoiceRemoval(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	api.Connectivity = fakeTTSVoiceSystemAgent(t, t.TempDir())
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/tts/voices/de-DE-thorsten-medium", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSVoiceCatalogProtectsConfiguredVoiceRemoval(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	voicesDir := t.TempDir()
	api.TTSVoicesDir = voicesDir
	api.Connectivity = fakeTTSVoiceSystemAgent(t, voicesDir)
	id := "de-DE-kerstin-low"
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/voices/"+id+"/install", ""); w.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", w.Code, w.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings err=%v ok=%v", err, ok)
	}
	settings.TTS.VoiceID = id
	settings.TTS.Language = "de-DE"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/tts/voices/"+id, "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected configured voice removal blocked, got %d: %s", w.Code, w.Body.String())
	}
}

func TestDownloadTTSPreviewIsBounded(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("small mp3 fixture"))
	}))
	defer srv.Close()
	api := &API{TTSPreviewHTTP: srv.Client(), AllowInsecureTTSPreviewURLs: true}
	path, cleanup, err := api.downloadTTSPreview(context.Background(), srv.URL+"/sample.mp3")
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "small mp3 fixture" {
		t.Fatalf("unexpected preview data %q", raw)
	}
}

func TestTTSVoiceCatalogSharedModelActivatesAllCuratedSpeakers(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	voicesDir := t.TempDir()
	api.TTSVoicesDir = voicesDir
	api.Connectivity = fakeTTSVoiceSystemAgent(t, voicesDir)

	id := "de-DE-mls_2422-medium"
	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/voices/"+id+"/install", ""); w.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", w.Code, w.Body.String())
	}
	for _, sibling := range []string{"de-DE-mls_2422-medium", "de-DE-mls_4536-medium", "de-DE-mls_9565-medium", "de-DE-mls_5055-medium", "de-DE-mls_2037-medium", "de-DE-mls_10148-medium", "de-DE-mls_6507-medium", "de-DE-mls_3990-medium"} {
		entry := voiceCatalogEntry(t, api, "de-DE", sibling)
		if entry["installed"] != true || entry["shared_model"] != true {
			t.Fatalf("expected shared MLS voice installed: %s %#v", sibling, entry)
		}
	}
}

func TestTTSVoiceCatalogBlocksRemovalOfSharedMandatoryVCTKModel(t *testing.T) {
	api, _ := newTTSTestAPI(t, &fakeTTSEngine{})
	voicesDir := t.TempDir()
	api.TTSVoicesDir = voicesDir
	api.Connectivity = fakeTTSVoiceSystemAgent(t, voicesDir)

	voices, _ := manifest.Load()
	base, _ := manifest.FindSelectable(voices, "en-GB-vctk-medium")
	if err := os.WriteFile(manifest.ModelPath(voicesDir, base), []byte("model"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest.ConfigPath(voicesDir, base), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := tts.SyncInstalledVoices(api.Store, voicesDir); err != nil {
		t.Fatal(err)
	}

	entry := voiceCatalogEntry(t, api, "en-GB", "en-GB-vctk_p236-medium")
	if entry["installed"] != true || entry["removable"] != false || entry["shared_model"] != true {
		t.Fatalf("unexpected shared mandatory state: %#v", entry)
	}
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/tts/voices/en-GB-vctk_p236-medium", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for shared mandatory model, got %d: %s", w.Code, w.Body.String())
	}
}

func TestTTSVoiceCatalogBlocksRemovingSharedModelUsedByActiveSibling(t *testing.T) {
	api, db := newTTSTestAPI(t, &fakeTTSEngine{})
	voicesDir := t.TempDir()
	api.TTSVoicesDir = voicesDir
	api.Connectivity = fakeTTSVoiceSystemAgent(t, voicesDir)

	if w := ttsRequest(t, api.Handler(), http.MethodPost, "/api/admin/tts/voices/de-DE-mls_2422-medium/install", ""); w.Code != http.StatusOK {
		t.Fatalf("install failed: %d %s", w.Code, w.Body.String())
	}
	settings, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("settings err=%v ok=%v", err, ok)
	}
	settings.TTS.VoiceID = "de-DE-mls_4536-medium"
	settings.TTS.Language = "de-DE"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	entry := voiceCatalogEntry(t, api, "de-DE", "de-DE-mls_2422-medium")
	if entry["removable"] != false {
		t.Fatalf("shared model used by active sibling must not be removable: %#v", entry)
	}
	w := ttsRequest(t, api.Handler(), http.MethodDelete, "/api/admin/tts/voices/de-DE-mls_2422-medium", "")
	if w.Code != http.StatusConflict {
		t.Fatalf("expected 409 for active shared model, got %d: %s", w.Code, w.Body.String())
	}
}
