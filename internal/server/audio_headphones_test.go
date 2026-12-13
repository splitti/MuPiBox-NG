package server

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

func headphoneFixtureSinks() []audioPipeWireSink {
	return []audioPipeWireSink{
		{Name: "mupibox_audio_bus"},
		{Name: "bluez_output.11_22_33_44_55_66"},
		{Name: "alsa_output.platform-hdmi", ALSACardID: "vc4-hdmi"},
		{Name: "alsa_output.platform-soc_sound", ALSACardID: "MAX98357A", Description: "MuPiHAT"},
		{Name: "alsa_output.usb-USB_DAC.analog-stereo", ALSACardID: "USB DAC", Description: "Headphone DAC"},
	}
}

func TestSecondaryAudioCandidatesExcludePrimaryAndNonALSA(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{})
	settings.MuPiHAT.AudioEnabled = true
	settings.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
	candidates := secondaryAudioCandidates(settings, headphoneFixtureSinks())
	if len(candidates) != 1 || candidates[0].Name != "alsa_output.usb-USB_DAC.analog-stereo" {
		t.Fatalf("expected exactly USB headphones: %#v", candidates)
	}
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = candidates[0].Name
	if !activeHeadphoneSink(settings, headphoneFixtureSinks()) {
		t.Fatal("configured headphones must be selectable")
	}
	settings.Output.HeadphonesSink = headphoneFixtureSinks()[3].Name
	if activeHeadphoneSink(settings, headphoneFixtureSinks()) {
		t.Fatal("MuPiHAT speaker is not a secondary headphone")
	}
	settings.Output.HeadphonesSink = candidates[0].Name
	if activeHeadphoneSink(settings, headphoneFixtureSinks()[:4]) {
		t.Fatal("disconnected headphones must be unavailable")
	}
	if candidates := secondaryAudioCandidates(settings, headphoneFixtureSinks()[3:4]); len(candidates) != 0 {
		t.Fatalf("a single physical output must not expose a second choice: %#v", candidates)
	}
}

func TestSecondaryAudioCandidatesRejectExplicitPrimaryUSB(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{})
	settings.Audio.Device = "pipewire/alsa_output.usb-USB_DAC.analog-stereo"
	candidates := secondaryAudioCandidates(settings, headphoneFixtureSinks())
	if len(candidates) != 1 || candidates[0].Name != "alsa_output.platform-soc_sound" {
		t.Fatalf("the existing USB primary must not be offered as an extra output: %#v", candidates)
	}
}

func TestDisableHeadphonesResetsLocalRouteAndPreservesPrimary(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-USB_DAC.analog-stereo"
	settings.Output.TargetID = "local-headphones"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}

	api := &API{Store: db}
	mux := http.NewServeMux()
	api.registerHeadphoneRoutes(mux)
	req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/headphones", bytes.NewBufferString(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("disable failed: %d: %s", rr.Code, rr.Body.String())
	}
	got, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if got.Output.TargetID != "local" || got.Output.HeadphonesEnabled || got.Output.HeadphonesSink != "" {
		t.Fatalf("headphone output not fully disabled: %+v", got.Output)
	}
}

func TestEnableHeadphonesRequiresDetectedSeparateOutput(t *testing.T) {
	db := outputTargetTestStore(t)
	api := &API{Store: db}
	mux := http.NewServeMux()
	api.registerHeadphoneRoutes(mux)
	req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/headphones", bytes.NewBufferString(`{"enabled":true,"sink":"alsa_output.no_such_device","max_volume":30}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusConflict {
		t.Fatalf("missing output must be rejected: %d: %s", rr.Code, rr.Body.String())
	}
	got, _, _ := db.LoadBoxSettings()
	if got.Output.HeadphonesEnabled {
		t.Fatal("invalid secondary output was persisted")
	}
}

