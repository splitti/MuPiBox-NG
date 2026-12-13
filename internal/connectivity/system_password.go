package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"
)

// SetSystemPassword sends the credential change over the local privileged
// system-agent socket. The secret is never persisted by MuPiBox.
func (m *Manager) SetSystemPassword(ctx context.Context, accounts []string, password string) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(15 * time.Second))

	request := struct {
		Action   string   `json:"action"`
		Accounts []string `json:"accounts"`
		Password string   `json:"password"`
	}{
		Action:   "system-password",
		Accounts: accounts,
		Password: password,
	}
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
			response.Error = "system password update failed"
		}
		return errors.New(response.Error)
	}
	return nil
}
