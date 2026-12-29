// Package connectivity provides narrow adapters for the host Wi-Fi and Bluetooth tools.
package connectivity

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"mupibox/internal/bootconfig"
	"mupibox/internal/mupihat"
)

type Runner interface {
	LookPath(name string) (string, error)
	Run(ctx context.Context, input, name string, args ...string) (string, error)
}

type ExecRunner struct{}

func (ExecRunner) LookPath(name string) (string, error) { return exec.LookPath(name) }
func (ExecRunner) Run(ctx context.Context, input, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	output, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(output)))
	}
	return string(output), nil
}

type Manager struct {
	Runner        Runner
	WiFiInterface string
	NetworkPath   string
	ControlPath   string
	AgentSocket   string
	// InterfacesDir/InterfacesFile locate DietPi's ifupdown configuration and
	// IPv4Lookup reports whether an interface holds an address; all default to
	// the real system and exist so tests can use fixtures.
	InterfacesDir  string
	InterfacesFile string
	IPv4Lookup     func(iface string) bool

	// Serialize supplicant mutations, including background scan-hint saves.
	wpaMu sync.Mutex
	// wpaBehind: supplicants that have not read the latest saved networks.
	wpaBehind map[string]bool

	// btCache holds the last known-devices answer so the touch UI's status
	// poll does not start three bluetoothctl processes on every request.
	btMu    sync.Mutex
	btCache []BluetoothDevice
	btAt    time.Time
	btGen   uint64
	// noOutputs are phones and notebooks that play to the box.
	noOutputs map[string]bool
}

// knownBluetoothTTL bounds how long a known-devices answer is reused. Every
// command or power change drops it immediately, so the UI never shows its own
// action late; only changes made from outside (phone, speaker) take up to this
// long to appear.
const knownBluetoothTTL = 5 * time.Second

func New() *Manager { return &Manager{Runner: ExecRunner{}} }

type WiFiNetwork struct {
	SSID          string `json:"ssid"`
	SignalPercent int    `json:"signal_percent"`
	Security      string `json:"security,omitempty"`
	Connected     bool   `json:"connected"`
	Interface     string `json:"interface,omitempty"`
}

type WiFiAdapter struct {
	Interface string `json:"interface"`
	MAC       string `json:"mac,omitempty"`
	Driver    string `json:"driver,omitempty"`
	State     string `json:"state,omitempty"`
	Managed   bool   `json:"managed"`
	Usable    bool   `json:"usable"`
	Enabled   bool   `json:"enabled"`
	Preferred bool   `json:"preferred"`
	Selected  bool   `json:"selected"`
	Active    bool   `json:"active"`
	// Onboard/Bus identify the hardware (board-attached vs external), from
	// sysfs -- never from the wlanN number or the driver name. Connected means
	// the adapter currently holds an IPv4 address. Enabled is DietPi's real
	// state (the interface is configured to be brought up), not a preference.
	Onboard   bool   `json:"onboard"`
	Bus       string `json:"bus,omitempty"`
	Connected bool   `json:"connected"`
	// Additional: runs next to the main connection.
	Additional bool `json:"additional,omitempty"`
}

type NetworkAdapter struct {
	Interface string `json:"interface"`
	MAC       string `json:"mac,omitempty"`
	Driver    string `json:"driver,omitempty"`
	State     string `json:"state,omitempty"`
	Kind      string `json:"kind"`
	Bus       string `json:"bus,omitempty"`
	Onboard   bool   `json:"onboard"`
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	Preferred bool   `json:"preferred"`
	Selected  bool   `json:"selected"`
	// Additional: runs next to the main connection.
	Additional bool `json:"additional,omitempty"`
}

type WiFiConnectRequest struct {
	SSID      string `json:"ssid"`
	Password  string `json:"password,omitempty"`
	Interface string `json:"interface,omitempty"`
	SaveOnly  bool   `json:"save_only,omitempty"`
	UseSaved  bool   `json:"use_saved,omitempty"`
}

type SavedWiFiNetwork struct {
	SSID     string `json:"ssid"`
	Current  bool   `json:"current"`
	Priority *int   `json:"priority,omitempty"`
}

type SystemTuning struct {
	SwapEnabled         *bool  `json:"swap_enabled,omitempty"`
	WaitOnlineEnabled   *bool  `json:"wait_online_enabled,omitempty"`
	PerformanceMode     string `json:"performance_mode,omitempty"`
	InitialTurboSeconds *int   `json:"initial_turbo_seconds,omitempty"`
	SDOverclockMHz      *int   `json:"sd_overclock_mhz,omitempty"`
}

type SambaConfig struct {
	Enabled   bool   `json:"samba_enabled"`
	Mode      string `json:"samba_mode"`
	ShareName string `json:"samba_share_name"`
	Workgroup string `json:"samba_workgroup"`
	Password  string `json:"samba_password,omitempty"`
}

type IPv4Config struct {
	Mode      string   `json:"ipv4_mode"`
	Interface string   `json:"interface"`
	Address   string   `json:"ipv4_address,omitempty"`
	Gateway   string   `json:"ipv4_gateway,omitempty"`
	DNS       []string `json:"ipv4_dns,omitempty"`
}

type WiFiProfileConfig struct {
	SSID    string   `json:"ssid"`
	Mode    string   `json:"mode"`
	Address string   `json:"address,omitempty"`
	Gateway string   `json:"gateway,omitempty"`
	DNS     []string `json:"dns,omitempty"`
}

func WiFiProfileID(ssid string) string {
	sum := sha256.Sum256([]byte(ssid))
	return fmt.Sprintf("mupibox_%x", sum[:6])
}

func (m *Manager) runner() Runner {
	if m != nil && m.Runner != nil {
		return m.Runner
	}
	return ExecRunner{}
}

// wifiInterface returns the explicitly configured interface, otherwise the
// best current candidate: an enabled adapter with a running supplicant, then any
// usable one, then any adapter at all. There is deliberately no hardcoded
// "wlan0": interface numbers are not stable hardware identities.
func (m *Manager) wifiInterface() string {
	if m != nil && strings.TrimSpace(m.WiFiInterface) != "" {
		return m.WiFiInterface
	}
	adapters, err := m.ListWiFiAdapters()
	if err != nil || len(adapters) == 0 {
		return ""
	}
	for _, adapter := range adapters {
		if adapter.Enabled && adapter.Managed {
			return adapter.Interface
		}
	}
	for _, adapter := range adapters {
		if adapter.Usable {
			return adapter.Interface
		}
	}
	return adapters[0].Interface
}
func (m *Manager) interfacesDir() string {
	if m != nil && strings.TrimSpace(m.InterfacesDir) != "" {
		return m.InterfacesDir
	}
	return DefaultInterfacesDir
}
func (m *Manager) interfacesFile() string {
	if m != nil && strings.TrimSpace(m.InterfacesFile) != "" {
		return m.InterfacesFile
	}
	return DefaultInterfacesFile
}
func (m *Manager) hasIPv4(iface string) bool {
	if m != nil && m.IPv4Lookup != nil {
		return m.IPv4Lookup(iface)
	}
	return InterfaceHasGlobalIPv4(iface)
}
func (m *Manager) networkPath() string {
	if m != nil && strings.TrimSpace(m.NetworkPath) != "" {
		return m.NetworkPath
	}
	return "/sys/class/net"
}
func (m *Manager) controlPath() string {
	if m != nil && strings.TrimSpace(m.ControlPath) != "" {
		return m.ControlPath
	}
	return "/run/wpa_supplicant"
}
func (m *Manager) agentSocket() string {
	if m != nil && strings.TrimSpace(m.AgentSocket) != "" {
		return m.AgentSocket
	}
	return "/run/mupibox-system-agent/control.sock"
}

var wifiInterfaceName = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

func readTrimmed(path string) string {
	value, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(value))
}

func (m *Manager) ListWiFiAdapters() ([]WiFiAdapter, error) {
	entries, err := os.ReadDir(m.networkPath())
	if err != nil {
		return nil, err
	}
	adapters := []WiFiAdapter{}
	for _, entry := range entries {
		name := entry.Name()
		if !wifiInterfaceName.MatchString(name) {
			continue
		}
		base := filepath.Join(m.networkPath(), name)
		if _, err = os.Stat(filepath.Join(base, "wireless")); err != nil {
			continue
		}
		driver := ""
		if target, linkErr := filepath.EvalSymlinks(filepath.Join(base, "device", "driver")); linkErr == nil {
			driver = filepath.Base(target)
		}
		if driver == "" {
			for _, line := range strings.Split(readTrimmed(filepath.Join(base, "device", "uevent")), "\n") {
				if strings.HasPrefix(line, "DRIVER=") {
					driver = strings.TrimPrefix(line, "DRIVER=")
					break
				}
			}
		}
		_, controlErr := os.Stat(filepath.Join(m.controlPath(), name))
		managed := controlErr == nil
		state := readTrimmed(filepath.Join(base, "operstate"))
		flags, parseErr := strconv.ParseUint(strings.TrimPrefix(readTrimmed(filepath.Join(base, "flags")), "0x"), 16, 64)
		active := parseErr == nil && flags&1 == 1
		bus := AdapterBus(m.networkPath(), name)
		adapters = append(adapters, WiFiAdapter{
			Interface: name, MAC: readTrimmed(filepath.Join(base, "address")), Driver: driver, State: state,
			Managed: managed, Usable: active && (managed || state == "up"), Active: active,
			Enabled: DietPiInterfaceEnabled(m.interfacesDir(), m.interfacesFile(), name), Additional: m.isAdditional(name),
			Onboard: IsOnboardBus(bus), Bus: bus, Connected: m.hasIPv4(name),
		})
	}
	sort.Slice(adapters, func(i, j int) bool { return adapters[i].Interface < adapters[j].Interface })
	return adapters, nil
}

