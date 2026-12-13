package connectivity

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSavedWiFiUsesExistingUnicodeProfileWithoutCredentials(t *testing.T) {
	r := ssidRunner("id=1\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n")
	r.outputSequences = map[string][]string{"wpa_cli -i wlan0 status": {"id=0\nssid=Home\nwpa_state=COMPLETED\n", r.outputs["wpa_cli -i wlan0 status"]}}
	r.outputs["wpa_cli -i wlan0 select_network 1"] = "OK\n"
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Demo1 net Wörter", UseSaved: true}); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "select_network 1") || !strings.Contains(calls, "enable_network all") {
		t.Fatal(calls)
	}
	for _, forbidden := range []string{"add_network", "remove_network", "save_config", "get_network", "set_network"} {
		if strings.Contains(calls, forbidden) || strings.Contains(strings.Join(r.inputs, "\n"), forbidden) {
			t.Fatal("mutated saved profile: " + forbidden)
		}
	}
}

func TestSavedWiFiFailureRestoresPreviousProfile(t *testing.T) {
	r := ssidRunner("id=0\nssid=Home\nwpa_state=COMPLETED\n")
	r.outputs["wpa_cli -i wlan0 select_network 1"] = "OK\n"
	m := &Manager{Runner: r}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := m.connectSavedWPA(ctx, "Demo1 net Wörter", "wlan0"); err == nil {
		t.Fatal("false success")
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "select_network 0\nwpa_cli -i wlan0 enable_network all") || strings.Contains(calls, "remove_network") || strings.Contains(calls, "save_config") {
		t.Fatal(calls)
	}
}

func TestSavedWiFiMissingAndConflictingRequestDoNotCreateProfiles(t *testing.T) {
	r := ssidRunner("")
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	for _, req := range []WiFiConnectRequest{
		{SSID: "Unknown", UseSaved: true},
		{SSID: "Home", UseSaved: true, Password: "new password"},
		{SSID: "Home", UseSaved: true, SaveOnly: true},
	} {
		if err := m.ConnectWiFi(context.Background(), req); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	calls := strings.Join(r.calls, "\n")
	if strings.Contains(calls, "add_network") || strings.Contains(calls, "select_network") {
		t.Fatal(calls)
	}
}
