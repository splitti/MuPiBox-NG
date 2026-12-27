package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"mupibox/internal/certificate"
)

// Certificate passes one action on to the system agent, which owns the
// settings and the credentials.
func (m *Manager) Certificate(ctx context.Context, action string, settings *certificate.Settings, enabled bool) (certificate.Status, error) {
	var result certificate.Status
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return result, errors.New("system agent unavailable")
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	request := struct {
		Action   string                `json:"action"`
		Settings *certificate.Settings `json:"certificate_settings,omitempty"`
		Enabled  bool                  `json:"enabled"`
	}{action, settings, enabled}
	if json.NewEncoder(conn).Encode(request) != nil {
		return result, errors.New("certificate request failed")
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if json.NewDecoder(conn).Decode(&response) != nil {
		return result, errors.New("invalid answer of the system agent")
	}
	if !response.OK {
		return result, errors.New(response.Error)
	}
	if json.Unmarshal([]byte(response.Data), &result) != nil {
		return result, errors.New("invalid certificate status")
	}
	return result, nil
}
