package connectivity

import (
	"context"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestWPASSIDRoundTrip(t *testing.T) {
	for _, tc := range []struct{ encoded, want string }{
		{"Demo1 net W\\xc3\\xb6rter", "Demo1 net Wörter"},
		{"Familie \\xf0\\x9f\\x8f\\xa0", "Familie 🏠"},
		{"Literal \\\\xc3\\\\xb6", "Literal \\xc3\\xb6"},
		{" \\\"quoted\\\" ", " \"quoted\" "},
		{"A\\tB", "A\tB"},
	} {
		got, ok := DecodeWPASSID(tc.encoded)
		if !ok || got != tc.want {
			t.Fatalf("%q decoded as %q (%t), want %q", tc.encoded, got, ok, tc.want)
		}
		scan := "aa:bb:cc:dd:ee:ff\t5220\t-48\t[WPA2-PSK][ESS]\t" + tc.encoded + "\n"
		networks := parseWPAScan(scan)
		saved := parseWPASavedNetworks("1\t" + tc.encoded + "\tany\t[CURRENT]\n")
		status := parseWPAStatus("id=1\nssid=" + tc.encoded + "\nwpa_state=COMPLETED\n")
		if len(networks) != 1 || networks[0].SSID != tc.want || len(saved) != 1 || saved[0].SSID != tc.want || status.SSID != tc.want {
			t.Fatalf("inconsistent name: scan=%v saved=%v status=%v", networks, saved, status)
		}
	}
	for _, invalid := range []string{"", "A\\xff", "A\\x00", "A\\xg1", "A\\x", "A\\", strings.Repeat("ö", 17)} {
		if _, ok := DecodeWPASSID(invalid); ok {
			t.Fatalf("accepted malformed %q", invalid)
		}
	}
}

func ssidRunner(status string) *fakeRunner {
	return &fakeRunner{paths: map[string]bool{"wpa_cli": true}, outputs: map[string]string{
		"wpa_cli -i wlan0 list_networks":    "network id / ssid / bssid / flags\n0\tHome\tany\t[CURRENT]\n1\tDemo1 net W\\xc3\\xb6rter\tany\t\n2\tDemo1 net W\\xc3\\xb6rter\tany\t\n3\tHandy des K\\\\xc3\\\\xb6nigs\tany\t\n",
		"wpa_cli -i wlan0 add_network":      "4\n",
		"wpa_cli -i wlan0 status":           status,
		"wpa_cli -i wlan0 remove_network 4": "OK\n",
		"wpa_cli -i wlan0 select_network 0": "OK\n",
	}}
}

func TestWPAUnicodeConnectReplacesOnlyExactSSID(t *testing.T) {
	r := ssidRunner("id=4\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n")
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	ssid := "Demo1 net Wörter"
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: ssid, Password: "safe password"}); err != nil {
		t.Fatal(err)
	}
	input := strings.Join(r.inputs, "\n")
	if !strings.Contains(input, "set_network 4 ssid "+hex.EncodeToString([]byte(ssid))) {
		t.Fatal("SSID not encoded as exact bytes")
	}
	if !strings.Contains(input, "remove_network 1\nremove_network 2") || strings.Contains(input, "remove_network 3") || strings.Contains(input, "remove_network 0") {
		t.Fatal("incorrect deduplication")
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "wpa_cli -i wlan0 status\nwpa_cli -i wlan0\nwpa_cli -i wlan0 enable_network all\nwpa_cli -i wlan0 save_config\nwpa_cli -i wlan0 status") {
		t.Fatalf("unsafe order: %s", calls)
	}
	if strings.Contains(calls, "safe password") {
		t.Fatal("password exposed in process arguments")
	}
}

func TestWPARejectsFallbackAndKeepsSavedProfiles(t *testing.T) {
	for _, status := range []string{"id=0\nssid=Home\nwpa_state=COMPLETED\n", "id=4\nssid=Home\nwpa_state=COMPLETED\n", "id=1\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n", "id=4\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=ASSOCIATING\n"} {
		r := ssidRunner(status)
		m := &Manager{Runner: r, WiFiInterface: "wlan0"}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		err := m.connectWPA(ctx, WiFiConnectRequest{SSID: "Demo1 net Wörter", Password: "safe password"}, "wlan0")
		cancel()
		if err == nil {
			t.Fatal("false success on " + status)
		}
		calls := strings.Join(r.calls, "\n")
		inputs := strings.Join(r.inputs, "\n")
		if strings.Contains(calls, "save_config") || strings.Contains(inputs, "remove_network 1") || strings.Contains(inputs, "remove_network 2") || !strings.Contains(calls, "remove_network 4\nwpa_cli -i wlan0 select_network 0\nwpa_cli -i wlan0 enable_network all") {
			t.Fatalf("unsafe rollback %v", r.calls)
		}
	}
}
func TestWPASaveOnlyDoesNotSelect(t *testing.T) {
	r := ssidRunner("id=0\nssid=Home\nwpa_state=COMPLETED\n")
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Demo1 net Wörter", Password: "safe password", SaveOnly: true}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(r.inputs, "\n"), "select_network") || strings.Contains(strings.Join(r.calls, "\n"), " status") {
		t.Fatal("save-only selected network")
	}
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Home", Password: "safe password", SaveOnly: true}); err == nil {
		t.Fatal("save-only would remove current profile")
	}
}

func TestWPAReportsFailureIfAssociationLostAfterSave(t *testing.T) {
	r := ssidRunner("")
	r.outputSequences = map[string][]string{"wpa_cli -i wlan0 status": {
		"id=4\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n",
		"id=0\nssid=Home\nwpa_state=COMPLETED\n",
	}}
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Demo1 net Wörter", Password: "safe password"})
	if err == nil || !strings.Contains(err.Error(), "profile saved") {
		t.Fatalf("expected saved but not connected, got %v", err)
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "save_config") || strings.Contains(calls, "remove_network 4") {
		t.Fatalf("persisted configuration must not be rolled back: %s", calls)
	}
}

func TestWPASaveFailureReloadsAndResolvesPreviousID(t *testing.T) {
	r := ssidRunner("id=4\nssid=Demo1 net W\\xc3\\xb6rter\nwpa_state=COMPLETED\n")
	const list = "wpa_cli -i wlan0 list_networks"
	r.outputSequences = map[string][]string{list: {r.outputs[list], "network id / ssid / bssid / flags\n9\tHome\tany\t\n0\tAnother\tany\t\n"}}
	r.outputs["wpa_cli -i wlan0 save_config"] = "FAIL\n"
	r.outputs["wpa_cli -i wlan0 reconfigure"] = "OK\n"
	r.outputs["wpa_cli -i wlan0 select_network 9"] = "OK\n"
	m := &Manager{Runner: r, WiFiInterface: "wlan0"}
	if err := m.ConnectWiFi(context.Background(), WiFiConnectRequest{SSID: "Demo1 net Wörter", Password: "safe password"}); err == nil {
		t.Fatal("failed persistence reported success")
	}
	calls := strings.Join(r.calls, "\n")
	if !strings.Contains(calls, "reconfigure\nwpa_cli -i wlan0 list_networks\nwpa_cli -i wlan0 select_network 9\nwpa_cli -i wlan0 enable_network all") || strings.Contains(calls, "select_network 0") {
		t.Fatalf("unsafe restore order: %s", calls)
	}
}
