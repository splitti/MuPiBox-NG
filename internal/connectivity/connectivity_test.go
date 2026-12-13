package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeRunner struct {
	paths           map[string]bool
	outputs         map[string]string
	outputSequences map[string][]string
	errors          map[string]error
	calls           []string
	inputs          []string
}

func TestSetWiFiAdapterStateUsesSystemAgent(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "wlan1")
	if err := os.MkdirAll(filepath.Join(base, "wireless"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(base, "flags"), []byte("0x1002\n"), 0600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{NetworkPath: root, AgentSocket: socket}
	if err = manager.SetWiFiAdapterState(context.Background(), "wlan1", true, false); err != nil {
		t.Fatal(err)
	}
	request := <-received
	if request["action"] != "wifi-state" || request["interface"] != "wlan1" || request["enabled"] != true {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestSetHostnameUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "changed": true})
	}()
	manager := &Manager{AgentSocket: socket}
	changed, err := manager.SetHostname(context.Background(), "mupibox-demo")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	request := <-received
	if request["action"] != "set-hostname" || request["hostname"] != "mupibox-demo" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestSetHostnameSurfacesAgentError(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": false, "error": "invalid hostname"})
	}()
	manager := &Manager{AgentSocket: socket}
	if _, err := manager.SetHostname(context.Background(), "!!!"); err == nil || err.Error() != "invalid hostname" {
		t.Fatalf("expected the agent's error surfaced, got %v", err)
	}
}

func TestSetTimezoneUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true, "changed": true})
	}()
	manager := &Manager{AgentSocket: socket}
	changed, err := manager.SetTimezone(context.Background(), "Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("expected changed=true")
	}
	request := <-received
	if request["action"] != "set-timezone" || request["timezone"] != "Europe/Berlin" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestRestartSpotifyServiceUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err := manager.RestartSpotifyService(context.Background()); err != nil {
		t.Fatal(err)
	}
	if request := <-received; request["action"] != "spotify-restart" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestRestartAudioBusUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err := manager.RestartAudioBus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if request := <-received; request["action"] != "audio-bus-restart" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestMuPiHATTelemetryDecodesAgentResponse(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{
			"ok": true, "data": `{"BatteryVoltageMV":7800,"ChargeState":3,"BatteryPresent":true,"ExternalPowerPresent":true}`,
		})
	}()
	manager := &Manager{AgentSocket: socket}
	telemetry, err := manager.MuPiHATTelemetry(context.Background(), 2, 2200)
	if err != nil {
		t.Fatal(err)
	}
	if telemetry.BatteryVoltageMV != 7800 || !telemetry.BatteryPresent || !telemetry.ExternalPowerPresent {
		t.Fatalf("unexpected telemetry: %#v", telemetry)
	}
	request := <-received
	if request["expected_battery_cells"] != float64(2) {
		t.Fatalf("expected 2S safety hint sent to system agent, got %#v", request)
	}
	if request["input_current_limit_ma"] != float64(2200) {
		t.Fatalf("configured input current limit must reach the system agent, got %#v", request)
	}
}

func TestMuPiHATTelemetrySurfacesUnavailableError(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": false, "error": "mupihat not reachable"})
	}()
	manager := &Manager{AgentSocket: socket}
	if _, err := manager.MuPiHATTelemetry(context.Background(), 2, 0); err == nil || err.Error() != "mupihat not reachable" {
		t.Fatalf("expected the agent's error surfaced, got %v", err)
	}
}

func TestMuPiHATSoftResetUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err := manager.MuPiHATSoftReset(context.Background(), 2, 1790); err != nil {
		t.Fatal(err)
	}
	request := <-received
	if request["action"] != "mupihat-soft-reset" || request["expected_battery_cells"] != float64(2) || request["input_current_limit_ma"] != float64(1790) {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestSchedulePowerUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err = manager.SchedulePower(context.Background(), "reboot"); err != nil {
		t.Fatal(err)
	}
	request := <-received
	if request["action"] != "power" || request["power_action"] != "reboot" {
		t.Fatalf("unexpected agent request: %#v", request)
	}
	if err = manager.SchedulePower(context.Background(), "halt"); err == nil {
		t.Fatal("invalid power action accepted")
	}
}

func (f *fakeRunner) LookPath(name string) (string, error) {
	if f.paths[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New("missing")
}
func (f *fakeRunner) Run(_ context.Context, input, name string, args ...string) (string, error) {
	key := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, key)
	f.inputs = append(f.inputs, input)
	if err, ok := f.errors[key]; ok {
		return "", err
	}
	if outputs := f.outputSequences[key]; len(outputs) > 0 {
		f.outputSequences[key] = outputs[1:]
		return outputs[0], nil
	}
	if output, ok := f.outputs[key]; ok {
		return output, nil
	}
	if strings.HasSuffix(key, " enable_network all") || strings.HasSuffix(key, " save_config") {
		return "OK\n", nil
	}
	return "", nil
}

func TestParseWiFiScans(t *testing.T) {
	nm := parseNMCLI("*:79:WPA2:Home\n:35:WPA2:Guest\\:West\n:62:WPA2:Home\n")
	if len(nm) != 2 || !nm[0].Connected || nm[0].SSID != "Home" || nm[1].SSID != "Guest:West" {
		t.Fatalf("unexpected nmcli scan: %#v", nm)
	}
	wpa := parseWPAScan("bssid / frequency / signal level / flags / ssid\naa:bb:cc:dd:ee:ff\t2412\t-61\t[WPA2-PSK-CCMP][ESS]\thocuspocus\n")
	if len(wpa) != 1 || wpa[0].SSID != "hocuspocus" || wpa[0].SignalPercent != 78 || wpa[0].Security != "WPA/WPA2" {
		t.Fatalf("unexpected wpa scan: %#v", wpa)
	}
}

