package server

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/gpio"
	"mupibox/internal/rfid"
	"mupibox/internal/store"
)

func TestAdminSettingsEndpointPersistsRFIDAndButtonsSettings(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	body := `{"language":"de","admin_language":"de","tts":{"enabled":false,"language":"de","provider":""},"power":{"idle_shutdown_minutes":0},` +
		`"audio":{"startup_volume":30,"max_volume":60,"start_sound_enabled":false,"shutdown_sound_enabled":false},"display":{"idle_off_minutes":0,"brightness":80,"ui_size":"normal"},"theme":"modern-dark",` +
		`"rfid":{"enabled":true,"debounce_ms":2000},"buttons":{"enabled":true,"play_pause":{"pin":17,"pull_mode":"up","active_low":true,"debounce_ms":50},"previous":{"pin":0,"pull_mode":"","active_low":false,"debounce_ms":0},"next":{"pin":0,"pull_mode":"","active_low":false,"debounce_ms":0},"volume_up":{"pin":0,"pull_mode":"","active_low":false,"debounce_ms":0},"volume_down":{"pin":0,"pull_mode":"","active_low":false,"debounce_ms":0}}}`
	w := ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/settings", body)
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("expected settings to load, ok=%v err=%v", ok, err)
	}
	if !saved.RFID.Enabled || saved.RFID.DebounceMS != 2000 {
		t.Fatalf("expected rfid settings persisted, got %#v", saved.RFID)
	}
	if !saved.Buttons.Enabled || saved.Buttons.PlayPause.Pin != 17 || !saved.Buttons.PlayPause.ActiveLow {
		t.Fatalf("expected buttons settings persisted, got %#v", saved.Buttons)
	}
}

func TestDisplayDetectedTrueWhenDRMDeviceExists(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "dri"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "dri", "card0"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	if !displayDetected(root) {
		t.Fatal("expected display_detected=true when a cardN device exists")
	}
}

func TestDisplayDetectedFalseWithoutDRMDirectory(t *testing.T) {
	if displayDetected(filepath.Join(t.TempDir(), "does-not-exist")) {
		t.Fatal("expected display_detected=false without any /dri directory")
	}
}

func TestHeadlessStatusEndpointWorksWithNothingConfigured(t *testing.T) {
	// The core Phase 6 claim: the server must start and answer this
	// endpoint even with no Player, no Store, no Spotify, no RFID reader,
	// and no display -- headless-first, nothing here may block startup.
	a := &API{DeviceRoot: filepath.Join(t.TempDir(), "no-dri-here")}
	w := ttsRequest(t, a.Handler(), http.MethodGet, "/api/admin/system/headless-status", "")
	if w.Code != 200 {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var status HeadlessStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if status.DisplayDetected || status.RFIDConnected || status.ButtonsRunning {
		t.Fatalf("expected an all-false baseline status, got %#v", status)
	}
}

func TestHeadlessStatusReflectsRFIDAndButtons(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark",
		RFID:    store.RFIDSettings{Enabled: true},
		Buttons: store.ButtonSettings{Enabled: true, PlayPause: store.GPIOButtonPin{Pin: 17, PullMode: "up"}},
	}); err != nil {
		t.Fatal(err)
	}
	backend := &gpio.SimulatedBackend{}
	a := &API{Store: db, GPIOBackend: backend, DeviceRoot: filepath.Join(t.TempDir(), "no-dri")}
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		return newFakeReader(readerID, devicePath), nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake"); err != nil {
		t.Fatal(err)
	}
	defer a.StopRFIDReader()
	if err := a.StartButtonManager(store.ButtonSettings{Enabled: true, PlayPause: store.GPIOButtonPin{Pin: 17, PullMode: "up"}}); err != nil {
		t.Fatal(err)
	}
	defer a.StopButtonManager()

	status := a.headlessStatus()
	if !status.RFIDEnabled || !status.RFIDConnected {
		t.Fatalf("expected rfid enabled+connected, got %#v", status)
	}
	if !status.ButtonsEnabled || !status.ButtonsRunning {
		t.Fatalf("expected buttons enabled+running, got %#v", status)
	}
	if status.ConfiguredGPIOs["play_pause"] != 17 {
		t.Fatalf("expected configured_gpios.play_pause=17, got %#v", status.ConfiguredGPIOs)
	}
}

func TestStartButtonManagerWiresPressesToTransport(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	backend := &gpio.SimulatedBackend{}
	a.GPIOBackend = backend
	if err := a.StartButtonManager(store.ButtonSettings{
		Enabled:   true,
		PlayPause: store.GPIOButtonPin{Pin: 17, PullMode: "up", ActiveLow: true},
	}); err != nil {
		t.Fatal(err)
	}
	defer a.StopButtonManager()

	line := backend.Lines()[0]
	line.Inject(gpio.Edge{Pressed: true, At: time.Now()})

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && a.Player.Status().State != "paused" {
		time.Sleep(10 * time.Millisecond)
	}
	if a.Player.Status().State != "paused" {
		t.Fatalf("expected the GPIO play/pause press to pause playback, got state=%q", a.Player.Status().State)
	}
}