func (m *Manager) SetWiFiAdapterState(ctx context.Context, iface string, enabled, powerSave bool) error {
	iface = strings.TrimSpace(iface)
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	adapters, err := m.ListWiFiAdapters()
	if err != nil {
		return err
	}
	found := false
	for _, adapter := range adapters {
		if adapter.Interface == iface {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("unknown Wi-Fi adapter %s", iface)
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	deadline := time.Now().Add(95 * time.Second)
	_ = connection.SetDeadline(deadline)
	request := struct {
		Action        string `json:"action"`
		Interface     string `json:"interface"`
		Enabled       bool   `json:"enabled"`
		WiFiPowerSave bool   `json:"wifi_power_save"`
	}{Action: "wifi-state", Interface: iface, Enabled: enabled, WiFiPowerSave: powerSave}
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
			response.Error = "adapter state change failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) SelectWiFiAdapter(ctx context.Context, iface string, powerSave bool) error {
	iface = strings.TrimSpace(iface)
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(125 * time.Second))
	request := struct {
		Action        string `json:"action"`
		Interface     string `json:"interface"`
		WiFiPowerSave bool   `json:"wifi_power_save"`
	}{Action: "wifi-select", Interface: iface, WiFiPowerSave: powerSave}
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
			response.Error = "Wi-Fi adapter switch failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) CheckWiFiPath(ctx context.Context, iface string) error {
	iface = strings.TrimSpace(iface)
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(8 * time.Second))
	request := struct {
		Action    string `json:"action"`
		Interface string `json:"interface"`
	}{Action: "wifi-path", Interface: iface}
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
			response.Error = "Wi-Fi path is not usable"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) SetOnboardWiFiDisabled(ctx context.Context, disabled bool) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(95 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "wifi-onboard", Enabled: !disabled}); err != nil {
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
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ApplyIPv4(ctx context.Context, config IPv4Config) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(70 * time.Second))
	payload := struct {
		Action   string `json:"action"`
		ChangeID string `json:"change_id,omitempty"`
		IPv4Config
	}{Action: "ipv4-config", ChangeID: networkChangeID(ctx), IPv4Config: config}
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
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ApplyWiFiProfiles(ctx context.Context, profiles []WiFiProfileConfig, powerSave bool) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	request := struct {
		Action        string              `json:"action"`
		ChangeID      string              `json:"change_id,omitempty"`
		Profiles      []WiFiProfileConfig `json:"profiles"`
		WiFiPowerSave bool                `json:"wifi_power_save"`
	}{Action: "wifi-profiles", ChangeID: networkChangeID(ctx), Profiles: profiles, WiFiPowerSave: powerSave}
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
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) SyncWiFiProfileIDs(ctx context.Context, iface string, profiles []WiFiProfileConfig) error {
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	iface = strings.TrimSpace(iface)
	if iface == "" || iface == "auto" {
		iface = m.wifiInterface()
	}
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	profileBySSID := map[string]WiFiProfileConfig{}
	for _, profile := range profiles {
		profileBySSID[profile.SSID] = profile
	}
	r := m.runner()
	if _, err := r.LookPath("wpa_cli"); err != nil {
		// NetworkManager-only hosts have no supplicant configuration to sync.
		return nil
	}
	if err := m.refreshSupplicant(ctx, iface); err != nil {
		return err
	}
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil {
		return err
	}
	if !strings.HasPrefix(output, "network id") {
		return errors.New("could not list saved Wi-Fi networks")
	}
	commands := []string{}
	needsRecovery := false
	for _, entry := range parseWPASavedNetworks(output) {
		needsRecovery = needsRecovery || entry.Disabled
		profile, ok := profileBySSID[entry.SSID]
		if !ok {
			continue
		}
		idStr := strconv.Quote(WiFiProfileID(profile.SSID))
		commands = append(commands, fmt.Sprintf("set_network %s id_str %s", entry.ID, idStr))
	}
	if len(commands) == 0 && !needsRecovery {
		return nil
	}
	return m.persistWPA(ctx, iface, commands, nil)
}

func (m *Manager) StartReleaseUpdate(ctx context.Context, target string) error {
	target = strings.TrimSpace(target)
	if target == "" || len(target) > 64 {
		return errors.New("invalid release target")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	request := struct {
		Action string `json:"action"`
		Target string `json:"target"`
	}{Action: "release-update", Target: target}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "update could not be started"
		}
		return errors.New(response.Error)
	}
	return nil
}

// StartOSPackageUpdate triggers one of the three fixed privileged APT actions.
// Agent validation repeats the allow-list; neither side accepts shell commands.
func (m *Manager) StartOSPackageUpdate(ctx context.Context, mode string) error {
	switch mode {
	case "check", "upgrade", "full-upgrade":
	default:
		return errors.New("invalid OS package update mode")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
		Target string `json:"target"`
	}{Action: "os-package-update", Target: mode}); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

// StartDietPiUpdate uses a fixed system-agent action for OS-level DietPi
// maintenance. No shell command, path or arbitrary argument reaches the agent.
func (m *Manager) StartDietPiUpdate(ctx context.Context, mode string) error {
	if mode != "check" && mode != "install" {
		return errors.New("invalid DietPi update mode")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	if err := json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
		Target string `json:"target"`
	}{Action: "dietpi-update", Target: mode}); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.NewDecoder(connection).Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		return errors.New(response.Error)
	}
	return nil
}

// StartArtifactUpdate triggers the manifest/artifact-based update engine
// (internal/updater, Phase 11 Alpha-distribution round) for the given
// version, mirroring StartReleaseUpdate exactly -- same validation, same
// system-agent request shape, same "start a templated systemd unit and
// return" semantics, just a different action name/unit.
func (m *Manager) StartArtifactUpdate(ctx context.Context, version, manifestSource, channel string) error {
	version = strings.TrimSpace(version)
	if version == "" || len(version) > 64 {
		return errors.New("invalid release version")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	request := struct {
		Action         string `json:"action"`
		Target         string `json:"target"`
		ManifestSource string `json:"manifest_source"`
		Channel        string `json:"channel"`
	}{Action: "artifact-update", Target: version, ManifestSource: manifestSource, Channel: channel}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "update could not be started"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ApplySystemTuning(ctx context.Context, tuning SystemTuning) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(35 * time.Second))
	request := struct {
		Action string `json:"action"`
		SystemTuning
	}{Action: "system-tuning", SystemTuning: tuning}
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
			response.Error = "system tuning failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// SetAdafruitStereoAudio configures the independent Adafruit Stereo
// Speaker Bonnet MAX98357A overlay, not the MuPiHAT hardware profile.
func (m *Manager) SetAdafruitStereoAudio(ctx context.Context, enabled bool) (bool, bool, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(12 * time.Second))
	input := struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "adafruit-stereo-audio", Enabled: enabled}
	if err = json.NewEncoder(connection).Encode(input); err != nil {
		return false, false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
		Data    string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, false, err
	}
	if !response.OK {
		return false, false, errors.New(response.Error)
	}
	var detail struct {
		AsoundRateChanged bool `json:"asound_rate_changed"`
	}
	_ = json.Unmarshal([]byte(response.Data), &detail)
	return response.Changed, detail.AsoundRateChanged, nil
}

// SetMuPiHATAudio enables or disables the MuPiHAT/MAX98357A device-tree
// overlay in the Raspberry Pi boot config via the system agent. The device
// tree only takes effect after a reboot, so the returned changed flag tells
// the caller whether one is actually needed -- toggling to an already
// -applied state is a no-op and never claims a reboot is required.
// SetMuPiHATAudio's second bool return, asoundRateChanged, tells the
// caller whether the ALSA dmix-rate fix (Phase 11 round, §1 -- see
// cmd/mupibox-system-agent's mupihatAsoundRateLines) was newly applied,
// so it can restart just mupibox-spotify (a service restart, not the
// changed/reboot_required overlay change's full reboot) to pick it up.
func (m *Manager) SetMuPiHATAudio(ctx context.Context, enabled bool) (changed bool, asoundRateChanged bool, err error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	request := struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "mupihat-audio", Enabled: enabled}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
		Data    string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "mupihat audio configuration failed"
		}
		return false, false, errors.New(response.Error)
	}
	if response.Data != "" {
		var data struct {
			AsoundRateChanged bool `json:"asound_rate_changed"`
		}
		if json.Unmarshal([]byte(response.Data), &data) == nil {
			asoundRateChanged = data.AsoundRateChanged
		}
	}
	return response.Changed, asoundRateChanged, nil
}

