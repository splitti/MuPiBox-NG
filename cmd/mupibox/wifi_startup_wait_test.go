package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

func TestStartupWaitsForALatePreferredWiFiAdapter(t *testing.T) {
	onboard := connectivity.WiFiAdapter{Interface: "wlan0", MAC: "02:99:00:00:00:0f", Onboard: true, Enabled: true}
	usb := connectivity.WiFiAdapter{Interface: "wlan1", MAC: "02:99:00:00:00:06"}
	var calls atomic.Int32
	list := func() ([]connectivity.WiFiAdapter, error) {
		// The USB stick registers on the third look, like on test-device where it
		// appeared ~1 s after the backend first asked.
		if calls.Add(1) < 3 {
			return []connectivity.WiFiAdapter{onboard}, nil
		}
		return []connectivity.WiFiAdapter{onboard, usb}, nil
	}
	settings := store.WiFiSettings{PrimaryMAC: "02:99:00:00:00:06", PrimaryInterface: "wlan1"}
	adapters, err := waitForPreferredWiFiAdapter(context.Background(), list, settings, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if preferred, _, _ := preferredWiFiTargets(adapters, settings.PrimaryMAC, settings.PrimaryInterface); preferred != "wlan1" {
		t.Fatalf("preferred=%q after %d looks, want wlan1", preferred, calls.Load())
	}
}

func TestStartupStopsWaitingForAMissingWiFiAdapter(t *testing.T) {
	list := func() ([]connectivity.WiFiAdapter, error) {
		return []connectivity.WiFiAdapter{{Interface: "wlan0", MAC: "02:99:00:00:00:0f", Onboard: true}}, nil
	}
	started := time.Now()
	adapters, err := waitForPreferredWiFiAdapter(context.Background(), list, store.WiFiSettings{PrimaryMAC: "02:99:00:00:00:06"}, 1500*time.Millisecond)
	if err != nil || len(adapters) != 1 {
		t.Fatalf("adapters=%v err=%v", adapters, err)
	}
	if elapsed := time.Since(started); elapsed < time.Second || elapsed > 4*time.Second {
		t.Fatalf("waited %s for an unplugged adapter", elapsed)
	}
}

// TestAgentWPACLIRepliesReachTheSandbox guards the cause of spurious Wi-Fi
// fallbacks: with PrivateTmp, wpa_cli's default reply socket in /tmp is
// invisible to wpa_supplicant, so the agent must use its runtime directory.
func TestAgentWPACLIRepliesReachTheSandbox(t *testing.T) {
	unit := string(mustReadFile(t, "../../deploy/mupibox-system-agent.service"))
	source := string(mustReadFile(t, "../../cmd/mupibox-system-agent/network_gateway.go"))
	if !strings.Contains(unit, "PrivateTmp=true") || !strings.Contains(unit, "RuntimeDirectory=mupibox-system-agent") {
		t.Fatal("unit changed: re-check where wpa_cli may put its reply socket")
	}
	if !strings.Contains(source, `"wpa_cli", "-s", wpaClientSocketDir`) || !strings.Contains(source, `wpaClientSocketDir = "/run/mupibox-system-agent"`) {
		t.Fatal("the agent's wpa_cli must put its reply socket into the runtime directory")
	}
	for _, file := range []string{"main.go", "wifi.go", "network_gateway.go", "bootloader.go"} {
		text := string(mustReadFile(t, "../../cmd/mupibox-system-agent/"+file))
		if strings.Count(text, `"wpa_cli"`) != strings.Count(text, `"wpa_cli", "-s", wpaClientSocketDir`) {
			t.Fatalf("%s runs wpa_cli without the sandbox-safe reply socket", file)
		}
	}
}
