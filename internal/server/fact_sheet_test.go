package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/netstatus"
	"mupibox/internal/store"
	"mupibox/internal/updater"
)

func TestFactSheetText(t *testing.T) {
	battery, signal := 84, -58
	settings := store.BoxSettings{}
	settings.Display.NativeUIRotation = 90
	settings.MuPiHAT.Enabled = true
	settings.RFID.Enabled = true
	settings.RFID.SelectedReaderType = "rc522"
	settings.Providers.Spotify.Enabled = true
	settings.WiFi.Profiles = map[string]store.WiFiNetworkSettings{"Familie Beispiel": {}}
	text := factSheetText(factSheet{
		Version: "1.2.1-test.8", Channel: "test", Model: "Raspberry Pi 5", OS: "Debian GNU/Linux 13", DietPi: "9.20",
		Update: updater.Status{State: updater.StateDone, TargetVersion: "1.2.1-test.8"}, UpdateAt: time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC),
		Metrics:    systemMetrics{RAMTotalBytes: 4 << 30, DiskTotalBytes: 32 << 30, DiskUsedBytes: 12 << 30, TemperatureC: 47.6, UptimeSeconds: 93780},
		Connectors: []displayConnectorStatus{{ID: "HDMI-A-1"}, {ID: "DSI-1", Connected: true, Modes: []string{"800x480"}}},
		Settings:   settings, Hat: MuPiHATStatus{HardwareAvailable: true, BatteryPercent: &battery, Charging: true},
		Cards: " 0 [vc4hdmi0       ]: vc4-hdmi - vc4-hdmi-0\n                      vc4-hdmi-0\n 1 [MAX98357A      ]: simple-card - MAX98357A\n                      MAX98357A\n",
		Adapters: []netstatus.Adapter{
			{Name: "wlan0", Type: "wifi", Physical: true, State: "connected", MAC: "02:00:00:00:00:01", Gateway: "192.0.2.1",
				IPv4: []netstatus.Address{{Address: "192.0.2.7/24"}}, WiFi: &netstatus.WiFi{SSID: "Familie Beispiel", SignalDBM: &signal, Band: "5 GHz"}},
			{Name: "eth0", Type: "ethernet", Physical: true, State: "disconnected"},
		},
	})
	want := `**MuPiBox NG – Steckbrief**
Version: 1.2.1-test.8 · Kanal test
Letztes Update: 1.2.1-test.8 · fertig · 30.12.2026
Gerät: Raspberry Pi 5 · 4,0 GB RAM
System: Debian GNU/Linux 13 · DietPi 9.20
Laufwerk: 20,0 GB frei von 32,0 GB
Display: DSI-1 800x480 · Drehung 90°
Soundkarte: vc4-hdmi - vc4-hdmi-0 · simple-card - MAX98357A
MuPiHAT: Akku 84 % · lädt
Eingeschaltet: RFID rc522
Dienste: Spotify
Netzwerk: WLAN 5 GHz -58 dBm
Zustand: 48 °C · Laufzeit 1 T 2 Std 3 Min
`
	if text != want {
		t.Fatalf("got:\n%s\nwant:\n%s", text, want)
	}
	for _, private := range []string{"Familie", "192.0.2", "02:00"} {
		if strings.Contains(text, private) {
			t.Errorf("the fact sheet contains %q", private)
		}
	}
}

func TestFactSheetOnABareBox(t *testing.T) {
	text := factSheetText(factSheet{Version: "1.2.1", OS: "unknown", DietPi: "unknown"})
	for _, line := range []string{"System: unbekannt\n", "Display: keins erkannt\n", "Dienste: keine\n", "Netzwerk: unbekannt\n"} {
		if !strings.Contains(text, line) {
			t.Errorf("missing %q in\n%s", line, text)
		}
	}
	if strings.Contains(text, "Update") || strings.Contains(text, "MuPiHAT") {
		t.Errorf("unexpected line in\n%s", text)
	}
}

func TestFactSheetNeedsAnAdminPassword(t *testing.T) {
	a, _ := externalMediaTestAPI(t)
	mux := http.NewServeMux()
	a.registerDiagnosticRoutes(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/admin/diagnostics/fact-sheet", nil))
	if w.Code != http.StatusConflict || strings.Contains(w.Body.String(), "Steckbrief") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}
