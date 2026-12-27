package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"slices"
	"strings"
	"time"

	"mupibox/internal/netguard"
)

// A network change is prepared, applied and confirmed through the system
// agent, which puts the previous configuration back on its own otherwise.

// ErrNetworkUnsupported: there is no system agent or it knows no reversible
// changes, so none can be open.
var ErrNetworkUnsupported = errors.New("network_unsupported")

type changeKey struct{}

// WithNetworkChange marks the network operations of ctx as part of a change.
// The agent refuses all others while a change is open.
func WithNetworkChange(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, changeKey{}, id)
}

func networkChangeID(ctx context.Context) string {
	id, _ := ctx.Value(changeKey{}).(string)
	return id
}

type networkChangeRequest struct {
	Action        string `json:"action"`
	Interface     string `json:"interface,omitempty"`
	Target        string `json:"target,omitempty"`
	Enabled       bool   `json:"enabled"`
	ChangeID      string `json:"change_id,omitempty"`
	WiFiPowerSave bool   `json:"wifi_power_save"`
	IPv4Mode      string `json:"ipv4_mode,omitempty"`
	IPv4Address   string `json:"ipv4_address,omitempty"`
	IPv4Gateway   string `json:"ipv4_gateway,omitempty"`
}

type networkChangeReply struct {
	ID        string           `json:"id"`
	Open      bool             `json:"open"`
	Change    *netguard.Change `json:"change"`
	Connected bool             `json:"connected"`
}

func (m *Manager) networkChange(ctx context.Context, timeout time.Duration, request networkChangeRequest) (networkChangeReply, error) {
	var reply networkChangeReply
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", m.agentSocket())
	if errors.Is(err, os.ErrNotExist) {
		return reply, ErrNetworkUnsupported
	}
	if err != nil {
		return reply, errors.New("system agent unavailable")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if json.NewEncoder(conn).Encode(request) != nil {
		return reply, errors.New("network request failed")
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if json.NewDecoder(conn).Decode(&response) != nil {
		return reply, errors.New("invalid answer of the system agent")
	}
	if !response.OK {
		return reply, agentNetworkError(response.Error)
	}
	if response.Data != "" && json.Unmarshal([]byte(response.Data), &reply) != nil {
		return reply, errors.New("invalid answer of the system agent")
	}
	return reply, nil
}

func agentNetworkError(text string) error {
	if text == "unsupported action" || text == "invalid request" {
		return ErrNetworkUnsupported // an older agent
	}
	for _, known := range []error{netguard.ErrBusy, netguard.ErrUnknown, netguard.ErrTooEarly} {
		if text == known.Error() {
			return known
		}
	}
	return errors.New(text)
}

// BeginNetworkChange copies the current configuration. The change is taken
// back unless FinishNetworkChange and, if asked for, KeepNetworkChange follow.
func (m *Manager) BeginNetworkChange(ctx context.Context, kind, iface string) (string, error) {
	reply, err := m.networkChange(ctx, 45*time.Second, networkChangeRequest{Action: "network-change-begin", Target: kind, Interface: iface})
	return reply.ID, err
}

func (m *Manager) NetworkChangeStep(ctx context.Context, step string) {
	_, _ = m.networkChange(ctx, 5*time.Second, networkChangeRequest{Action: "network-change-step", Target: step, ChangeID: networkChangeID(ctx)})
}

// FinishNetworkChange ends the work. With confirm the change waits for
// KeepNetworkChange, otherwise it is final.
func (m *Manager) FinishNetworkChange(ctx context.Context, confirm bool) error {
	_, err := m.networkChange(ctx, 75*time.Second, networkChangeRequest{Action: "network-change-applied", Enabled: confirm, ChangeID: networkChangeID(ctx)})
	return err
}

func (m *Manager) KeepNetworkChange(ctx context.Context, id string) error {
	_, err := m.networkChange(ctx, 10*time.Second, networkChangeRequest{Action: "network-change-keep", ChangeID: id})
	return err
}

func (m *Manager) RevertNetworkChange(ctx context.Context, id, reason string) error {
	_, err := m.networkChange(ctx, 10*time.Second, networkChangeRequest{Action: "network-change-revert", Target: reason, ChangeID: id})
	return err
}

// NetworkChangeStatus returns the open change, or the last one with open false.
func (m *Manager) NetworkChangeStatus(ctx context.Context) (change *netguard.Change, open bool, err error) {
	reply, err := m.networkChange(ctx, 5*time.Second, networkChangeRequest{Action: "network-change-status"})
	return reply.Change, reply.Open, err
}

// AddNetworkAdapter switches an adapter on next to the main connection. A nil
// config keeps the stored address. It reports whether a network was found.
func (m *Manager) AddNetworkAdapter(ctx context.Context, iface string, powerSave bool, config *IPv4Config) (bool, error) {
	request := networkChangeRequest{Action: "network-add", Interface: iface, WiFiPowerSave: powerSave, ChangeID: networkChangeID(ctx)}
	if config != nil {
		request.IPv4Mode, request.IPv4Address, request.IPv4Gateway = config.Mode, config.Address, config.Gateway
	}
	reply, err := m.networkChange(ctx, 155*time.Second, request)
	return reply.Connected, err
}

func (m *Manager) RemoveNetworkAdapter(ctx context.Context, iface string) error {
	_, err := m.networkChange(ctx, 155*time.Second, networkChangeRequest{Action: "network-remove", Interface: iface, ChangeID: networkChangeID(ctx)})
	return err
}

// SetMainNetworkAdapter makes an adapter that works the main connection. The
// previous one stays on next to it or is switched off.
func (m *Manager) SetMainNetworkAdapter(ctx context.Context, iface string, powerSave, keepPrevious bool) error {
	_, err := m.networkChange(ctx, 155*time.Second, networkChangeRequest{Action: "network-main", Interface: iface, WiFiPowerSave: powerSave,
		Enabled: keepPrevious, ChangeID: networkChangeID(ctx)})
	return err
}

// CheckNetworkPath proves that the gateway answers through this adapter.
func (m *Manager) CheckNetworkPath(ctx context.Context, iface string) error {
	_, err := m.networkChange(ctx, 10*time.Second, networkChangeRequest{Action: "network-path", Interface: iface})
	return err
}

func (m *Manager) isAdditional(name string) bool {
	return InterfaceIsAdditional(m.interfacesDir(), m.networkPath(), name)
}

// Two Wi-Fi adapters have a supplicant each, but share the file with the saved
// networks: whoever saves writes its own list. The one that is behind reads the
// file again before its next change. That interrupts its connection, so it is
// left until then. Both functions need wpaMu; with a single adapter they do
// nothing.
func (m *Manager) markOtherSupplicants(iface string) {
	adapters, err := m.ListWiFiAdapters()
	if err != nil || !slices.ContainsFunc(adapters, func(a WiFiAdapter) bool { return a.Additional }) {
		return
	}
	for _, adapter := range adapters {
		if adapter.Interface != iface && adapter.Managed {
			if m.wpaBehind == nil {
				m.wpaBehind = map[string]bool{}
			}
			m.wpaBehind[adapter.Interface] = true
		}
	}
}

func (m *Manager) refreshSupplicant(ctx context.Context, iface string) error {
	if !m.wpaBehind[iface] {
		return nil
	}
	out, err := m.runner().Run(ctx, "", "wpa_cli", "-i", iface, "reconfigure")
	if err != nil || strings.TrimSpace(out) != "OK" {
		return errors.New("saved Wi-Fi networks could not be read again")
	}
	delete(m.wpaBehind, iface)
	return nil
}
