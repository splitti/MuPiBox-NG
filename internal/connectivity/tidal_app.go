package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"mupibox/internal/tidalapp"
)

// TIDALApp passes one of the fixed orders to the system agent: status,
// install, start, stop or purge.
func (m *Manager) TIDALApp(ctx context.Context, order string) (tidalapp.Status, error) {
	var status tidalapp.Status
	result, err := m.agentCall(ctx, struct {
		Action string `json:"action"`
	}{Action: "tidal-app-" + order}, 45*time.Second)
	if err != nil {
		return status, err
	}
	if json.Unmarshal([]byte(result.Data), &status) != nil {
		return status, errors.New("invalid answer of the system agent")
	}
	return status, nil
}