// SetMuPiHATCore enables or disables MuPiHAT's I2C/GPIO core config.txt
// block (mupihat.CoreConfigLines: I2C for the BQ25792 charger IC, plus the
// gpio-poweroff/gpio-shutdown power-path overlays) via the system agent --
// see cmd/mupibox-system-agent's setMuPiHATCoreBlock. Conflict-aware: a
// manufacturer line already satisfied or conflicting outside our own
// managed block is reported in the returned statuses but never duplicated
// or silently overwritten. changed reports whether the boot config file
// actually changed, so the caller knows whether a reboot/power-cycle is
// needed; like SetMuPiHATAudio, toggling to an already-applied state is a
// no-op and never claims one is required.
func (m *Manager) SetMuPiHATCore(ctx context.Context, enabled bool) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	return m.setBootBlock(ctx, "mupihat-core", enabled, 0)
}

// SetOnOffShim enables or disables the OnOff SHIM's power overlays
// (onoffshim.ConfigLines) the same way; the agent never writes them while
// a MuPiHAT core block already provides them.
func (m *Manager) SetOnOffShim(ctx context.Context, enabled bool) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	return m.setBootBlock(ctx, "onoff-shim", enabled, 0)
}

// SetPowerButton configures a GPIO shutdown key without a power-cut overlay.
func (m *Manager) SetPowerButton(ctx context.Context, enabled bool, pin int) (bool, string, []bootconfig.LineStatus, error) {
	return m.setBootBlock(ctx, "power-button", enabled, pin)
}

func (m *Manager) setBootBlock(ctx context.Context, action string, enabled bool, pin int) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, "", nil, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	request := struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
		Pin     int    `json:"pin,omitempty"`
	}{Action: action, Enabled: enabled, Pin: pin}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, "", nil, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
		Data    string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, "", nil, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = action + " configuration failed"
		}
		return false, "", nil, errors.New(response.Error)
	}
	var data struct {
		ConfigPath string                  `json:"config_path"`
		Lines      []bootconfig.LineStatus `json:"lines"`
	}
	if err = json.Unmarshal([]byte(response.Data), &data); err != nil {
		return false, "", nil, fmt.Errorf("decode %s status: %w", action, err)
	}
	return response.Changed, data.ConfigPath, data.Lines, nil
}

// CaptureScreenshot asks the system agent for a single PNG frame of the
// active display output. The image is held in memory only; neither side
// writes it to disk.
func (m *Manager) CaptureScreenshot(ctx context.Context) ([]byte, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return nil, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(15 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
	}{Action: "screenshot"}); err != nil {
		return nil, err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return nil, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "screenshot capture failed"
		}
		return nil, errors.New(response.Error)
	}
	image, err := base64.StdEncoding.DecodeString(response.Data)
	if err != nil {
		return nil, fmt.Errorf("decode screenshot: %w", err)
	}
	return image, nil
}

// SetHostname changes the box's Linux hostname via mupibox-system-agent
// (hostnamectl, no reboot -- see cmd/mupibox-system-agent's setHostname).
// changed=false means the requested name already matched the current one
// (idempotent no-op). Callers are responsible for anything downstream that
// should follow a real hostname change (see internal/server: regenerating
// go-librespot's config.yml and requesting RestartSpotifyService).
func (m *Manager) SetHostname(ctx context.Context, hostname string) (changed bool, err error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	request := struct {
		Action   string `json:"action"`
		Hostname string `json:"hostname"`
	}{Action: "set-hostname", Hostname: hostname}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "hostname change failed"
		}
		return false, errors.New(response.Error)
	}
	return response.Changed, nil
}

// SetTimezone changes the host timezone via the privileged system agent.
// The agent validates against the installed IANA zoneinfo database and also
// keeps DietPi's provisioning setting in sync for future maintenance runs.
func (m *Manager) SetTimezone(ctx context.Context, timezone string) (changed bool, err error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(15 * time.Second))
	request := struct {
		Action   string `json:"action"`
		Timezone string `json:"timezone"`
	}{Action: "set-timezone", Timezone: timezone}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "timezone change failed"
		}
		return false, errors.New(response.Error)
	}
	return response.Changed, nil
}

// InstallTTSVoice asks the privileged system agent to download one
// catalog-pinned Piper model/config pair. The agent resolves the voice ID
// against its embedded manifest, so this API never forwards a caller URL.
func (m *Manager) InstallTTSVoice(ctx context.Context, voiceID string) (bool, error) {
	return m.mutateTTSVoice(ctx, "tts-voice-install", voiceID, 9*time.Minute)
}

// RemoveTTSVoice removes one optional catalog voice. Mandatory voices are
// protected again by the system agent; server-side checks additionally
// prevent removal of the currently configured active voice.
func (m *Manager) RemoveTTSVoice(ctx context.Context, voiceID string) (bool, error) {
	return m.mutateTTSVoice(ctx, "tts-voice-remove", voiceID, 20*time.Second)
}

func (m *Manager) mutateTTSVoice(ctx context.Context, action, voiceID string, deadline time.Duration) (bool, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return false, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(deadline))
	request := struct {
		Action  string `json:"action"`
		VoiceID string `json:"voice_id"`
	}{Action: action, VoiceID: voiceID}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return false, err
	}
	var response struct {
		OK      bool   `json:"ok"`
		Error   string `json:"error"`
		Changed bool   `json:"changed"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return false, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "TTS voice operation failed"
		}
		return false, errors.New(response.Error)
	}
	return response.Changed, nil
}

// SetSendspinService enables/starts or disables/stops the dedicated MuPiBox
// Sendspin player through the restricted root system agent. The player itself
// runs unprivileged as the mupibox user; only systemd state needs privilege.
func (m *Manager) SetSendspinService(ctx context.Context, enabled bool) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(27 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "sendspin-service", Enabled: enabled}); err != nil {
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
			response.Error = "Sendspin service change failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// RestartSpotifyService restarts mupibox-spotify.service (a no-op if it is
// not currently active, e.g. Spotify Connect was never installed) so
// go-librespot picks up a freshly regenerated config.yml -- used after a
// hostname change updates the Spotify device name, see internal/server.
func (m *Manager) RestartSpotifyService(ctx context.Context) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
	}{Action: "spotify-restart"}); err != nil {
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
			response.Error = "spotify service restart failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// RestartAudioBus applies a newly selected local/Bluetooth output without
// touching any provider. The system agent restarts the root-managed systemd
// unit; the unprivileged backend only asks for that one allowlisted action.
func (m *Manager) RestartAudioBus(ctx context.Context) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
	}{Action: "audio-bus-restart"}); err != nil {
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
			response.Error = "audio bus restart failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// RetargetAudioBus applies a physical output selection without destroying
// the virtual PipeWire bus. The agent merely ensures the bus is running;
// the bus's own route monitor moves its playback stream on the next tick.
func (m *Manager) RetargetAudioBus(ctx context.Context) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(20 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action string `json:"action"`
	}{Action: "audio-bus-retarget"}); err != nil {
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
		return fmt.Errorf("audio bus retarget: %s", response.Error)
	}
	return nil
}

// MuPiHATTelemetry asks the system agent for a fresh BQ25792 read (see
// cmd/mupibox-system-agent's readMuPiHATTelemetry) -- on-demand, not
// pushed/cached here, so the caller (internal/server) owns polling cadence.
// inputCurrentLimitMA is the configured IINDPM profile the agent keeps applied
// (0 = leave the charger's own limit alone).
func (m *Manager) MuPiHATTelemetry(ctx context.Context, expectedBatteryCells, inputCurrentLimitMA int) (mupihat.Telemetry, error) {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return mupihat.Telemetry{}, fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action               string `json:"action"`
		ExpectedBatteryCells int    `json:"expected_battery_cells,omitempty"`
		InputCurrentLimitMA  int    `json:"input_current_limit_ma,omitempty"`
	}{Action: "mupihat-telemetry", ExpectedBatteryCells: expectedBatteryCells, InputCurrentLimitMA: inputCurrentLimitMA}); err != nil {
		return mupihat.Telemetry{}, err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Data  string `json:"data"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return mupihat.Telemetry{}, fmt.Errorf("system agent response: %w", err)
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "mupihat telemetry unavailable"
		}
		return mupihat.Telemetry{}, errors.New(response.Error)
	}
	var telemetry mupihat.Telemetry
	if err = json.Unmarshal([]byte(response.Data), &telemetry); err != nil {
		return mupihat.Telemetry{}, fmt.Errorf("decode mupihat telemetry: %w", err)
	}
	return telemetry, nil
}

