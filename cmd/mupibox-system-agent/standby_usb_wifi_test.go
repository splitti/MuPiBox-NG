package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// fakeUSBWiFiSysfs builds wlan1 on USB (device 1-1.3) and wlan0 on SDIO.
func fakeUSBWiFiSysfs(t *testing.T) (usbDevice string) {
	t.Helper()
	root := t.TempDir()
	usbDevice = filepath.Join(root, "devices", "platform", "usb1", "1-1", "1-1.3")
	usbIface := filepath.Join(usbDevice, "1-1.3:1.0")
	sdio := filepath.Join(root, "devices", "platform", "mmc1", "mmc1:0001:1")
	for _, dir := range []string{usbIface, sdio} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(usbDevice, "authorized"), []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	net := filepath.Join(root, "class", "net")
	for iface, target := range map[string]string{"wlan1": usbIface, "wlan0": sdio} {
		if err := os.MkdirAll(filepath.Join(net, iface), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(net, iface, "device")); err != nil {
			t.Fatal(err)
		}
	}
	oldNet, oldState, oldDown, oldUp, oldWait, oldPoll, oldHook := standbySysClassNet, standbyUSBWiFiState, standbyIfdown, standbyIfup, standbyUSBWiFiWait, standbyUSBWiFiPoll, standbyUSBWiFiRestored
	standbySysClassNet = net
	standbyUSBWiFiState = filepath.Join(root, "run", "standby-usb-wifi.json")
	standbyIfdown = func(context.Context, string) error { return nil }
	standbyIfup = func(context.Context, string) error { return nil }
	standbyUSBWiFiWait, standbyUSBWiFiPoll = 2*time.Second, 10*time.Millisecond
	t.Cleanup(func() {
		standbySysClassNet, standbyUSBWiFiState, standbyIfdown, standbyIfup, standbyUSBWiFiWait, standbyUSBWiFiPoll, standbyUSBWiFiRestored = oldNet, oldState, oldDown, oldUp, oldWait, oldPoll, oldHook
	})
	return usbDevice
}

func TestStandbyDetachesOnlyUSBWiFiAndReattachesIt(t *testing.T) {
	fakeStandbyHost(t)
	usbDevice := fakeUSBWiFiSysfs(t)
	standbyWiFiIfaces = func() []string { return []string{"wlan0", "wlan1"} }
	// The reconnect runs in a goroutine; record power-save calls safely.
	var psMu sync.Mutex
	var psCalls []string
	standbySetWiFiPS = func(_ context.Context, iface string, on bool) error {
		psMu.Lock()
		defer psMu.Unlock()
		state := "off"
		if on {
			state = "on"
		}
		psCalls = append(psCalls, iface+" "+state)
		return nil
	}

	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true, USBWiFiOff: true}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(usbDevice, "authorized")); string(raw) != "0" {
		t.Fatalf("USB stick still authorized: %q", raw)
	}
	if _, err := os.Stat(standbyUSBWiFiState); err != nil {
		t.Fatalf("detached adapters must be remembered for wake: %v", err)
	}

	// The re-attached stick comes up; the reconnect must apply power save.
	if err := os.WriteFile(filepath.Join(standbySysClassNet, "wlan1", "operstate"), []byte("up\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan []standbyUSBAdapter, 1)
	standbyUSBWiFiRestored = func(a []standbyUSBAdapter) { done <- a }
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: false, WiFiPowerSave: false}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(usbDevice, "authorized")); string(raw) != "1" {
		t.Fatalf("USB stick not re-authorized on wake: %q", raw)
	}
	select {
	case adapters := <-done:
		if len(adapters) != 1 || adapters[0].Iface != "wlan1" {
			t.Fatalf("restored %v", adapters)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reconnect did not finish")
	}
	psMu.Lock()
	last := psCalls[len(psCalls)-1]
	psMu.Unlock()
	if last != "wlan1 off" {
		t.Fatalf("power save of the reconnected stick not restored: %v", psCalls)
	}
	if _, err := os.Stat(standbyUSBWiFiState); !os.IsNotExist(err) {
		t.Fatal("state file must be removed after wake")
	}
}

func TestStandbyKeepsUSBWiFiWithoutOptIn(t *testing.T) {
	fakeStandbyHost(t)
	usbDevice := fakeUSBWiFiSysfs(t)
	standbyWiFiIfaces = func() []string { return []string{"wlan1"} }
	if err := setStandbyHost(context.Background(), standbyHostRequest{Active: true}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(filepath.Join(usbDevice, "authorized")); string(raw) != "1" {
		t.Fatalf("USB stick detached without opt-in: %q", raw)
	}
}
