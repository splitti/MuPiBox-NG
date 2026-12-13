package connectivity

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Select an existing profile without ever reading or changing its credentials.
func (m *Manager) connectSavedWPA(ctx context.Context, ssid, iface string) (err error) {
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	r := m.runner()
	out, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil || !strings.HasPrefix(out, "network id") {
		return errors.New("could not list saved Wi-Fi networks")
	}
	var selected, previous string
	for _, entry := range parseWPASavedNetworks(out) {
		if entry.Current {
			previous = entry.ID
		}
		if entry.SSID == ssid && (selected == "" || entry.Current) {
			selected = entry.ID
		}
	}
	if selected == "" {
		return errors.New("saved Wi-Fi profile not found")
	}
	if status, e := m.wpaStatus(ctx, iface); e == nil && status.State == "COMPLETED" && status.NetworkID == selected && status.SSID == ssid {
		return nil
	}
	monitor := m.openWPAEventMonitor(iface)
	defer monitor.close()
	command := func(c context.Context, args ...string) error {
		out, e := r.Run(c, "", "wpa_cli", append([]string{"-i", iface}, args...)...)
		if e != nil || strings.TrimSpace(out) != "OK" {
			return errors.New("saved Wi-Fi selection command failed")
		}
		return nil
	}
	// Restore the previous connection on every failure, including when
	// re-enabling roaming candidates changes the association unexpectedly.
	defer func() {
		if err == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if previous != "" {
			err = errors.Join(err, command(cleanup, "select_network", previous))
		}
		err = errors.Join(err, command(cleanup, "enable_network", "all"))
	}()
	if err = command(ctx, "select_network", selected); err != nil {
		return err
	}
	if err = m.waitWPASelection(ctx, iface, selected, ssid, monitor); err != nil {
		return err
	}
	if err = command(ctx, "enable_network", "all"); err != nil {
		return err
	}
	status, statusErr := m.wpaStatus(ctx, iface)
	if statusErr != nil || status.State != "COMPLETED" || status.NetworkID != selected || status.SSID != ssid {
		return errors.New("saved Wi-Fi profile is no longer connected")
	}
	return nil
}