func (m *Manager) MuPiHATSoftReset(ctx context.Context, expectedBatteryCells, inputCurrentLimitMA int) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action               string `json:"action"`
		ExpectedBatteryCells int    `json:"expected_battery_cells,omitempty"`
		InputCurrentLimitMA  int    `json:"input_current_limit_ma,omitempty"`
	}{Action: "mupihat-soft-reset", ExpectedBatteryCells: expectedBatteryCells, InputCurrentLimitMA: inputCurrentLimitMA}); err != nil {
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
			response.Error = "mupihat soft reset failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ApplySamba(ctx context.Context, config SambaConfig) error {
	if config.Mode != "guest" && config.Mode != "password" {
		return errors.New("invalid Samba mode")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(65 * time.Second))
	request := struct {
		Action string `json:"action"`
		SambaConfig
	}{Action: "samba-config", SambaConfig: config}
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
			response.Error = "Samba configuration failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) SchedulePower(ctx context.Context, action string) error {
	if action != "reboot" && action != "poweroff" {
		return errors.New("invalid power action")
	}
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(10 * time.Second))
	if err = json.NewEncoder(connection).Encode(struct {
		Action      string `json:"action"`
		PowerAction string `json:"power_action"`
	}{Action: "power", PowerAction: action}); err != nil {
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
			response.Error = "power action could not be scheduled"
		}
		return errors.New(response.Error)
	}
	return nil
}

func (m *Manager) ScanWiFi(ctx context.Context) ([]WiFiNetwork, error) {
	adapters, _ := m.ListWiFiAdapters()
	interfaces := []string{}
	for _, adapter := range adapters {
		if adapter.State == "up" {
			interfaces = []string{adapter.Interface}
			break
		}
	}
	if len(interfaces) == 0 {
		for _, adapter := range adapters {
			if adapter.Managed {
				interfaces = []string{adapter.Interface}
				break
			}
		}
	}
	if len(interfaces) == 0 {
		interfaces = []string{m.wifiInterface()}
	}
	networks := []WiFiNetwork{}
	scanErrors := []error{}
	successful := false
	for _, iface := range interfaces {
		found, err := m.ScanWiFiOn(ctx, iface)
		if err != nil {
			scanErrors = append(scanErrors, fmt.Errorf("%s: %w", iface, err))
			continue
		}
		successful = true
		networks = append(networks, found...)
	}
	if len(networks) > 0 {
		return deduplicateWiFi(networks), nil
	}
	if successful {
		return []WiFiNetwork{}, nil
	}
	if len(scanErrors) > 0 {
		return nil, errors.Join(scanErrors...)
	}
	return []WiFiNetwork{}, nil
}

func (m *Manager) ScanWiFiOn(ctx context.Context, iface string) ([]WiFiNetwork, error) {
	iface = strings.TrimSpace(iface)
	if iface == "" {
		iface = m.wifiInterface()
	}
	if iface == "" {
		return nil, errors.New("no Wi-Fi adapter found")
	}
	if !wifiInterfaceName.MatchString(iface) {
		return nil, errors.New("invalid Wi-Fi interface")
	}
	if adapters, err := m.ListWiFiAdapters(); err == nil {
		for _, adapter := range adapters {
			if adapter.Interface == iface && !adapter.Usable {
				return nil, fmt.Errorf("Wi-Fi adapter %s is not ready (state=%s, no wpa_supplicant control)", iface, adapter.State)
			}
		}
	}
	r := m.runner()
	available := false
	successful := false
	scanErrors := []error{}
	if _, err := r.LookPath("nmcli"); err == nil {
		available = true
		scanCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		output, err := r.Run(scanCtx, "", "nmcli", "-t", "--escape", "yes", "-f", "IN-USE,SIGNAL,SECURITY,SSID", "device", "wifi", "list", "--rescan", "yes", "ifname", iface)
		cancel()
		if err == nil {
			successful = true
			if networks := tagWiFiInterface(parseNMCLI(output), iface); len(networks) > 0 {
				return networks, nil
			}
		} else {
			scanErrors = append(scanErrors, err)
		}
	}
	if _, err := r.LookPath("wpa_cli"); err == nil {
		available = true
		cacheCtx, cacheCancel := context.WithTimeout(ctx, 2*time.Second)
		output, cacheErr := r.Run(cacheCtx, "", "wpa_cli", "-i", iface, "scan_results")
		cacheCancel()
		cachedNetworks := []WiFiNetwork{}
		if cacheErr == nil {
			successful = true
			cachedNetworks = tagWiFiInterface(parseWPAScan(output), iface)
		} else if errors.Is(cacheCtx.Err(), context.DeadlineExceeded) {
			// Wi-Fi hardware-regression round: a wpa_supplicant control
			// socket that doesn't even answer this cheap, cached-results
			// query within 2s is not "busy scanning" -- it's the exact
			// hung/deadlocked state found on real hardware (its own
			// STATUS command timed out too). Fail fast with a clear
			// message instead of spending up to 12 more seconds hammering
			// an unresponsive socket only to surface a vague "signal:
			// killed" error at the end.
			return nil, fmt.Errorf("Wi-Fi adapter %s is not responding (wpa_supplicant control socket unresponsive) -- try re-selecting the adapter to restart it", iface)
		}
		// scan_results is a cache. Trigger a real scan before returning it, or
		// an associated adapter often exposes only the currently connected SSID.
		activeCtx, activeCancel := context.WithTimeout(ctx, 4*time.Second)
		// Discovery must not initiate network selection or roaming.
		output, activeErr := r.Run(activeCtx, "", "wpa_cli", "-i", iface, "scan", "TYPE=ONLY")
		activeCancel()
		if activeErr == nil && !strings.Contains(strings.ToUpper(output), "FAIL") {
			successful = true
		} else if activeErr != nil {
			scanErrors = append(scanErrors, activeErr)
		} else {
			scanErrors = append(scanErrors, fmt.Errorf("wpa_cli rejected scan: %s", strings.TrimSpace(output)))
		}
		// Dual-band USB adapters can need well over eight seconds for a full
		// active scan. Keep polling long enough for CTRL-EVENT-SCAN-RESULTS to
		// refresh the cache instead of falling back to the stale, often
		// single-SSID cache from the currently associated network.
		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			resultCtx, resultCancel := context.WithTimeout(ctx, 2*time.Second)
			output, err = r.Run(resultCtx, "", "wpa_cli", "-i", iface, "scan_results")
			resultCancel()
			if err == nil {
				successful = true
				if networks := tagWiFiInterface(parseWPAScan(output), iface); len(networks) > 0 {
					if len(cachedNetworks) == 0 || wifiNetworkSignature(networks) != wifiNetworkSignature(cachedNetworks) {
						return m.markCurrentWPA(ctx, networks, iface), nil
					}
				}
			}
			timer := time.NewTimer(500 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, ctx.Err()
			case <-timer.C:
			}
		}
		if len(cachedNetworks) > 0 {
			return m.markCurrentWPA(ctx, cachedNetworks, iface), nil
		}
	}
	if successful {
		return []WiFiNetwork{}, nil
	}
	if len(scanErrors) > 0 {
		return nil, fmt.Errorf("Wi-Fi scan failed: %w", errors.Join(scanErrors...))
	}
	if !available {
		return nil, errors.New("no supported Wi-Fi manager found (nmcli or wpa_cli)")
	}
	return []WiFiNetwork{}, nil
}

func wifiNetworkSignature(networks []WiFiNetwork) string {
	parts := make([]string, 0, len(networks))
	for _, network := range deduplicateWiFi(networks) {
		parts = append(parts, fmt.Sprintf("%s|%d|%s|%t", network.SSID, network.SignalPercent, network.Security, network.Connected))
	}
	return strings.Join(parts, "\n")
}

type savedWPAEntry struct {
	ID       string
	SSID     string
	Current  bool
	Disabled bool
}

func parseWPASavedNetworks(output string) []savedWPAEntry {
	entries := []savedWPAEntry{}
	for _, line := range strings.Split(strings.TrimRight(output, "\r\n"), "\n") {
		fields := strings.SplitN(line, "	", 4)
		if len(fields) < 4 || strings.HasPrefix(strings.ToLower(fields[0]), "network id") {
			continue
		}
		ssid, valid := DecodeWPASSID(fields[1])
		id := strings.TrimSpace(fields[0])
		if !valid || !wpaNetworkIDPattern.MatchString(id) || strings.Contains(fields[3], "[P2P-PERSISTENT]") {
			continue
		}
		entries = append(entries, savedWPAEntry{
			ID: id, SSID: ssid,
			Current:  strings.Contains(fields[3], "[CURRENT]"),
			Disabled: strings.Contains(fields[3], "[DISABLED]") && !strings.Contains(fields[3], "[P2P-PERSISTENT]"),
		})
	}
	return entries
}

func (m *Manager) SavedWiFiNetworks(ctx context.Context, iface string) ([]SavedWiFiNetwork, error) {
	return m.savedWiFiNetworks(ctx, iface, false)
}

