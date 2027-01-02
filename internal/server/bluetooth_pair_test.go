package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

const (
	pairFirst  = "AA:BB:CC:DD:EE:01"
	pairSecond = "AA:BB:CC:DD:EE:02"
	pairOther  = "AA:BB:CC:DD:EE:03"
)

// pairRunner is a small BlueZ: three paired audio devices that connect unless
// they are switched off.
type pairRunner struct {
	mu        sync.Mutex
	connected map[string]bool
	off       map[string]bool
	onConnect func(address string)
	calls     []string
}

func (r *pairRunner) LookPath(name string) (string, error) { return "/usr/bin/" + name, nil }

func (r *pairRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := []string{pairFirst, pairSecond, pairOther}
	list := func(use func(string) bool) (out string) {
		for _, address := range all {
			if use(address) {
				out += "Device " + address + " Kopfhörer " + address[15:] + "\n"
			}
		}
		return out
	}
	switch key := name + " " + strings.Join(args, " "); {
	case key == "bluetoothctl devices Paired":
		return list(func(string) bool { return true }), nil
	case key == "bluetoothctl devices Connected":
		return list(func(a string) bool { return r.connected[a] }), nil
	case strings.HasPrefix(key, "bluetoothctl info "):
		state := "no"
		if r.connected[args[1]] {
			state = "yes"
		}
		return "Alias: Kopfhörer " + args[1][15:] + "\nPaired: yes\nTrusted: yes\nConnected: " + state + "\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n", nil
	case strings.HasPrefix(key, "bluetoothctl connect "), strings.HasPrefix(key, "bluetoothctl disconnect "):
		r.calls = append(r.calls, args[0]+" "+args[1][15:])
		if args[0] == "connect" {
			if r.off[args[1]] {
				return "", errors.New("Failed to connect: org.bluez.Error.Failed br-connection-page-timeout")
			}
			r.connected[args[1]] = true
			if r.onConnect != nil {
				r.onConnect(args[1])
			}
		} else {
			delete(r.connected, args[1])
		}
	case key == "bluetoothctl show":
		return "Powered: yes\n", nil
	}
	return "", nil
}

func (r *pairRunner) state() (connected, calls []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, address := range []string{pairFirst, pairSecond, pairOther} {
		if r.connected[address] {
			connected = append(connected, address[15:])
		}
	}
	return connected, slices.Clone(r.calls)
}

func pairAPI(t *testing.T, target string, active bool, connected ...string) (*API, *pairRunner, func() store.BoxSettings) {
	t.Helper()
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Bluetooth.Enabled = true
	settings.Output = store.OutputSettings{TargetID: target, BluetoothPair: []string{pairFirst, pairSecond}, BluetoothPairActive: active}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner := &pairRunner{connected: map[string]bool{}, off: map[string]bool{}}
	for _, address := range connected {
		runner.connected[address] = true
	}
	api := &API{Store: db, Connectivity: &connectivity.Manager{Runner: runner, AgentSocket: t.TempDir() + "/none"}}
	return api, runner, func() store.BoxSettings {
		t.Helper()
		saved, _, err := db.LoadBoxSettings()
		if err != nil {
			t.Fatal(err)
		}
		return saved
	}
}