func TestStartButtonManagerNoOpWithoutConfiguredPins(t *testing.T) {
	a := &API{}
	if err := a.StartButtonManager(store.ButtonSettings{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if a.buttonManagerRunning() {
		t.Fatal("expected no manager to start with zero configured pins")
	}
}

func TestStopButtonManagerIsSafeWithoutOne(t *testing.T) {
	a := &API{}
	a.StopButtonManager() // must not panic
}

func TestShutdownClosesRFIDReaderAndButtonManagerWithoutLeaks(t *testing.T) {
	before := runtime.NumGoroutine()
	a, folderID := localTestAPI(t)
	_ = folderID
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.Store = db
	a.RFIDReaderFactory = func(readerID, devicePath, name string, debounceMS int) (rfid.Reader, error) {
		return newFakeReader(readerID, devicePath), nil
	}
	if _, err := a.StartRFIDReader("/dev/input/event3", "Fake"); err != nil {
		t.Fatal(err)
	}
	backend := &gpio.SimulatedBackend{}
	a.GPIOBackend = backend
	if err := a.StartButtonManager(store.ButtonSettings{Enabled: true, PlayPause: store.GPIOButtonPin{Pin: 17, PullMode: "up"}}); err != nil {
		t.Fatal(err)
	}

	a.Shutdown()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && runtime.NumGoroutine() > before+2 {
		time.Sleep(10 * time.Millisecond)
	}
	if runtime.NumGoroutine() > before+2 {
		t.Fatalf("expected goroutines to wind down after Shutdown, before=%d after=%d", before, runtime.NumGoroutine())
	}
}

func TestStartLEDManagerUsesPowerAndButtonLEDs(t *testing.T) {
	backend := &gpio.SimulatedBackend{}
	a := &API{GPIOBackend: backend}
	settings := store.ButtonSettings{
		Enabled:  true,
		PowerLED: store.GPIOLEDSettings{Enabled: true, Pin: 13},
		PlayPause: store.GPIOButtonPin{
			Pin: 17, PullMode: "up",
			LED: store.GPIOLEDSettings{Enabled: true, Pin: 5, ActiveLow: true},
		},
	}
	if err := a.StartLEDManager(settings); err != nil {
		t.Fatal(err)
	}
	defer a.StopLEDManager()

	lines := backend.OutputLines()
	if len(lines) != 2 {
		t.Fatalf("expected power + button LED outputs, got %d", len(lines))
	}
	if !a.ledManagerRunning() {
		t.Fatal("expected LED manager to be running")
	}
	if !lines[0].Value() {
		t.Fatal("power LED should be logically on")
	}
	if lines[1].Value() {
		t.Fatal("active-low button LED should use physical LOW while on")
	}
}

func TestPowerLEDWorksWithoutHardwareButtonsEnabled(t *testing.T) {
	backend := &gpio.SimulatedBackend{}
	a := &API{GPIOBackend: backend}
	if err := a.StartLEDManager(store.ButtonSettings{
		Enabled:  false,
		PowerLED: store.GPIOLEDSettings{Enabled: true, Pin: 13},
	}); err != nil {
		t.Fatal(err)
	}
	defer a.StopLEDManager()
	if got := len(backend.OutputLines()); got != 1 {
		t.Fatalf("expected standalone power LED output, got %d", got)
	}
}

func TestButtonManagerOnlyOpensIndividuallyEnabledButtons(t *testing.T) {
	backend := &gpio.SimulatedBackend{}
	a := &API{GPIOBackend: backend}
	settings := store.ButtonSettings{
		Enabled:    true,
		PlayPause:  store.GPIOButtonPin{Pin: 17, PullMode: "up"},
		Previous:   store.GPIOButtonPin{Disabled: true, Pin: 22, PullMode: "up"},
		Next:       store.GPIOButtonPin{Pin: 27, PullMode: "up"},
		VolumeUp:   store.GPIOButtonPin{Disabled: true, Pin: 23, PullMode: "up"},
		VolumeDown: store.GPIOButtonPin{Disabled: true, Pin: 24, PullMode: "up"},
	}
	if err := a.StartButtonManager(settings); err != nil {
		t.Fatal(err)
	}
	defer a.StopButtonManager()
	if got := len(backend.Lines()); got != 2 {
		t.Fatalf("expected only Play/Pause + Next GPIO inputs, got %d", got)
	}
}

func TestLEDManagerOnlyOpensLEDsForEnabledButtons(t *testing.T) {
	backend := &gpio.SimulatedBackend{}
	a := &API{GPIOBackend: backend}
	settings := store.ButtonSettings{
		Enabled:  true,
		PowerLED: store.GPIOLEDSettings{Enabled: true, Pin: 13},
		PlayPause: store.GPIOButtonPin{
			Pin: 17, PullMode: "up",
			LED: store.GPIOLEDSettings{Enabled: true, Pin: 5},
		},
		Previous: store.GPIOButtonPin{
			Disabled: true, Pin: 22, PullMode: "up",
			LED: store.GPIOLEDSettings{Enabled: true, Pin: 6},
		},
	}
	if err := a.StartLEDManager(settings); err != nil {
		t.Fatal(err)
	}
	defer a.StopLEDManager()
	if got := len(backend.OutputLines()); got != 2 {
		t.Fatalf("expected power LED + Play/Pause LED only, got %d", got)
	}
}