// SavedWiFiNetworksWithPriority is used by administration, not the boot path.
func (m *Manager) SavedWiFiNetworksWithPriority(ctx context.Context, iface string) ([]SavedWiFiNetwork, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return m.savedWiFiNetworks(ctx, iface, true)
}

func (m *Manager) savedWiFiNetworks(ctx context.Context, iface string, includePriority bool) ([]SavedWiFiNetwork, error) {
	iface = strings.TrimSpace(iface)
	if iface == "" || iface == "auto" {
		iface = m.wifiInterface()
	}
	if !wifiInterfaceName.MatchString(iface) {
		return nil, errors.New("invalid Wi-Fi interface")
	}
	r := m.runner()
	if _, err := r.LookPath("wpa_cli"); err != nil {
		return nil, errors.New("wpa_cli is not installed")
	}
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil {
		return nil, err
	}
	bySSID := map[string]SavedWiFiNetwork{}
	for _, entry := range parseWPASavedNetworks(output) {
		item := bySSID[entry.SSID]
		item.SSID = entry.SSID
		item.Current = item.Current || entry.Current
		if includePriority {
			if priority, err := m.wpaNetworkPriority(ctx, iface, entry.ID); err == nil && (item.Priority == nil || priority > *item.Priority) {
				item.Priority = &priority
			}
		}
		bySSID[entry.SSID] = item
	}
	result := make([]SavedWiFiNetwork, 0, len(bySSID))
	for _, item := range bySSID {
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool { return strings.ToLower(result[i].SSID) < strings.ToLower(result[j].SSID) })
	return result, nil
}

func (m *Manager) wpaNetworkPriority(ctx context.Context, iface, id string) (int, error) {
	if !wifiInterfaceName.MatchString(iface) || !wpaNetworkIDPattern.MatchString(id) {
		return 0, errors.New("invalid Wi-Fi network identifier")
	}
	output, err := m.runner().Run(ctx, "", "wpa_cli", "-i", iface, "get_network", id, "priority")
	if err != nil {
		return 0, err
	}
	value, err := strconv.ParseInt(strings.TrimSpace(output), 10, 32)
	if err != nil {
		return 0, errors.New("Wi-Fi priority unavailable")
	}
	return int(value), nil
}

// SetSavedWiFiPriority changes only saved infrastructure profiles of this
// exact SSID. It never issues SELECT_NETWORK or REASSOCIATE. Other profiles
// remain enabled and can still be selected on loss of the preferred network.
func (m *Manager) SetSavedWiFiPriority(ctx context.Context, iface, ssid string, priority int) (err error) {
	if !validSSID(ssid) || priority < 0 || priority > 100 {
		return errors.New("invalid SSID or Wi-Fi priority (0..100)")
	}
	if iface == "" || iface == "auto" {
		iface = m.wifiInterface()
	}
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	r := m.runner()
	if err := m.refreshSupplicant(ctx, iface); err != nil {
		return err
	}
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil || !strings.HasPrefix(output, "network id") {
		return errors.New("could not list saved Wi-Fi networks")
	}
	type previous struct {
		id       string
		priority int
	}
	var entries []previous
	for _, entry := range parseWPASavedNetworks(output) {
		if entry.SSID != ssid {
			continue
		}
		value, readErr := m.wpaNetworkPriority(ctx, iface, entry.ID)
		if readErr != nil {
			return readErr
		}
		entries = append(entries, previous{entry.ID, value})
	}
	if len(entries) == 0 {
		return errors.New("saved Wi-Fi network not found")
	}
	commands := []string{}
	for _, entry := range entries {
		if entry.priority != priority {
			commands = append(commands, fmt.Sprintf("set_network %s priority %d", entry.id, priority))
		}
	}
	if len(commands) == 0 {
		return nil
	}
	if err = m.persistWPA(ctx, iface, commands, nil); err != nil {
		rollbackCtx, rollbackCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer rollbackCancel()
		rollback := []string{}
		for _, entry := range entries {
			rollback = append(rollback, fmt.Sprintf("set_network %s priority %d", entry.id, entry.priority))
		}
		err = errors.Join(err, m.runWPABatch(rollbackCtx, iface, rollback))
		return err
	}
	return nil
}

func (m *Manager) CurrentIPv4Config(ctx context.Context, iface string) (IPv4Config, error) {
	iface = strings.TrimSpace(iface)
	if !wifiInterfaceName.MatchString(iface) {
		return IPv4Config{}, errors.New("invalid network interface")
	}
	netIface, err := net.InterfaceByName(iface)
	if err != nil {
		return IPv4Config{}, err
	}
	address := ""
	addrs, err := netIface.Addrs()
	if err != nil {
		return IPv4Config{}, err
	}
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP.To4() == nil || !ipNet.IP.IsGlobalUnicast() {
			continue
		}
		ones, _ := ipNet.Mask.Size()
		address = fmt.Sprintf("%s/%d", ipNet.IP.String(), ones)
		break
	}
	if address == "" {
		return IPv4Config{}, fmt.Errorf("%s has no IPv4 address", iface)
	}

	gateway := ""
	routeOut, _ := m.runner().Run(ctx, "", "ip", "-4", "route", "show", "default", "dev", iface)
	fields := strings.Fields(routeOut)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "via" && net.ParseIP(fields[i+1]) != nil {
			gateway = fields[i+1]
			break
		}
	}
	if gateway == "" {
		return IPv4Config{}, fmt.Errorf("%s has no IPv4 default gateway", iface)
	}

	dns := []string{}
	if raw, readErr := os.ReadFile("/etc/resolv.conf"); readErr == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			parts := strings.Fields(line)
			if len(parts) != 2 || parts[0] != "nameserver" {
				continue
			}
			if ip := net.ParseIP(parts[1]); ip != nil && ip.To4() != nil {
				dns = append(dns, ip.String())
			}
		}
	}
	return IPv4Config{Mode: "static", Interface: iface, Address: address, Gateway: gateway, DNS: dns}, nil
}

func (m *Manager) ForgetWiFi(ctx context.Context, iface, ssid string) error {
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	iface = strings.TrimSpace(iface)
	if iface == "" || iface == "auto" {
		iface = m.wifiInterface()
	}
	if !wifiInterfaceName.MatchString(iface) || ssid == "" {
		return errors.New("invalid Wi-Fi interface or SSID")
	}
	r := m.runner()
	if err := m.refreshSupplicant(ctx, iface); err != nil {
		return err
	}
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil {
		return err
	}
	ids := []string{}
	for _, entry := range parseWPASavedNetworks(output) {
		if entry.SSID == ssid {
			ids = append(ids, entry.ID)
		}
	}
	if len(ids) == 0 {
		return fmt.Errorf("saved Wi-Fi network %q was not found", ssid)
	}
	commands := []string{}
	for _, id := range ids {
		commands = append(commands, "remove_network "+id)
	}
	return m.persistWPA(ctx, iface, commands, nil)
}

func (m *Manager) ConnectWiFi(ctx context.Context, request WiFiConnectRequest) error {
	if !validSSID(request.SSID) {
		return errors.New("SSID must contain 1..32 bytes")
	}
	if request.UseSaved && (request.Password != "" || request.SaveOnly) {
		return errors.New("saved Wi-Fi selection cannot include a password or save-only mode")
	}
	if len(request.Password) > 63 {
		return errors.New("Wi-Fi password must not exceed 63 characters")
	}
	if request.Password != "" && len(request.Password) < 8 {
		return errors.New("secured Wi-Fi passwords must contain at least 8 characters")
	}
	iface := strings.TrimSpace(request.Interface)
	if iface == "" {
		iface = m.wifiInterface()
	}
	if !wifiInterfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	r := m.runner()
	if err := ctx.Err(); err != nil {
		return err
	}
	// The browser may lose its HTTP connection during an intentional Wi-Fi switch.
	// Finish or roll back the authorized operation within a fixed deadline.
	connectCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	if request.UseSaved {
		return m.connectSavedWPA(connectCtx, request.SSID, iface)
	}
	connectErrors := []error{}
	if _, err := r.LookPath("nmcli"); err == nil && !request.SaveOnly {
		args := []string{"--wait", "35", "device", "wifi", "connect", request.SSID, "ifname", iface}
		input := ""
		if request.Password != "" {
			args = append([]string{"--ask"}, args...)
			input = request.Password + "\n"
		}
		if _, err = r.Run(connectCtx, input, "nmcli", args...); err == nil {
			return nil
		}
		connectErrors = append(connectErrors, err)
	}
	if _, err := r.LookPath("wpa_cli"); err == nil {
		if err = m.connectWPA(connectCtx, request, iface); err == nil {
			return nil
		}
		connectErrors = append(connectErrors, err)
	}
	if len(connectErrors) > 0 {
		return fmt.Errorf("Wi-Fi connection failed: %w", errors.Join(connectErrors...))
	}
	return errors.New("no supported Wi-Fi manager found (nmcli or wpa_cli)")
}

