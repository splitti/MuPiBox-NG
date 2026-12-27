package connectivity

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"time"
)

// Remove legacy scan_freq restrictions from existing profiles. Mobile
// hotspots and mesh networks may change their channel or frequency band.
var (
	wifiHintPollIdle      = 5 * time.Second
	wifiHintPollConnected = 30 * time.Second
)

var (
	wpaNetworkIDPattern = regexp.MustCompile(`^[0-9]{1,4}$`)
)

type wpaStatus struct {
	State     string
	Frequency string
	NetworkID string
	SSID      string
}

func parseWPAStatus(output string) wpaStatus {
	var status wpaStatus
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "=")
		if !ok {
			continue
		}
		switch key {
		case "wpa_state":
			status.State = value
		case "freq":
			status.Frequency = value
		case "id":
			status.NetworkID = value
		case "ssid":
			status.SSID, _ = DecodeWPASSID(value)
		}
	}
	return status
}

func (m *Manager) wpaStatus(ctx context.Context, iface string) (wpaStatus, error) {
	output, err := m.runner().Run(ctx, "", "wpa_cli", "-i", iface, "status")
	if err != nil {
		return wpaStatus{}, err
	}
	if strings.Contains(output, "Failed to connect") {
		return wpaStatus{}, errors.New("wpa_supplicant is not running on " + iface)
	}
	return parseWPAStatus(output), nil
}

// hintedNetworks lists the saved networks that carry a scan_freq hint.
func (m *Manager) hintedNetworks(ctx context.Context, iface string) ([]string, error) {
	r := m.runner()
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(output, "network id") {
		return nil, errors.New("could not list saved Wi-Fi networks")
	}
	var hinted []string
	for _, entry := range parseWPASavedNetworks(output) {
		if !wpaNetworkIDPattern.MatchString(entry.ID) {
			continue
		}
		value, getErr := r.Run(ctx, "", "wpa_cli", "-i", iface, "get_network", entry.ID, "scan_freq")
		value = strings.TrimSpace(value)
		if getErr != nil {
			return nil, getErr
		}
		if value != "" && value != "FAIL" {
			hinted = append(hinted, entry.ID)
		}
	}
	return hinted, nil
}

// runWPABatch deliberately omits command/output details: callers can pass credentials.
func (m *Manager) runWPABatch(ctx context.Context, iface string, commands []string) error {
	if len(commands) == 0 {
		return nil
	}
	output, err := m.runner().Run(ctx, strings.Join(append(commands, "quit"), "\n")+"\n", "wpa_cli", "-i", iface)
	if err != nil || strings.Contains(output, "FAIL") || strings.Contains(output, "UNKNOWN COMMAND") {
		return errors.New("wpa_supplicant rejected Wi-Fi configuration commands")
	}
	return nil
}

// persistWPA requires wpaMu to be held. NG treats saved infrastructure
// networks as roaming candidates; SELECT_NETWORK only disables alternatives
// temporarily. SAVE_CONFIG serializes the whole running configuration.
// Never save unless re-enabling the alternatives actually succeeded.
func (m *Manager) persistWPA(ctx context.Context, iface string, before, after []string) (err error) {
	if len(after) > 0 {
		defer func() {
			cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err = errors.Join(err, m.runWPABatch(cleanupCtx, iface, after))
		}()
	}
	if err = m.runWPABatch(ctx, iface, before); err != nil {
		return err
	}
	r := m.runner()
	output, runErr := r.Run(ctx, "", "wpa_cli", "-i", iface, "enable_network", "all")
	if runErr != nil || strings.TrimSpace(output) != "OK" {
		return errors.New("wpa_supplicant could not enable saved Wi-Fi networks; configuration not saved")
	}
	output, runErr = r.Run(ctx, "", "wpa_cli", "-i", iface, "save_config")
	if runErr != nil || strings.TrimSpace(output) != "OK" {
		return errors.New("wpa_supplicant could not save Wi-Fi configuration")
	}
	m.markOtherSupplicants(iface)
	return nil
}

func (m *Manager) wpaBatch(ctx context.Context, iface string, commands []string) error {
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	for i, command := range commands {
		if command == "save_config" {
			return m.persistWPA(ctx, iface, commands[:i], commands[i+1:])
		}
	}
	return m.runWPABatch(ctx, iface, commands)
}

// KeepWiFiScanHint migrates old profiles and retries after adapter changes.
// It never writes a new frequency restriction. Query and update network IDs
// under the same lock as explicit connections and profile replacement.
func (m *Manager) KeepWiFiScanHint(ctx context.Context, iface func() string) {
	pendingSave := map[string]bool{}
	for ctx.Err() == nil {
		name := iface()
		wait := wifiHintPollIdle
		if wifiInterfaceName.MatchString(name) {
			m.wpaMu.Lock()
			if ctx.Err() == nil && !m.wpaBehind[name] {
				bounded, cancel := context.WithTimeout(ctx, 5*time.Second)
				hinted, err := m.hintedNetworks(bounded, name)
				if err == nil {
					wait = wifiHintPollConnected
				}
				if err == nil && (len(hinted) > 0 || pendingSave[name]) {
					commands := make([]string, 0, len(hinted))
					for _, id := range hinted {
						commands = append(commands, fmt.Sprintf(`set_network %s scan_freq ""`, id))
					}
					if err = m.persistWPA(bounded, name, commands, nil); err != nil {
						// Retry saving without reloading the supplicant or dropping
						// a working association if persistence temporarily fails.
						pendingSave[name] = true
						wait = wifiHintPollIdle
						log.Printf("Wi-Fi legacy channel restriction could not be removed: %v", err)
					} else {
						delete(pendingSave, name)
						if status, e := m.wpaStatus(bounded, name); e == nil && status.State != "COMPLETED" {
							_, _ = m.runner().Run(bounded, "", "wpa_cli", "-i", name, "scan")
						}
					}
				}
				cancel()
			}
			m.wpaMu.Unlock()
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}
