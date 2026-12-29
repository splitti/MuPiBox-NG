// mupibox-system-agent performs a very small set of privileged host operations.
// It has no network listener; only the mupibox group can access its Unix socket.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/bootconfig"
	"mupibox/internal/certificate"
	"mupibox/internal/connectivity"
	"mupibox/internal/mupihat"
	"mupibox/internal/onoffshim"
	"mupibox/internal/powerbutton"
	"mupibox/internal/qtguest"
	"mupibox/internal/wireguard"
)

const socketPath = "/run/mupibox-system-agent/control.sock"

var interfaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var releaseName = regexp.MustCompile(`^(rollback|v?[0-9][A-Za-z0-9._-]{0,63})$`)

// manifestSourceURL restricts the artifact-update manifest source to
// file:// (local/dev testing, this round's owner instruction) or https://
// -- never plain http://, never anything a shell could reinterpret.
var manifestSourceURL = regexp.MustCompile(`^(https://[A-Za-z0-9._~:/?#\[\]@!$&'()*+,;=%-]+|file:///[A-Za-z0-9._/-]+)$`)
var updateChannelName = regexp.MustCompile(`^(auto|stable|alpha|test|development)$`)

const updateStateDir = "/var/lib/mupibox-ng/updates"

// ensureUpdateStateDir keeps the hand-off directory writable by the
// system-agent's configured mupibox group. The agent deliberately does not
// have CAP_DAC_OVERRIDE, so 0750 mupibox:mupibox makes a root:mupibox process
// read-only despite uid 0. CAP_FOWNER is enough to repair legacy 0750 dirs
// without weakening the sandbox with a broad DAC-bypass capability.
func ensureUpdateStateDir(path string) error {
	if err := os.MkdirAll(path, 0770); err != nil {
		return err
	}
	return os.Chmod(path, 0770)
}

// hostnameLabel is a single RFC 1123 DNS label: letters/digits/hyphens,
// 1-63 chars, never starting or ending with a hyphen. A box hostname stays
// a single label (no dots) -- simpler and safer than accepting an FQDN for
// what is really just "the name this box calls itself and advertises".
var hostnameLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

type request struct {
	WireGuardSettings    *wireguard.Settings              `json:"wireguard_settings,omitempty"`
	WireGuardHomeIndex   *int                             `json:"wireguard_home_index,omitempty"`
	CertificateSettings  *certificate.Settings            `json:"certificate_settings,omitempty"`
	PluginVolume         int                              `json:"plugin_volume,omitempty"`
	LinkPage             *qtguest.LinkPage                `json:"link_page,omitempty"`
	Action               string                           `json:"action"`
	Protocol             string                           `json:"protocol,omitempty"`
	Pin                  int                              `json:"pin,omitempty"`
	Interface            string                           `json:"interface"`
	Enabled              bool                             `json:"enabled"`
	Target               string                           `json:"target"`
	SwapEnabled          *bool                            `json:"swap_enabled,omitempty"`
	WaitOnlineEnabled    *bool                            `json:"wait_online_enabled,omitempty"`
	PerformanceMode      string                           `json:"performance_mode,omitempty"`
	InitialTurboSeconds  *int                             `json:"initial_turbo_seconds,omitempty"`
	SDOverclockMHz       *int                             `json:"sd_overclock_mhz,omitempty"`
	PowerAction          string                           `json:"power_action,omitempty"`
	BootOrder            string                           `json:"boot_order,omitempty"`
	SambaEnabled         bool                             `json:"samba_enabled,omitempty"`
	SambaMode            string                           `json:"samba_mode,omitempty"`
	SambaShareName       string                           `json:"samba_share_name,omitempty"`
	SambaWorkgroup       string                           `json:"samba_workgroup,omitempty"`
	SambaPassword        string                           `json:"samba_password,omitempty"`
	IPv4Mode             string                           `json:"ipv4_mode,omitempty"`
	IPv4Address          string                           `json:"ipv4_address,omitempty"`
	IPv4Gateway          string                           `json:"ipv4_gateway,omitempty"`
	IPv4DNS              []string                         `json:"ipv4_dns,omitempty"`
	Profiles             []connectivity.WiFiProfileConfig `json:"profiles,omitempty"`
	WiFiPowerSave        bool                             `json:"wifi_power_save"`
	ChangeID             string                           `json:"change_id,omitempty"`
	StandbyUSBWiFiOff    bool                             `json:"standby_usb_wifi_off,omitempty"`
	StandbyBluetoothOff  bool                             `json:"standby_bluetooth_off,omitempty"`
	StandbySignalOff     bool                             `json:"standby_signal_off,omitempty"`
	DisableRTW88DeepLPS  bool                             `json:"disable_rtw88_deep_lps"`
	Hostname             string                           `json:"hostname,omitempty"`
	Timezone             string                           `json:"timezone,omitempty"`
	VoiceID              string                           `json:"voice_id,omitempty"`
	Accounts             []string                         `json:"accounts,omitempty"`
	Password             string                           `json:"password,omitempty"`
	ManifestSource       string                           `json:"manifest_source,omitempty"`
	Channel              string                           `json:"channel,omitempty"`
	ExpectedBatteryCells int                              `json:"expected_battery_cells,omitempty"`
	InputCurrentLimitMA  int                              `json:"input_current_limit_ma,omitempty"`
	SoundCard            string                           `json:"sound_card,omitempty"`
	DisplayProfile       string                           `json:"display_profile,omitempty"`
	DisplayConnector     string                           `json:"display_connector,omitempty"`
	DisplayMode          string                           `json:"display_mode,omitempty"`
	DisplayRotation      int                              `json:"display_rotation,omitempty"`
	DisplayEnabled       *bool                            `json:"display_enabled,omitempty"`
	DisplayDSI0          bool                             `json:"display_dsi0,omitempty"`
	DisplayPower         string                           `json:"display_power,omitempty"`
	DisplayBrightness    int                              `json:"display_brightness,omitempty"`
	DurationSeconds      int                              `json:"duration_seconds,omitempty"`
	TouchPhase           string                           `json:"touch_phase,omitempty"`
	LogSource            string                           `json:"log_source,omitempty"`
	LogLines             int                              `json:"log_lines,omitempty"`
	LogBoot              int                              `json:"log_boot,omitempty"`
	LogPriority          string                           `json:"log_priority,omitempty"`
	TouchX               int                              `json:"touch_x,omitempty"`
	TouchY               int                              `json:"touch_y,omitempty"`
	USBID                string                           `json:"usb_id,omitempty"`
	NASID                string                           `json:"nas_id,omitempty"`
	NASServer            string                           `json:"nas_server,omitempty"`
	NASShare             string                           `json:"nas_share,omitempty"`
	NASUsername          string                           `json:"nas_username,omitempty"`
	NASDomain            string                           `json:"nas_domain,omitempty"`
	NASPassword          string                           `json:"nas_password,omitempty"`
	NASGuest             bool                             `json:"nas_guest,omitempty"`
	NASProtocol          string                           `json:"nas_protocol,omitempty"` // smb (default) or webdav
	NASURL               string                           `json:"nas_url,omitempty"`
	NASInsecureTLS       bool                             `json:"nas_insecure_tls,omitempty"`
}

// ipv4ApplyArgs builds the dietpi-network arguments for an IPv4 change. It never
// passes --hotplug: DietPi 10.7.2 writes that value as a bare "hotplug <if>" line
// that ifupdown ignores (so the interface silently stops coming up at boot). The
// default boot mode DietPi keeps is the valid "allow-hotplug".
func ipv4ApplyArgs(input request) ([]string, error) {
	if !interfaceName.MatchString(input.Interface) {
		return nil, errors.New("invalid network interface")
	}
	// --force prevents DietPi from prompting/refusing when another adapter
	// currently carries the default route. MuPiBox only uses this through the
	// restricted agent and validates the complete IPv4 configuration first.
	args := []string{"apply", input.Interface, "--enable", "--force"}
	switch input.IPv4Mode {
	case "dhcp":
		args = append(args, "--dhcp")
	case "static":
		if _, _, err := net.ParseCIDR(input.IPv4Address); err != nil {
			return nil, errors.New("invalid static IPv4 address")
		}
		if ip := net.ParseIP(input.IPv4Gateway); ip == nil || ip.To4() == nil {
			return nil, errors.New("invalid IPv4 gateway")
		}
		args = append(args, "--static", "--ip", input.IPv4Address, "--gateway", input.IPv4Gateway)
		if len(input.IPv4DNS) > 0 {
			args = append(args, "--dns", strings.Join(input.IPv4DNS, " "))
		}
	default:
		return nil, errors.New("invalid IPv4 mode")
	}
	return args, nil
}

func applyIPv4(ctx context.Context, input request) error {
	args, err := ipv4ApplyArgs(input)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", input.Interface)); err != nil {
		return errors.New("network interface not found")
	}
	if defaultWiFiEnv().isAdditional(input.Interface) {
		return errors.New("additional adapters are configured with network-add")
	}
	return runDietPiNetwork(ctx, args...)
}

type response struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Data    string `json:"data,omitempty"`
	Changed bool   `json:"changed,omitempty"`
}

func runCommand(ctx context.Context, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s is not installed", name)
	}
	command := exec.CommandContext(ctx, path, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func runCommandInput(ctx context.Context, input, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s is not installed", name)
	}
	command := exec.CommandContext(ctx, path, args...)
	command.Stdin = strings.NewReader(input)
	output, err := command.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", name, err, strings.TrimSpace(string(output)))
	}
	return nil
}

func wifiInterface(name string) error {
	if !interfaceName.MatchString(name) {
		return errors.New("invalid Wi-Fi interface")
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", name, "wireless")); err != nil {
		return fmt.Errorf("unknown Wi-Fi adapter %s", name)
	}
	return nil
}

func optionalSystemdUnit(ctx context.Context, action string, unit string) error {
	args := []string{action}
	if action == "mask" {
		args = append(args, "--now")
	}
	args = append(args, unit)
	err := runCommand(ctx, "systemctl", args...)
	if err != nil && (strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not found")) {
		return nil
	}
	return err
}

