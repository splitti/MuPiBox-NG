package connectivity

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const NASMountRoot = "/var/lib/mupibox-ng/mounts/nas"

var nasMountIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type NASMountRequest struct {
	ID          string
	Protocol    string // smb (default) or webdav
	URL         string // webdav only
	InsecureTLS bool   // webdav only
	Server      string
	Share       string
	Username    string
	Domain      string
	Password    string
	Guest       bool
}

func NASMountPath(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !nasMountIDPattern.MatchString(id) {
		return "", fmt.Errorf("invalid NAS id %q", id)
	}
	return filepath.Join(NASMountRoot, id), nil
}

func (m *Manager) MountNAS(ctx context.Context, request NASMountRequest) error {
	if _, err := NASMountPath(request.ID); err != nil {
		return err
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(25 * time.Second))
	payload := struct {
		Action   string `json:"action"`
		NASID    string `json:"nas_id"`
		Server   string `json:"nas_server"`
		Share    string `json:"nas_share"`
		Username string `json:"nas_username,omitempty"`
		Domain   string `json:"nas_domain,omitempty"`
		Password string `json:"nas_password,omitempty"`
		Guest    bool   `json:"nas_guest"`
		Protocol string `json:"nas_protocol,omitempty"`
		URL      string `json:"nas_url,omitempty"`
		Insecure bool   `json:"nas_insecure_tls,omitempty"`
	}{
		Action: "nas-mount", NASID: request.ID, Server: request.Server, Share: request.Share,
		Username: request.Username, Domain: request.Domain, Password: request.Password, Guest: request.Guest,
		Protocol: request.Protocol, URL: request.URL, Insecure: request.InsecureTLS,
	}
	if err = json.NewEncoder(connection).Encode(payload); err != nil {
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
			response.Error = "NAS mount failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) UnmountNAS(ctx context.Context, id string) error {
	return m.unmountNAS(ctx, id, "nas-unmount")
}

func (m *Manager) DetachSMBNAS(ctx context.Context, id string) error {
	return m.unmountNAS(ctx, id, "nas-detach-smb")
}

func (m *Manager) unmountNAS(ctx context.Context, id, action string) error {
	if _, err := NASMountPath(id); err != nil {
		return err
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	deadline := time.Now().Add(20 * time.Second)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	_ = connection.SetDeadline(deadline)
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
		NASID  string `json:"nas_id"`
	}{Action: action, NASID: id}); err != nil {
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
			response.Error = "NAS unmount failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// NASMounted reads the caller's mount namespace. mupibox-ng itself does not use
// PrivateMounts, so mounts created by the host system manager are visible here.
func NASMounted(id string) (bool, error) {
	target, err := NASMountPath(id)
	if err != nil {
		return false, err
	}
	return mountedAt(target)
}

func mountedAt(target string) (bool, error) {
	file, err := os.Open("/proc/self/mountinfo")
	if err != nil {
		return false, err
	}
	defer file.Close()
	cleanTarget := filepath.Clean(target)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) > 4 && unescapeMountInfo(fields[4]) == cleanTarget {
			return true, nil
		}
	}
	return false, scanner.Err()
}

func unescapeMountInfo(value string) string {
	replacer := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	return replacer.Replace(value)
}

// CurrentWiFiSSID returns the currently completed WPA association. Empty means
// Ethernet/no Wi-Fi; callers use that distinction for optional SSID-bound NAS
// shares without making Wi-Fi mandatory for NAS playback.
func (m *Manager) CurrentWiFiSSID(ctx context.Context) string {
	adapters, err := m.ListWiFiAdapters()
	if err != nil {
		return ""
	}
	for _, adapter := range adapters {
		statusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		status, runErr := m.wpaStatus(statusCtx, adapter.Interface)
		cancel()
		if runErr == nil && status.State == "COMPLETED" && status.SSID != "" {
			return status.SSID
		}
	}
	return ""
}