func waitPair(t *testing.T, api *API, runner *pairRunner, want ...string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		connected, calls := runner.state()
		if slices.Equal(connected, want) && !api.pairConnecting.Load() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("connected %v, want %v, calls %v", connected, want, calls)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestSelectHeadphonePairKeepsPlayingOneAndFetchesTheOther(t *testing.T) {
	t.Parallel()
	api, runner, saved := pairAPI(t, "bluetooth:"+pairFirst, false, pairFirst, pairOther)
	if _, err := api.selectOutputTarget(context.Background(), bluetoothPairTargetID); err != nil {
		t.Fatal(err)
	}
	// An older version knows target_id only and plays on the first headphone.
	if out := saved().Output; out.TargetID != "bluetooth:"+pairFirst || out.BluetoothPartner() != pairSecond {
		t.Fatalf("output %+v", out)
	}
	waitPair(t, api, runner, "01", "02")
	if _, calls := runner.state(); !slices.Equal(calls, []string{"disconnect 03", "connect 02"}) {
		t.Fatalf("calls %v", calls)
	}

	// A single headphone ends the pair and lets the other one go.
	if _, err := api.selectOutputTarget(context.Background(), "bluetooth:"+pairSecond); err != nil {
		t.Fatal(err)
	}
	if out := saved().Output; out.TargetID != "bluetooth:"+pairSecond || out.BluetoothPairActive || len(out.BluetoothPair) != 2 {
		t.Fatalf("output %+v", out)
	}
	waitPair(t, api, runner, "02")
	if _, err := api.selectOutputTarget(context.Background(), bluetoothPairTargetID); err != nil {
		t.Fatal(err)
	}
	waitPair(t, api, runner, "01", "02")
	if _, err := api.selectOutputTarget(context.Background(), "local"); err != nil {
		t.Fatal(err)
	}
	waitPair(t, api, runner)
}

func TestSelectHeadphonePairWithOneSwitchedOff(t *testing.T) {
	t.Parallel()
	// The other one of the two answers.
	ctx := context.Background()
	api, runner, saved := pairAPI(t, "local", false, pairSecond)
	runner.off[pairFirst] = true
	if _, err := api.selectOutputTarget(ctx, bluetoothPairTargetID); err != nil {
		t.Fatal(err)
	}
	waitPair(t, api, runner, "02")
	if saved().Output.BluetoothPartner() != pairSecond {
		t.Fatalf("output %+v", saved().Output)
	}
	// Not configured or no longer paired.
	settings := saved()
	settings.Output = store.OutputSettings{TargetID: "local"}
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := api.selectOutputTarget(ctx, bluetoothPairTargetID); err == nil {
		t.Fatal("selected a pair that is not configured")
	}
	settings.Output.BluetoothPair = []string{pairFirst, "AA:BB:CC:DD:EE:99"}
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	if _, err := api.selectOutputTarget(ctx, bluetoothPairTargetID); err == nil || saved().Output.TargetID != "local" {
		t.Fatalf("selected an unpaired headphone: %v", err)
	}
}

func TestLateHeadphoneIsReleasedAfterAnotherChoice(t *testing.T) {
	t.Parallel()
	api, runner, saved := pairAPI(t, "bluetooth:"+pairFirst, true, pairFirst)
	runner.onConnect = func(string) { // the user chooses the speaker meanwhile
		settings := saved()
		settings.Output.TargetID = "local"
		if err := api.Store.SaveBoxSettings(settings); err != nil {
			t.Error(err)
		}
	}
	api.ConnectMissingHeadphone()
	if connected, calls := runner.state(); slices.Contains(connected, "02") || !slices.Equal(calls, []string{"connect 02", "disconnect 02"}) {
		t.Fatalf("connected %v, calls %v", connected, calls)
	}
}

func TestHeadphonePairIsThereWhileOneIs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	api, runner, saved := pairAPI(t, "bluetooth:"+pairFirst, true, pairSecond, pairOther)
	source := api.BluetoothMonitorSource()
	check := func(want bool) {
		t.Helper()
		if ok, err := source.SelectedBluetoothAudioConnected(ctx, pairFirst); err != nil || ok != want {
			t.Fatalf("connected %v, %v, want %v", ok, err, want)
		}
	}
	check(true)
	// A third headphone never takes the place of the pair.
	if api.TryBluetoothHandoff(ctx, pairFirst) || saved().Output.TargetID != "bluetooth:"+pairFirst {
		t.Fatal("handoff replaced the pair")
	}
	delete(runner.connected, pairSecond)
	check(false)
	if api.TryBluetoothHandoff(ctx, pairFirst) {
		t.Fatal("handoff replaced the pair")
	}
	runner.off[pairFirst], runner.off[pairSecond] = true, true
	for range 2 {
		short, cancel := context.WithTimeout(ctx, 3500*time.Millisecond)
		_ = source.ConnectBluetoothAudio(short, pairFirst)
		cancel()
	}
	if _, calls := runner.state(); !slices.Contains(calls, "connect 01") || !slices.Contains(calls, "connect 02") {
		t.Fatalf("calls %v", calls)
	}
	// Without an active pair only the selected one counts.
	settings := saved()
	settings.Output.BluetoothPairActive = false
	if err := api.Store.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	runner.connected[pairSecond] = true
	check(false)
}