func setSwap(ctx context.Context, enabled bool) error {
	if info, err := os.Stat("/boot/dietpi/func/dietpi-set_swapfile"); err == nil && info.Mode().IsRegular() {
		size := "0"
		if enabled {
			size = "1"
		}
		unit := fmt.Sprintf("mupibox-swap-%d", time.Now().UnixNano())
		return runCommand(ctx, "systemd-run", "--quiet", "--wait", "--collect", "--pipe", "--unit", unit, "/boot/dietpi/func/dietpi-set_swapfile", size)
	}
	if enabled {
		if err := runCommand(ctx, "systemctl", "unmask", "swap.target"); err != nil {
			return err
		}
		return runCommand(ctx, "systemctl", "start", "swap.target")
	}
	active, err := activeSwap("/proc/swaps")
	if err != nil {
		return fmt.Errorf("read active swap: %w", err)
	}
	if active {
		if err = runCommand(ctx, "swapoff", "-a"); err != nil {
			// Some swap implementations return a non-zero exit after the last
			// device has already disappeared. Only fail when swap is still active.
			if stillActive, readErr := activeSwap("/proc/swaps"); readErr != nil || stillActive {
				return err
			}
		}
	}
	return runCommand(ctx, "systemctl", "mask", "--now", "swap.target")
}

func sambaConfig(mode, shareName, workgroup string) (string, error) {
	validShare := regexp.MustCompile(`^[A-Za-z0-9 _-]{1,32}$`)
	validWorkgroup := regexp.MustCompile(`^[A-Za-z0-9_-]{1,15}$`)
	if mode != "guest" && mode != "password" {
		return "", errors.New("invalid Samba mode")
	}
	if !validShare.MatchString(shareName) || !validWorkgroup.MatchString(workgroup) {
		return "", errors.New("invalid Samba share name or workgroup")
	}
	access := "guest ok = yes\n"
	if mode == "password" {
		access = "guest ok = no\nvalid users = mupibox\n"
	}
	return fmt.Sprintf(`# Managed by MuPiBox-NG. Changes are overwritten by the admin interface.
[global]
workgroup = %s
server role = standalone server
server string = MuPiBox
map to guest = Bad User
server min protocol = SMB2
load printers = no
printing = bsd
printcap name = /dev/null
disable spoolss = yes

[%s]
path = /srv/mupibox
browseable = yes
read only = no
force user = mupibox
create mask = 0664
directory mask = 0775
%s`, workgroup, shareName, access), nil
}

func sambaServiceUnits() []string {
	units := []string{"smbd.service", "nmbd.service"}
	if _, err := exec.LookPath("wsdd2"); err == nil {
		units = append(units, "wsdd2.service")
	}
	return units
}

func configureSamba(ctx context.Context, input request) error {
	units := sambaServiceUnits()
	// Keep service enable/disable outside this agent's ProtectSystem=strict
	// mount namespace. On DietPi/Debian, enabling smbd/nmbd synchronizes the
	// SysV scripts via systemd-sysv-install -> update-rc.d (writing /etc/rc*.d),
	// while native helpers such as wsdd2 can write /etc/systemd/system/*.wants.
	// runPrivilegedSystemctl delegates only this fixed unit operation to a
	// transient root service, so we do not have to make those directories
	// writable to the long-running system agent.
	if !input.SambaEnabled {
		if err := ensureUnitsDisabled(ctx, units); err != nil && !strings.Contains(err.Error(), "not found") {
			return err
		}
		return nil
	}
	config, err := sambaConfig(input.SambaMode, input.SambaShareName, input.SambaWorkgroup)
	if err != nil {
		return err
	}
	if _, err = exec.LookPath("smbd"); err != nil {
		return errors.New("Samba is not installed; run the MuPiBox installer again")
	}
	if input.SambaMode == "password" {
		if input.SambaPassword != "" {
			if len(input.SambaPassword) < 8 || len(input.SambaPassword) > 128 {
				return errors.New("Samba password must contain 8..128 characters")
			}
			if err = runCommandInput(ctx, input.SambaPassword+"\n"+input.SambaPassword+"\n", "smbpasswd", "-s", "-a", "mupibox"); err != nil {
				return err
			}
		} else if err = runCommand(ctx, "pdbedit", "-L", "-u", "mupibox"); err != nil {
			return errors.New("set a Samba password when enabling password protection for the first time")
		}
	}
	if err = os.MkdirAll("/srv/mupibox", 0775); err != nil {
		return err
	}
	if account, lookupErr := user.Lookup("mupibox"); lookupErr == nil {
		uid, uidErr := strconv.Atoi(account.Uid)
		gid, gidErr := strconv.Atoi(account.Gid)
		if uidErr == nil && gidErr == nil {
			_ = os.Chown("/srv/mupibox", uid, gid)
		}
	}
	if err = os.MkdirAll("/etc/samba", 0755); err != nil {
		return err
	}
	if current, readErr := os.ReadFile("/etc/samba/smb.conf"); readErr == nil && string(current) == config {
		// Unchanged (every backend start sends this): skip testparm and the
		// rewrite, only make sure the services run.
		return ensureUnitsEnabled(ctx, units, true)
	}
	temporary, err := os.CreateTemp("/etc/samba", ".mupibox-smb-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(config); err == nil {
		err = temporary.Chmod(0644)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = runCommand(ctx, "testparm", "-s", temporaryPath); err != nil {
		return fmt.Errorf("validate Samba configuration: %w", err)
	}
	if err = os.Rename(temporaryPath, "/etc/samba/smb.conf"); err != nil {
		return err
	}
	return ensureUnitsEnabled(ctx, units, true)
}

func activeSwap(path string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	return len(lines) > 1, nil
}

func setWaitOnline(ctx context.Context, enabled bool) error {
	units := []string{"systemd-networkd-wait-online.service", "NetworkManager-wait-online.service"}
	action := "mask"
	if enabled {
		action = "unmask"
	}
	fileState, _ := unitStates(ctx, units)
	for _, unit := range units {
		state := fileState[unit]
		if state == "" || state == "not-found" || strings.HasPrefix(state, "masked") == (action == "mask") {
			continue // missing, or already in the wanted state: no reload
		}
		if err := optionalSystemdUnit(ctx, action, unit); err != nil {
			return err
		}
	}
	return nil
}

func setPerformanceMode(mode string) error {
	if mode == "" {
		return nil
	}
	if mode != "balanced" && mode != "performance" && mode != "powersave" {
		return errors.New("invalid performance mode")
	}
	paths, err := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_governor")
	if err != nil {
		return err
	}
	if len(paths) == 0 {
		return nil
	}
	for _, path := range paths {
		available, _ := os.ReadFile(filepath.Join(filepath.Dir(path), "scaling_available_governors"))
		availableSet := map[string]bool{}
		for _, value := range strings.Fields(string(available)) {
			availableSet[value] = true
		}
		governor := mode
		if mode == "balanced" {
			for _, candidate := range []string{"schedutil", "ondemand", "powersave", "performance"} {
				if availableSet[candidate] {
					governor = candidate
					break
				}
			}
		}
		if !availableSet[governor] {
			return fmt.Errorf("CPU governor %s is unavailable", governor)
		}
		if err = os.WriteFile(path, []byte(governor), 0644); err != nil {
			return fmt.Errorf("set CPU governor: %w", err)
		}
	}
	return nil
}

func setInitialTurbo(path string, seconds int) error {
	if seconds < 0 || seconds > 60 {
		return errors.New("initial turbo must be 0..60 seconds")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	replacement := fmt.Sprintf("initial_turbo=%d", seconds)
	replaced := false
	for index, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "#"))
		if strings.HasPrefix(trimmed, "initial_turbo=") {
			lines[index] = replacement
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, replacement)
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-config-*")
	if err != nil {
		return fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(strings.Join(lines, "\n") + "\n"); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace Raspberry Pi boot config: %w", err)
	}
	return nil
}

const mupihatAudioBeginMarker = "# BEGIN MUPIBOX-NG MUPIHAT AUDIO"
const mupihatAudioEndMarker = "# END MUPIBOX-NG MUPIHAT AUDIO"

// mupihatAudioOverlayLines are the device-tree overlays MuPiHAT V3.x needs
// for its MAX98357A I2S DAC/amp. They are shared across the V3.x family
// (see docs/mupihat.md); revision-specific differences, if any turn up on
// real hardware, would only ever narrow what is written here, not change
// this mechanism. dtparam=audio=off (disabling the onboard analog/HDMI
// audio path) is intentionally NOT managed here: DietPi already sets it by
// default when no sound card is selected, and it does not conflict with
// this I2S overlay, so touching it risks duplicating a line DietPi itself
// owns.
var mupihatAudioOverlayLines = []string{
	"dtoverlay=max98357a,sdmode-pin=16",
	"dtoverlay=i2s-mmap",
}

// setMuPiHATAudioBlock idempotently adds or removes exactly the lines
// between the MuPiBox-NG markers in a Raspberry Pi boot config.txt, never
// touching anything outside that block. Returns whether the file actually
// changed, so the caller knows whether a reboot is required for the
// device-tree change to take effect.
func setMuPiHATAudioBlock(path string, enabled bool) (changed bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	original := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	if enabled {
		for _, line := range original {
			if strings.TrimSpace(line) == adafruitStereoAudioBeginMarker {
				return false, errors.New("Adafruit stereo I2S is configured; disable it before enabling MuPiHAT audio")
			}
		}
	}
	beginIdx, endIdx := -1, -1
	for i, line := range original {
		switch strings.TrimSpace(line) {
		case mupihatAudioBeginMarker:
			beginIdx = i
		case mupihatAudioEndMarker:
			endIdx = i
		}
	}
	lines := original
	if beginIdx >= 0 && endIdx > beginIdx {
		lines = append(append([]string{}, original[:beginIdx]...), original[endIdx+1:]...)
	}
	if enabled {
		block := append([]string{mupihatAudioBeginMarker}, mupihatAudioOverlayLines...)
		block = append(block, mupihatAudioEndMarker)
		lines = append(lines, block...)
	}
	if strings.Join(lines, "\n") == strings.Join(original, "\n") {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-config-*")
	if err != nil {
		return false, fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(strings.Join(lines, "\n") + "\n"); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return false, fmt.Errorf("replace Raspberry Pi boot config: %w", err)
	}
	return true, nil
}

func setMuPiHATAudioOnHost(enabled bool) (bool, error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return setMuPiHATAudioBlock(path, enabled)
		}
	}
	return false, errors.New("Raspberry Pi boot config was not found")
}

// The Adafruit stereo bonnet and MuPiHAT share MAX98357A, but they must
// never share a managed boot block. Each can be enabled and removed without
// deleting the other manufacturer's unrelated settings.
const adafruitStereoAudioBeginMarker = "# BEGIN MUPIBOX-NG ADAFRUIT STEREO AUDIO"
const adafruitStereoAudioEndMarker = "# END MUPIBOX-NG ADAFRUIT STEREO AUDIO"

// Adafruit's current board guide uses the plain MAX98357A overlay with
// I2S enabled. The MuPiHAT sdmode-pin=16 parameter does NOT apply here.
var adafruitStereoOverlayLines = []string{"dtparam=i2s=on", "dtoverlay=max98357a"}

