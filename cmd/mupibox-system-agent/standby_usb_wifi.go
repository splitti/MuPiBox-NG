package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// USB Wi-Fi sticks draw about 0.5 W even while idle (box .110, 2026-10-14).
// With the owner's opt-in, standby detaches them from the USB bus and wake
// re-attaches them; the reconnect takes roughly 10-20 seconds, during which
// the box is not reachable over Wi-Fi.

var (
	standbyUSBWiFiState    = "/run/mupibox-system-agent/standby-usb-wifi.json"
	standbySysClassNet     = "/sys/class/net"
	standbyIfdown          = func(ctx context.Context, iface string) error { return runCommand(ctx, "ifdown", "--force", iface) }
	standbyIfup            = func(ctx context.Context, iface string) error { return runCommand(ctx, "ifup", iface) }
	standbyUSBWiFiWait     = 25 * time.Second
	standbyUSBWiFiPoll     = time.Second
	standbyUSBWiFiRestored = func(adapters []standbyUSBAdapter) {} // test hook
)

type standbyUSBAdapter struct {
	Iface  string `json:"iface"`
	Device string `json:"device"` // USB device directory holding "authorized"
}

// usbWiFiAdapters returns the Wi-Fi interfaces that sit on the USB bus. The
// onboard (SDIO) Wi-Fi is never touched.
func usbWiFiAdapters(ifaces []string) []standbyUSBAdapter {
	var out []standbyUSBAdapter
	for _, iface := range ifaces {
		real, err := filepath.EvalSymlinks(filepath.Join(standbySysClassNet, iface, "device"))
		if err != nil || !strings.Contains(real, "/usb") {
			continue
		}
		device := filepath.Dir(real) // ".../1-1.3:1.0" -> ".../1-1.3"
		if _, err := os.Stat(filepath.Join(device, "authorized")); err != nil {
			continue
		}
		out = append(out, standbyUSBAdapter{Iface: iface, Device: device})
	}
	return out
}

func detachUSBWiFi(ctx context.Context, ifaces []string) error {
	adapters := usbWiFiAdapters(ifaces)
	if len(adapters) == 0 {
		return nil
	}
	raw, _ := json.Marshal(adapters)
	if err := os.MkdirAll(filepath.Dir(standbyUSBWiFiState), 0o750); err != nil {
		return err
	}
	if err := os.WriteFile(standbyUSBWiFiState, raw, 0o640); err != nil {
		return err
	}
	var errs []string
	for _, adapter := range adapters {
		_ = standbyIfdown(ctx, adapter.Iface) // a stale lease must not block the detach
		if err := os.WriteFile(filepath.Join(adapter.Device, "authorized"), []byte("0"), 0o644); err != nil {
			errs = append(errs, adapter.Iface+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// reattachUSBWiFi re-authorizes the detached sticks right away and finishes
// the reconnect in the background, so waking the box is not delayed.
func reattachUSBWiFi(wifiPowerSave bool) error {
	raw, err := os.ReadFile(standbyUSBWiFiState)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	_ = os.Remove(standbyUSBWiFiState)
	var adapters []standbyUSBAdapter
	if err := json.Unmarshal(raw, &adapters); err != nil {
		return err
	}
	var errs []string
	for _, adapter := range adapters {
		if err := os.WriteFile(filepath.Join(adapter.Device, "authorized"), []byte("1"), 0o644); err != nil {
			errs = append(errs, adapter.Iface+": "+err.Error())
		}
	}
	go func() {
		for _, adapter := range adapters {
			reconnectUSBWiFi(adapter.Iface, wifiPowerSave)
		}
		standbyUSBWiFiRestored(adapters)
	}()
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// reconnectUSBWiFi waits for the interface; ifupdown's allow-hotplug usually
// brings it up on its own. If it is not up within the wait, it is restarted.
func reconnectUSBWiFi(iface string, wifiPowerSave bool) {
	operstate := filepath.Join(standbySysClassNet, iface, "operstate")
	deadline := time.Now().Add(standbyUSBWiFiWait)
	for time.Now().Before(deadline) {
		if raw, err := os.ReadFile(operstate); err == nil && strings.TrimSpace(string(raw)) == "up" {
			_ = standbySetWiFiPS(context.Background(), iface, wifiPowerSave)
			return
		}
		time.Sleep(standbyUSBWiFiPoll)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	_ = standbyIfdown(ctx, iface)
	if err := standbyIfup(ctx, iface); err != nil {
		log.Printf("standby: USB Wi-Fi %s reconnect failed: %v", iface, err)
		return
	}
	_ = standbySetWiFiPS(ctx, iface, wifiPowerSave)
}