func TestOutputTargetsShowTheHeadphonePair(t *testing.T) {
	t.Parallel()
	api, runner, _ := pairAPI(t, "bluetooth:"+pairFirst, true, pairFirst, pairSecond)
	show := func(nodes ...string) (pair outputTarget, active []string) {
		t.Helper()
		api.Connectivity = &connectivity.Manager{Runner: runner} // without the cached device list
		api.audioOutput.checked = time.Now().Add(time.Hour)
		api.audioOutput.status = audioOutputStatus{Available: true, Kind: "bluetooth", NodeNames: nodes}
		if len(nodes) == 0 {
			api.audioOutput.status = audioOutputStatus{Available: true, Kind: "speaker", NodeNames: []string{"alsa_output.hat"}}
		}
		targets, err := api.outputTargets(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range targets {
			if target.ID == bluetoothPairTargetID {
				pair = target
			}
			if target.Active {
				active = append(active, target.ID)
			}
		}
		return pair, active
	}
	a, b := "bluez_output.aa_bb_cc_dd_ee_01.1", "bluez_output.aa_bb_cc_dd_ee_02.1"
	if pair, active := show(a, b); !slices.Equal(active, []string{bluetoothPairTargetID}) || !pair.Connected || pair.Name != "Kopfhörer 01 + Kopfhörer 02" {
		t.Fatalf("pair %+v, active %v", pair, active)
	}
	delete(runner.connected, pairFirst)
	if pair, active := show(b); len(active) != 0 || !pair.Preferred || pair.Connected || !pair.Selectable {
		t.Fatalf("pair %+v, active %v", pair, active)
	}
	delete(runner.connected, pairSecond)
	if _, active := show(); !slices.Equal(active, []string{"local"}) {
		t.Fatalf("active %v", active)
	}
	targets, err := api.equalizerTargets(context.Background())
	if err != nil || slices.ContainsFunc(targets, func(target outputTarget) bool { return target.ID == bluetoothPairTargetID }) || len(targets) != 4 {
		t.Fatalf("equalizer targets %+v, %v", targets, err)
	}
}

func TestAdminBluetoothCommandsWithAPair(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, action, address, wantTarget string
		connected                         []string
		wantPair, wantActive              bool
	}{
		{"disconnect the first", "disconnect", pairFirst, "bluetooth:" + pairSecond, []string{pairFirst, pairSecond}, true, false},
		{"disconnect the second", "disconnect", pairSecond, "bluetooth:" + pairFirst, []string{pairFirst, pairSecond}, true, false},
		{"disconnect the last one", "disconnect", pairSecond, "local", []string{pairSecond}, true, false},
		{"connect the second", "connect", pairSecond, "bluetooth:" + pairFirst, []string{pairFirst}, true, true},
		{"remove the second", "remove", pairSecond, "bluetooth:" + pairFirst, []string{pairFirst, pairSecond}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api, _, saved := pairAPI(t, "bluetooth:"+pairFirst, true, tc.connected...)
			body, _ := json.Marshal(map[string]string{"action": tc.action, "address": tc.address})
			request := httptest.NewRequest(http.MethodPost, "/api/connectivity/bluetooth/command", strings.NewReader(string(body)))
			request.Header.Set("Content-Type", "application/json")
			answer := httptest.NewRecorder()
			api.Handler().ServeHTTP(answer, request)
			out := saved().Output
			if answer.Code != 200 || out.TargetID != tc.wantTarget || (len(out.BluetoothPair) == 2) != tc.wantPair || out.BluetoothPairActive != tc.wantActive {
				t.Fatalf("%d %s, output %+v", answer.Code, answer.Body, out)
			}
		})
	}
}