func setAdafruitStereoAudioBlock(path string, enabled bool) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	original := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	begin, end := -1, -1
	for i, line := range original {
		switch strings.TrimSpace(line) {
		case adafruitStereoAudioBeginMarker:
			begin = i
		case adafruitStereoAudioEndMarker:
			end = i
		}
	}
	if (begin >= 0) != (end >= 0) || (begin >= 0 && end <= begin) {
		return false, errors.New("invalid Adafruit stereo audio marker block; refusing to rewrite boot config")
	}
	retained := original
	if begin >= 0 {
		retained = append(append([]string{}, original[:begin]...), original[end+1:]...)
	}
	if enabled {
		for _, line := range retained {
			value := strings.TrimSpace(line)
			if value == mupihatAudioBeginMarker || (strings.HasPrefix(value, "dtoverlay=max98357a") && !strings.HasPrefix(value, "#")) {
				return false, errors.New("MAX98357A overlay already configured outside Adafruit block (possibly MuPiHAT); disable it first")
			}
		}
		retained = append(retained, append(append([]string{adafruitStereoAudioBeginMarker}, adafruitStereoOverlayLines...), adafruitStereoAudioEndMarker)...)
	}
	if strings.Join(retained, "\n") == strings.Join(original, "\n") {
		return false, nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-config-*")
	if err != nil {
		return false, fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	defer os.Remove(temporary.Name())
	if _, err = temporary.WriteString(strings.Join(retained, "\n") + "\n"); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, err
	}
	if err = os.Rename(temporary.Name(), path); err != nil {
		return false, fmt.Errorf("replace Raspberry Pi boot config: %w", err)
	}
	return true, nil
}

func setAdafruitStereoAudioOnHost(enabled bool) (bool, error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return setAdafruitStereoAudioBlock(path, enabled)
		}
	}
	return false, errors.New("Raspberry Pi boot config was not found")
}

// Keep dmix at the source sample rate, as for MuPiHAT, but own our
// separate ALSA block so disabling Adafruit does not affect MuPiHAT.
func setAdafruitStereoAsoundRateOnHost(enabled bool) (bool, error) {
	return setManagedAsoundRateBlock("/etc/asound.conf",
		"# BEGIN MUPIBOX-NG ADAFRUIT STEREO ASOUND",
		"# END MUPIBOX-NG ADAFRUIT STEREO ASOUND", enabled)
}

func setManagedAsoundRateBlock(path, beginMarker, endMarker string, enabled bool) (bool, error) {
	raw, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return false, readErr
	}
	existed := readErr == nil
	original := []string{}
	if existed {
		original = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	}
	begin, end := -1, -1
	for i, line := range original {
		switch strings.TrimSpace(line) {
		case beginMarker:
			begin = i
		case endMarker:
			end = i
		}
	}
	if (begin >= 0) != (end >= 0) || (begin >= 0 && end <= begin) {
		return false, errors.New("invalid ALSA rate marker block")
	}
	lines := original
	if begin >= 0 {
		lines = append(append([]string{}, original[:begin]...), original[end+1:]...)
	}
	if enabled {
		for _, line := range lines {
			value := strings.TrimSpace(line)
			if strings.HasPrefix(value, "defaults.pcm.dmix.rate ") && !strings.HasPrefix(value, "#") {
				if value != "defaults.pcm.dmix.rate 44100" {
					return false, errors.New("conflicting ALSA dmix sample rate; configure it manually")
				}
				// An existing setting for 44100 is already satisfactory.
				return false, nil
			}
		}
		lines = append(lines, beginMarker, "defaults.pcm.dmix.rate 44100", endMarker)
	}
	if strings.Join(lines, "\n") == strings.Join(original, "\n") {
		return false, nil
	}
	mode := os.FileMode(0644)
	if existed {
		if info, err := os.Stat(path); err == nil {
			mode = info.Mode().Perm()
		}
	}
	content := strings.Join(lines, "\n")
	if content != "" {
		content += "\n"
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		return false, err
	}
	return true, nil
}

const mupihatAsoundBeginMarker = "# BEGIN MUPIBOX-NG MUPIHAT ASOUND"
const mupihatAsoundEndMarker = "# END MUPIBOX-NG MUPIHAT ASOUND"

// mupihatAsoundRateLines (Phase 11 hardware-acceptance FINAL CORRECTNESS
// round, §1): measured on real hardware, Spotify played back ~9-10%
// faster than its metadata duration -- root cause was the system-wide
// ALSA default for the shared dmix device (/usr/share/alsa/alsa.conf's
// defaults.pcm.dmix.rate, 48000 on stock DietPi) not matching Spotify's
// native 44100Hz decode rate; go-librespot does not resample to whatever
// rate dmix negotiates the way mpv already does, so its 44.1kHz-rate
// samples were clocked out at 48kHz. Forcing dmix's own rate to 44100
// fixes this for Spotify while leaving local playback correct either way
// (mpv resamples to whatever rate is negotiated, verified via a same-path
// wall-clock measurement -- see internal/providers/spotify/config.go's
// ALSADeviceFromMPV doc comment for the measured numbers and the
// alternative approaches ruled out, e.g. wrapping the device string in
// ALSA's plug: plugin, which does not compose with the CARD=/DEV=
// shorthand the way a single device string would need to). This is a
// dmix-wide, not Spotify-specific, setting -- correct here rather than
// per-app because MuPiBox-NG's local and Spotify playback deliberately
// share this exact dmix device (see docs/mupihat.md's "dmix statt
// plughw").
var mupihatAsoundRateLines = []string{
	"defaults.pcm.dmix.rate 44100",
}

// setMuPiHATAsoundBlock mirrors setMuPiHATAudioBlock's idempotent
// add/remove-between-markers approach, but for /etc/asound.conf and with a
// direct (non-atomic) write -- see the write site's own comment for why.
// An absent file is treated as empty for the purposes of computing the
// new content (a bare defaults.pcm.dmix.rate line is valid, complete ALSA
// config on its own, no pcm.!default/ctl.!default block required), but
// note that actually WRITING a brand new file still requires create
// permission on its parent directory, which this process's minimal
// ReadWritePaths= grant (the file itself, not /etc) does not provide --
// in practice this only manages the block on a box whose /etc/asound.conf
// already exists, which every MuPiHAT box seen so far already has as part
// of its manual hardware bring-up.
func setMuPiHATAsoundBlock(path string, enabled bool) (changed bool, err error) {
	raw, readErr := os.ReadFile(path)
	var original []string
	fileExisted := readErr == nil
	if readErr == nil {
		original = strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	} else if !os.IsNotExist(readErr) {
		return false, fmt.Errorf("read ALSA config: %w", readErr)
	}
	beginIdx, endIdx := -1, -1
	for i, line := range original {
		switch strings.TrimSpace(line) {
		case mupihatAsoundBeginMarker:
			beginIdx = i
		case mupihatAsoundEndMarker:
			endIdx = i
		}
	}
	lines := original
	if beginIdx >= 0 && endIdx > beginIdx {
		lines = append(append([]string{}, original[:beginIdx]...), original[endIdx+1:]...)
	}
	if enabled {
		block := append([]string{mupihatAsoundBeginMarker}, mupihatAsoundRateLines...)
		block = append(block, mupihatAsoundEndMarker)
		lines = append(lines, block...)
	}
	if strings.Join(lines, "\n") == strings.Join(original, "\n") {
		return false, nil
	}
	mode := os.FileMode(0644)
	if fileExisted {
		if info, statErr := os.Stat(path); statErr == nil {
			mode = info.Mode().Perm()
		}
	}
	content := strings.Join(lines, "\n")
	if content != "" {
		content += "\n"
	}
	// Deliberately a direct write, NOT the temp-file-then-atomic-rename
	// pattern setMuPiHATAudioBlock uses for config.txt: this process's
	// systemd sandbox (ProtectSystem=strict) grants ReadWritePaths= on
	// the exact file /etc/asound.conf, not its parent directory /etc --
	// creating a temp file in /etc (needed for a rename-based write)
	// requires write access to the DIRECTORY itself, which this
	// deliberately narrow, minimal-privilege grant does not include (and
	// should not: whitelisting all of /etc would defeat the point of the
	// sandbox). Verified on real hardware: the rename-based version
	// failed silently (no error surfaced, file simply never changed);
	// this direct-write version, targeting only the already-whitelisted
	// file, works. config.txt's own /boot entry is a whole directory
	// (already broader), so its rename-based approach is unaffected.
	if err = os.WriteFile(path, []byte(content), mode); err != nil {
		return false, fmt.Errorf("write ALSA config: %w", err)
	}
	return true, nil
}

// setMuPiHATAsoundRateOnHost writes to /etc/asound.conf. This process runs
// under systemd's ProtectSystem=strict (see deploy/mupibox-system-agent.
// service), which makes /etc read-only except for the paths explicitly
// listed in ReadWritePaths= -- /etc/asound.conf must be (and, as of this
// change, is) one of them, or every write here fails silently from this
// function's perspective (a plain permission/read-only-filesystem error);
// verified on real hardware that this is exactly what happened before
// that path was added.
func setMuPiHATAsoundRateOnHost(enabled bool) (bool, error) {
	return setMuPiHATAsoundBlock("/etc/asound.conf", enabled)
}

// setMuPiHATCoreBlock idempotently adds or removes MuPiHAT's I2C/GPIO
// core config.txt lines (see mupihat.CoreConfigLines) between MuPiBox-NG's
// own markers, using the exact same read-modify-atomically-rename
// approach as setMuPiHATAudioBlock above -- but conflict-aware: unlike
// the audio overlay lines (which nothing else on a stock DietPi image
// would plausibly already set), i2c_arm/i2c1/gpio are common things
// dietpi-config itself manages, so a manufacturer line already present
// and correct elsewhere in the file is left alone and never duplicated
// into this block (bootconfig.StatusSatisfiedExternal), and a line
// present with a *different* value (e.g. a different I2C baudrate --
// bootconfig.StatusConflict) is reported back but never silently
// overwritten or duplicated. Only lines genuinely missing from the rest
// of the file (bootconfig.StatusMissing) are written into the managed
// block, so a second call with nothing new to add is a true no-op even
// though the block itself might then be shorter than the full
// mupihat.CoreConfigLines list, or omitted entirely if every line is
// already satisfied externally.
//
// GPIO4 (power cut) and GPIO17 (shutdown trigger) are handled purely by
// the two stock kernel overlays this writes -- gpio-poweroff/
// gpio-shutdown. Nothing here, or anywhere else in MuPiBox-NG, polls or
// drives either pin from userspace; see docs/mupihat.md.
func setMuPiHATCoreBlock(path string, enabled bool) (changed bool, statuses []bootconfig.LineStatus, err error) {
	// The MuPiHAT brings the OnOff SHIM's power path itself: an enabled
	// core replaces a SHIM block instead of leaning on it.
	var replace []managedBlock
	if enabled {
		replace = []managedBlock{{onoffshim.ConfigBeginMarker, onoffshim.ConfigEndMarker}, {powerbutton.ConfigBeginMarker, powerbutton.ConfigEndMarker}}
	}
	return setManagedConfigBlock(path, mupihat.CoreConfigBeginMarker, mupihat.CoreConfigEndMarker, mupihat.CoreConfigLines, enabled, replace...)
}

