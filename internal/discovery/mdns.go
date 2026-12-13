package discovery

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"

	"github.com/grandcat/zeroconf"

	"mupibox/internal/store"
)

const (
	ServiceType     = "_mupibox._tcp"
	ServiceTypeFQDN = "_mupibox._tcp.local."
	APIVersion      = "1"
)

type Status struct {
	Enabled    bool   `json:"enabled"`
	Active     bool   `json:"active"`
	Service    string `json:"service"`
	Instance   string `json:"instance"`
	Hostname   string `json:"hostname"`
	Port       int    `json:"port"`
	BoxID      string `json:"box_id"`
	Version    string `json:"version"`
	APIVersion string `json:"api_version"`
	LastError  string `json:"last_error,omitempty"`
}

type Manager struct {
	mu     sync.RWMutex
	server *zeroconf.Server
	status Status
}

func NewManager(stateStore *store.Store, version, listen string) (*Manager, error) {
	if stateStore == nil {
		return nil, fmt.Errorf("discovery: persistent store unavailable")
	}
	boxID, err := stateStore.GetOrCreateBoxID()
	if err != nil {
		return nil, err
	}
	port, err := listenPort(listen)
	if err != nil {
		return nil, err
	}
	hostname, err := os.Hostname()
	if err != nil {
		return nil, fmt.Errorf("discovery: determine hostname: %w", err)
	}
	instance := safeInstanceName(hostname)
	return &Manager{status: Status{
		Service: ServiceTypeFQDN, Instance: instance, Hostname: strings.TrimSuffix(hostname, ".") + ".local.",
		Port: port, BoxID: boxID, Version: version, APIVersion: APIVersion,
	}}, nil
}

func (m *Manager) SetEnabled(enabled bool) error {
	// Legacy HTTP mDNS was retired. Secure HTTPS v1 announces itself on 8443.
	enabled = false
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.Enabled = enabled
	if !enabled {
		if m.server != nil {
			m.server.Shutdown()
			m.server = nil
		}
		m.status.Active = false
		m.status.LastError = ""
		return nil
	}
	if m.server != nil {
		m.status.Active = true
		m.status.LastError = ""
		return nil
	}
	txt := []string{
		"id=" + m.status.BoxID,
		"model=mupibox-ng",
		"api=" + APIVersion,
		"version=" + m.status.Version,
		"path=/api/info",
	}
	server, err := zeroconf.Register(m.status.Instance, ServiceType, "local.", m.status.Port, txt, nil)
	if err != nil {
		m.status.Active = false
		m.status.LastError = err.Error()
		return fmt.Errorf("discovery: register mDNS service: %w", err)
	}
	m.server = server
	m.status.Active = true
	m.status.LastError = ""
	return nil
}

func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *Manager) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.server != nil {
		m.server.Shutdown()
		m.server = nil
	}
	m.status.Active = false
}

func listenPort(listen string) (int, error) {
	_, portText, err := net.SplitHostPort(strings.TrimSpace(listen))
	if err != nil {
		return 0, fmt.Errorf("discovery: parse listen address %q: %w", listen, err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("discovery: invalid listen port %q", portText)
	}
	return port, nil
}

func safeInstanceName(hostname string) string {
	value := strings.TrimSpace(strings.TrimSuffix(hostname, "."))
	if value == "" {
		return "MuPiBox"
	}
	value = strings.ReplaceAll(value, ".", "-")
	runes := []rune(value)
	if len(runes) > 63 {
		value = string(runes[:63])
	}
	return value
}
