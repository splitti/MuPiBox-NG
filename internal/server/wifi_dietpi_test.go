package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

type wifiAPIFixture struct {
	api     *API
	db      *store.Store
	ipv4    map[string]bool
	runner  *connectivityRunner
	mu      sync.Mutex
	actions []string
}

// adapter describes one fake wireless interface: bus decides onboard/external.
type fakeAdapter struct {
	name, mac, bus string
	enabled        bool
}

func newWiFiAPIFixture(t *testing.T, adapters []fakeAdapter, primaryMAC string) *wifiAPIFixture {
	t.Helper()
	dir := t.TempDir()
	sys := filepath.Join(dir, "net")
	interfacesD := filepath.Join(dir, "interfaces.d")
	if err := os.MkdirAll(interfacesD, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, a := range adapters {
		base := filepath.Join(sys, a.name)
		for _, sub := range []string{"wireless", "device"} {
			if err := os.MkdirAll(filepath.Join(base, sub), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("/sys/bus/"+a.bus, filepath.Join(base, "device", "subsystem")); err != nil {
			t.Fatal(err)
		}
		for file, content := range map[string]string{"address": a.mac + "\n", "operstate": "up\n", "flags": "0x1003\n"} {
			if err := os.WriteFile(filepath.Join(base, file), []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		// A control socket file marks a running (DietPi-owned) supplicant.
		control := filepath.Join(dir, "ctrl")
		if err := os.MkdirAll(control, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(control, a.name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
		if a.enabled {
			if err := os.WriteFile(filepath.Join(interfacesD, a.name+".conf"), []byte("allow-hotplug "+a.name+"\niface "+a.name+" inet dhcp\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := &wifiAPIFixture{ipv4: map[string]bool{}}
	socket := filepath.Join(dir, "agent.sock")
	listener, err := net.Listen("unix", socket)
	if errors.Is(err, syscall.EPERM) {
		t.Skip("Unix sockets are unavailable in this test sandbox")
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			var request struct {
				Action    string `json:"action"`
				Interface string `json:"interface"`
				Enabled   bool   `json:"enabled"`
			}
			_ = json.NewDecoder(conn).Decode(&request)
			f.mu.Lock()
			if request.Action != "network-change-status" { // only asks
				f.actions = append(f.actions, request.Action+":"+request.Interface)
			}
			f.mu.Unlock()
			_, _ = conn.Write([]byte(`{"ok":true}` + "\n"))
			conn.Close()
		}
	}()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	settings := store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100, UISize: "normal"}, Theme: "modern-dark", WiFi: store.WiFiSettings{PrimaryMAC: primaryMAC}}
	if err = db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	f.db = db
	f.runner = &connectivityRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{}}
	f.api = &API{Store: db, Connectivity: &connectivity.Manager{
		Runner: f.runner, NetworkPath: sys, ControlPath: filepath.Join(dir, "ctrl"), AgentSocket: socket,
		InterfacesDir: interfacesD, InterfacesFile: filepath.Join(dir, "no-main"),
		IPv4Lookup: func(name string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.ipv4[name] },
	}}
	return f
}

func (f *wifiAPIFixture) do(method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.api.Handler().ServeHTTP(rec, req)
	return rec
}

func (f *wifiAPIFixture) actionLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.actions...)
}

func TestAdapterListReflectsDietPiStateAndHardwareIdentity(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{
		{"wlan0", "02:99:00:00:00:10", "sdio", true},
		{"wlan1", "02:99:00:00:00:01", "usb", false},
	}, "")
	f.ipv4["wlan0"] = true
	rec := f.do("GET", "/api/connectivity/wifi/adapters", "")
	var body struct {
		Adapters []connectivity.WiFiAdapter `json:"adapters"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
		t.Fatalf("status=%d err=%v body=%s", rec.Code, err, rec.Body.String())
	}
	byName := map[string]connectivity.WiFiAdapter{}
	for _, a := range body.Adapters {
		byName[a.Interface] = a
	}
	if a := byName["wlan0"]; !a.Onboard || a.Bus != "sdio" || !a.Enabled || !a.Connected {
		t.Fatalf("wlan0 should be onboard/enabled/connected: %+v", a)
	}
	if a := byName["wlan1"]; a.Onboard || a.Bus != "usb" || a.Enabled || a.Connected {
		t.Fatalf("wlan1 should be an external, disabled, unconnected adapter: %+v", a)
	}
}

// The preference follows the hardware (MAC), not the interface number.
func TestPreferredAdapterFollowsMACWhenInterfaceNumbersChange(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{
		{"wlan0", "02:99:00:00:00:01", "usb", true},
		{"wlan1", "02:99:00:00:00:10", "sdio", false},
	}, "02:99:00:00:00:10") // the onboard chip, which is wlan1 this boot
	rec := f.do("GET", "/api/connectivity/wifi/adapters", "")
	var body struct {
		Primary string `json:"primary_interface"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Primary != "wlan1" {
		t.Fatalf("expected the MAC-preferred (onboard) adapter wlan1 as primary, got %q", body.Primary)
	}
}

func TestScanAutoEnablesDietPiDisabledAdapterForLANFirstSetup(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{{"wlan0", "02:99:00:00:00:0a", "sdio", false}}, "")
	f.runner.paths["nmcli"] = true
	f.runner.outputs["nmcli -t --escape yes -f IN-USE,SIGNAL,SECURITY,SSID device wifi list --rescan yes ifname wlan0"] = "*:80:WPA2:Home\n"

	rec := f.do("GET", "/api/connectivity/wifi?interface=auto", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ssid":"Home"`) {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	if got := f.actionLog(); len(got) == 0 || got[0] != "wifi-state:wlan0" {
		t.Fatalf("disabled Wi-Fi must be enabled automatically before scanning: %v", got)
	}
}

func TestDisableOnboardRequiresAConnectedExternalAdapter(t *testing.T) {
	adapters := []fakeAdapter{
		{"wlan0", "02:99:00:00:00:10", "sdio", true},
		{"wlan1", "02:99:00:00:00:01", "usb", true},
	}
	body := `{"primary_interface":"wlan1","disable_onboard":true}`

	f := newWiFiAPIFixture(t, adapters, "")
	rec := f.do("PUT", "/api/connectivity/wifi/preferences", body)
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 while the USB adapter is not connected, got %d %s", rec.Code, rec.Body.String())
	}
	if got := f.actionLog(); len(got) != 0 {
		t.Fatalf("no agent action may run for a refused request: %v", got)
	}
	if saved, _, _ := f.db.LoadBoxSettings(); saved.WiFi.DisableOnboard {
		t.Fatal("refused request must not persist DisableOnboard")
	}

	f.ipv4["wlan1"] = true
	rec = f.do("PUT", "/api/connectivity/wifi/preferences", body)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"restart_required":false`) {
		t.Fatalf("expected 202 without a reboot requirement, got %d %s", rec.Code, rec.Body.String())
	}
	saved, _, _ := f.db.LoadBoxSettings()
	if !saved.WiFi.DisableOnboard || saved.WiFi.PrimaryMAC != "02:99:00:00:00:01" || len(saved.WiFi.DisabledInterfaces) != 0 {
		t.Fatalf("unexpected saved settings: %+v", saved.WiFi)
	}
	if got := f.actionLog(); len(got) == 0 || got[0] != "wifi-onboard:" {
		t.Fatalf("expected the onboard change to go through the system agent first: %v", got)
	}
}

func TestDisableOnboardIsRefusedWhenTheOnboardAdapterIsSelected(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{
		{"wlan0", "02:99:00:00:00:10", "sdio", true},
		{"wlan1", "02:99:00:00:00:01", "usb", true},
	}, "")
	f.ipv4["wlan0"] = true
	rec := f.do("PUT", "/api/connectivity/wifi/preferences", `{"primary_interface":"wlan0","disable_onboard":true}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d %s", rec.Code, rec.Body.String())
	}
}

func TestOnboardIdentificationDoesNotDependOnTheDriverName(t *testing.T) {
	// Same hardware bus rules apply whichever driver reports itself: a fixture
	// without any driver link still classifies by bus.
	f := newWiFiAPIFixture(t, []fakeAdapter{{"wlan7", "aa:bb:cc:dd:ee:01", "usb", true}, {"wlan3", "aa:bb:cc:dd:ee:02", "mmc", true}}, "")
	adapters, err := f.api.Connectivity.ListWiFiAdapters()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range adapters {
		if a.Driver != "" {
			t.Fatalf("fixture must not provide a driver, got %q", a.Driver)
		}
		if want := a.Interface == "wlan3"; a.Onboard != want {
			t.Fatalf("%s onboard=%v want %v", a.Interface, a.Onboard, want)
		}
	}
}

// Preferred != active: a preferred external adapter that is enabled but has no
// address (the failed-boot rtl8192cu) must not be reported as the current
// adapter while the onboard adapter carries the working connection.
func TestSavedWiFiProfileLifecycleIsIndependentFromAdapterPreference(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{{"wlan0", "02:99:00:00:00:10", "sdio", true}}, "02:99:00:00:00:10")
	f.runner.outputs["wpa_cli -i wlan0 list_networks"] = "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n"

	rec := f.do("GET", "/api/connectivity/wifi/saved?interface=wlan0", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ssid":"Home"`) || !strings.Contains(rec.Body.String(), `"mode":"dhcp"`) {
		t.Fatalf("saved Wi-Fi list status=%d body=%s", rec.Code, rec.Body.String())
	}

	rec = f.do("PUT", "/api/connectivity/wifi/saved/profile", `{"ssid":"Home","interface":"wlan0","ipv4":{"mode":"static","address":"192.168.249.77/23","gateway":"192.168.249.1","dns":["192.168.249.6"]}}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("save profile status=%d body=%s", rec.Code, rec.Body.String())
	}
	saved, _, err := f.db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	profile := saved.WiFi.Profiles["Home"]
	if profile.Mode != "static" || profile.Address != "192.168.249.77/23" || saved.WiFi.PrimaryMAC != "02:99:00:00:00:10" {
		t.Fatalf("profile or adapter preference changed incorrectly: profile=%+v wifi=%+v", profile, saved.WiFi)
	}
	if actions := f.actionLog(); len(actions) == 0 || actions[len(actions)-1] != "wifi-profiles:" {
		t.Fatalf("profile configuration must be sent to the privileged agent: %v", actions)
	}

	rec = f.do("DELETE", "/api/connectivity/wifi/saved", `{"ssid":"Home","interface":"wlan0"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("forget Wi-Fi status=%d body=%s", rec.Code, rec.Body.String())
	}
	saved, _, err = f.db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.WiFi.Profiles["Home"]; ok {
		t.Fatalf("forgotten Wi-Fi profile still persisted: %+v", saved.WiFi.Profiles)
	}
	if saved.WiFi.PrimaryMAC != "02:99:00:00:00:10" {
		t.Fatalf("forgetting a network must not change adapter preference: %+v", saved.WiFi)
	}
}

func TestPreferredAdapterWithoutAPathIsNotReportedAsSelected(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{
		{"wlan0", "02:99:00:00:00:01", "usb", true},
		{"wlan1", "02:99:00:00:00:10", "sdio", true},
	}, "02:99:00:00:00:01")
	f.ipv4["wlan1"] = true // only the onboard adapter has an address
	rec := f.do("GET", "/api/connectivity/wifi/adapters", "")
	var body struct {
		Adapters []connectivity.WiFiAdapter `json:"adapters"`
		Selected string                     `json:"selected_interface"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Selected != "wlan1" {
		t.Fatalf("the working adapter must be selected, got %q", body.Selected)
	}
	for _, a := range body.Adapters {
		if a.Interface == "wlan0" && (!a.Preferred || a.Selected) {
			t.Fatalf("preferred-but-not-working adapter must be preferred=true selected=false: %+v", a)
		}
		if a.Interface == "wlan1" && (a.Preferred || !a.Selected) {
			t.Fatalf("working adapter must be selected=true preferred=false: %+v", a)
		}
	}
	// and when the preferred adapter works, it stays the selected one
	f.ipv4["wlan0"] = true
	rec = f.do("GET", "/api/connectivity/wifi/adapters", "")
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	if body.Selected != "wlan0" {
		t.Fatalf("a working preferred adapter must be selected, got %q", body.Selected)
	}
}

func TestWiFiAssociationAndPriorityEndpoints(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{{"wlan0", "02:98:00:00:00:07", "sdio", true}}, "")
	f.runner.outputs["wpa_cli -i wlan0 status"] = "ssid=Home\nwpa_state=COMPLETED\n"
	f.runner.outputs["wpa_cli -i wlan0 list_networks"] = "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n"
	f.runner.outputs["wpa_cli -i wlan0 get_network 0 priority"] = "0"
	rec := f.do("GET", "/api/connectivity/wifi/status?interface=wlan0", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ssid":"Home"`) || !strings.Contains(rec.Body.String(), `"connected":true`) {
		t.Fatalf("status=%d %s", rec.Code, rec.Body.String())
	}
	rec = f.do("GET", "/api/connectivity/wifi/saved?interface=wlan0", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"priority":0`) {
		t.Fatalf("status=%d %s", rec.Code, rec.Body.String())
	}
	for _, body := range []string{`{"ssid":"Home","interface":"wlan0"}`, `{"ssid":"Home","interface":"wlan0","priority":101}`, `{"ssid":"Home","interface":"wlan0","priority":-1}`} {
		rec = f.do("PUT", "/api/connectivity/wifi/saved/priority", body)
		if rec.Code != 400 {
			t.Fatalf("invalid priority status=%d", rec.Code)
		}
	}
	rec = f.do("PUT", "/api/connectivity/wifi/saved/priority", `{"ssid":"Home","interface":"wlan0","priority":50}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"priority":50`) {
		t.Fatalf("status=%d %s", rec.Code, rec.Body.String())
	}
}

func TestTouchScanReportsActualSavedSSIDsAndRejectsMissingProfile(t *testing.T) {
	f := newWiFiAPIFixture(t, []fakeAdapter{{"wlan0", "02:98:00:00:00:07", "sdio", true}}, "")
	f.runner.paths["nmcli"] = true
	f.runner.outputs["nmcli -t --escape yes -f IN-USE,SIGNAL,SECURITY,SSID device wifi list --rescan yes ifname wlan0"] = "*:80:WPA2:Home\n:70:WPA2:Demo1 net Wörter\n:60:WPA2:Other\n"
	f.runner.outputs["wpa_cli -i wlan0 list_networks"] = "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n1\tDemo1 net W\\xc3\\xb6rter\tany\t\n"
	rec := f.do("GET", "/api/connectivity/wifi?interface=wlan0", "")
	var data struct {
		Saved []string `json:"saved_ssids"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil || rec.Code != 200 || len(data.Saved) != 2 || data.Saved[0] != "Demo1 net Wörter" || data.Saved[1] != "Home" {
		t.Fatalf("scan status=%d saved=%v err=%v", rec.Code, data.Saved, err)
	}
	rec = f.do("POST", "/api/connectivity/wifi/connect", `{"ssid":"Other","interface":"wlan0","use_saved":true}`)
	if rec.Code != 502 || strings.Contains(strings.Join(f.runner.calls, "\n"), "add_network") {
		t.Fatalf("missing saved profile must not create an open network: status=%d", rec.Code)
	}
}