// setOnOffShimBlock manages the OnOff SHIM's power overlays the same way
// (onoffshim.ConfigLines). With a MuPiHAT core block present both lines
// are already satisfied there and nothing is written.
func setOnOffShimBlock(path string, enabled bool) (changed bool, statuses []bootconfig.LineStatus, err error) {
	if enabled {
		return setManagedConfigBlock(path, onoffshim.ConfigBeginMarker, onoffshim.ConfigEndMarker, onoffshim.ConfigLines, true, managedBlock{powerbutton.ConfigBeginMarker, powerbutton.ConfigEndMarker})
	}
	return setManagedConfigBlock(path, onoffshim.ConfigBeginMarker, onoffshim.ConfigEndMarker, onoffshim.ConfigLines, false)
}

// setPowerButtonBlock never enables gpio-poweroff and refuses to take over
// an external gpio-shutdown configuration with different pin/polarity.
func setPowerButtonBlock(path string, enabled bool, pin int) (bool, []bootconfig.LineStatus, error) {
	if enabled && (pin < 2 || pin > 27) {
		return false, nil, fmt.Errorf("power button GPIO must be 2..27")
	}
	if !enabled && pin == 0 {
		pin = 3
	}
	if enabled {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return false, nil, readErr
		}
		lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		statuses := bootconfig.ComputeStatus(lines, powerbutton.ConfigBeginMarker, powerbutton.ConfigEndMarker, powerbutton.ConfigLines(pin))
		for _, status := range statuses {
			if status.Status == bootconfig.StatusConflict {
				return false, statuses, fmt.Errorf("conflicting external gpio-shutdown overlay: %s (wanted %s)", status.Actual, status.Expected)
			}
		}
	}
	return setManagedConfigBlock(path, powerbutton.ConfigBeginMarker, powerbutton.ConfigEndMarker, powerbutton.ConfigLines(pin), enabled)
}

type managedBlock struct{ begin, end string }

// setManagedConfigBlock writes the missing lines of wanted between begin/end
// (or removes that block), conflict-aware as described above; replace lists
// other managed blocks removed in the same write.
func setManagedConfigBlock(path, begin, end string, wanted []string, enabled bool, replace ...managedBlock) (changed bool, statuses []bootconfig.LineStatus, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, nil, fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	original := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	stripped := bootconfig.StripBlock(original, begin, end)
	for _, other := range replace {
		stripped = bootconfig.StripBlock(stripped, other.begin, other.end)
	}

	lines := stripped
	if enabled {
		external := bootconfig.ComputeStatus(stripped, begin, end, wanted)
		missing := make([]string, 0, len(wanted))
		for _, status := range external {
			if status.Status == bootconfig.StatusMissing {
				missing = append(missing, status.Expected)
			}
		}
		if len(missing) > 0 {
			block := append([]string{begin}, missing...)
			block = append(block, end)
			lines = append(lines, block...)
		}
	}

	if strings.Join(lines, "\n") == strings.Join(original, "\n") {
		return false, bootconfig.ComputeStatus(original, begin, end, wanted), nil
	}

	info, err := os.Stat(path)
	if err != nil {
		return false, nil, err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-config-*")
	if err != nil {
		return false, nil, fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(strings.Join(lines, "\n") + "\n"); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return false, nil, err
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return false, nil, fmt.Errorf("replace Raspberry Pi boot config: %w", err)
	}
	return true, bootconfig.ComputeStatus(lines, begin, end, wanted), nil
}

const mupihatModulesLoadPath = "/etc/modules-load.d/mupibox-mupihat.conf"

func setMuPiHATModuleLoad(enabled bool) error {
	if !enabled {
		if err := os.Remove(mupihatModulesLoadPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove MuPiHAT module-load config: %w", err)
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(mupihatModulesLoadPath), 0755); err != nil {
		return err
	}
	const content = "i2c-dev\n"
	current, _ := os.ReadFile(mupihatModulesLoadPath)
	if string(current) != content {
		if err := os.WriteFile(mupihatModulesLoadPath, []byte(content), 0644); err != nil {
			return fmt.Errorf("write MuPiHAT module-load config: %w", err)
		}
	}
	// If the I2C controller is already active (e.g. after a reboot), expose
	// /dev/i2c-1 immediately. On a pre-reboot enable this is harmless and the
	// modules-load file guarantees the device node appears on the next boot.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runCommand(ctx, "systemd-run", "--quiet", "--wait", "--pipe", "--collect", "modprobe", "i2c-dev"); err != nil {
		return fmt.Errorf("load i2c-dev: %w", err)
	}
	return nil
}

func setPowerButtonOnHost(enabled bool, pin int) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
			changed, statuses, err = setPowerButtonBlock(path, enabled, pin)
			return changed, path, statuses, err
		}
	}
	return false, "", nil, errors.New("Raspberry Pi boot config was not found")
}

func setOnOffShimOnHost(enabled bool) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
			changed, statuses, err = setOnOffShimBlock(path, enabled)
			return changed, path, statuses, err
		}
	}
	return false, "", nil, errors.New("Raspberry Pi boot config was not found")
}

func setMuPiHATCoreOnHost(enabled bool) (changed bool, configPath string, statuses []bootconfig.LineStatus, err error) {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, statErr := os.Stat(path); statErr == nil && info.Mode().IsRegular() {
			changed, statuses, err = setMuPiHATCoreBlock(path, enabled)
			if err == nil {
				err = setMuPiHATModuleLoad(enabled)
			}
			return changed, path, statuses, err
		}
	}
	return false, "", nil, errors.New("Raspberry Pi boot config was not found")
}

// currentHostname reads the box's static hostname the same way hostnamectl
// itself would report it, without shelling out just to check.
func currentHostname() (string, error) {
	data, err := os.ReadFile("/etc/hostname")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// syncHostsHostname keeps the Debian/DietPi self-resolution entry aligned with
// the live hostname. sudo and hostname -f rely on this entry; hostnamectl only
// changes /etc/hostname and the kernel hostname, not /etc/hosts.
func syncHostsHostname(path, hostname string) (bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	hadTrailingNewline := len(raw) > 0 && raw[len(raw)-1] == '\n'
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	out := make([]string, 0, len(lines)+1)
	found := false
	changed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "#") {
			fields := strings.Fields(trimmed)
			if len(fields) > 0 && fields[0] == "127.0.1.1" {
				if found {
					// One canonical self-resolution line is enough. Removing
					// duplicates prevents stale hostnames from surviving a rename.
					changed = true
					continue
				}
				found = true
				replacement := "127.0.1.1\t" + hostname
				if line != replacement {
					changed = true
				}
				out = append(out, replacement)
				continue
			}
		}
		out = append(out, line)
	}
	if !found {
		out = append(out, "127.0.1.1\t"+hostname)
		changed = true
	}
	if !changed {
		return false, nil
	}
	content := strings.Join(out, "\n")
	if hadTrailingNewline || content != "" {
		content += "\n"
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if err = os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

// syncDietPiHostname keeps DietPi's provisioning source of truth aligned with
// the running hostname. The file is optional on non-DietPi installations.
func syncDietPiHostname(path, hostname string) (bool, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	lines := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	replacement := "AUTO_SETUP_NET_HOSTNAME=" + hostname
	found := false
	changed := false
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "AUTO_SETUP_NET_HOSTNAME=") {
			found = true
			if line != replacement {
				lines[i] = replacement
				changed = true
			}
			break
		}
	}
	if !found {
		lines = append(lines, replacement)
		changed = true
	}
	if !changed {
		return false, nil
	}
	content := strings.Join(lines, "\n") + "\n"
	info, err := os.Stat(path)
	if err != nil {
		return false, err
	}
	if err = os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return false, err
	}
	return true, nil
}

// setHostname applies and fully synchronizes a box hostname without rebooting.
// Besides hostnamectl it keeps /etc/hosts and DietPi's provisioning setting in
// sync, then refreshes discovery services that cache or advertise the hostname.
// Re-saving an already-active hostname also repairs stale side files.
func setHostname(ctx context.Context, hostname string) (changed bool, err error) {
	if !hostnameLabel.MatchString(hostname) {
		return false, errors.New("invalid hostname")
	}
	current, currentErr := currentHostname()
	hostnameChanged := currentErr != nil || current != hostname
	if hostnameChanged {
		if err := runCommand(ctx, "hostnamectl", "set-hostname", hostname); err != nil {
			return false, err
		}
	}

	hostsChanged, err := syncHostsHostname("/etc/hosts", hostname)
	if err != nil {
		return hostnameChanged, fmt.Errorf("sync /etc/hosts: %w", err)
	}
	dietPiChanged, err := syncDietPiHostname("/boot/dietpi.txt", hostname)
	if err != nil {
		return hostnameChanged || hostsChanged, fmt.Errorf("sync DietPi hostname: %w", err)
	}
	changed = hostnameChanged || hostsChanged || dietPiChanged

	if changed {
		for _, unit := range []string{"avahi-daemon.service", "nmbd.service", "smbd.service", "wsdd2.service"} {
			if restartErr := restartIfActive(ctx, unit); restartErr != nil {
				log.Printf("%s restart after hostname change failed, continuing: %v", unit, restartErr)
			}
		}
	}
	return changed, nil
}

// restartIfActive restarts unit only if systemd currently reports it as
// active, so this is a safe no-op on a box that never installed/enabled it
// (e.g. no avahi-daemon package) rather than an error.
func restartIfActive(ctx context.Context, unit string) error {
	path, err := exec.LookPath("systemctl")
	if err != nil {
		return nil
	}
	if err := exec.CommandContext(ctx, path, "is-active", "--quiet", unit).Run(); err != nil {
		return nil
	}
	return runCommand(ctx, "systemctl", "restart", unit)
}