func TestScanWiFiFallsBackFromEmptyNMCLIToWPA(t *testing.T) {
	resultHeader := "bssid / frequency / signal level / flags / ssid\n"
	runner := &fakeRunner{paths: map[string]bool{"nmcli": true, "wpa_cli": true}, outputs: map[string]string{
		"nmcli -t --escape yes -f IN-USE,SIGNAL,SECURITY,SSID device wifi list --rescan yes ifname wlan0": "",
		"wpa_cli -i wlan0 scan TYPE=ONLY": "OK\n",
	}, outputSequences: map[string][]string{
		"wpa_cli -i wlan0 scan_results": {
			resultHeader + "aa:bb:cc:dd:ee:ff\t2412\t-55\t[WPA2-PSK-CCMP][ESS]\thocuspocus\n",
			resultHeader + "aa:bb:cc:dd:ee:ff\t2412\t-55\t[WPA2-PSK-CCMP][ESS]\thocuspocus\n11:22:33:44:55:66\t2462\t-67\t[WPA2-PSK-CCMP][ESS]\tNachbarn\n",
		},
	}}
	networks, err := (&Manager{Runner: runner, WiFiInterface: "wlan0", NetworkPath: t.TempDir()}).ScanWiFi(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(networks) != 2 || networks[0].SSID != "hocuspocus" || networks[1].SSID != "Nachbarn" {
		t.Fatalf("unexpected networks: %#v", networks)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "wpa_cli -i wlan0 scan_results") {
		t.Fatalf("wpa_cli fallback was not used: %#v", runner.calls)
	}
}

func TestWiFiScanDoesNotReturnStaleCacheBeforeActiveScan(t *testing.T) {
	resultHeader := "bssid / frequency / signal level / flags / ssid\n"
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 scan TYPE=ONLY": "OK\n",
	}, outputSequences: map[string][]string{
		"wpa_cli -i wlan0 scan_results": {
			resultHeader + "aa:bb:cc:dd:ee:ff\t2412\t-55\t[CURRENT][WPA2-PSK-CCMP][ESS]\thocuspocus\n",
			resultHeader + "aa:bb:cc:dd:ee:ff\t2412\t-55\t[CURRENT][WPA2-PSK-CCMP][ESS]\thocuspocus\n11:22:33:44:55:66\t2462\t-60\t[WPA2-PSK-CCMP][ESS]\tKinderzimmer\n",
		},
	}}
	networks, err := (&Manager{Runner: runner, WiFiInterface: "wlan0", NetworkPath: t.TempDir()}).ScanWiFiOn(context.Background(), "wlan0")
	if err != nil {
		t.Fatal(err)
	}
	if len(networks) != 2 {
		t.Fatalf("active scan was not awaited: %#v", networks)
	}
	if len(runner.calls) < 3 || runner.calls[1] != "wpa_cli -i wlan0 scan TYPE=ONLY" {
		t.Fatalf("active scan was not triggered after cache read: %#v", runner.calls)
	}
}

// hangingRunner simulates a fully unresponsive wpa_supplicant control
// socket (Wi-Fi hardware-regression round: even `wpa_cli STATUS` timed
// out on real hardware) -- unlike fakeRunner, it actually respects ctx
// cancellation, so it can exercise ScanWiFiOn's fast-fail path exactly
// the way the real ExecRunner does when its subprocess gets killed on
// context deadline.
type hangingRunner struct{ hasWPA bool }

func (h hangingRunner) LookPath(name string) (string, error) {
	if h.hasWPA && name == "wpa_cli" {
		return "/usr/sbin/wpa_cli", nil
	}
	return "", errors.New("missing")
}
func (h hangingRunner) Run(ctx context.Context, _ string, _ string, _ ...string) (string, error) {
	<-ctx.Done()
	return "", ctx.Err()
}

func TestScanWiFiOnFailsFastForAnUnresponsiveControlSocket(t *testing.T) {
	runner := hangingRunner{hasWPA: true}
	start := time.Now()
	_, err := (&Manager{Runner: runner, WiFiInterface: "wlan0", NetworkPath: t.TempDir()}).ScanWiFiOn(context.Background(), "wlan0")
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected an error for an unresponsive control socket")
	}
	if !strings.Contains(err.Error(), "not responding") {
		t.Fatalf("expected a clear 'not responding' message, got: %v", err)
	}
	// The cache-check timeout is 2s; failing fast means well under the
	// ~14s worst case of the old behaviour (cache + active scan + poll
	// loop all hanging in sequence).
	if elapsed > 4*time.Second {
		t.Fatalf("expected ScanWiFiOn to fail fast instead of exhausting every nested timeout, took %s", elapsed)
	}
}

