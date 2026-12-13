package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"mupibox/internal/wireguard"
)

func (m *Manager) WireGuard(ctx context.Context, action string, settings *wireguard.Settings, index *int) (wireguard.Status, error) {
	var result wireguard.Status
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return result, errors.New("system agent unavailable")
	}
	defer conn.Close()
	deadline := time.Now().Add(25 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	req := struct {
		Action   string              `json:"action"`
		Settings *wireguard.Settings `json:"wireguard_settings,omitempty"`
		Index    *int                `json:"wireguard_home_index,omitempty"`
	}{action, settings, index}
	if json.NewEncoder(conn).Encode(req) != nil {
		return result, errors.New("WireGuard request failed")
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if json.NewDecoder(conn).Decode(&response) != nil {
		return result, errors.New("WireGuard agent response failed")
	}
	if !response.OK {
		return result, errors.New(response.Error)
	}
	if json.Unmarshal([]byte(response.Data), &result) != nil {
		return result, errors.New("invalid WireGuard status")
	}
	return result, nil
}
