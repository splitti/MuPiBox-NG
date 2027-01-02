package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

type outputTargetRunner struct {
	outputs map[string]string
	calls   []string
}

func (r *outputTargetRunner) LookPath(name string) (string, error) {
	if name == "bluetoothctl" || name == "pw-dump" {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("not found")
}

func (r *outputTargetRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	key := strings.TrimSpace(name + " " + strings.Join(args, " "))
	r.calls = append(r.calls, key)
	return r.outputs[key], nil
}

func outputTargetTestStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mupibox.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	defaults := store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark",
	}
	if _, err := db.EnsureBoxSettings(defaults); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestOutputTargetsIncludeLocalAndPairedBluetoothAudio(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:FF Echo Dot\nDevice 11:22:33:44:55:66 Keyboard\n",
		"bluetoothctl devices Connected":      "Device AA:BB:CC:DD:EE:FF Echo Dot\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": "Alias: Kinderzimmer Echo\nPaired: yes\nTrusted: yes\nConnected: yes\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
		"bluetoothctl info 11:22:33:44:55:66": "Alias: Keyboard\nPaired: yes\nTrusted: yes\nConnected: no\nUUID: Human Interface Device\n",
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	targets, err := api.outputTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 {
		t.Fatalf("expected local + one audio target, got %#v", targets)
	}
	if targets[0].ID != "local" || !targets[0].Active {
		t.Fatalf("persisted local output must remain active even when a paired Bluetooth device is connected: %#v", targets[0])
	}
	if targets[1].Kind != "alexa" || !targets[1].Connected || targets[1].Active {
		t.Fatalf("connected Echo must stay visible but not steal the active route while local is selected: %#v", targets[1])
	}
}

func TestSelectLocalOutputDisconnectsBluetoothAndPersists(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired":               "Device AA:BB:CC:DD:EE:FF Speaker\n",
		"bluetoothctl devices Connected":            "Device AA:BB:CC:DD:EE:FF Speaker\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF":       "Alias: Speaker\nPaired: yes\nTrusted: yes\nConnected: yes\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
		"bluetoothctl disconnect AA:BB:CC:DD:EE:FF": "Successful disconnected\n",
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	if _, err := api.selectOutputTarget(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	saved, _, _ := db.LoadBoxSettings()
	if saved.Output.TargetID != "local" {
		t.Fatalf("target not persisted: %#v", saved.Output)
	}
	foundDisconnect := false
	for _, call := range runner.calls {
		if call == "bluetoothctl disconnect AA:BB:CC:DD:EE:FF" {
			foundDisconnect = true
		}
	}
	if !foundDisconnect {
		t.Fatalf("expected disconnect call, got %v", runner.calls)
	}
}

func TestOutputTargetsClassifySonosFromMusicAssistant(t *testing.T) {
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Command string `json:"command"`
		}
		if err := decodeJSONBody(r, &body); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		if body.Command == "players/all" {
			_, _ = w.Write([]byte(`[{"player_id":"RINCON_1","provider":"sonos","name":"Kinderzimmer","available":true}]`))
			return
		}
		_, _ = w.Write([]byte(`null`))
	}))
	defer ma.Close()

	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Providers.MusicAssistant = store.RemoteMediaProviderSettings{Enabled: true, ServerURL: ma.URL, PlayerID: "RINCON_1"}
	settings.Output.TargetID = "ma:RINCON_1"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveExternalProviderToken("music-assistant", "token"); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	targets, err := api.outputTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[1].Kind != "sonos" || !targets[1].Active {
		t.Fatalf("expected active Sonos target, got %#v", targets)
	}
}

func decodeJSONBody(r *http.Request, out any) error {
	return json.NewDecoder(r.Body).Decode(out)
}

func TestBluetoothTargetActiveOnlyWhenSelectedAndConnected(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired": `Device AA:BB:CC:DD:EE:FF Headphones
`,
		"bluetoothctl devices Connected": "",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": `Alias: Headphones
Paired: yes
Trusted: yes
Connected: no
UUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)
`,
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	targets, err := api.outputTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || !targets[0].Active || targets[1].Active || !targets[1].Preferred {
		t.Fatalf("local must be active while preferred Bluetooth is disconnected: %#v", targets)
	}

	runner.outputs["bluetoothctl devices Connected"] = `Device AA:BB:CC:DD:EE:FF Headphones
`
	runner.outputs["bluetoothctl info AA:BB:CC:DD:EE:FF"] = `Alias: Headphones