func TestListWiFiAdapters(t *testing.T) {
	root := t.TempDir()
	for _, adapter := range []struct{ name, mac, driver, state string }{{"wlan0", "00:11:22:33:44:55", "brcmfmac", "up"}, {"wlan1", "02:99:00:00:00:05", "rtl8192cu", "down"}} {
		base := filepath.Join(root, adapter.name)
		if err := os.MkdirAll(filepath.Join(base, "wireless"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(base, "device"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "address"), []byte(adapter.mac+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "operstate"), []byte(adapter.state+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		flags := "0x1002\n"
		if adapter.state == "up" {
			flags = "0x1003\n"
		}
		if err := os.WriteFile(filepath.Join(base, "flags"), []byte(flags), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "device", "uevent"), []byte("DRIVER="+adapter.driver+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	adapters, err := (&Manager{NetworkPath: root}).ListWiFiAdapters()
	if err != nil {
		t.Fatal(err)
	}
	if len(adapters) != 2 || adapters[0].Interface != "wlan0" || adapters[0].Driver != "brcmfmac" || !adapters[0].Active || adapters[1].Active || adapters[1].Interface != "wlan1" || adapters[1].MAC != "02:99:00:00:00:05" {
		t.Fatalf("unexpected adapters: %#v", adapters)
	}
}

func TestConnectWiFiUsesArgumentSafeNMCLI(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"nmcli": true}, outputs: map[string]string{}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	if err := manager.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Kids; network", Password: "safe password"}); err != nil {
		t.Fatal(err)
	}
	call := runner.calls[len(runner.calls)-1]
	if !strings.Contains(call, "nmcli --ask --wait 35 device wifi connect Kids; network ifname wlan0") {
		t.Fatalf("unexpected command: %s", call)
	}
	if runner.inputs[len(runner.inputs)-1] != "safe password\n" {
		t.Fatal("password was not supplied through stdin")
	}
	if err := manager.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "x", Password: "short"}); err == nil {
		t.Fatal("short secured password accepted")
	}
}

func TestConnectWiFiFallsBackFromNMCLIToWPA(t *testing.T) {
	nmCall := "nmcli --ask --wait 35 device wifi connect Home ifname wlan0"
	runner := &fakeRunner{paths: map[string]bool{"nmcli": true, "wpa_cli": true}, errors: map[string]error{nmCall: errors.New("device is not managed")}, outputs: map[string]string{"wpa_cli -i wlan0 add_network": "4\n", "wpa_cli -i wlan0 list_networks": "network id / ssid / bssid / flags\n", "wpa_cli -i wlan0 status": "id=4\nssid=Home\nwpa_state=COMPLETED\n"}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	if err := manager.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Home", Password: "safe password"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "wpa_cli -i wlan0 add_network") {
		t.Fatalf("wpa_cli fallback was not used: %#v", runner.calls)
	}
}

func TestWiFiConnectKeepsOtherSavedProfilesEnabled(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{"wpa_cli -i wlan0 add_network": "4\n", "wpa_cli -i wlan0 list_networks": "network id / ssid / bssid / flags\n", "wpa_cli -i wlan0 status": "id=4\nssid=Parents\nwpa_state=COMPLETED\n"}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	for _, saveOnly := range []bool{false, true} {
		runner.calls, runner.inputs = nil, nil
		if err := manager.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Parents", Password: "secret1234", SaveOnly: saveOnly}); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(runner.inputs, "\n"), "select_network 4") == saveOnly {
			t.Fatal("incorrect network selection for save-only mode")
		}
		if got := strings.Join(runner.calls, "\n"); !strings.Contains(got, "wpa_cli -i wlan0 enable_network all\nwpa_cli -i wlan0 save_config") {
			t.Fatalf("unsafe persistence order: %s", got)
		}
	}
}

func TestWPASaveRequiresSuccessfulEnable(t *testing.T) {
	for _, response := range []string{"FAIL", "", "UNKNOWN COMMAND"} {
		runner := &fakeRunner{outputs: map[string]string{"wpa_cli -i wlan0 enable_network all": response}}
		manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
		err := manager.wpaBatch(context.Background(), "wlan0", []string{"set_network 0 scan_freq 2412", "save_config", `set_network 0 scan_freq ""`})
		if err == nil || strings.Contains(strings.Join(runner.calls, "\n"), "save_config") {
			t.Fatalf("saved despite unsuccessful enable: %q, %v", response, err)
		}
		if !strings.Contains(runner.inputs[len(runner.inputs)-1], `set_network 0 scan_freq ""`) {
			t.Fatal("temporary scan hint was not cleaned up")
		}
	}
}

func TestSyncWiFiProfileIDsRecoversDisabledNetworksWithoutCustomProfiles(t *testing.T) {
	for _, flag := range []string{"[DISABLED]", "", "[TEMP-DISABLED]", "[DISABLED][P2P-PERSISTENT]"} {
		runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
			"wpa_cli -i wlan0 list_networks": "network id / ssid / bssid / flags\n0\tHome\tany\t" + flag + "\n1\tHotspot\tany\t[CURRENT]\n",
		}}
		manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
		if err := manager.SyncWiFiProfileIDs(context.Background(), "", nil); err != nil {
			t.Fatal(err)
		}
		got := strings.Contains(strings.Join(runner.calls, "\n"), "enable_network all\nwpa_cli -i wlan0 save_config")
		if got != (flag == "[DISABLED]") {
			t.Fatalf("unexpected recovery for %q: %v", flag, runner.calls)
		}
	}
}

func TestSavedWiFiNetworksParsesAndDeduplicates(t *testing.T) {
	output := "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n1\tGuest\tany\t\n2\tHome\tany\t\n"
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 list_networks": output,
	}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	networks, err := manager.SavedWiFiNetworks(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(networks) != 2 || networks[0].SSID != "Guest" || networks[1].SSID != "Home" || !networks[1].Current {
		t.Fatalf("unexpected saved networks: %#v", networks)
	}
}

func TestForgetWiFiRemovesMatchingNetworkAndSaves(t *testing.T) {
	output := "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n1\tGuest\tany\t\n"
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 list_networks": output,
	}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	if err := manager.ForgetWiFi(context.Background(), "", "Guest"); err != nil {
		t.Fatal(err)
	}
	if got := runner.inputs[1]; got != "remove_network 1\nquit\n" {
		t.Fatalf("unexpected wpa_cli input: %q", got)
	}
}

func TestWiFiProfileIDIsStableAndInterfaceSafe(t *testing.T) {
	a := WiFiProfileID("hocuspocus_iot")
	b := WiFiProfileID("hocuspocus_iot")
	if a != b || !strings.HasPrefix(a, "mupibox_") || len(a) != len("mupibox_")+12 {
		t.Fatalf("unexpected profile id %q / %q", a, b)
	}
	if a == WiFiProfileID("other") {
		t.Fatal("different SSIDs must not share the same profile id")
	}
}

func TestSyncWiFiProfileIDsSetsIDStrForKnownSSIDs(t *testing.T) {
	list := "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n1\tGuest\tany\t\n"
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 list_networks": list,
	}}
	manager := &Manager{Runner: runner, WiFiInterface: "wlan0"}
	if err := manager.SyncWiFiProfileIDs(context.Background(), "", []WiFiProfileConfig{{SSID: "Home", Mode: "dhcp"}}); err != nil {
		t.Fatal(err)
	}
	input := runner.inputs[1]
	want := "set_network 0 id_str " + strconv.Quote(WiFiProfileID("Home"))
	if !strings.Contains(input, want) || strings.Contains(input, "set_network 1") {
		t.Fatalf("unexpected wpa_cli profile commands: %q", input)
	}
}