// validSSID accepts only names that can round-trip through the JSON API.
func validSSID(ssid string) bool {
	return len(ssid) >= 1 && len(ssid) <= 32 && utf8.ValidString(ssid) && !strings.ContainsRune(ssid, 0)
}

// DecodeWPASSID decodes wpa_supplicant's printf_encode representation exactly
// once, never the literal string supplied by the user. Reject unrepresentable
// names rather than converting them into a different network through JSON.
func DecodeWPASSID(encoded string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(encoded); i++ {
		c := encoded[i]
		if c != '\\' {
			out.WriteByte(c)
			continue
		}
		i++
		if i >= len(encoded) {
			return "", false
		}
		switch encoded[i] {
		case '\\', '"':
			out.WriteByte(encoded[i])
		case 'n':
			out.WriteByte('\n')
		case 'r':
			out.WriteByte('\r')
		case 't':
			out.WriteByte('\t')
		case 'e':
			out.WriteByte(27)
		case 'x':
			if i+2 >= len(encoded) {
				return "", false
			}
			value, err := strconv.ParseUint(encoded[i+1:i+3], 16, 8)
			if err != nil {
				return "", false
			}
			out.WriteByte(byte(value))
			i += 2
		default:
			return "", false
		}
	}
	ssid := out.String()
	return ssid, validSSID(ssid)
}

const wifiAssociationWait = 20 * time.Second

func (m *Manager) waitWPASelection(ctx context.Context, iface, id, ssid string, monitor *wpaEventMonitor) error {
	waitCtx, cancel := context.WithTimeout(ctx, wifiAssociationWait)
	defer cancel()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		if waitCtx.Err() != nil {
			return errors.New("selected Wi-Fi network was not connected; previous saved networks retained")
		}
		status, err := m.wpaStatus(waitCtx, iface)
		if err == nil && status.State == "COMPLETED" && status.NetworkID == id && status.SSID == ssid {
			return nil
		}
		if monitor.wrongKey(id) {
			return ErrWiFiWrongKey
		}
		select {
		case <-waitCtx.Done():
			return errors.New("selected Wi-Fi network was not connected; previous saved networks retained")
		case <-ticker.C:
		}
	}
}

func (m *Manager) connectWPA(ctx context.Context, request WiFiConnectRequest, iface string) (err error) {
	m.wpaMu.Lock()
	defer m.wpaMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	r := m.runner()
	if err := m.refreshSupplicant(ctx, iface); err != nil {
		return err
	}
	output, err := r.Run(ctx, "", "wpa_cli", "-i", iface, "list_networks")
	if err != nil || !strings.HasPrefix(output, "network id") {
		return errors.New("could not list saved Wi-Fi networks")
	}
	var previous, previousSSID string
	var duplicates []string
	for _, entry := range parseWPASavedNetworks(output) {
		if entry.Current {
			previous, previousSSID = entry.ID, entry.SSID
		}
		if entry.SSID == request.SSID {
			if request.SaveOnly && entry.Current {
				return errors.New("cannot replace the active Wi-Fi profile in save-only mode; use Connect")
			}
			duplicates = append(duplicates, entry.ID)
		}
	}
	output, err = r.Run(ctx, "", "wpa_cli", "-i", iface, "add_network")
	if err != nil {
		return errors.New("could not create Wi-Fi profile")
	}
	id := strings.TrimSpace(output)
	if !wpaNetworkIDPattern.MatchString(id) {
		return errors.New("wpa_cli returned invalid network id")
	}
	// Stage credentials in a fresh profile. Do not delete the working profile or
	// save temporary selection flags until the requested association is proven.
	// If old profiles have already been removed from RAM, reload the previously
	// saved configuration on failure rather than reconstructing credentials.
	removedOld, committed := false, false
	defer func() {
		if err == nil || committed {
			return
		}
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		var cleanupErr error
		command := func(args ...string) {
			out, runErr := r.Run(cleanupCtx, "", "wpa_cli", append([]string{"-i", iface}, args...)...)
			if runErr != nil || strings.TrimSpace(out) != "OK" {
				cleanupErr = errors.New("Wi-Fi rollback could not be fully confirmed")
			}
		}
		if removedOld {
			command("reconfigure")
			// Reload may renumber network IDs. Only select a freshly resolved ID.
			previous = ""
			if previousSSID != "" {
				out, readErr := r.Run(cleanupCtx, "", "wpa_cli", "-i", iface, "list_networks")
				if readErr == nil {
					for _, entry := range parseWPASavedNetworks(out) {
						if entry.SSID == previousSSID {
							previous = entry.ID
							break
						}
					}
				}
			}
		} else {
			command("remove_network", id)
		}
		if !request.SaveOnly && previous != "" {
			command("select_network", previous)
		}
		command("enable_network", "all")
		err = errors.Join(err, cleanupErr)
	}()
	commands := []string{fmt.Sprintf("set_network %s ssid %s", id, hex.EncodeToString([]byte(request.SSID)))}
	if request.Password == "" {
		commands = append(commands, fmt.Sprintf("set_network %s key_mgmt NONE", id))
	} else {
		commands = append(commands, fmt.Sprintf("set_network %s psk %s", id, strconv.Quote(request.Password)))
	}
	// Preserve an existing NG IP-profile identifier when it is actually
	// configured. Do not invent an ifupdown profile for an unmanaged network.
	profileID := WiFiProfileID(request.SSID)
	for _, old := range duplicates {
		value, getErr := r.Run(ctx, "", "wpa_cli", "-i", iface, "get_network", old, "id_str")
		if getErr == nil && (strings.TrimSpace(value) == strconv.Quote(profileID) || strings.TrimSpace(value) == profileID) {
			commands = append(commands, fmt.Sprintf("set_network %s id_str %s", id, strconv.Quote(profileID)))
			break
		}
	}
	// When credentials are replaced, retain the previous SSID preference.
	// Duplicate profiles are consolidated using their highest known priority.
	var priorPriority *int
	for _, old := range duplicates {
		if value, readErr := m.wpaNetworkPriority(ctx, iface, old); readErr == nil && (priorPriority == nil || value > *priorPriority) {
			priorPriority = &value
		}
	}
	if priorPriority != nil {
		commands = append(commands, fmt.Sprintf("set_network %s priority %d", id, *priorPriority))
	}
	var monitor *wpaEventMonitor
	if !request.SaveOnly {
		monitor = m.openWPAEventMonitor(iface)
		defer monitor.close()
		commands = append(commands, fmt.Sprintf("select_network %s", id))
	}
	if err = m.runWPABatch(ctx, iface, commands); err != nil {
		return err
	}
	if !request.SaveOnly {
		if err = m.waitWPASelection(ctx, iface, id, request.SSID, monitor); err != nil {
			return err
		}
	}
	remove := []string{}
	for _, old := range duplicates {
		remove = append(remove, "remove_network "+old)
	}
	if len(remove) > 0 {
		removedOld = true
	}
	if err = m.persistWPA(ctx, iface, remove, nil); err != nil {
		return errors.New("wpa_supplicant could not save Wi-Fi configuration")
	}
	committed = true
	if !request.SaveOnly {
		status, statusErr := m.wpaStatus(ctx, iface)
		if statusErr != nil || status.State != "COMPLETED" || status.NetworkID != id || status.SSID != request.SSID {
			return errors.New("Wi-Fi profile saved, but selected network is no longer connected")
		}
	}
	return nil
}

func tagWiFiInterface(networks []WiFiNetwork, iface string) []WiFiNetwork {
	for index := range networks {
		networks[index].Interface = iface
	}
	return networks
}