// setSpotifyServices reconciles the optional Spotify units with consent.
// Do not unmask administrator-masked units or enable missing units.
func setSpotifyServices(ctx context.Context, enabled bool) error {
	units := []string{"mupibox-soloist-update.timer", "mupibox-spotify.service", "mupibox-soloist.service"}
	states, active := unitStates(ctx, units)
	if enabled {
		var installed []string
		for _, unit := range units {
			state := states[unit]
			if state != "" && state != "not-found" && !strings.HasPrefix(state, "masked") {
				installed = append(installed, unit)
			}
		}
		// The backend ExecConditions select exactly one playback process.
		if err := runSystemctlCommands(ctx, enableUnitsCommands(installed, states, active, true)); err != nil {
			return err
		}
		if !active[units[0]] && states[units[0]] != "" && states[units[0]] != "not-found" && !strings.HasPrefix(states[units[0]], "masked") {
			// Also provisions Soloist on first consent. Do not block Admin on a download.
			return privilegedSystemctl(ctx, "start", "--no-block", "mupibox-soloist-update@auto.service")
		}
		return ctx.Err()
	}
	// Stop the timer, cancel updates, then stop playback. Even an
	// activating (not yet active) unit must not survive consent revocation.
	var errs []error
	stopUnits := func(group []string) {
		for _, unit := range group {
			if state := states[unit]; state != "" && state != "not-found" {
				active[unit] = true
			}
		}
		if err := runSystemctlCommands(ctx, disableUnitsCommands(group, states, active)); err != nil {
			errs = append(errs, err)
		}
	}
	stopUnits(units[:1])
	var updates []string
	for _, unit := range []string{"mupibox-soloist-update@auto.service", "mupibox-soloist-update@force.service"} {
		if state := systemctlQuery(ctx, "is-enabled", unit); state != "" && state != "not-found" {
			updates = append(updates, unit)
		}
	}
	if len(updates) > 0 {
		if err := privilegedSystemctl(ctx, append([]string{"stop"}, updates...)...); err != nil {
			errs = append(errs, err)
		}
	}
	stopUnits(units[1:])
	return errors.Join(append(errs, ctx.Err())...)
}

// restartSpotifyService picks up a regenerated go-librespot config.yml
// (see internal/providers/spotify.WriteConfig, called by mupibox-ng before
// requesting this) -- e.g. after the device_name changed to follow a new
// hostname. Never fails hard if the unit simply is not installed/enabled
// (Spotify Connect is optional, see scripts/install-go-librespot.sh).
func restartSpotifyService(ctx context.Context) error {
	if err := restartIfActive(ctx, "mupibox-spotify.service"); err != nil {
		return err
	}
	return nil
}

// restartSoloistService makes a running Soloist read its stored Spotify
// session again: Soloist logs in once at start and does not retry, so a login
// that failed before the network was up stays failed (see
// spotify.SoloistLoginRecovery). --no-block keeps the request short; a Soloist
// that is not running (other backend, no API key) is left alone.
func restartSoloistService(ctx context.Context) error {
	path, err := exec.LookPath("systemctl")
	if err != nil {
		return nil
	}
	if err := exec.CommandContext(ctx, path, "is-active", "--quiet", "mupibox-soloist.service").Run(); err != nil {
		return nil
	}
	return runCommand(ctx, "systemctl", "restart", "--no-block", "mupibox-soloist.service")
}

// restartAudioBus re-resolves the selected physical/Bluetooth PipeWire sink
// from persistent BoxSettings and recreates the virtual MuPiBox bus routing.
// Providers keep targeting the same virtual sink, so an output switch never
// requires provider-specific playback reconfiguration.
// retargetAudioBus is intentionally non-destructive. The active audio bus
// observes BoxSettings and retargets its existing playback stream every
// second. A stopped bus is started; an active bus must never be restarted
// merely because Bluetooth connects or disconnects.
func retargetAudioBus(ctx context.Context) error {
	if _, err := os.Stat("/etc/systemd/system/mupibox-audio-bus.service"); err != nil {
		return fmt.Errorf("MuPiBox audio bus is not installed: %w", err)
	}
	if err := exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", "mupibox-audio-bus.service").Run(); err == nil {
		return nil
	}
	return runPrivilegedSystemctl(ctx, "start", "mupibox-audio-bus.service")
}

func restartAudioBus(ctx context.Context) error {
	if _, err := os.Stat("/etc/systemd/system/mupibox-audio-bus.service"); err != nil {
		return fmt.Errorf("MuPiBox audio bus is not installed: %w", err)
	}
	return runPrivilegedSystemctl(ctx, "restart", "mupibox-audio-bus.service")
}

func setInitialTurboOnHost(seconds int) error {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return setInitialTurbo(path, seconds)
		}
	}
	return errors.New("Raspberry Pi boot config was not found")
}

func applySystemTuning(ctx context.Context, input request) error {
	if input.SwapEnabled != nil {
		if err := setSwap(ctx, *input.SwapEnabled); err != nil {
			return err
		}
	}
	if input.WaitOnlineEnabled != nil {
		if err := setWaitOnline(ctx, *input.WaitOnlineEnabled); err != nil {
			return err
		}
	}
	if err := setPerformanceMode(input.PerformanceMode); err != nil {
		return err
	}
	if input.SDOverclockMHz != nil {
		if err := setSDOverclockOnHost(*input.SDOverclockMHz); err != nil {
			return err
		}
	}
	if input.InitialTurboSeconds != nil {
		return setInitialTurboOnHost(*input.InitialTurboSeconds)
	}
	return nil
}

var drmConnectorCard = regexp.MustCompile(`^card(\d+)-`)

// activeDRMCard finds the DRM device backing the currently enabled display
// output. The legacy /dev/fb0 framebuffer is not scanned out once the native
// Qt Quick UI takes KMS master, so screenshots must read the real DRM plane.
func activeDRMCard(drmClassPath string) (string, error) {
	matches, err := filepath.Glob(filepath.Join(drmClassPath, "card*-*", "enabled"))
	if err != nil {
		return "", err
	}
	for _, match := range matches {
		raw, readErr := os.ReadFile(match)
		if readErr != nil || strings.TrimSpace(string(raw)) != "enabled" {
			continue
		}
		name := filepath.Base(filepath.Dir(match))
		if sub := drmConnectorCard.FindStringSubmatch(name); sub != nil {
			return "/dev/dri/card" + sub[1], nil
		}
	}
	return "", errors.New("no active display output found")
}

func captureScreenshot(ctx context.Context) ([]byte, error) {
	card, err := activeDRMCard("/sys/class/drm")
	if err != nil {
		return nil, err
	}
	path, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, errors.New("ffmpeg is not installed")
	}
	pixelFormat, err := detectKMSPixelFormat(ctx, path, card)
	if err != nil {
		return nil, err
	}
	command := exec.CommandContext(ctx, path,
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "kmsgrab", "-device", card,
		"-i", "-",
		"-vf", kmsDownloadFilter(pixelFormat),
		"-frames:v", "1", "-update", "1",
		"-c:v", "png", "-f", "image2", "-",
	)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err = command.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	if stdout.Len() == 0 {
		return nil, errors.New("empty screenshot capture")
	}
	return stdout.Bytes(), nil
}

func runPrivilegedSystemctl(ctx context.Context, args ...string) error {
	command := []string{"--quiet", "--wait", "--pipe", "--collect", "systemctl"}
	command = append(command, args...)
	return runCommand(ctx, "systemd-run", command...)
}

// Every systemctl enable/disable/mask/unmask makes PID 1 reload all units
// (0.6-1.4 s on a Pi 4, several times for units with SysV scripts), and the
// backend aligns Samba and Bluetooth on every start. Running them blindly
// cost 11 reloads and ~16 s of systemd work during each boot, right while
// the touchscreen UI was loading. The helpers below read the state first
// (is-enabled/is-active never reload) and only change what differs.
var (
	privilegedSystemctl = runPrivilegedSystemctl
	systemctlQuery      = func(ctx context.Context, args ...string) string {
		// is-enabled/is-active exit non-zero for disabled/inactive units but
		// still print the state on stdout.
		out, _ := exec.CommandContext(ctx, "systemctl", args...).Output()
		lines := strings.Fields(strings.TrimSpace(string(out)))
		if len(lines) == 0 {
			return ""
		}
		return lines[len(lines)-1]
	}
)

// unitFileEnabled: states in which a unit already starts at boot (or can
// never be enabled), so systemctl enable would change nothing.
var unitFileEnabled = map[string]bool{
	"enabled": true, "enabled-runtime": true, "static": true, "indirect": true,
	"alias": true, "generated": true, "transient": true, "linked": true, "linked-runtime": true,
}

func unitStates(ctx context.Context, units []string) (fileState map[string]string, active map[string]bool) {
	fileState, active = map[string]string{}, map[string]bool{}
	for _, unit := range units {
		fileState[unit] = systemctlQuery(ctx, "is-enabled", unit)
		active[unit] = systemctlQuery(ctx, "is-active", unit) == "active"
	}
	return fileState, active
}

// enableUnitsCommands lists the systemctl calls that make units enabled and,
// with start, running: only masked units are unmasked, only units that are
// not enabled yet are enabled, only stopped ones are started.
func enableUnitsCommands(units []string, fileState map[string]string, active map[string]bool, start bool) [][]string {
	var unmask, enable, startUnits []string
	for _, unit := range units {
		state := fileState[unit]
		if strings.HasPrefix(state, "masked") {
			unmask = append(unmask, unit)
		}
		if !unitFileEnabled[state] {
			enable = append(enable, unit)
		}
		if start && !active[unit] {
			startUnits = append(startUnits, unit)
		}
	}
	var commands [][]string
	if len(unmask) > 0 {
		commands = append(commands, append([]string{"unmask"}, unmask...))
	}
	if len(enable) > 0 {
		commands = append(commands, append([]string{"enable"}, enable...))
	}
	if len(startUnits) > 0 {
		commands = append(commands, append([]string{"start"}, startUnits...))
	}
	return commands
}

// disableUnitsCommands lists the calls that make units disabled and stopped;
// units that are not installed are left alone.
func disableUnitsCommands(units []string, fileState map[string]string, active map[string]bool) [][]string {
	var disable, stop []string
	for _, unit := range units {
		switch state := fileState[unit]; {
		case state == "" || state == "not-found":
		case state == "enabled" || state == "enabled-runtime" || strings.HasPrefix(state, "linked"):
			disable = append(disable, unit)
		case active[unit]:
			stop = append(stop, unit)
		}
	}
	var commands [][]string
	if len(disable) > 0 {
		commands = append(commands, append([]string{"disable", "--now"}, disable...))
	}
	if len(stop) > 0 {
		commands = append(commands, append([]string{"stop"}, stop...))
	}
	return commands
}