func TestBluetoothScanAndCommandValidation(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices":                "Device AA:BB:CC:DD:EE:FF Kids Headphones\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": "Name: Kids Headphones\nPaired: yes\nTrusted: yes\nConnected: no\n",
	}}
	manager := &Manager{Runner: runner}
	devices, err := manager.ScanBluetooth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || !devices[0].Paired || !devices[0].Trusted || devices[0].Connected {
		t.Fatalf("unexpected devices: %#v", devices)
	}
	if err = manager.BluetoothCommand(context.Background(), "connect", "not-a-mac"); err == nil {
		t.Fatal("invalid address accepted")
	}
}

func TestBluetoothScanIncludesNewEventsMissingFromDeviceList(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl --timeout 8 scan on":    "\x1b[0;92m[NEW] Device AA:BB:CC:DD:EE:11 Kids Headphones\x1b[0m\n[CHG] Device AA:BB:CC:DD:EE:11 RSSI: -54\n",
		"bluetoothctl devices":                "",
		"bluetoothctl info AA:BB:CC:DD:EE:11": "Alias: Kids Headphones\nPaired: no\nConnected: no\n",
	}}
	devices, err := (&Manager{Runner: runner}).ScanBluetooth(context.Background())
	if err != nil || len(devices) != 1 || devices[0].Name != "Kids Headphones" || devices[0].Paired {
		t.Fatalf("new devices from discovery events must be visible: %#v, %v", devices, err)
	}
}

func TestBluetoothScanReportsControllerAndScanErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		output string
		err    error
	}{
		{"no-controller", "No default controller available\n", nil},
		{"not-ready", "Failed to start discovery: org.bluez.Error.NotReady\n", nil},
		{"command-error", "", errors.New("bluetoothctl: exit status 1: Failed to start discovery")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			runner := &fakeRunner{
				paths:   map[string]bool{"bluetoothctl": true},
				outputs: map[string]string{"bluetoothctl --timeout 8 scan on": tt.output},
				errors:  map[string]error{},
			}
			if tt.err != nil {
				runner.errors["bluetoothctl --timeout 8 scan on"] = tt.err
			}
			devices, err := (&Manager{Runner: runner}).ScanBluetooth(context.Background())
			if err == nil || len(devices) != 0 || !strings.Contains(err.Error(), "Bluetooth discovery failed") {
				t.Fatalf("scan error must be reported, got %#v, %v", devices, err)
			}
			for _, call := range runner.calls {
				if call == "bluetoothctl devices" {
					t.Fatalf("must not silently list stale devices after failed scan: %#v", runner.calls)
				}
			}
		})
	}
}

func TestBluetoothScanAllowsAlreadyRunningDiscovery(t *testing.T) {
	runner := &fakeRunner{
		paths:   map[string]bool{"bluetoothctl": true},
		errors:  map[string]error{"bluetoothctl --timeout 8 scan on": errors.New("org.bluez.Error.InProgress")},
		outputs: map[string]string{"bluetoothctl devices": "Device 11:22:33:44:55:66 Existing Headset\n"},
	}
	devices, err := (&Manager{Runner: runner}).ScanBluetooth(context.Background())
	if err != nil || len(devices) != 1 {
		t.Fatalf("existing discovery must remain usable: %#v, %v", devices, err)
	}
}

func TestBluetoothPrefersAliasFromInfoOverListName(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices":                "Device 02:99:00:00:00:0E Unknown\n",
		"bluetoothctl info 02:99:00:00:00:0E": "Name: Pixel 9 Pro\nAlias: Ollis Telefon\nPaired: no\nTrusted: no\nConnected: no\n",
	}}
	manager := &Manager{Runner: runner}
	devices, err := manager.ScanBluetooth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 1 || devices[0].Name != "Ollis Telefon" {
		t.Fatalf("expected BlueZ Alias to replace discovery placeholder, got %#v", devices)
	}
}

func TestKnownBluetoothIncludesConnectedDevicesAndDeduplicates(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:01 Speaker\n",
		"bluetoothctl devices Connected":      "Device AA:BB:CC:DD:EE:01 Speaker\nDevice AA:BB:CC:DD:EE:02 Headphones\n",
		"bluetoothctl info AA:BB:CC:DD:EE:01": "Name: Speaker\nPaired: yes\nConnected: yes\n",
		"bluetoothctl info AA:BB:CC:DD:EE:02": "Name: Headphones\nPaired: no\nConnected: yes\n",
	}}
	manager := &Manager{Runner: runner}
	devices, err := manager.KnownBluetooth(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devices) != 2 {
		t.Fatalf("expected two known devices, got %#v", devices)
	}
	if !devices[0].Connected || !devices[1].Connected {
		t.Fatalf("connected devices must stay visible: %#v", devices)
	}
}