Paired: yes
Trusted: yes
Connected: yes
UUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)
`
	// The known-device list is cached briefly; a fresh manager stands for the
	// cache having expired after the headphones connected on their own.
	api.Connectivity = &connectivity.Manager{Runner: runner}
	api.audioOutput.checked = time.Now()
	api.audioOutput.status = audioOutputStatus{Available: true, Kind: "speaker", NodeNames: []string{"alsa_output.local"}}
	targets, err = api.outputTargets(context.Background())
	if err != nil || len(targets) != 2 || !targets[0].Active || targets[1].Active {
		t.Fatalf("Bluetooth connected but not routed: %#v, %v", targets, err)
	}
	api.audioOutput.status = audioOutputStatus{Available: true, Kind: "bluetooth", NodeNames: []string{"bluez_output.11_22_33_44_55_66.1"}}
	targets, err = api.outputTargets(context.Background())
	if err != nil || len(targets) != 2 || targets[1].Active {
		t.Fatalf("wrong headset must not be reported active: %#v, %v", targets, err)
	}
	api.audioOutput.status = audioOutputStatus{Available: true, Kind: "bluetooth", NodeNames: []string{"bluez_output.aa_bb_cc_dd_ee_ff.1"}}
	targets, err = api.outputTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(targets) != 2 || targets[0].Active || !targets[1].Active || !targets[1].Preferred {
		t.Fatalf("selected connected Bluetooth target must be active: %#v", targets)
	}
}

func TestWaitBluetoothAudioReadySeesConnectedAudioSink(t *testing.T) {
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired": `Device AA:BB:CC:DD:EE:FF Speaker
`,
		"bluetoothctl devices Connected": `Device AA:BB:CC:DD:EE:FF Speaker
`,
		"bluetoothctl info AA:BB:CC:DD:EE:FF": `Alias: Speaker
Paired: yes
Trusted: yes
Connected: yes
UUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)
`,
	}}
	api := &API{Connectivity: &connectivity.Manager{Runner: runner}}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	ready, err := api.waitBluetoothAudioReady(ctx, "aa:bb:cc:dd:ee:ff")
	if err != nil || !ready {
		t.Fatalf("ready=%v err=%v", ready, err)
	}
}

func TestAdminDisconnectSelectedBluetoothSwitchesRouteToLocal(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired": `Device AA:BB:CC:DD:EE:FF Speaker
`,
		"bluetoothctl devices Connected": `Device AA:BB:CC:DD:EE:FF Speaker
`,
		"bluetoothctl info AA:BB:CC:DD:EE:FF": `Alias: Speaker
Paired: yes
Trusted: yes
Connected: yes
UUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)
`,
		"bluetoothctl disconnect AA:BB:CC:DD:EE:FF": `Successful disconnected
`,
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	body := strings.NewReader(`{"action":"disconnect","address":"AA:BB:CC:DD:EE:FF"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/connectivity/bluetooth/command", body)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("disconnect status=%d body=%s", rec.Code, rec.Body.String())
	}
	saved, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Output.TargetID != "local" {
		t.Fatalf("manual disconnect must clear selected Bluetooth route, got %#v", saved.Output)
	}
}

func TestOutputTargetsExposeBatteryOnlyWhenKnown(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:FF Headphones\n",
		"bluetoothctl devices Connected":      "Device AA:BB:CC:DD:EE:FF Headphones\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": "Paired: yes\nConnected: yes\nBattery Percentage: 0x46 (70)\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	targets, err := api.outputTargets(context.Background())
	if err != nil || len(targets) != 2 || targets[1].BatteryPercent == nil || *targets[1].BatteryPercent != 70 {
		t.Fatalf("expected 70 percent in output target: %#v, %v", targets, err)
	}
	payload, _ := json.Marshal(targets[1])
	if !strings.Contains(string(payload), `"battery_percent":70`) {
		t.Fatalf("missing battery in API JSON: %s", payload)
	}
	runner.outputs["bluetoothctl info AA:BB:CC:DD:EE:FF"] = "Paired: yes\nConnected: no\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n"
	api.Connectivity = &connectivity.Manager{Runner: runner}
	targets, err = api.outputTargets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	payload, _ = json.Marshal(targets[1])
	if strings.Contains(string(payload), "battery_percent") {
		t.Fatalf("disconnected target must omit battery: %s", payload)
	}
}

type failingOutputBluetoothRunner struct {
	outputTargetRunner
}

func (r *failingOutputBluetoothRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.calls = append(r.calls, strings.TrimSpace(name+" "+strings.Join(args, " ")))
	return "", errors.New("bluetoothctl: signal: killed")
}