func runSystemctlCommands(ctx context.Context, commands [][]string) error {
	for _, args := range commands {
		if err := privilegedSystemctl(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func ensureUnitsEnabled(ctx context.Context, units []string, start bool) error {
	fileState, active := unitStates(ctx, units)
	return runSystemctlCommands(ctx, enableUnitsCommands(units, fileState, active, start))
}

func ensureUnitsDisabled(ctx context.Context, units []string) error {
	fileState, active := unitStates(ctx, units)
	return runSystemctlCommands(ctx, disableUnitsCommands(units, fileState, active))
}

func setSendspinService(ctx context.Context, enabled bool) error {
	if _, err := os.Stat("/etc/systemd/system/mupibox-sendspin.service"); err != nil {
		return fmt.Errorf("Sendspin service is not installed: %w", err)
	}
	if _, err := os.Stat("/opt/mupibox-release/current/bin/sendspin-player"); err != nil {
		return fmt.Errorf("Sendspin player is not installed: %w", err)
	}
	// Keep the unit enabled even while the feature is disabled. On boot the
	// wrapper reads box.settings and exits immediately when Sendspin is off;
	// when it is on, the same enabled unit starts the player automatically.
	// This keeps DB restore/migration as the single source of truth instead of
	// duplicating enabled state in systemd symlinks.
	if err := ensureUnitsEnabled(ctx, []string{"mupibox-sendspin.service"}, false); err != nil {
		return err
	}
	if enabled {
		return runPrivilegedSystemctl(ctx, "restart", "mupibox-sendspin.service")
	}
	return runPrivilegedSystemctl(ctx, "stop", "mupibox-sendspin.service")
}

func setBluetoothService(ctx context.Context, enabled bool) error {
	if enabled {
		return ensureUnitsEnabled(ctx, []string{"bluetooth.service"}, true)
	}
	return ensureUnitsDisabled(ctx, []string{"bluetooth.service"})
}

// Delegate the delayed transition to PID 1, not a goroutine that could
// disappear on a service restart. A successful response means systemd
// accepted the timer; it does not certify physical power removal.
func schedulePower(action string) error {
	if action != "reboot" && action != "poweroff" {
		return errors.New("invalid power action")
	}
	path, err := exec.LookPath("systemctl")
	if err != nil {
		return errors.New("systemctl is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runCommand(ctx, "systemd-run", "--quiet", "--collect", "--unit=mupibox-power-transition", "--on-active=1500ms", "--timer-property=AccuracySec=100ms", "--timer-property=RemainAfterElapse=no", path, "--no-block", action); err != nil {
		return fmt.Errorf("systemd did not accept power transition: %w", err)
	}
	log.Printf("systemd accepted %s timer (mupibox-power-transition.timer)", action)
	return nil
}

var nasMountID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
var nasServerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)

func nasTargetPath(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !nasMountID.MatchString(id) {
		return "", errors.New("invalid NAS id")
	}
	return filepath.Join("/var/lib/mupibox-ng/mounts/nas", id), nil
}

func legacyNASTargetPath(id string) (string, error) {
	id = strings.TrimSpace(id)
	if !nasMountID.MatchString(id) {
		return "", errors.New("invalid NAS id")
	}
	return filepath.Join("/srv/mupibox/nas", id), nil
}

func hostMountPoint(target string) bool {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return false
	}
	target = filepath.Clean(target)
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 4 && strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\").Replace(fields[4]) == target {
			return true
		}
	}
	return false
}

func migrateLegacyNASMount(ctx context.Context, id string) error {
	legacy, err := legacyNASTargetPath(id)
	if err != nil {
		return err
	}
	if hostMountPoint(legacy) {
		unitID := strings.NewReplacer(".", "-", "_", "-").Replace(id)
		if err := runHostCommand(ctx, "mupibox-nas-legacy-unmount-"+unitID+".service", 10, "umount", legacy); err != nil {
			return fmt.Errorf("unmount legacy NAS path: %w", err)
		}
	}
	_ = os.Remove(legacy)
	return nil
}

func validateNASRequest(input request) error {
	if _, err := nasTargetPath(input.NASID); err != nil {
		return err
	}
	if !nasServerName.MatchString(strings.TrimSpace(input.NASServer)) || strings.Contains(input.NASServer, "..") {
		return errors.New("invalid NAS server")
	}
	if input.NASShare == "" || len([]rune(input.NASShare)) > 80 || strings.ContainsAny(input.NASShare, "/\\\r\n\x00") {
		return errors.New("invalid SMB share")
	}
	for _, pair := range []struct{ name, value string }{{"username", input.NASUsername}, {"domain", input.NASDomain}, {"password", input.NASPassword}} {
		if strings.ContainsAny(pair.value, "\r\n\x00") {
			return fmt.Errorf("invalid NAS %s", pair.name)
		}
	}
	if !input.NASGuest && strings.TrimSpace(input.NASUsername) == "" {
		return errors.New("NAS username is required")
	}
	return nil
}

func runHostCommand(ctx context.Context, unit string, timeoutSeconds int, name string, args ...string) error {
	path, err := exec.LookPath(name)
	if err != nil {
		return fmt.Errorf("%s is not installed", name)
	}
	runArgs := []string{"--quiet", "--wait", "--collect", "--pipe", "--unit", unit,
		"--property", fmt.Sprintf("TimeoutStartSec=%ds", timeoutSeconds), path}
	runArgs = append(runArgs, args...)
	return runCommand(ctx, "systemd-run", runArgs...)
}

// Each read-only SMB mount owns its transport; a new mount must not reuse
// a dead socket after roaming. Shorten kernel dead-peer detection as a fallback.
func smbReadOnlyOptions() []string {
	return []string{"ro", "nosuid", "nodev", "noexec", "soft", "iocharset=utf8", "nosharesock", "echo_interval=10"}
}

// Only detach a MuPiBox read-only CIFS mount. Never force a writable or
// unrelated filesystem off the host.
func readOnlyCIFSMount(raw, target string) bool {
	found := false
	for _, line := range strings.Split(raw, "\n") {
		parts := strings.SplitN(line, " - ", 2)
		if len(parts) != 2 {
			continue
		}
		left, right := strings.Fields(parts[0]), strings.Fields(parts[1])
		if len(left) < 6 || len(right) < 3 || left[4] != target {
			continue
		}
		if found || right[0] != "cifs" || !strings.Contains(","+left[5]+",", ",ro,") {
			return false
		}
		found = true
	}
	return found
}

// Enumerate only direct, validated NAS mountpoints; the shutdown helper
// never traverses or stats an unreachable remote filesystem.
func readOnlyCIFSNASMounts(raw string) []string {
	var targets []string
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		target := fields[4]
		id := filepath.Base(target)
		canonical, err := nasTargetPath(id)
		if err == nil && canonical == target && readOnlyCIFSMount(raw, target) {
			targets = append(targets, target)
		}
	}
	return targets
}

func detachNASForShutdown() error {
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	var result error
	for _, target := range readOnlyCIFSNASMounts(string(raw)) {
		if err := syscall.Unmount(target, syscall.MNT_DETACH); err != nil && !errors.Is(err, syscall.EINVAL) {
			result = errors.Join(result, err)
		}
	}
	return result
}

func detachSMBNAS(ctx context.Context, id string) error {
	target, err := nasTargetPath(id)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile("/proc/self/mountinfo")
	if err != nil {
		return err
	}
	if !readOnlyCIFSMount(string(raw), target) {
		return errors.New("not a read-only CIFS NAS mount")
	}
	unitID := strings.NewReplacer(".", "-", "_", "-").Replace(id)
	return runHostCommand(ctx, "mupibox-nas-detach-"+unitID+".service", 5, "umount", "-l", "--", target)
}

func mountNAS(ctx context.Context, input request) error {
	if err := wireGuardNASAccess(input); err != nil {
		return err
	}
	if strings.EqualFold(strings.TrimSpace(input.NASProtocol), "webdav") {
		return mountWebDAV(ctx, input)
	}
	if err := validateNASRequest(input); err != nil {
		return err
	}
	if err := migrateLegacyNASMount(ctx, input.NASID); err != nil {
		return err
	}
	target, _ := nasTargetPath(input.NASID)
	if err := os.MkdirAll(target, 0750); err != nil {
		return err
	}
	account, err := user.Lookup("mupibox")
	if err != nil {
		return fmt.Errorf("lookup mupibox account: %w", err)
	}
	uid, err := strconv.Atoi(account.Uid)
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(account.Gid)
	if err != nil {
		return err
	}
	options := append(smbReadOnlyOptions(),
		fmt.Sprintf("uid=%d", uid), fmt.Sprintf("gid=%d", gid), "file_mode=0440", "dir_mode=0550")
	credentials := ""
	if input.NASGuest {
		options = append(options, "guest")
	} else {
		credentialDir := "/run/mupibox-system-agent"
		credentialPath := filepath.Join(credentialDir, "nas-"+input.NASID+".credentials")
		credentials = "username=" + input.NASUsername + "\npassword=" + input.NASPassword + "\n"
		if input.NASDomain != "" {
			credentials += "domain=" + input.NASDomain + "\n"
		}
		if err := os.WriteFile(credentialPath, []byte(credentials), 0600); err != nil {
			return fmt.Errorf("write NAS credentials: %w", err)
		}
		defer os.Remove(credentialPath)
		options = append(options, "credentials="+credentialPath)
	}
	source := "//" + input.NASServer + "/" + input.NASShare
	unitID := strings.NewReplacer(".", "-", "_", "-").Replace(input.NASID)
	unit := "mupibox-nas-mount-" + unitID + ".service"
	if err := runHostCommand(ctx, unit, 15, "mount.cifs", source, target, "-o", strings.Join(options, ",")); err != nil {
		return fmt.Errorf("mount NAS: %w", err)
	}
	return nil
}

func unmountNAS(ctx context.Context, id string) error {
	target, err := nasTargetPath(id)
	if err != nil {
		return err
	}
	unitID := strings.NewReplacer(".", "-", "_", "-").Replace(id)
	// A WebDAV share is an rclone process; stopping it unmounts the share.
	stopWebDAVMount(ctx, id)
	if hostMountPoint(target) {
		unit := "mupibox-nas-unmount-" + unitID + ".service"
		args := []string{target}
		if raw, err := os.ReadFile("/proc/self/mountinfo"); err == nil && readOnlyCIFSMount(string(raw), target) {
			args = []string{"-l", "--", target}
		}
		if err := runHostCommand(ctx, unit, 10, "umount", args...); err != nil {
			return fmt.Errorf("unmount NAS: %w", err)
		}
	}
	legacy, _ := legacyNASTargetPath(id)
	if hostMountPoint(legacy) {
		if err := runHostCommand(ctx, "mupibox-nas-legacy-unmount-"+unitID+".service", 10, "umount", legacy); err != nil {
			return fmt.Errorf("unmount legacy NAS: %w", err)
		}
	}
	_ = os.Remove(legacy)
	return nil
}