// Wi-Fi networking-repair round: with no explicitly configured interface the
// default must be the adapter DietPi actually runs (enabled + supplicant socket),
// whatever its wlanN number -- never a hardcoded "wlan0".
func TestDefaultWiFiInterfaceIsTheEnabledAdapterNotAHardcodedName(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"wlan0", "wlan1"} {
		base := filepath.Join(root, "net", name)
		if err := os.MkdirAll(filepath.Join(base, "wireless"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "flags"), []byte("0x1003\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, "operstate"), []byte("up\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	control := filepath.Join(root, "ctrl")
	interfacesD := filepath.Join(root, "interfaces.d")
	for _, dir := range []string{control, interfacesD} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Only wlan1 is enabled in DietPi and has a running supplicant.
	if err := os.WriteFile(filepath.Join(control, "wlan1"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(interfacesD, "wlan1.conf"), []byte("allow-hotplug wlan1\niface wlan1 inet dhcp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := &Manager{NetworkPath: filepath.Join(root, "net"), ControlPath: control, InterfacesDir: interfacesD, InterfacesFile: filepath.Join(root, "none"), IPv4Lookup: func(string) bool { return false }}
	if got := manager.wifiInterface(); got != "wlan1" {
		t.Fatalf("expected the DietPi-enabled adapter wlan1, got %q", got)
	}
	if got := (&Manager{NetworkPath: filepath.Join(root, "empty")}).wifiInterface(); got != "" {
		t.Fatalf("expected no default adapter (and no invented name) without hardware, got %q", got)
	}
	if _, err := (&Manager{NetworkPath: filepath.Join(root, "empty")}).ScanWiFiOn(context.Background(), ""); err == nil || !strings.Contains(err.Error(), "no Wi-Fi adapter") {
		t.Fatalf("expected a clear 'no Wi-Fi adapter' error, got %v", err)
	}
}

func TestMarkCurrentWPAFlagsTheAssociatedSSID(t *testing.T) {
	runner := &fakeRunner{outputs: map[string]string{
		"wpa_cli -i wlan0 status": "bssid=aa\nssid=Home\nwpa_state=COMPLETED\n",
	}}
	m := &Manager{Runner: runner}
	got := m.markCurrentWPA(context.Background(), []WiFiNetwork{{SSID: "Other", Connected: true}, {SSID: "Home"}}, "wlan0")
	if got[0].Connected || !got[1].Connected {
		t.Fatalf("only the associated SSID may be marked connected: %+v", got)
	}
	runner.outputs["wpa_cli -i wlan0 status"] = "ssid=Home\nwpa_state=SCANNING\n"
	got = m.markCurrentWPA(context.Background(), []WiFiNetwork{{SSID: "Home", Connected: true}}, "wlan0")
	if got[0].Connected {
		t.Fatal("a non-COMPLETED supplicant state must not mark a network connected")
	}
}

// DietPi/ifupdown only bring an interface up at boot for auto / allow-auto /
// allow-hotplug. A bare "hotplug <if>" line (what DietPi 10.7.2 writes for
// --hotplug) is ignored by ifupdown and must never count as enabled.
func TestDietPiEnabledOnlyForValidBootDirectives(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]bool{
		"allow-hotplug":  true,
		"auto":           true,
		"allow-auto":     true,
		"hotplug":        false,
		"#allow-hotplug": false,
	}
	i := 0
	for directive, want := range cases {
		name := fmt.Sprintf("wlan%d", i)
		i++
		content := directive + " " + name + "\niface " + name + " inet dhcp\nwpa-conf /etc/wpa_supplicant/wpa_supplicant.conf\n"
		if err := os.WriteFile(filepath.Join(dir, name+".conf"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := DietPiInterfaceEnabled(dir, filepath.Join(dir, "none"), name); got != want {
			t.Errorf("%q: enabled=%v, want %v", directive, got, want)
		}
	}
}

func TestBluetoothErrorKeepsOnlyTheFailureLine(t *testing.T) {
	raw := "\x1b[0;92mNEW\x1b[0m Device 02:99:00:00:00:12 S55 F0F8 LE\n\x1b[0;93mCHG\x1b[0m Device 02:99:00:00:00:04 Connected: no\nAttempting to pair with 02:99:00:00:00:04\nFailed to pair: org.bluez.Error.AuthenticationFailed\n"
	got := bluetoothError(raw).Error()
	if got != "Failed to pair: org.bluez.Error.AuthenticationFailed" {
		t.Fatalf("unexpected error text %q", got)
	}
	if got := bluetoothError("\x1b[0;92mNEW\x1b[0m Device AA:BB:CC:DD:EE:FF X\n").Error(); strings.Contains(got, "\x1b") || got == "" {
		t.Fatalf("escape codes must be stripped, got %q", got)
	}
	if got := bluetoothError(""); got == nil || got.Error() == "" {
		t.Fatal("empty output must still give a message")
	}
}

func TestBluetoothPairRefreshesDiscoveryBeforePairing(t *testing.T) {
	bluetoothConnectDelay = 0
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{}}
	manager := &Manager{Runner: runner}
	if err := manager.BluetoothCommand(context.Background(), "pair", "02:99:00:00:00:03"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"bluetoothctl pairable on",
		"bluetoothctl --timeout 10 scan on",
		"bluetoothctl --timeout 30 pair 02:99:00:00:00:03",
		"bluetoothctl trust 02:99:00:00:00:03",
		"bluetoothctl connect 02:99:00:00:00:03",
	}
	if strings.Join(runner.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

func TestBluetoothConnectRetriesAfterPairing(t *testing.T) {
	bluetoothConnectDelay = 0
	key := "bluetoothctl connect AA:BB:CC:DD:EE:FF"
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{}, outputSequences: map[string][]string{
		key: {"Failed to connect: org.bluez.Error.Failed\n", "Connection successful\n"},
	}}
	manager := &Manager{Runner: runner}
	if err := manager.BluetoothCommand(context.Background(), "connect", "aa:bb:cc:dd:ee:ff"); err != nil {
		t.Fatalf("expected retry to succeed, got %v", err)
	}
	if n := strings.Count(strings.Join(runner.calls, "|"), key); n != 2 {
		t.Fatalf("expected 2 connect attempts, got %d", n)
	}
}

func TestBluetoothConnectReportsLostKey(t *testing.T) {
	bluetoothConnectDelay = 0
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl connect AA:BB:CC:DD:EE:FF": "Failed to connect: org.bluez.Error.Failed br-connection-key-missing\n",
	}}
	manager := &Manager{Runner: runner}
	err := manager.BluetoothCommand(context.Background(), "connect", "AA:BB:CC:DD:EE:FF")
	if err == nil || !strings.Contains(err.Error(), "pairing key") {
		t.Fatalf("expected lost-key hint, got %v", err)
	}
}

func TestConnectedBluetoothAudioNeedsAudioSink(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices Connected":      "Device 11:22:33:44:55:66 Keyboard\nDevice 02:99:00:00:00:04 Jabra\n",
		"bluetoothctl info 11:22:33:44:55:66": "Name: Keyboard\n\tUUID: Human Interface Device (00001124-0000-1000-8000-00805f9b34fb)\n",
		"bluetoothctl info 02:99:00:00:00:04": "Name: Jabra\n\tUUID: Audio Sink                (0000110b-0000-1000-8000-00805f9b34fb)\n",
	}}
	manager := &Manager{Runner: runner}
	got, err := manager.ConnectedBluetoothAudio(context.Background())
	if err != nil || got != "02:99:00:00:00:04" {
		t.Fatalf("got %q, %v", got, err)
	}
	runner.outputs["bluetoothctl devices Connected"] = "Device 11:22:33:44:55:66 Keyboard\n"
	if got, _ = manager.ConnectedBluetoothAudio(context.Background()); got != "" {
		t.Fatalf("a keyboard is not an audio output, got %q", got)
	}
}

func TestConnectTrustedBluetoothAudioSkipsUntrustedAndConnected(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices Paired":         "Device 02:99:00:00:00:08 Untrusted\nDevice 02:99:00:00:00:09 Trusted\n",
		"bluetoothctl info 02:99:00:00:00:08": "Trusted: no\nConnected: no\n\tUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
		"bluetoothctl info 02:99:00:00:00:09": "Trusted: yes\nConnected: no\n\tUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
	}}
	manager := &Manager{Runner: runner}
	if err := manager.ConnectTrustedBluetoothAudio(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "|")
	if strings.Contains(joined, "connect 02:99:00:00:00:08") || !strings.Contains(joined, "--timeout 10 connect 02:99:00:00:00:09") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

func TestMaxDefaultSinkVolumeUsesThePrivatePipeWireDir(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"wpctl": true}, outputs: map[string]string{}}
	manager := &Manager{Runner: runner}
	if err := manager.MaxDefaultSinkVolume(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"env XDG_RUNTIME_DIR=/run/mupibox-pipewire wpctl set-volume @DEFAULT_AUDIO_SINK@ 1.0",
		"env XDG_RUNTIME_DIR=/run/mupibox-pipewire wpctl set-mute @DEFAULT_AUDIO_SINK@ 0",
	}
	if strings.Join(runner.calls, "|") != strings.Join(want, "|") {
		t.Fatalf("unexpected calls %v", runner.calls)
	}
}