func TestActiveAudioOutputNamesBothHeadphones(t *testing.T) {
	node := func(id int, name, class, description string) map[string]any {
		return map[string]any{"id": id, "type": "PipeWire:Interface:Node", "info": map[string]any{"props": map[string]any{"node.name": name, "media.class": class, "node.description": description}}}
	}
	link := func(to int) map[string]any {
		return map[string]any{"id": 90 + to, "type": "PipeWire:Interface:Link", "info": map[string]any{"output-node-id": 1, "input-node-id": to}}
	}
	raw, _ := json.Marshal([]any{node(1, "mupibox_audio_bus_output", "Stream/Output/Audio", ""), node(5, "bluez_output.AA_01.1", "Audio/Sink", "Rot"),
		node(6, "bluez_output.AA_02.1", "Audio/Sink", "Blau"), link(6), link(5), link(6), link(5)})
	got := parseActiveAudioOutput(raw)
	if got.Name != "Rot + Blau" || got.Kind != "bluetooth" || !slices.Equal(got.NodeNames, []string{"bluez_output.aa_01.1", "bluez_output.aa_02.1"}) {
		t.Fatalf("%+v", got)
	}
}

func TestStaleSettingsFormKeepsTheHeadphonePair(t *testing.T) {
	t.Parallel()
	api, _, saved := pairAPI(t, "bluetooth:"+pairFirst, true, pairFirst, pairSecond)
	settings := saved()
	settings.Output.BluetoothPairActive = false // loaded before the pair was chosen
	settings.Bluetooth.DeviceNames = map[string]string{pairFirst: "Rot"}
	body, _ := json.Marshal(settings)
	request := httptest.NewRequest(http.MethodPut, "/api/admin/settings", strings.NewReader(string(body)))
	request.Header.Set("Content-Type", "application/json")
	answer := httptest.NewRecorder()
	api.Handler().ServeHTTP(answer, request)
	if answer.Code != 200 || saved().Output.BluetoothPartner() != pairSecond {
		t.Fatalf("%d %s, output %+v", answer.Code, answer.Body, saved().Output)
	}
}

func TestChangingThePairReleasesTheOtherHeadphone(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(*store.OutputSettings)
		active bool
		want   []string
	}{
		"pair removed":    {func(o *store.OutputSettings) { o.BluetoothPair, o.BluetoothPairActive = nil, false }, true, []string{"01"}},
		"another partner": {func(o *store.OutputSettings) { o.BluetoothPair[1], o.BluetoothPairActive = pairOther, false }, true, []string{"01"}},
		"nothing changed": {func(*store.OutputSettings) {}, true, []string{"01", "02"}},
		"pair not in use": {func(o *store.OutputSettings) { o.BluetoothPair = nil }, false, []string{"01", "02"}},
	} {
		t.Run(name, func(t *testing.T) {
			api, runner, saved := pairAPI(t, "bluetooth:"+pairFirst, tc.active, pairFirst, pairSecond)
			before, next := saved(), saved()
			tc.change(&next.Output)
			if err := api.Store.SaveBoxSettings(next); err != nil {
				t.Fatal(err)
			}
			api.releaseHeadphones(before.Output)
			if connected, calls := runner.state(); !slices.Equal(connected, tc.want) {
				t.Fatalf("connected %v, want %v, calls %v", connected, tc.want, calls)
			}
		})
	}
}