func handle(connection net.Conn) {
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(70 * time.Second))
	decoder := json.NewDecoder(bufio.NewReader(io.LimitReader(connection, 16<<20)))
	decoder.DisallowUnknownFields()
	var input request
	if err := decoder.Decode(&input); err != nil {
		_ = json.NewEncoder(connection).Encode(response{Error: "invalid request"})
		return
	}
	var err error
	var screenshot []byte
	var telemetryJSON string
	var dataJSON string
	var changed bool
	switch input.Action {
	case "wireguard-status", "wireguard-update", "wireguard-forget", "wireguard-trust", "wireguard-untrust":
		dataJSON, err = handleWireGuard(input)
	case "certificate-status", "certificate-update", "certificate-test", "certificate-enable", "certificate-remove":
		dataJSON, err = handleCertificate(input)
	case "tidal-app-status", "tidal-app-install", "tidal-app-start", "tidal-app-stop", "tidal-app-purge":
		dataJSON, err = handleTIDALApp(input.Action)
	case "lost-notes-guest":
		if err := serveNotesGuest(connection, input.Target, input.PluginVolume); err != nil {
			log.Printf("Lost Notes launcher unavailable: %v", err)
			_ = json.NewEncoder(connection).Encode(response{Error: err.Error()})
		}
		return
	case "links-guest":
		if err := serveLinksGuest(connection, input.Target, input.LinkPage); err != nil {
			log.Printf("Links browser unavailable: %v", err)
			_ = json.NewEncoder(connection).Encode(response{Error: err.Error()})
		}
		return
	case "bluetooth-service":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = setBluetoothService(ctx, input.Enabled)
		cancel()
	case "bluetooth-recover":
		ctx, cancel := context.WithTimeout(context.Background(), 18*time.Second)
		changed, err = recoverBluetoothRadio(ctx)
		cancel()
	case "sendspin-service":
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		err = setSendspinService(ctx, input.Enabled)
		cancel()
	case "mupihat-telemetry":
		var telemetry mupihat.Telemetry
		if input.ExpectedBatteryCells != 0 && input.ExpectedBatteryCells != 2 {
			err = fmt.Errorf("unsupported MuPiHAT battery cell count %d", input.ExpectedBatteryCells)
			break
		}
		telemetry, err = readMuPiHATTelemetry(input.ExpectedBatteryCells, input.InputCurrentLimitMA)
		if err == nil {
			raw, marshalErr := json.Marshal(telemetry)
			if marshalErr != nil {
				err = marshalErr
			} else {
				telemetryJSON = string(raw)
			}
		}
	case "mupihat-soft-reset":
		if input.ExpectedBatteryCells != 0 && input.ExpectedBatteryCells != 2 {
			err = fmt.Errorf("unsupported MuPiHAT battery cell count %d", input.ExpectedBatteryCells)
			break
		}
		err = manualResetMuPiHAT(input.ExpectedBatteryCells, input.InputCurrentLimitMA)
	case "adafruit-stereo-audio":
		changed, err = setAdafruitStereoAudioOnHost(input.Enabled)
		if err == nil {
			asoundChanged, asoundErr := setAdafruitStereoAsoundRateOnHost(input.Enabled)
			if asoundErr != nil {
				log.Printf("Adafruit stereo ALSA rate config failed: %v", asoundErr)
			}
			if raw, marshalErr := json.Marshal(struct {
				AsoundRateChanged bool `json:"asound_rate_changed"`
			}{AsoundRateChanged: asoundChanged}); marshalErr == nil {
				dataJSON = string(raw)
			}
		}
	case "mupihat-audio":
		changed, err = setMuPiHATAudioOnHost(input.Enabled)
		// §1: also manage the ALSA dmix-rate fix (see
		// mupihatAsoundRateLines' doc comment) alongside the
		// device-tree overlay -- same "enable MuPiHAT audio
		// correctly" action, but deliberately NOT folded into
		// `changed`/reboot_required above: the boot-config overlay
		// needs a reboot, this only needs mupibox-spotify restarted
		// (the caller, PUT /api/admin/audio/mupihat, does that itself
		// via RestartSpotifyService when asound_rate_changed is true).
		// Best-effort: a failure here must not fail the primary
		// overlay request, which already succeeded/failed on its own.
		if asoundChanged, asoundErr := setMuPiHATAsoundRateOnHost(input.Enabled); asoundErr == nil {
			if raw, marshalErr := json.Marshal(struct {
				AsoundRateChanged bool `json:"asound_rate_changed"`
			}{AsoundRateChanged: asoundChanged}); marshalErr == nil {
				dataJSON = string(raw)
			}
		} else {
			log.Printf("ALSA dmix-rate config update failed, continuing: %v", asoundErr)
		}
	case "sd-controller-status":
		var status sdControllerStatus
		status, err = hostSDControllerStatus()
		if err == nil {
			var encoded []byte
			encoded, err = json.Marshal(status)
			if err == nil {
				dataJSON = string(encoded)
			}
		}
	case "sd-controller-set":
		var status sdControllerStatus
		status, changed, err = setSDControllerDisabled(input.Enabled)
		if err == nil {
			var encoded []byte
			encoded, err = json.Marshal(status)
			if err == nil {
				dataJSON = string(encoded)
			}
		}
	case "fan-pwm-remove":
		var configPath string
		changed, configPath, err = removeFanPWMOverlay()
		if err == nil {
			buf, marshalErr := json.Marshal(struct {
				ConfigPath string `json:"config_path"`
				Changed    bool   `json:"changed"`
			}{ConfigPath: configPath, Changed: changed})
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(buf)
			}
		}
	case "fan-pwm-configure":
		var configPath string
		changed, configPath, err = applyFanPWMOverlay(input.Pin)
		if err == nil {
			buf, marshalErr := json.Marshal(struct {
				ConfigPath string `json:"config_path"`
				Changed    bool   `json:"changed"`
			}{ConfigPath: configPath, Changed: changed})
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(buf)
			}
		}
	case "mupihat-core", "onoff-shim", "power-button":
		var configPath string
		var statuses []bootconfig.LineStatus
		if input.Action == "onoff-shim" {
			changed, configPath, statuses, err = setOnOffShimOnHost(input.Enabled)
		} else if input.Action == "power-button" {
			changed, configPath, statuses, err = setPowerButtonOnHost(input.Enabled, input.Pin)
		} else {
			changed, configPath, statuses, err = setMuPiHATCoreOnHost(input.Enabled)
		}
		if err == nil {
			raw, marshalErr := json.Marshal(struct {
				ConfigPath string                  `json:"config_path"`
				Lines      []bootconfig.LineStatus `json:"lines"`
			}{ConfigPath: configPath, Lines: statuses})
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "dietpi-soundcards":
		dataJSON, err = dietPiSoundCardsJSON()
	case "dietpi-soundcard":
		ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
		var status dietPiSoundCardStatus
		changed, status, err = setDietPiSoundCard(ctx, input.SoundCard)
		cancel()
		if err == nil {
			raw, marshalErr := json.Marshal(status)
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "display-profile":
		var status displayProfileApplyStatus
		changed, status, err = setDisplayProfileOnHost(input.DisplayProfile, input.DisplayDSI0)
		if err == nil {
			raw, marshalErr := json.Marshal(status)
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "display-touch-rotation":
		changed, err = setTouchRotationOnHost(input.DisplayRotation)
	case "dietpi-display":
		if input.DisplayEnabled == nil {
			err = errors.New("display_enabled is required")
			break
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = applyDietPiDisplay(ctx, input.DisplayConnector, input.DisplayMode, input.DisplayRotation, *input.DisplayEnabled)
		cancel()
		changed = err == nil
	case "display-backlight":
		var status displayBacklightStatus
		status, err = setDisplayBacklightOnHost(input.DisplayPower, input.DisplayBrightness)
		if err == nil {
			raw, marshalErr := json.Marshal(status)
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "screenshot":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		screenshot, err = captureScreenshot(ctx)
		cancel()
	case "remote-display":
		var status agentRemoteDisplayStatus
		if input.Enabled {
			status, err = startRemoteDisplay(time.Duration(input.DurationSeconds) * time.Second)
		} else {
			status = stopRemoteDisplay()
		}
		if err == nil {
			raw, marshalErr := json.Marshal(status)
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "remote-display-status":
		raw, marshalErr := json.Marshal(remoteDisplayStatus())
		if marshalErr != nil {
			err = marshalErr
		} else {
			dataJSON = string(raw)
		}
	case "remote-display-frame":
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		screenshot, err = remoteDisplayFrame(ctx)
		cancel()
	case "remote-touch":
		err = remoteDisplayTouch(input.TouchPhase, input.TouchX, input.TouchY)
	case "screencast-start":
		var status agentScreenCastStatus
		status, err = startScreenCastRotated(input.DisplayRotation)
		if err == nil {
			raw, marshalErr := json.Marshal(status)
			if marshalErr != nil {
				err = marshalErr
			} else {
				dataJSON = string(raw)
			}
		}
	case "screencast-stop":
		raw, marshalErr := json.Marshal(stopScreenCast())
		if marshalErr != nil {
			err = marshalErr
		} else {
			dataJSON = string(raw)
		}
	case "screencast-status":
		raw, marshalErr := json.Marshal(screenCastStatus())
		if marshalErr != nil {
			err = marshalErr
		} else {
			dataJSON = string(raw)
		}
	case "network-change-begin", "network-change-step", "network-change-applied", "network-change-keep",
		"network-change-revert", "network-change-status", "network-path", "network-add", "network-remove", "network-main":
		_ = connection.SetDeadline(time.Now().Add(160 * time.Second))
		dataJSON, err = handleNetworkChange(input)
	case "wifi-state":
		err = networkOperation(networkGuard, input.ChangeID, 90*time.Second, func(ctx context.Context) error {
			return setWiFiState(ctx, input.Interface, input.Enabled, input.WiFiPowerSave)
		})
	case "network-select":
		err = networkOperation(networkGuard, input.ChangeID, 120*time.Second, func(ctx context.Context) error {
			return selectActiveNetworkAdapter(ctx, input.Interface, input.WiFiPowerSave)
		})
	case "wifi-select":
		// Compatibility path for older clients; selection now uses the same
		// single-active-adapter safety logic as the generic network endpoint.
		err = networkOperation(networkGuard, input.ChangeID, 120*time.Second, func(ctx context.Context) error {
			return selectWiFiAdapter(ctx, input.Interface, input.WiFiPowerSave)
		})
	case "wifi-onboard":
		err = networkOperation(networkGuard, input.ChangeID, 90*time.Second, func(ctx context.Context) error {
			return setOnboardWiFi(ctx, input.Enabled)
		})
	case "wifi-path":
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		err = checkWiFiPath(ctx, input.Interface)
		cancel()
	case "wifi-profiles":
		err = networkOperation(networkGuard, input.ChangeID, 15*time.Second, func(context.Context) error {
			return applyWiFiProfiles(input.Profiles, input.WiFiPowerSave)
		})
	case "wifi-stability":
		changed, err = setRTW88DeepLPSDisabled(input.DisableRTW88DeepLPS)
	case "ipv4-config":
		err = networkOperation(networkGuard, input.ChangeID, 65*time.Second, func(ctx context.Context) error {
			return applyIPv4(ctx, input)
		})
	case "release-update":
		if !releaseName.MatchString(input.Target) {
			err = errors.New("invalid release target")
		} else if err = changeOpen(); err == nil {
			err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-update@"+input.Target+".service")
		}
	case "dietpi-update":
		// Only the fixed DietPi check/install actions are permitted; start
		// out-of-process via systemd so a reboot cannot strand this request.
		switch input.Target {
		case "check", "install":
			if err = changeOpen(); err != nil {
				break
			}
			err = runCommand(context.Background(), "systemctl", "start", "--no-block",
				"mupibox-dietpi-update@"+input.Target+".service")
		default:
			err = errors.New("invalid DietPi update action")
		}
	case "os-package-update":
		// The browser can request only three hard-coded APT actions; no
		// arguments or shell expressions ever cross the agent boundary.
		switch input.Target {
		case "check", "upgrade", "full-upgrade":
			if err = changeOpen(); err != nil {
				break
			}
			err = runCommand(context.Background(), "systemctl", "start", "--no-block",
				"mupibox-os-package-update@"+input.Target+".service")
		default:
			err = errors.New("invalid OS package update action")
		}
	case "artifact-update":
		// Phase 11 Alpha-distribution round: the manifest/artifact-based
		// update engine's privileged trigger, mirroring "release-update"
		// exactly (same parameterized-unit-name pattern, same validation)
		// -- never a second, differently-shaped privileged mechanism.
		// ManifestSource/Channel come from the unprivileged mupibox-ng
		// Admin API over the same trusted Unix-socket request this whole
		// switch already gates on; narrowly validated here, then written
		// to a root-owned state file (mupibox-ng cannot write directly
		// under /etc/mupibox-ng -- see scripts/run-artifact-update.sh)
		// before starting the unit that reads them. Local-AI DEEP review
		// (Phase 11 Alpha-distribution round) flagged the write-then-start
		// gap as a theoretical race if two artifact-update requests
		// overlap; accepted as-is for this first implementation (single-
		// admin tool, not attacker-exploitable -- both requests can only
		// ever write the one admin-configured manifest source/channel,
		// never different attacker-chosen values), revisit with a lock
		// file if concurrent update requests become a real scenario.
		switch {
		case !releaseName.MatchString(input.Target):
			err = errors.New("invalid release version")
		case !manifestSourceURL.MatchString(input.ManifestSource):
			err = errors.New("invalid manifest source")
		case !updateChannelName.MatchString(input.Channel):
			err = errors.New("invalid update channel")
		case changeOpen() != nil:
			err = changeOpen()
		default:
			if dirErr := ensureUpdateStateDir(updateStateDir); dirErr != nil {
				err = dirErr
				break
			}
			if writeErr := os.WriteFile(filepath.Join(updateStateDir, "pending-manifest-source"), []byte(input.ManifestSource), 0640); writeErr != nil {
				err = writeErr
				break
			}
			if writeErr := os.WriteFile(filepath.Join(updateStateDir, "pending-channel"), []byte(input.Channel), 0640); writeErr != nil {
				err = writeErr
				break
			}
			err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-artifact-update@"+input.Target+".service")
		}
	case "system-tuning":
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = applySystemTuning(ctx, input)
		cancel()
	case "power":
		err = schedulePower(input.PowerAction)
	case "samba-config":
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		err = configureSamba(ctx, input)
		cancel()
	case "nas-mount":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		// Validation trims the id; file, unit and mount names must use
		// exactly the validated value.
		input.NASID = strings.TrimSpace(input.NASID)
		err = mountNAS(ctx, input)
		cancel()
	case "nas-detach-smb":
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		err = detachSMBNAS(ctx, strings.TrimSpace(input.NASID))
		cancel()
	case "nas-unmount":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = unmountNAS(ctx, strings.TrimSpace(input.NASID))
		cancel()
	case "usb-list":
		var media []usbMedium
		if media, err = realUSBHost.list(); err == nil {
			var raw []byte
			raw, err = json.Marshal(media)
			dataJSON = string(raw)
		}
	case "usb-mount":
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		err = mountUSB(ctx, input.USBID)
		cancel()
	case "usb-unmount":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = unmountUSB(ctx, input.USBID)
		cancel()
	case "set-hostname":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		changed, err = setHostname(ctx, input.Hostname)
		cancel()
	case "set-timezone":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		changed, err = setTimezone(ctx, input.Timezone)
		cancel()
	case "tts-voice-install":
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
		changed, err = installTTSVoice(ctx, input.VoiceID)
		cancel()
	case "tts-voice-remove":
		changed, err = removeTTSVoice(input.VoiceID)
	case "system-password":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err = updateSystemAccountCredentials(ctx, input.Accounts, input.Password)
		cancel()
	case "spotify-services":
		ctx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
		err = setSpotifyServices(ctx, input.Enabled)
		cancel()
	case "spotify-restart":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = restartSpotifyService(ctx)
		cancel()
	case "audio-bus-retarget":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = retargetAudioBus(ctx)
		cancel()
	case "audio-bus-restart":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = restartAudioBus(ctx)
		cancel()
	case "plugin-webengine-install":
		// Fixed on-demand unit. Untrusted plugins cannot select packages or commands.
		err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-plugin-webengine.service")
	case "gallery-video-install":
		// Fixed unit, started when a parent switches videos on.
		err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-gallery-video.service")
	case "plugin-camera-permissions":
		err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-plugin-camera-permissions.service")
	case "soloist-update":
		err = runCommand(context.Background(), "systemctl", "start", "--no-block", "mupibox-soloist-update@force.service")
	case "soloist-restart":
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = restartSoloistService(ctx)
		cancel()
	case "waveshare43-touch":
		var status string
		changed, status, err = setWaveshare43Touch(input.Enabled)
		if raw, marshalErr := json.Marshal(map[string]string{"status": status}); marshalErr == nil {
			dataJSON = string(raw)
		}
	case "power-key-mode":
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		changed, err = setPowerKeyMode(ctx, input.Enabled)
		cancel()
	case "standby-host":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = setStandbyHost(ctx, standbyHostRequest{Active: input.Enabled, PerformanceMode: input.PerformanceMode, DisplayBrightness: input.DisplayBrightness, WiFiPowerSave: input.WiFiPowerSave, USBWiFiOff: input.StandbyUSBWiFiOff, BluetoothOff: input.StandbyBluetoothOff, SignalOff: input.StandbySignalOff})
		cancel()
	case "ui-restart":
		// For a UI that hangs. try-restart leaves a stopped unit stopped.
		_ = connection.SetDeadline(time.Now().Add(100 * time.Second))
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		err = standbySystemctl(ctx, "try-restart", standbyUIUnit)
		cancel()
	case "display-signal":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		err = setDisplaySignal(ctx, input.Enabled)
		cancel()
	case "journal":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		dataJSON, err = readJournal(ctx, input.LogSource, input.LogLines, input.LogBoot, input.LogPriority)
		cancel()
	case "journal-storage-status":
		dataJSON, err = journalStorageStatus()
	case "journal-storage":
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		dataJSON, err = setJournalStorage(ctx, input.Enabled)
		cancel()
	case "power-button-status":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		dataJSON, err = powerButtonHostStatus(ctx, input.Target)
		cancel()
	case "bootloader-status":
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		dataJSON, err = bootloaderStatusJSON(ctx)
		cancel()
	case "bootloader-boot-order":
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		changed, err = setBootOrder(ctx, input.BootOrder)
		if err == nil {
			dataJSON, err = bootloaderStatusJSON(ctx)
		}
		cancel()
	default:
		err = errors.New("unsupported action")
	}
	result := response{OK: err == nil, Changed: changed}
	if err != nil {
		result.Error = err.Error()
	} else if screenshot != nil {
		result.Data = base64.StdEncoding.EncodeToString(screenshot)
	} else if telemetryJSON != "" {
		result.Data = telemetryJSON
	} else if dataJSON != "" {
		result.Data = dataJSON
	}
	_ = json.NewEncoder(connection).Encode(result)
}

func run() error {
	if os.Geteuid() != 0 {
		return errors.New("mupibox-system-agent must run as root")
	}
	defer stopRemoteDisplay()
	defer stopScreenCast()
	if err := os.MkdirAll(filepath.Dir(socketPath), 0770); err != nil {
		return err
	}
	_ = os.Remove(socketPath)
	listener, err := net.Listen("unix", socketPath)
	if err != nil {
		return err
	}
	defer listener.Close()
	defer os.Remove(socketPath)
	if err = os.Chmod(socketPath, 0660); err != nil {
		return err
	}
	networkGuard.Recover()
	recoverStandbyBluetoothOnStart()
	startWaveshare43TouchOnBoot()
	defer ws43.stop()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	wgDone := make(chan struct{})
	go func() { defer close(wgDone); wireGuardController.Run(ctx, wireguard.NetworkEvents(ctx)) }()
	<-wireGuardController.Ready()
	defer func() { stop(); <-wgDone }()
	go func() { <-ctx.Done(); _ = listener.Close() }()
	for {
		connection, acceptErr := listener.Accept()
		if acceptErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			return acceptErr
		}
		go handle(connection)
	}
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--detach-read-only-nas" && os.Geteuid() == 0 {
		if err := detachNASForShutdown(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--network-restore" && os.Geteuid() == 0 {
		if err := runNetworkRestore(os.Args[2:]); err != nil {
			log.Fatal(err)
		}
		return
	}
	if handled, err := runTIDALApp(os.Args[1:]); handled {
		if err != nil {
			log.Fatalf("TIDAL: %v", err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--links-browser" && os.Geteuid() != 0 {
		if err := runLinksBrowser(os.Stdin); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) != 1 {
		log.Fatal("unknown system agent command")
	}
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