func TestNASMountPathLivesOutsideSambaTree(t *testing.T) {
	path, err := NASMountPath("home-nas")
	if err != nil {
		t.Fatal(err)
	}
	want := "/var/lib/mupibox-ng/mounts/nas/home-nas"
	if path != want {
		t.Fatalf("path=%q want=%q", path, want)
	}
	if strings.HasPrefix(filepath.Clean(path)+string(filepath.Separator), filepath.Clean("/srv/mupibox")+string(filepath.Separator)) {
		t.Fatalf("NAS mount must not live below Samba tree: %q", path)
	}
}

func TestSetSendspinServiceUsesSystemAgent(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan map[string]any, 1)
	go func() {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			return
		}
		defer connection.Close()
		var request map[string]any
		_ = json.NewDecoder(connection).Decode(&request)
		received <- request
		_ = json.NewEncoder(connection).Encode(map[string]any{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err := manager.SetSendspinService(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	request := <-received
	if request["action"] != "sendspin-service" || request["enabled"] != true {
		t.Fatalf("unexpected agent request: %#v", request)
	}
}

func TestKnownBluetoothIsCachedAndDroppedByCommands(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:01 Speaker\n",
		"bluetoothctl info AA:BB:CC:DD:EE:01": "Name: Speaker\nPaired: yes\nConnected: no\n",
	}}
	manager := &Manager{Runner: runner}
	for i := 0; i < 5; i++ {
		devices, err := manager.KnownBluetooth(context.Background())
		if err != nil || len(devices) != 1 {
			t.Fatalf("poll %d: %v %#v", i, err, devices)
		}
		// Callers rename devices in place; that must never leak into the cache.
		devices[0].Name = "renamed"
	}
	if len(runner.calls) != 3 {
		t.Fatalf("five polls must cost one refresh (paired, connected, info), got %v", runner.calls)
	}
	devices, _ := manager.KnownBluetooth(context.Background())
	if devices[0].Name != "Speaker" {
		t.Fatalf("cache returned a caller-modified slice: %#v", devices)
	}

	if err := manager.BluetoothCommand(context.Background(), "connect", "AA:BB:CC:DD:EE:01"); err != nil {
		t.Fatal(err)
	}
	before := len(runner.calls)
	if _, err := manager.KnownBluetooth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) <= before {
		t.Fatal("a Bluetooth command must drop the cached device list")
	}

	manager.btAt = time.Now().Add(-knownBluetoothTTL - time.Second)
	before = len(runner.calls)
	if _, err := manager.KnownBluetooth(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(runner.calls) <= before {
		t.Fatal("an expired cache entry must be refreshed")
	}
}

func TestSelectedBluetoothAudioConnectedChecksRequestedAddress(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl devices Connected":      "Device 11:22:33:44:55:66 DemoN Speaker\nDevice AA:BB:CC:DD:EE:FF Selected Speaker\n",
		"bluetoothctl info AA:BB:CC:DD:EE:FF": "Connected: yes\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
	}}
	manager := &Manager{Runner: runner}
	active, err := manager.SelectedBluetoothAudioConnected(context.Background(), "aa:bb:cc:dd:ee:ff")
	if err != nil || !active {
		t.Fatalf("selected speaker connected: active=%v err=%v", active, err)
	}
	active, err = manager.SelectedBluetoothAudioConnected(context.Background(), "02:99:00:00:00:11")
	if err != nil || active {
		t.Fatalf("other device must not be considered connected: active=%v err=%v", active, err)
	}
	runner.outputs["bluetoothctl devices Connected"] = "Device 11:22:33:44:55:66 DemoN Speaker\n"
	active, err = manager.SelectedBluetoothAudioConnected(context.Background(), "AA:BB:CC:DD:EE:FF")
	if err != nil || active {
		t.Fatalf("selected device disconnected: active=%v err=%v", active, err)
	}
}

// BlueZ was Busy for the first power-on after service startup on a test box.
// A second attempt should succeed without a manual UI retry.
func TestBluetoothPowerRetriesBusyAtStartup(t *testing.T) {
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputSequences: map[string][]string{
		"bluetoothctl power on": {"Failed to set power on: org.bluez.Error.Busy", "Changing power on succeeded"},
	}}
	manager := &Manager{Runner: r}
	if err := manager.SetBluetoothPower(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if len(r.calls) != 2 || r.calls[0] != "bluetoothctl power on" || r.calls[1] != "bluetoothctl power on" {
		t.Fatalf("expected exactly two power attempts: %#v", r.calls)
	}
}