func TestHeadphoneButtonCannotStealBluetoothOrEnableMissingHeadphones(t *testing.T) {
	db := outputTargetTestStore(t)
	api := &API{Store: db}
	if err := api.switchLocalHeadphones(context.Background()); err != nil {
		t.Fatal(err)
	}
	settings, _, _ := db.LoadBoxSettings()
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-USB_DAC.analog-stereo"
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := api.switchLocalHeadphones(context.Background()); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := db.LoadBoxSettings()
	if saved.Output.TargetID != settings.Output.TargetID {
		t.Fatal("hardware button stole remote audio")
	}
}

func TestDisableElevatedHeadphonesClampsBeforeSpeaker(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.MaxVolume = 100
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-DAC.analog-stereo"
	settings.Output.HeadphonesMaxVolume = 100
	settings.Output.TargetID = "local-headphones"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	player := testPlayer(t)
	if err := player.SetMaxVolume(100); err != nil {
		t.Fatal(err)
	}
	if err := player.Execute(core.Command{Action: "volume", Value: 90}); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: player}
	mux := http.NewServeMux()
	api.registerHeadphoneRoutes(mux)
	req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/headphones", bytes.NewBufferString(`{"enabled":false}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("disable: %d %s", rr.Code, rr.Body.String())
	}
	if player.Status().Volume != 35 {
		t.Fatalf("speaker volume: %d", player.Status().Volume)
	}
	got, _, _ := db.LoadBoxSettings()
	if got.Output.TargetID != "local" || got.Output.HeadphonesMaxVolume != 100 {
		t.Fatalf("settings: %+v", got.Output)
	}
}

func TestHeadphoneAdminRejectsInvalidLimits(t *testing.T) {
	api := &API{Store: outputTargetTestStore(t)}
	mux := http.NewServeMux()
	api.registerHeadphoneRoutes(mux)
	for _, body := range []string{`{"enabled":true,"max_volume":0}`, `{"enabled":true,"max_volume":101}`, `{"enabled":true,"max_volume":-1}`} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/headphones", bytes.NewBufferString(body))
		req.Header.Set("Content-Type", "application/json")
		mux.ServeHTTP(rr, req)
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rr.Code)
		}
	}
}

func TestHeadphoneAdminElevatedLimitAndMissingTarget(t *testing.T) {
	// Fake only device discovery; use the real settings store and player.
	dir := t.TempDir()
	dump := filepath.Join(dir, "pw-dump")
	script := `#!/bin/sh
printf '%s' '[{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.primary"}}},{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.usb-DAC"}}}]'
`
	if err := os.WriteFile(dump, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.Device = "pipewire/alsa_output.primary"
	settings.Audio.MaxVolume = 100
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-DAC"
	settings.Output.TargetID = "local-headphones"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	player := testPlayer(t)
	if err := player.SetMaxVolume(30); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Player: player}
	mux := http.NewServeMux()
	api.registerHeadphoneRoutes(mux)
	req := httptest.NewRequest(http.MethodPut, "/api/admin/audio/headphones", bytes.NewBufferString(`{"enabled":true,"sink":"alsa_output.usb-DAC","max_volume":100}`))
	req.Header.Set("Content-Type", "application/json")
	rr := httptest.NewRecorder()
	mux.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("enable: %d %s", rr.Code, rr.Body.String())
	}
	if player.Status().Volume != 30 || player.Status().MaxVolume != 100 {
		t.Fatalf("raising limit changed current volume: %+v", player.Status())
	}
	if err := player.Execute(core.Command{Action: "volume", Value: 100}); err != nil {
		t.Fatal(err)
	}
	if player.Status().Volume != 100 {
		t.Fatalf("new maximum not applied: %+v", player.Status())
	}
	if err := os.WriteFile(dump, []byte("#!/bin/sh\nprintf '[]'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	targets, err := api.outputTargets(context.Background())
	if err != nil || len(targets) == 0 || targets[0].Active || !targets[0].Selectable {
		t.Fatalf("speaker falsely active or not selectable: %+v %v", targets, err)
	}
}
