package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func (m *Manager) ListNetworkAdapters() ([]NetworkAdapter, error) {
	wifi, err := m.ListWiFiAdapters()
	if err != nil {
		return nil, err
	}
	result := make([]NetworkAdapter, 0, len(wifi)+1)
	seen := map[string]bool{}
	for _, adapter := range wifi {
		seen[adapter.Interface] = true
		result = append(result, NetworkAdapter{
			Interface: adapter.Interface, MAC: adapter.MAC, Driver: adapter.Driver,
			State: adapter.State, Kind: "wifi", Bus: adapter.Bus, Onboard: adapter.Onboard,
			Enabled: adapter.Enabled, Connected: adapter.Connected, Additional: adapter.Additional,
		})
	}
	entries, err := os.ReadDir(m.networkPath())
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		name := entry.Name()
		if seen[name] || !strings.HasPrefix(name, "eth") {
			continue
		}
		base := filepath.Join(m.networkPath(), name)
		if _, err = os.Stat(filepath.Join(base, "device")); err != nil {
			continue
		}
		if strings.TrimSpace(readTrimmed(filepath.Join(base, "type"))) != "1" {
			continue
		}
		driver := ""
		if target, linkErr := filepath.EvalSymlinks(filepath.Join(base, "device", "driver")); linkErr == nil {
			driver = filepath.Base(target)
		}
		result = append(result, NetworkAdapter{
			Interface:  name,
			MAC:        readTrimmed(filepath.Join(base, "address")),
			Driver:     driver,
			State:      readTrimmed(filepath.Join(base, "operstate")),
			Kind:       "ethernet",
			Bus:        AdapterBus(m.networkPath(), name),
			Enabled:    DietPiInterfaceEnabled(m.interfacesDir(), m.interfacesFile(), name),
			Connected:  m.hasIPv4(name),
			Additional: m.isAdditional(name),
		})
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Kind != result[j].Kind {
			return result[i].Kind == "wifi"
		}
		if result[i].Onboard != result[j].Onboard {
			return result[i].Onboard
		}
		return result[i].Interface < result[j].Interface
	})
	return result, nil
}

func (m *Manager) SelectNetworkAdapter(ctx context.Context, iface string, powerSave bool) error {
	iface = strings.TrimSpace(iface)
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid network interface")
	}
	found := false
	adapters, err := m.ListNetworkAdapters()
	if err != nil {
		return err
	}
	for _, adapter := range adapters {
		if adapter.Interface == iface {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unknown network adapter %s", iface)
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(125 * time.Second))
	request := struct {
		Action        string `json:"action"`
		Interface     string `json:"interface"`
		WiFiPowerSave bool   `json:"wifi_power_save"`
	}{Action: "network-select", Interface: iface, WiFiPowerSave: powerSave}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "network adapter switch failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ApplyWiFiStability(ctx context.Context, disableRTW88DeepLPS bool) (bool, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	request := struct {
		Action              string `json:"action"`
		DisableRTW88DeepLPS bool   `json:"disable_rtw88_deep_lps"`
	}{Action: "wifi-stability", DisableRTW88DeepLPS: disableRTW88DeepLPS}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "Wi-Fi stability update failed"
		}
		return false, errors.New(response.Error)
	}
	return response.Changed, nil
}