func splitEscaped(line string, separator rune) []string {
	fields := []string{}
	var b strings.Builder
	escaped := false
	for _, r := range line {
		if escaped {
			b.WriteRune(r)
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == separator {
			fields = append(fields, b.String())
			b.Reset()
			continue
		}
		b.WriteRune(r)
	}
	fields = append(fields, b.String())
	return fields
}

func parseNMCLI(output string) []WiFiNetwork {
	networks := []WiFiNetwork{}
	for _, line := range strings.Split(output, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		fields := splitEscaped(line, ':')
		if len(fields) < 4 {
			continue
		}
		signal, _ := strconv.Atoi(fields[1])
		ssid := strings.TrimSuffix(strings.Join(fields[3:], ":"), "\r")
		if !validSSID(ssid) {
			continue
		}
		networks = append(networks, WiFiNetwork{SSID: ssid, SignalPercent: clamp(signal), Security: strings.TrimSpace(fields[2]), Connected: strings.TrimSpace(fields[0]) == "*"})
	}
	return deduplicateWiFi(networks)
}

// WiFiConnectionStatus reads the association without scanning or changing profiles.
type WiFiConnectionStatus struct {
	Interface string `json:"interface"`
	SSID      string `json:"ssid"`
	Connected bool   `json:"connected"`
}

func (m *Manager) WiFiConnectionStatus(ctx context.Context, iface string) (WiFiConnectionStatus, error) {
	result := WiFiConnectionStatus{Interface: iface}
	if !wifiInterfaceName.MatchString(iface) {
		return result, errors.New("invalid Wi-Fi interface")
	}
	r := m.runner()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if _, err := r.LookPath("wpa_cli"); err == nil {
		status, err := m.wpaStatus(ctx, iface)
		if err == nil && status.State != "" {
			result.Connected = status.State == "COMPLETED" && status.SSID != ""
			if result.Connected {
				result.SSID = status.SSID
			}
			return result, nil
		}
	}
	if _, err := r.LookPath("nmcli"); err == nil {
		output, err := r.Run(ctx, "", "nmcli", "-t", "--escape", "yes", "-f", "IN-USE,SIGNAL,SECURITY,SSID", "device", "wifi", "list", "--rescan", "no", "ifname", iface)
		if err == nil {
			for _, network := range parseNMCLI(output) {
				if network.Connected {
					result.Connected = true
					result.SSID = network.SSID
					break
				}
			}
			return result, nil
		}
	}
	return result, errors.New("Wi-Fi connection status unavailable")
}

// markCurrentWPA flags the network the supplicant is associated with:
// scan_results never carries a [CURRENT] flag, only `status` reports it.
func (m *Manager) markCurrentWPA(ctx context.Context, networks []WiFiNetwork, iface string) []WiFiNetwork {
	statusCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	output, err := m.runner().Run(statusCtx, "", "wpa_cli", "-i", iface, "status")
	if err != nil {
		return networks
	}
	completed, current := false, ""
	for _, line := range strings.Split(output, "\n") {
		switch {
		case strings.TrimSpace(line) == "wpa_state=COMPLETED":
			completed = true
		case strings.HasPrefix(line, "ssid="):
			current, _ = DecodeWPASSID(strings.TrimPrefix(strings.TrimSuffix(line, "\r"), "ssid="))
		}
	}
	for i := range networks {
		networks[i].Connected = completed && current != "" && networks[i].SSID == current
	}
	return networks
}

func parseWPAScan(output string) []WiFiNetwork {
	networks := []WiFiNetwork{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) < 5 || strings.EqualFold(fields[0], "bssid / frequency / signal level / flags / ssid") {
			continue
		}
		dbm, err := strconv.Atoi(strings.TrimSpace(fields[2]))
		if err != nil {
			continue
		}
		ssid, valid := DecodeWPASSID(strings.TrimSuffix(strings.Join(fields[4:], "\t"), "\r"))
		if !valid {
			continue
		}
		flags := strings.TrimSpace(fields[3])
		security := "Open"
		if strings.Contains(flags, "WPA") {
			security = "WPA/WPA2"
		} else if strings.Contains(flags, "WEP") {
			security = "WEP"
		}
		networks = append(networks, WiFiNetwork{SSID: ssid, SignalPercent: clamp(2 * (dbm + 100)), Security: security, Connected: strings.Contains(flags, "[CURRENT]")})
	}
	return deduplicateWiFi(networks)
}

func deduplicateWiFi(input []WiFiNetwork) []WiFiNetwork {
	bySSID := map[string]WiFiNetwork{}
	for _, network := range input {
		current, ok := bySSID[network.SSID]
		if !ok || network.Connected || network.SignalPercent > current.SignalPercent {
			bySSID[network.SSID] = network
		}
	}
	out := make([]WiFiNetwork, 0, len(bySSID))
	for _, network := range bySSID {
		out = append(out, network)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		if out[i].SignalPercent != out[j].SignalPercent {
			return out[i].SignalPercent > out[j].SignalPercent
		}
		return strings.ToLower(out[i].SSID) < strings.ToLower(out[j].SSID)
	})
	return out
}

