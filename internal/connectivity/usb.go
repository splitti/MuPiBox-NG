package connectivity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"time"
)

// USBMountRoot is where the system agent mounts USB media, one directory per ID.
const USBMountRoot = "/run/mupibox-usb"

// USBMedium is one USB volume the system itself does not use.
type USBMedium struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Filesystem string `json:"filesystem"`
	SizeBytes  int64  `json:"size_bytes"`
	Supported  bool   `json:"supported"`
	Mounted    bool   `json:"mounted"`
}

func (m *Manager) USBMedia(ctx context.Context) ([]USBMedium, error) {
	data, err := m.usbAgent(ctx, "usb-list", "")
	if err != nil {
		return nil, err
	}
	media := []USBMedium{}
	return media, json.Unmarshal([]byte(data), &media)
}

func (m *Manager) MountUSB(ctx context.Context, id string) error {
	_, err := m.usbAgent(ctx, "usb-mount", id)
	return err
}

func (m *Manager) UnmountUSB(ctx context.Context, id string) error {
	_, err := m.usbAgent(ctx, "usb-unmount", id)
	return err
}

// USBMounted reports whether the medium is mounted right now.
func USBMounted(id string) (bool, error) { return mountedAt(filepath.Join(USBMountRoot, id)) }

func (m *Manager) usbAgent(ctx context.Context, action, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return "", fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	stop := context.AfterFunc(ctx, func() { _ = connection.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	if err := json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
		USBID  string `json:"usb_id,omitempty"`
	}{action, id}); err != nil {
		return "", err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if err := json.NewDecoder(connection).Decode(&response); err != nil {
		return "", fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		return "", errors.New(response.Error)
	}
	return response.Data, nil
}