func TestBluetoothPowerDoesNotRetryOtherErrors(t *testing.T) {
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		"bluetoothctl power on": "Failed to set power on: org.bluez.Error.NotReady",
	}}
	manager := &Manager{Runner: r}
	if err := manager.SetBluetoothPower(context.Background(), true); err == nil {
		t.Fatal("expected actionable NotReady error")
	}
	if len(r.calls) != 1 {
		t.Fatalf("unexpected repeated command: %#v", r.calls)
	}
}

func TestBluetoothPairRetriesTransientBlueZBusyOnce(t *testing.T) {
	bluetoothConnectDelay = 0
	key := "bluetoothctl --timeout 30 pair AA:BB:CC:DD:EE:FF"
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputSequences: map[string][]string{
		key: {"Failed to pair: org.bluez.Error.Busy", "Pairing successful"},
	}}
	manager := &Manager{Runner: r}
	if err := manager.BluetoothCommand(context.Background(), "pair", "AA:BB:CC:DD:EE:FF"); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(strings.Join(r.calls, "|"), key); n != 2 {
		t.Fatalf("pair should retry once after Busy: calls %v", r.calls)
	}
}
func TestBluetoothPairDoesNotRepeatAuthenticationFailure(t *testing.T) {
	key := "bluetoothctl --timeout 30 pair AA:BB:CC:DD:EE:FF"
	r := &fakeRunner{paths: map[string]bool{"bluetoothctl": true}, outputs: map[string]string{
		key: "Failed to pair: org.bluez.Error.AuthenticationFailed",
	}}
	manager := &Manager{Runner: r}
	if err := manager.BluetoothCommand(context.Background(), "pair", "AA:BB:CC:DD:EE:FF"); err == nil {
		t.Fatal("expected authentication failure")
	}
	if n := strings.Count(strings.Join(r.calls, "|"), key); n != 1 {
		t.Fatalf("authentication failure retried: calls %v", r.calls)
	}
}

func TestBluetoothAudioSinkReadyWaitsForMatchingA2DP(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"pw-dump": true}, outputs: map[string]string{
		"env XDG_RUNTIME_DIR=/run/mupibox-pipewire PIPEWIRE_RUNTIME_DIR=/run/mupibox-pipewire pw-dump": `[{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound.stereo-fallback"}}},{"info":{"props":{"media.class":"Stream/Output/Audio","node.name":"bluez_output.AA_BB_CC_DD_EE_FF.1"}}}]`,
	}}
	manager := &Manager{Runner: runner}
	ready, err := manager.BluetoothAudioSinkReady(context.Background(), "AA:BB:CC:DD:EE:FF")
	if err != nil || ready {
		t.Fatalf("premature connected sink: ready=%t error=%v", ready, err)
	}
	runner.outputs["env XDG_RUNTIME_DIR=/run/mupibox-pipewire PIPEWIRE_RUNTIME_DIR=/run/mupibox-pipewire pw-dump"] = `[{"info":{"props":{"media.class":"Audio/Sink","node.name":"bluez_output.AA_BB_CC_DD_EE_FF.1"}}}]`
	ready, err = manager.BluetoothAudioSinkReady(context.Background(), "AA:BB:CC:DD:EE:FF")
	if err != nil || !ready {
		t.Fatalf("correct sink not recognised: ready=%t error=%v", ready, err)
	}
	ready, err = manager.BluetoothAudioSinkReady(context.Background(), "11:22:33:44:55:66")
	if err != nil || ready {
		t.Fatalf("wrong headset hijacked route: ready=%t error=%v", ready, err)
	}
}

func TestRetargetAudioBusUsesNonDestructiveAgentAction(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "agent.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	received := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var req struct {
			Action string `json:"action"`
		}
		_ = json.NewDecoder(conn).Decode(&req)
		received <- req.Action
		_ = json.NewEncoder(conn).Encode(map[string]bool{"ok": true})
	}()
	manager := &Manager{AgentSocket: socket}
	if err := manager.RetargetAudioBus(context.Background()); err != nil {
		t.Fatal(err)
	}
	if action := <-received; action != "audio-bus-retarget" {
		t.Fatalf("unexpected agent action: %s", action)
	}
}

func TestBluetoothBatteryPercentParsesBlueZAndDoesNotInventLevels(t *testing.T) {
	tests := []struct {
		info string
		want *int
	}{
		{"Battery Percentage: 0x00 (0)\n", intPointer(0)},
		{"Battery Percentage: 0x64 (100)\n", intPointer(100)},
		{"Battery Percentage: 55\n", intPointer(55)},
		{"Battery Percentage: 0x65 (101)\n", nil},
		{"Battery Percentage: -1\n", nil},
		{"Battery Percentage: not available\n", nil},
		{"Connected: yes\n", nil},
	}
	for _, tt := range tests {
		got := parseBluetoothBatteryPercent(tt.info)
		if (got == nil) != (tt.want == nil) || (got != nil && *got != *tt.want) {
			t.Errorf("%q: battery=%v, want=%v", tt.info, got, tt.want)
		}
	}
}

func intPointer(value int) *int { return &value }

func TestBluetoothBatteryPercentQueriesBlueZBattery1OverDBus(t *testing.T) {
	key := "busctl --system --timeout=500ms get-property org.bluez /org/bluez/hci0/dev_AA_BB_CC_DD_EE_FF org.bluez.Battery1 Percentage"
	runner := &fakeRunner{
		paths: map[string]bool{"bluetoothctl": true, "busctl": true},
		outputs: map[string]string{
			"bluetoothctl devices Paired":         "Device AA:BB:CC:DD:EE:FF JBL JR310BT\n",
			"bluetoothctl devices Connected":      "Device AA:BB:CC:DD:EE:FF JBL JR310BT\n",
			"bluetoothctl info AA:BB:CC:DD:EE:FF": "Paired: yes\nConnected: yes\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n",
			key:                                   "y 73\n",
		},
	}
	manager := &Manager{Runner: runner}
	devices, err := manager.KnownBluetooth(context.Background())
	if err != nil || len(devices) != 1 || devices[0].BatteryPercent == nil || *devices[0].BatteryPercent != 73 {
		t.Fatalf("got %#v, err %v", devices, err)
	}
	// No DBus lookup on a disconnected device.
	runner.outputs["bluetoothctl info AA:BB:CC:DD:EE:FF"] = "Paired: yes\nConnected: no\nUUID: Audio Sink (0000110b-0000-1000-8000-00805f9b34fb)\n"
	manager.invalidateBluetoothCache()
	before := len(runner.calls)
	devices, err = manager.KnownBluetooth(context.Background())
	if err != nil || len(devices) != 1 || devices[0].BatteryPercent != nil {
		t.Fatalf("disconnected device must not show stale battery: %#v, %v", devices, err)
	}
	for _, call := range runner.calls[before:] {
		if strings.HasPrefix(call, "busctl ") {
			t.Fatalf("unexpected battery lookup while disconnected: %s", call)
		}
	}
}