func clamp(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

type BluetoothDevice struct {
	Address   string `json:"address"`
	Name      string `json:"name"`
	Paired    bool   `json:"paired"`
	Trusted   bool   `json:"trusted"`
	Connected bool   `json:"connected"`
	// AudioSink is true for devices that can play audio from this box (headsets, speakers).
	AudioSink bool `json:"audio_sink"`
	// BatteryPercent is omitted when the connected audio device does not expose BlueZ battery data.
	BatteryPercent *int `json:"battery_percent,omitempty"`
}

var bluetoothAddress = regexp.MustCompile(`(?i)^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)

func (m *Manager) setBluetoothService(ctx context.Context, enabled bool) error {
	dialer := net.Dialer{}
	connection, err := dialer.DialContext(ctx, "unix", m.agentSocket())
	if err != nil {
		return fmt.Errorf("system agent unavailable: %w", err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(22 * time.Second))
	request := struct {
		Action  string `json:"action"`
		Enabled bool   `json:"enabled"`
	}{Action: "bluetooth-service", Enabled: enabled}
	if err = json.NewEncoder(connection).Encode(request); err != nil {
		return err
	}
	var response struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err = json.NewDecoder(connection).Decode(&response); err != nil {
		return err
	}
	if !response.OK {
		if response.Error == "" {
			response.Error = "Bluetooth service change failed"
		}
		return errors.New(response.Error)
	}
	return nil
}

// SetBluetoothEnabled keeps the BlueZ daemon aligned with the MuPiBox
// setting. Enabling starts BlueZ first and then powers the controller on;
// disabling powers it off best-effort and stops/disables the daemon so an
// unused Bluetooth stack cannot consume boot CPU/I/O.
func (m *Manager) SetBluetoothEnabled(ctx context.Context, enabled bool) error {
	defer m.invalidateBluetoothCache()
	if enabled {
		if err := m.setBluetoothService(ctx, true); err != nil {
			return err
		}
		return m.EnsureBluetoothReady(ctx)
	}
	_ = m.SetBluetoothPower(ctx, false)
	return m.setBluetoothService(ctx, false)
}

func (m *Manager) SetBluetoothPower(ctx context.Context, enabled bool) error {
	defer m.invalidateBluetoothCache()
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return errors.New("bluetoothctl is not installed")
	}
	value := "off"
	if enabled {
		value = "on"
	}
	// BlueZ often reports org.bluez.Error.Busy immediately after the service
	// starts. This was observed on a real MuPiBox when a controller was being
	// initialized at boot. Retry *only* that transient state, not arbitrary
	// failures, and never retry turning the radio off.
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		output, err := r.Run(runCtx, "", "bluetoothctl", "power", value)
		cancel()
		if err == nil && !strings.Contains(strings.ToLower(output), "failed") {
			return nil
		}
		if err != nil {
			lastErr = fmt.Errorf("bluetoothctl power %s: %w: %s", value, err, strings.TrimSpace(output))
		} else {
			lastErr = errors.New(strings.TrimSpace(output))
		}
		if !enabled || attempt == 3 || !strings.Contains(strings.ToLower(lastErr.Error()), "org.bluez.error.busy") {
			return lastErr
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(350 * time.Millisecond):
		}
	}
	return lastErr
}

func (m *Manager) ScanBluetooth(ctx context.Context) ([]BluetoothDevice, error) {
	m.invalidateBluetoothCache()
	return m.listBluetooth(ctx, true)
}

// KnownBluetooth lists devices that are already paired or currently connected.
// Unlike ScanBluetooth it does not start discovery, so simply opening the
// hardware page never fills the UI with every Bluetooth device in radio range.
func (m *Manager) KnownBluetooth(ctx context.Context) ([]BluetoothDevice, error) {
	m.btMu.Lock()
	if m.btCache != nil && time.Since(m.btAt) < knownBluetoothTTL {
		cached := append([]BluetoothDevice(nil), m.btCache...)
		m.btMu.Unlock()
		return cached, nil
	}
	gen := m.btGen
	m.btMu.Unlock()

	devices, err := m.listBluetooth(ctx, false)
	if err != nil {
		return nil, err
	}
	m.btMu.Lock()
	if gen == m.btGen {
		m.btCache, m.btAt = append([]BluetoothDevice{}, devices...), time.Now()
	}
	m.btMu.Unlock()
	return devices, nil
}

func (m *Manager) invalidateBluetoothCache() {
	m.btMu.Lock()
	m.btCache, m.btGen = nil, m.btGen+1
	m.btMu.Unlock()
}

func (m *Manager) listBluetooth(ctx context.Context, discover bool) ([]BluetoothDevice, error) {
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return nil, errors.New("bluetoothctl is not installed")
	}
	timeout := 8 * time.Second
	if discover {
		timeout = 18 * time.Second
	}
	listCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var output string
	if discover {
		// The scan result is not just a side effect: bluetoothctl prints newly
		// found devices as [NEW] events. An immediate separate "devices" query
		// may miss those temporary/unpaired BlueZ objects.
		scanOutput, scanErr := r.Run(listCtx, "", "bluetoothctl", "--timeout", "8", "scan", "on")
		alreadyDiscovering := strings.Contains(strings.ToLower(scanOutput+" "+fmt.Sprint(scanErr)), "org.bluez.error.inprogress")
		if scanErr != nil && !alreadyDiscovering {
			return nil, fmt.Errorf("Bluetooth discovery failed: %w", scanErr)
		}
		if err := bluetoothDiscoveryError(scanOutput); err != nil && !alreadyDiscovering {
			return nil, fmt.Errorf("Bluetooth discovery failed: %w", err)
		}
		var err error
		output, err = r.Run(listCtx, "", "bluetoothctl", "devices")
		if err != nil {
			return nil, fmt.Errorf("Bluetooth device list failed: %w", err)
		}
		output += "\n" + bluetoothDiscoveryDevices(scanOutput)
	} else {
		paired, pairedErr := r.Run(listCtx, "", "bluetoothctl", "devices", "Paired")
		connected, connectedErr := r.Run(listCtx, "", "bluetoothctl", "devices", "Connected")
		if pairedErr != nil && connectedErr != nil {
			return nil, pairedErr
		}
		output = paired + "\n" + connected
	}
	devices := []BluetoothDevice{}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] != "Device" || !bluetoothAddress.MatchString(fields[1]) {
			continue
		}
		device := BluetoothDevice{Address: strings.ToUpper(fields[1]), Name: strings.Join(fields[2:], " ")}
		if seen[device.Address] {
			continue
		}
		seen[device.Address] = true
		info, infoErr := r.Run(listCtx, "", "bluetoothctl", "info", device.Address)
		if infoErr == nil {
			if detected := bluetoothInfoDisplayName(info, device.Address); detected != "" {
				device.Name = detected
			}
			device.Paired = parseBluetoothBool(info, "Paired")
			device.Trusted = parseBluetoothBool(info, "Trusted")
			device.Connected = parseBluetoothBool(info, "Connected")
			device.AudioSink = m.audioOutput(device.Address, info)
			if device.Connected && device.AudioSink {
				device.BatteryPercent = bluetoothBatteryPercent(listCtx, r, device.Address, info)
			}
		}
		if !discover && !device.Paired && !device.Connected {
			continue
		}
		devices = append(devices, device)
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].Connected != devices[j].Connected {
			return devices[i].Connected
		}
		if devices[i].Paired != devices[j].Paired {
			return devices[i].Paired
		}
		return strings.ToLower(devices[i].Name) < strings.ToLower(devices[j].Name)
	})
	return devices, nil
}

// bluetoothDiscoveryError turns BlueZ failures that bluetoothctl can print
// with exit status zero into an actual API error instead of an empty list.
func bluetoothDiscoveryError(raw string) error {
	for _, line := range strings.Split(ansiEscape.ReplaceAllString(raw, ""), "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, "failed to ") ||
			strings.HasPrefix(lower, "no default controller") ||
			strings.HasPrefix(lower, "error:") {
			return bluetoothError(line)
		}
	}
	return nil
}

// BlueZ may remove an unpaired Device1 object before a second bluetoothctl
// process lists it. Include the [NEW] discovery events in the result as well.
func bluetoothDiscoveryDevices(raw string) string {
	var devices []string
	for _, line := range strings.Split(ansiEscape.ReplaceAllString(raw, ""), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 4 || fields[0] != "[NEW]" || fields[1] != "Device" || !bluetoothAddress.MatchString(fields[2]) {
			continue
		}
		devices = append(devices, strings.Join(fields[1:], " "))
	}
	return strings.Join(devices, "\n")
}

func parseBluetoothValue(info, key string) string {
	prefix := strings.ToLower(key) + ":"
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if strings.HasPrefix(lower, prefix) {
			if idx := strings.Index(line, ":"); idx >= 0 {
				return strings.TrimSpace(line[idx+1:])
			}
		}
	}
	return ""
}

func bluetoothInfoDisplayName(info, address string) string {
	for _, key := range []string{"Alias", "Name"} {
		value := strings.TrimSpace(parseBluetoothValue(info, key))
		if value == "" || strings.EqualFold(value, "unknown") || strings.EqualFold(value, "(null)") || strings.EqualFold(value, address) {
			continue
		}
		return value
	}
	return ""
}

func parseBluetoothBool(info, key string) bool {
	prefix := strings.ToLower(key) + ":"
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(strings.ToLower(line), prefix) {
			return strings.EqualFold(strings.TrimSpace(strings.TrimPrefix(line, key+":")), "yes")
		}
	}
	return false
}

func (m *Manager) BluetoothCommand(ctx context.Context, action, address string) error {
	defer m.invalidateBluetoothCache()
	address = strings.ToUpper(strings.TrimSpace(address))
	if !bluetoothAddress.MatchString(address) {
		return errors.New("invalid Bluetooth address")
	}
	allowed := map[string]bool{"pair": true, "connect": true, "disconnect": true, "remove": true}
	if !allowed[action] {
		return errors.New("unsupported Bluetooth action")
	}
	r := m.runner()
	if _, err := r.LookPath("bluetoothctl"); err != nil {
		return errors.New("bluetoothctl is not installed")
	}
	timeout := 15 * time.Second
	if action == "pair" {
		timeout = 90 * time.Second
	} else if action == "connect" {
		timeout = 40 * time.Second
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if action == "pair" {
		// Devices must be allowed to pair, and BlueZ drops undiscovered
		// "temporary" devices ~30 s after discovery stops (a later pair then
		// fails with "Device ... not available"): refresh discovery right
		// before pairing (the device must be in pairing mode anyway).
		_, _ = r.Run(runCtx, "", "bluetoothctl", "pairable", "on")
		_, _ = r.Run(runCtx, "", "bluetoothctl", "--timeout", "10", "scan", "on")
		var pairErr error
		for attempt := 0; attempt < 2; attempt++ {
			output, err := r.Run(runCtx, "", "bluetoothctl", "--timeout", "30", "pair", address)
			if err != nil {
				pairErr = bluetoothError(err.Error() + " " + output)
			} else if strings.Contains(strings.ToLower(output), "failed") {
				pairErr = bluetoothError(output)
			} else {
				pairErr = nil
				break
			}
			// BlueZ may still be busy starting discovery when the first pair
			// command arrives. Don't repeat authentication/key errors.
			lower := strings.ToLower(pairErr.Error())
			if attempt > 0 || (!strings.Contains(lower, "org.bluez.error.busy") &&
				!strings.Contains(lower, "org.bluez.error.inprogress")) {
				return pairErr
			}
			select {
			case <-runCtx.Done():
				return runCtx.Err()
			case <-time.After(800 * time.Millisecond):
			}
		}
		if pairErr != nil {
			return pairErr
		}
		_, _ = r.Run(runCtx, "", "bluetoothctl", "trust", address)
		// Most headsets drop the link right after pairing; connect only
		// works once they are ready again, so retry a few times.
		return m.connectBluetooth(runCtx, r, address)
	}
	if action == "connect" {
		return m.connectBluetooth(runCtx, r, address)
	}
	if _, err := r.Run(runCtx, "", "bluetoothctl", action, address); err != nil {
		return bluetoothError(err.Error())
	}
	return nil
}

// bluetoothConnectDelay is the pause before each connect attempt after pairing.
var bluetoothConnectDelay = 3 * time.Second

func (m *Manager) connectBluetooth(ctx context.Context, r Runner, address string) error {
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		select {
		case <-ctx.Done():
			return bluetoothError(ctx.Err().Error())
		case <-time.After(bluetoothConnectDelay):
		}
		output, err := r.Run(ctx, "", "bluetoothctl", "connect", address)
		if err == nil && !strings.Contains(strings.ToLower(output), "failed to connect") {
			return nil
		}
		if err != nil {
			lastErr = bluetoothError(err.Error())
		} else {
			lastErr = bluetoothError(output)
		}
		if strings.Contains(lastErr.Error(), "key-missing") {
			return errors.New("the device has lost the pairing key: remove it here, remove this box from the device's pairing list and pair again")
		}
	}
	return lastErr
}

var (
	ansiEscape       = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]|[\\x00-\\x08\\x0b-\\x1f\\x7f]")
	bluetoothFailure = regexp.MustCompile(`(?i)fail|error|not available|not ready|not connected|timed? ?out|denied|rejected`)
)

// bluetoothError turns raw bluetoothctl output (which, while discovery runs,
// is full of colour codes and NEW/CHG/DEL device events) into one short,
// readable line: the last line that names a failure, else the last line.
func bluetoothError(raw string) error {
	cleaned := ansiEscape.ReplaceAllString(raw, "")
	lines := strings.Split(cleaned, "\n")
	best, last := "", ""
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		last = line
		if bluetoothFailure.MatchString(line) && !strings.Contains(line, "[CHG]") && !strings.Contains(line, "[NEW]") && !strings.Contains(line, "[DEL]") {
			best = line
		}
	}
	if best == "" {
		best = last
	}
	if best == "" {
		best = "Bluetooth command failed"
	}
	if len(best) > 200 {
		best = best[:200]
	}
	return errors.New(best)
}