func TestWiredOutputSwitchDoesNotDependOnBluetooth(t *testing.T) {
	dir := t.TempDir()
	dump := "#!/bin/sh\n" + `printf '%s' '[{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound","alsa.card_name":"MAX98357A"}}},{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.usb-USB_DAC.analog-stereo","alsa.card_name":"USB DAC"}}}]'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pw-dump"), []byte(dump), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))

	for _, tc := range []struct {
		name, from, to   string
		enabled, cleanup bool
	}{
		{"disabled Bluetooth", "local", "local-headphones", false, false},
		{"enabled but unavailable Bluetooth", "local", "local-headphones", true, false},
		{"return to speaker", "local-headphones", "local", true, false},
		{"leave failed Bluetooth route", "bluetooth:AA:BB:CC:DD:EE:FF", "local-headphones", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := outputTargetTestStore(t)
			settings, _, err := db.LoadBoxSettings()
			if err != nil {
				t.Fatal(err)
			}
			settings.Bluetooth.Enabled = tc.enabled
			settings.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
			settings.Output.HeadphonesEnabled = true
			settings.Output.HeadphonesSink = "alsa_output.usb-USB_DAC.analog-stereo"
			settings.Output.HeadphonesMaxVolume = 30
			settings.Output.TargetID = tc.from
			if err := db.SaveBoxSettings(settings); err != nil {
				t.Fatal(err)
			}
			runner := &failingOutputBluetoothRunner{}
			api := &API{Store: db, Connectivity: &connectivity.Manager{
				Runner: runner, AgentSocket: filepath.Join(t.TempDir(), "missing.sock"),
			}}
			if _, err := api.selectOutputTarget(context.Background(), tc.to); err != nil {
				t.Fatalf("wired selection failed: %v", err)
			}
			saved, _, err := db.LoadBoxSettings()
			if err != nil || saved.Output.TargetID != tc.to {
				t.Fatalf("target not saved: %+v, %v", saved.Output, err)
			}
			if (len(runner.calls) > 0) != tc.cleanup {
				t.Fatalf("unexpected Bluetooth calls: %v", runner.calls)
			}
		})
	}
}

func TestAlternateBluetoothTargetUsesAddressAndTrust(t *testing.T) {
	previous := "AA:BB:CC:DD:EE:FF"
	other := "11:22:33:44:55:66"
	devices := []connectivity.BluetoothDevice{
		{Address: previous, Name: "POGS", Paired: true, Trusted: true, AudioSink: true},
		{Address: other, Name: "POGS", Paired: true, Trusted: true, AudioSink: true, Connected: true},
		{Address: "02:98:00:00:00:03", Paired: true, Trusted: false, AudioSink: true, Connected: true},
		{Address: "02:98:00:00:00:04", Paired: true, Trusted: true, AudioSink: false, Connected: true},
	}
	if got := alternateBluetoothTarget(devices, previous); got != other {
		t.Fatalf("got %q", got)
	}
	devices[2].Trusted = true
	if got := alternateBluetoothTarget(devices, previous); got != "" {
		t.Fatalf("ambiguous device selection %q", got)
	}
	devices[1].Connected = false
	devices[2].Connected = false
	if got := alternateBluetoothTarget(devices, previous); got != "" {
		t.Fatalf("disconnected device %q", got)
	}
}

func TestAutomaticBluetoothHandoffRespectsLocalSelection(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output.TargetID = "local"
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	if api.TryBluetoothHandoff(context.Background(), "AA:BB:CC:DD:EE:FF") || len(runner.calls) != 0 {
		t.Fatal("automatic handoff must not override local selection")
	}
}

func TestAutomaticBluetoothHandoffPersistsReadyAlternative(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	settings.Output.VolumeByTarget = map[string]int{"bluetooth:AA:BB:CC:DD:EE:FF": 17}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &outputTargetRunner{outputs: map[string]string{
		"bluetoothctl show":                   "Powered: yes",
		"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:FF POGS\nDevice 11:22:33:44:55:66 POGS\n",
		"bluetoothctl devices Connected":      "Device 11:22:33:44:55:66 POGS\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": "Alias: POGS\nPaired: yes\nTrusted: yes\nConnected: no\nUUID: Audio Sink\n",
		"bluetoothctl info 11:22:33:44:55:66": "Alias: POGS\nPaired: yes\nTrusted: yes\nConnected: yes\nUUID: Audio Sink\n",
		"env XDG_RUNTIME_DIR=/run/mupibox-pipewire PIPEWIRE_RUNTIME_DIR=/run/mupibox-pipewire pw-dump": "[]",
	}}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner}}
	if api.TryBluetoothHandoff(context.Background(), "AA:BB:CC:DD:EE:FF") {
		t.Fatal("connected headset without sink must not be selected")
	}
	runner.outputs["env XDG_RUNTIME_DIR=/run/mupibox-pipewire PIPEWIRE_RUNTIME_DIR=/run/mupibox-pipewire pw-dump"] = `[{"info":{"props":{"media.class":"Audio/Sink","node.name":"bluez_output.11_22_33_44_55_66.1"}}}]`
	if !api.TryBluetoothHandoff(context.Background(), "AA:BB:CC:DD:EE:FF") {
		t.Fatal("ready paired headset must be selected")
	}
	got, _, err := db.LoadBoxSettings()
	if err != nil || got.Output.TargetID != "bluetooth:11:22:33:44:55:66" || got.Output.VolumeByTarget["bluetooth:AA:BB:CC:DD:EE:FF"] != 17 {
		t.Fatalf("unexpected output settings %#v, %v", got.Output, err)
	}
	for _, call := range runner.calls {
		if strings.Contains(call, "bluetoothctl disconnect ") || strings.Contains(call, "bluetoothctl remove ") || strings.Contains(call, "bluetoothctl connect ") {
			t.Fatalf("automatic handoff must not disrupt pairings or initiate a connection: %s", call)
		}
	}
}