func TestBluetoothBatteryAbsentIfBlueZDoesNotSupportBattery1(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"busctl": true}}
	got := bluetoothBatteryPercent(context.Background(), runner, "AA:BB:CC:DD:EE:FF", "Connected: yes")
	if got != nil {
		t.Fatalf("unsupported Battery1 must be absent, got %v", *got)
	}
}

func TestWiFiConnectionStatusDoesNotScan(t *testing.T) {
	runner := &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 status": "ssid=Home\n" + "wpa_state=COMPLETED\n",
	}}
	m := &Manager{Runner: runner}
	status, err := m.WiFiConnectionStatus(context.Background(), "wlan0")
	if err != nil || !status.Connected || status.SSID != "Home" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	runner.outputs["wpa_cli -i wlan0 status"] = "ssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n"
	status, err = m.WiFiConnectionStatus(context.Background(), "wlan0")
	if err != nil || !status.Connected || status.SSID != "Demo1 net Wörter" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	runner.outputs["wpa_cli -i wlan0 status"] = "ssid=Home\nwpa_state=SCANNING\n"
	status, err = m.WiFiConnectionStatus(context.Background(), "wlan0")
	if err != nil || status.Connected || status.SSID != "" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if len(runner.calls) != 3 {
		t.Fatalf("unexpected commands %v", runner.calls)
	}
	for _, call := range runner.calls {
		if call != "wpa_cli -i wlan0 status" {
			t.Fatal(call)
		}
	}
	if _, err := m.WiFiConnectionStatus(context.Background(), "wlan0;bad"); err == nil {
		t.Fatal("invalid interface accepted")
	}
}
func TestWiFiConnectionStatusNMCLIUsesCache(t *testing.T) {
	cmd := "nmcli -t --escape yes -f IN-USE,SIGNAL,SECURITY,SSID device wifi list --rescan no ifname wlan0"
	runner := &fakeRunner{paths: map[string]bool{"nmcli": true}, outputs: map[string]string{cmd: "*:80:WPA2:Home\n"}}
	status, err := (&Manager{Runner: runner}).WiFiConnectionStatus(context.Background(), "wlan0")
	if err != nil || !status.Connected || status.SSID != "Home" || len(runner.calls) != 1 || runner.calls[0] != cmd {
		t.Fatalf("status=%+v err=%v calls=%v", status, err, runner.calls)
	}
}

func TestSavedWiFiPriorityPersistsOnlyExactSSID(t *testing.T) {
	r := ssidRunner("")
	r.outputs["wpa_cli -i wlan0 get_network 1 priority"] = "0\n"
	r.outputs["wpa_cli -i wlan0 get_network 2 priority"] = "5\n"
	r.outputs["wpa_cli -i wlan0 get_network 0 priority"] = "25\n"
	r.outputs["wpa_cli -i wlan0 get_network 3 priority"] = "2\n"
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	networks, err := m.SavedWiFiNetworksWithPriority(context.Background(), "wlan0")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, network := range networks {
		if network.SSID == "Demo1 net Wörter" {
			found = true
			if network.Priority == nil || *network.Priority != 5 {
				t.Fatalf("priority=%+v", network)
			}
		}
	}
	if !found {
		t.Fatal("missing SSID")
	}
	r.calls = nil
	r.inputs = nil
	if err = m.SetSavedWiFiPriority(context.Background(), "wlan0", "Demo1 net Wörter", 50); err != nil {
		t.Fatal(err)
	}
	commands := strings.Join(r.inputs, "\n")
	if !strings.Contains(commands, "set_network 1 priority 50\nset_network 2 priority 50") || strings.Contains(commands, "set_network 0") || strings.Contains(commands, "set_network 3") {
		t.Fatalf("commands=%s", commands)
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "enable_network all\nwpa_cli -i wlan0 save_config") || strings.Contains(calls, "select_network") || strings.Contains(calls, "reassociate") {
		t.Fatalf("calls=%s", calls)
	}
	if err = m.SetSavedWiFiPriority(context.Background(), "wlan0", "Home", 101); err == nil {
		t.Fatal("invalid priority accepted")
	}
}
func TestSavedWiFiPriorityRollsBackOnSaveFailure(t *testing.T) {
	r := ssidRunner("")
	r.outputs["wpa_cli -i wlan0 get_network 1 priority"] = "10"
	r.outputs["wpa_cli -i wlan0 get_network 2 priority"] = "20"
	r.outputs["wpa_cli -i wlan0 save_config"] = "FAIL"
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	if err := m.SetSavedWiFiPriority(context.Background(), "wlan0", "Demo1 net Wörter", 50); err == nil {
		t.Fatal("save failure hidden")
	}
	commands := strings.Join(r.inputs, "\n")
	if !strings.Contains(commands, "set_network 1 priority 10\nset_network 2 priority 20") {
		t.Fatalf("rollback missing: %s", commands)
	}
}
func TestReplacingWiFiProfilePreservesPriority(t *testing.T) {
	r := ssidRunner("id=4\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n")
	r.outputs["wpa_cli -i wlan0 get_network 1 priority"] = "10"
	r.outputs["wpa_cli -i wlan0 get_network 2 priority"] = "25"
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Demo1 net Wörter", Password: "safe password"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(r.inputs, "\n"), "set_network 4 priority 25") {
		t.Fatal("priority lost")
	}
}
