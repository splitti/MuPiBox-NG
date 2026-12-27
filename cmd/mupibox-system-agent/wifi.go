package main

// DietPi-native Wi-Fi ownership (Alpha networking-repair round).
//
// DietPi (>= 10.7) owns the network stack: /etc/network/interfaces.d/<iface>.conf
// is written by `dietpi-network apply`, ifupdown launches wpa_supplicant (with
// /etc/wpa_supplicant/wpa_supplicant.conf, ctrl_interface group netdev) and DHCP.
// Earlier versions of this agent ran a *second*, private wpa_supplicant per
// interface (own config copy, same /run/wpa_supplicant control directory, no
// DHCP, `ip link` toggling, dtoverlay=disable-wifi in config.txt). On real
// hardware that produced two supplicants on one interface, socket-path
// collisions, an associated-but-addressless USB adapter and a lockout after
// "disable onboard Wi-Fi". This file replaces all of that: the agent never
// starts, stops or configures wpa_supplicant itself, it only asks DietPi to
// enable/disable an interface. Scanning/connecting stays unprivileged through
// wpa_cli against DietPi's supplicant (internal/connectivity).

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mupibox/internal/connectivity"
)

const dietpiNetworkTool = "/boot/dietpi/dietpi-network"

var errDietPiNetworkMissing = errors.New("dietpi-network not found: MuPiBox-NG Wi-Fi management requires DietPi 10.7 or newer")

const wifiProfilesFile = "mupibox-wifi-profiles.conf"

func renderWiFiProfiles(profiles []connectivity.WiFiProfileConfig) (string, error) {
	sorted := append([]connectivity.WiFiProfileConfig(nil), profiles...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].SSID < sorted[j].SSID })
	lines := []string{
		"# Managed by MuPiBox-NG. Per-SSID IP profiles for wpa-roam.",
		"iface default inet dhcp",
	}
	seen := map[string]bool{}
	for _, profile := range sorted {
		if profile.SSID == "" || len([]byte(profile.SSID)) > 32 || seen[profile.SSID] {
			return "", errors.New("invalid or duplicate Wi-Fi profile SSID")
		}
		seen[profile.SSID] = true
		id := connectivity.WiFiProfileID(profile.SSID)
		switch profile.Mode {
		case "", "dhcp":
			lines = append(lines, "", "iface "+id+" inet dhcp")
		case "static":
			ip, _, err := net.ParseCIDR(profile.Address)
			if err != nil || ip.To4() == nil {
				return "", fmt.Errorf("invalid static IPv4 address for %s", profile.SSID)
			}
			if gateway := net.ParseIP(profile.Gateway); gateway == nil || gateway.To4() == nil {
				return "", fmt.Errorf("invalid IPv4 gateway for %s", profile.SSID)
			}
			lines = append(lines, "", "iface "+id+" inet static", "    address "+profile.Address, "    gateway "+profile.Gateway)
			if len(profile.DNS) > 0 {
				for _, value := range profile.DNS {
					if ip := net.ParseIP(value); ip == nil || ip.To4() == nil {
						return "", fmt.Errorf("invalid IPv4 DNS for %s", profile.SSID)
					}
				}
				lines = append(lines, "    dns-nameservers "+strings.Join(profile.DNS, " "))
			}
		default:
			return "", fmt.Errorf("invalid IP mode for %s", profile.SSID)
		}
	}
	return strings.Join(lines, "\n") + "\n", nil
}

func roamingInterfaceConfig(name string, powerSave bool, hardwareMAC string) (string, error) {
	if !interfaceName.MatchString(name) {
		return "", errors.New("invalid Wi-Fi interface")
	}
	parsedMAC, err := net.ParseMAC(strings.TrimSpace(hardwareMAC))
	if err != nil || len(parsedMAC) != 6 {
		return "", errors.New("invalid Wi-Fi hardware MAC")
	}
	hardwareMAC = strings.ToLower(parsedMAC.String())
	powerMode := "off"
	if powerSave {
		powerMode = "on"
	}
	return strings.Join([]string{
		"# Managed by MuPiBox-NG: fast boot + per-SSID IP profiles.",
		"# Hardware guard: runtime wlanN names may change between boots.",
		"allow-hotplug " + name,
		"iface " + name + " inet manual",
		"    pre-up test \"$(cat /sys/class/net/" + name + "/address 2>/dev/null)\" = \"" + hardwareMAC + "\"",
		"    wpa-roam /etc/wpa_supplicant/wpa_supplicant.conf",
		"    pre-up iw dev " + name + " set power_save " + powerMode + " || true",
		"    post-down iw dev " + name + " set power_save on || true",
		"",
	}, "\n"), nil
}

func (e wifiEnv) ensureRoamingConfig(name string, powerSave bool) error {
	rawMAC, err := os.ReadFile(filepath.Join(e.sysClassNet, name, "address"))
	if err != nil {
		return fmt.Errorf("read Wi-Fi hardware MAC for %s: %w", name, err)
	}
	content, err := roamingInterfaceConfig(name, powerSave, strings.TrimSpace(string(rawMAC)))
	if err != nil {
		return err
	}
	if err = os.MkdirAll(e.interfacesD, 0o755); err != nil {
		return err
	}
	_, err = writeFileIfChanged(filepath.Join(e.interfacesD, name+".conf"), content)
	return err
}

func (e wifiEnv) applyWiFiProfiles(profiles []connectivity.WiFiProfileConfig, powerSave bool) error {
	content, err := renderWiFiProfiles(profiles)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(e.interfacesD, 0o755); err != nil {
		return err
	}
	if _, err = writeFileIfChanged(filepath.Join(e.interfacesD, wifiProfilesFile), content); err != nil {
		return err
	}
	// Rewriting an already-UP interface file does not interrupt the current
	// connection. It only changes how the next ifup/boot behaves. This is
	// intentional: never risk the admin/SSH path while migrating to roaming.
	for _, name := range e.wifiInterfaces() {
		if !e.dietpiEnabled(name) || e.isAdditional(name) {
			continue
		}
		if err = e.ensureRoamingConfig(name, powerSave); err != nil {
			return err
		}
	}
	return nil
}

func applyWiFiProfiles(profiles []connectivity.WiFiProfileConfig, powerSave bool) error {
	return defaultWiFiEnv().applyWiFiProfiles(profiles, powerSave)
}

type wifiEnv struct {
	sysClassNet  string
	interfacesD  string
	mainFile     string
	bootConfigs  []string
	runTool      func(ctx context.Context, args ...string) error
	startIface   func(ctx context.Context, name string) error
	restartIface func(ctx context.Context, name string) error
	// restartNoWait leaves the wait for an address to the caller.
	restartNoWait func(ctx context.Context, name string) error
	// addressUsed: another adapter of the box has this address.
	addressUsed  func(address, except string) bool
	unblockRF    func(ctx context.Context)
	setPowerSave func(ctx context.Context, name string, enabled bool) error
	hasIPv4      func(name string) bool
	// clearStaleIPv4 removes a residual address on an adapter that DietPi
	// considers disabled. Only call after another network path is proven.
	clearStaleIPv4 func(ctx context.Context, name string) error
	// pathUsable proves an adapter is an independent working network path:
	// associated, has IPv4, and reaches the gateway through that interface.
	pathUsable        func(ctx context.Context, name string) error
	networkPathUsable func(ctx context.Context, name string) error
	ensureRoute       func(ctx context.Context, name string) error
	otherLink         func(name string) bool
	pollEvery         time.Duration
	connectWait       time.Duration
}

func defaultWiFiEnv() wifiEnv {
	return wifiEnv{
		sysClassNet: "/sys/class/net",
		interfacesD: connectivity.DefaultInterfacesDir,
		mainFile:    connectivity.DefaultInterfacesFile,
		bootConfigs: []string{"/boot/firmware/config.txt", "/boot/config.txt"},
		runTool:     runDietPiNetwork,
		startIface: func(ctx context.Context, name string) error {
			return runCommand(ctx, "systemctl", "start", "ifup@"+name+".service")
		},
		restartIface: func(ctx context.Context, name string) error {
			return runCommand(ctx, "systemctl", "restart", "ifup@"+name+".service")
		},
		restartNoWait: func(ctx context.Context, name string) error {
			return runCommand(ctx, "systemctl", "restart", "--no-block", "ifup@"+name+".service")
		},
		addressUsed: anotherInterfaceHasAddress,
		unblockRF:   func(ctx context.Context) { _ = runCommand(ctx, "rfkill", "unblock", "wifi") },
		setPowerSave: func(ctx context.Context, name string, enabled bool) error {
			mode := "off"
			if enabled {
				mode = "on"
			}
			return runCommand(ctx, "iw", "dev", name, "set", "power_save", mode)
		},
		hasIPv4: connectivity.InterfaceHasGlobalIPv4,
		clearStaleIPv4: func(ctx context.Context, name string) error {
			// The lingering ifup@ service can survive a previous fallback.
			// Never touch the active adapter; the caller has already proven
			// another network path and passes only the obsolete interface.
			if err := runCommand(ctx, "systemctl", "stop", "ifup@"+name+".service"); err != nil {
				return err
			}
			return runCommand(ctx, "ip", "-4", "addr", "flush", "dev", name)
		},
		pathUsable:        checkWiFiPath,
		networkPathUsable: checkIPv4Path,
		ensureRoute:       ensureDefaultRoute,
		otherLink:         anotherInterfaceHasGlobalIPv4,
		pollEvery:         time.Second,
		connectWait:       40 * time.Second,
	}
}

// runDietPiNetwork executes dietpi-network as a transient systemd unit, the
// same pattern setSwap uses for DietPi's own tools: the agent itself runs with
// ProtectSystem=strict and a short write allowlist that DietPi's scripts
// (interfaces.d, /run, /var/tmp, ifup) do not fit into.
var dietpiNetworkMu sync.Mutex

func runDietPiNetwork(ctx context.Context, args ...string) error {
	if info, err := os.Stat(dietpiNetworkTool); err != nil || info.IsDir() {
		return errDietPiNetworkMissing
	}
	// dietpi-network explicitly rejects concurrent runs. Adapter selection,
	// startup recovery and Admin actions may overlap, so serialize every
	// invocation through the privileged system agent.
	dietpiNetworkMu.Lock()
	defer dietpiNetworkMu.Unlock()
	unit := fmt.Sprintf("mupibox-dietpi-network-%d", time.Now().UnixNano())
	full := append([]string{"--quiet", "--wait", "--collect", "--pipe", "--unit", unit, dietpiNetworkTool}, args...)
	return runCommand(ctx, "systemd-run", full...)
}

func anotherInterfaceHasAddress(address, except string) bool {
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Name != except && currentIPv4(iface.Name) == address {
			return true
		}
	}
	return false
}

func anotherInterfaceHasGlobalIPv4(name string) bool {
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		if iface.Name != name && iface.Flags&net.FlagLoopback == 0 && connectivity.InterfaceHasGlobalIPv4(iface.Name) {
			return true
		}
	}
	return false
}

// wifiInterfaces returns every wireless interface, by name only as the
// current runtime handle (names are not stable identities).
func (e wifiEnv) wifiInterfaces() []string {
	entries, err := os.ReadDir(e.sysClassNet)
	if err != nil {
		return nil
	}
	names := []string{}
	for _, entry := range entries {
		name := entry.Name()
		if !interfaceName.MatchString(name) {
			continue
		}
		if _, err := os.Stat(filepath.Join(e.sysClassNet, name, "wireless")); err == nil {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// isOnboard: see connectivity.IsOnboardBus (hardware bus, not driver/name).
func (e wifiEnv) isOnboard(name string) bool {
	return connectivity.IsOnboardBus(connectivity.AdapterBus(e.sysClassNet, name))
}

func (e wifiEnv) dietpiEnabled(name string) bool {
	return connectivity.DietPiInterfaceEnabled(e.interfacesD, e.mainFile, name)
}

func (e wifiEnv) isAdditional(name string) bool {
	return connectivity.InterfaceIsAdditional(e.interfacesD, e.sysClassNet, name)
}

func (e wifiEnv) hasConfig(name string) bool {
	return connectivity.DietPiInterfaceConfigured(e.interfacesD, e.mainFile, name)
}

func (e wifiEnv) enableAdapter(ctx context.Context, name string, powerSave bool) error {
	if err := wifiInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	if e.isAdditional(name) {
		return nil // already on, with a configuration of its own
	}
	if e.dietpiEnabled(name) {
		if err := e.ensureRoamingConfig(name, powerSave); err != nil {
			return err
		}
		if e.setPowerSave != nil {
			_ = e.setPowerSave(ctx, name, powerSave)
		}
		// A stale allow-hotplug stanza may have failed its hardware-MAC guard
		// earlier in this boot after wlanN enumeration changed. Once the stanza
		// has been rewritten for the current hardware, start the unit again if
		// the adapter still has no usable IPv4 address.
		if e.startIface != nil && e.hasIPv4 != nil && !e.hasIPv4(name) {
			return e.startIface(ctx, name)
		}
		return nil
	}
	// --force: DietPi otherwise asks interactively about a second enabled
	// interface with a default route. The caller (selectAdapter) guarantees
	// the previously enabled Wi-Fi adapter is only disabled after this one is
	// connected, so a transient overlap is intentional.
	// No --hotplug: DietPi 10.7.2 writes that value as a bare "hotplug <if>"
	// line that ifupdown ignores; the default boot mode is allow-hotplug.
	args := []string{"apply", name, "--enable", "--force"}
	if !e.hasConfig(name) {
		args = append(args, "--dhcp")
	}
	if err := e.runTool(ctx, args...); err != nil {
		return err
	}
	if err := e.ensureRoamingConfig(name, powerSave); err != nil {
		return err
	}
	// dietpi-network may already have brought a newly-enabled adapter up using
	// the temporary DHCP stanza it just wrote. We replace that stanza with
	// manual+wpa-roam immediately above; restart the ifup unit so the running
	// interface actually uses the per-SSID profile (including a static IPv4)
	// instead of keeping the transient DHCP lease until the next reboot.
	if e.restartIface != nil {
		return e.restartIface(ctx, name)
	}
	if e.startIface != nil {
		return e.startIface(ctx, name)
	}
	return nil
}

func (e wifiEnv) disableAdapter(ctx context.Context, name string) error {
	if err := wifiInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	if !e.dietpiEnabled(name) {
		// On some DietPi fallback boots the interface stays connected with a
		// static IP despite its allow-hotplug stanza being disabled. Do not
		// mistake that stale runtime state for a safely disabled adapter.
		if e.hasIPv4 != nil && e.hasIPv4(name) && e.clearStaleIPv4 != nil {
			return e.clearStaleIPv4(ctx, name)
		}
		return nil
	}
	return e.runTool(ctx, "apply", name, "--disable")
}

func wifiInterfaceIn(sysClassNet, name string) error {
	if !interfaceName.MatchString(name) {
		return errors.New("invalid Wi-Fi interface")
	}
	if _, err := os.Stat(filepath.Join(sysClassNet, name, "wireless")); err != nil {
		return fmt.Errorf("unknown Wi-Fi adapter %s", name)
	}
	return nil
}

// waitForPath waits until the adapter is a proven, independent network path
// (see checkWiFiPath). A DHCP lease alone is not enough: the address may be
// shared with another interface, and traffic may in fact flow over eth0.
func (e wifiEnv) waitForPath(ctx context.Context, name string) error {
	waitCtx, cancel := context.WithTimeout(ctx, e.connectWait)
	defer cancel()
	ticker := time.NewTicker(e.pollEvery)
	defer ticker.Stop()
	var last error
	for {
		if last = e.pathUsable(waitCtx, name); last == nil {
			return nil
		}
		select {
		case <-waitCtx.Done():
			return fmt.Errorf("Wi-Fi adapter %s is not a working network path: %w", name, last)
		case <-ticker.C:
		}
	}
}

// checkWiFiPath verifies association (iw, no supplicant socket needed), an
// IPv4 address, and interface-bound gateway reachability (ICMP or a
// confirmed IPv4 neighbour). Traffic through another interface cannot make
// the check succeed.
func checkWiFiPath(ctx context.Context, name string) error {
	if !interfaceName.MatchString(name) {
		return errors.New("invalid Wi-Fi interface")
	}
	link, err := exec.CommandContext(ctx, "iw", "dev", name, "link").CombinedOutput()
	if err != nil || !strings.Contains(string(link), "Connected to") {
		return errors.New("not associated with an access point")
	}
	return checkIPv4Path(ctx, name)
}

func checkIPv4Path(ctx context.Context, name string) error {
	if !interfaceName.MatchString(name) {
		return errors.New("invalid network interface")
	}
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return err
	}
	addrs, _ := iface.Addrs()
	if !hasGlobalIPv4Address(addrs) {
		return errors.New("no IPv4 address")
	}
	gateway := gatewayForInterface(ctx, name)
	if gateway == "" {
		return errors.New("no gateway known for adapter")
	}
	return probeIPv4Gateway(ctx, name, gateway, func(ctx context.Context, cmd string, args ...string) ([]byte, error) {
		return exec.CommandContext(ctx, cmd, args...).CombinedOutput()
	})
}

// An ICMP timeout is not proof of a broken link: many gateways filter echo
// requests but answer ARP. The bound ping also initiates neighbour discovery.
// Only a kernel-confirmed REACHABLE neighbour on this exact interface counts;
// cached STALE, DELAY, PROBE, PERMANENT, INCOMPLETE and FAILED entries do not.
// No external Internet service is needed, and no routes are changed here.
func probeIPv4Gateway(ctx context.Context, name, gateway string, run func(context.Context, string, ...string) ([]byte, error)) error {
	out, pingErr := run(ctx, "ping", "-I", name, "-c", "2", "-W", "2", gateway)
	if pingErr == nil {
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var exit interface{ ExitCode() int }
	if errors.As(pingErr, &exit) && exit.ExitCode() == 1 {
		neighbours, err := run(ctx, "ip", "-4", "neigh", "show", "to", gateway, "dev", name)
		if err == nil && ctx.Err() == nil && reachableIPv4Neighbour(string(neighbours), name, gateway) {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fmt.Errorf("gateway %s unreachable through %s: %s", gateway, name, strings.TrimSpace(string(out)))
}

func reachableIPv4Neighbour(raw, name, gateway string) bool {
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 || fields[0] != gateway || fields[len(fields)-1] != "REACHABLE" {
			continue
		}
		var mac net.HardwareAddr
		validInterface := true
		for i := 1; i+1 < len(fields); i++ {
			switch fields[i] {
			case "dev":
				validInterface = validInterface && fields[i+1] == name
			case "lladdr":
				mac, _ = net.ParseMAC(fields[i+1])
			}
		}
		if validInterface && len(mac) == 6 && mac[0]&1 == 0 && mac.String() != "00:00:00:00:00:00" {
			return true
		}
	}
	return false
}

func hasGlobalIPv4Address(addrs []net.Addr) bool {
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsGlobalUnicast() {
			return true
		}
	}
	return false
}

// defaultGatewayFromRoutes reads "ip route show default dev NAME". ip leaves the
// "dev" out of the lines when it filters by it; without that a static Ethernet
// connection never had a known gateway and counted as broken.
func defaultGatewayFromRoutes(routes, name string) string {
	for _, line := range strings.Split(routes, "\n") {
		fields := strings.Fields(line)
		devOK := true
		gateway := ""
		for i := 0; i+1 < len(fields); i++ {
			switch fields[i] {
			case "dev":
				devOK = fields[i+1] == name
			case "via":
				if ip := net.ParseIP(fields[i+1]); ip != nil && ip.To4() != nil {
					gateway = ip.String()
				}
			}
		}
		if devOK && gateway != "" {
			return gateway
		}
	}
	return ""
}

// setWiFiState enables or disables one adapter through DietPi. Disabling is
// refused when the adapter is the box's only network link.
func (e wifiEnv) setWiFiState(ctx context.Context, name string, enabled, powerSave bool) error {
	if err := wifiInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	if enabled {
		e.unblockRF(ctx)
		return e.enableAdapter(ctx, name, powerSave)
	}
	if !e.dietpiEnabled(name) {
		return nil
	}
	if !e.otherLink(name) {
		return fmt.Errorf("refusing to disable %s: it is the only network connection of this box", name)
	}
	return e.disableAdapter(ctx, name)
}

// selectAdapter makes name the box's single active Wi-Fi adapter. Interface
// names are runtime handles only; persistent hardware identity is the MAC stored
// by the settings/API layer. Other Wi-Fi adapters are disabled only after the
// selected adapter has a proven working network path.
func (e wifiEnv) selectAdapter(ctx context.Context, name string, powerSave bool) error {
	if err := wifiInterfaceIn(e.sysClassNet, name); err != nil {
		return err
	}
	return e.selectNetworkAdapter(ctx, name, powerSave)
}

// setOnboard disables/enables the board-attached Wi-Fi at the DietPi level
// (reversible, no reboot, no config.txt overlay). Disabling requires another,
// enabled and connected Wi-Fi adapter.
func (e wifiEnv) setOnboard(ctx context.Context, enabled bool) error {
	onboard := []string{}
	external := []string{}
	for _, name := range e.wifiInterfaces() {
		if e.isOnboard(name) {
			onboard = append(onboard, name)
		} else {
			external = append(external, name)
		}
	}
	if !enabled {
		connected := false
		for _, name := range external {
			if e.dietpiEnabled(name) && e.pathUsable(ctx, name) == nil {
				connected = true
				break
			}
		}
		if !connected {
			return errors.New("refusing to disable onboard Wi-Fi: no other Wi-Fi adapter is enabled and connected")
		}
		for _, name := range onboard {
			if err := e.disableAdapter(ctx, name); err != nil {
				return err
			}
		}
		return nil
	}
	if changed, err := e.clearLegacyDisableOverlay(); err != nil {
		return err
	} else if changed {
		return errors.New("a legacy hardware disable overlay was removed from the boot configuration; reboot to bring the onboard Wi-Fi back")
	}
	for _, name := range onboard {
		if err := e.enableAdapter(ctx, name, false); err != nil {
			return err
		}
	}
	return nil
}

// clearLegacyDisableOverlay comments out "dtoverlay=disable-wifi" written by
// older MuPiBox versions (which removed the adapter at hardware level and
// could lock a box out). This code never writes that line anymore.
func (e wifiEnv) clearLegacyDisableOverlay() (bool, error) {
	for _, path := range e.bootConfigs {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		lines := strings.Split(string(raw), "\n")
		changed := false
		for i, line := range lines {
			if strings.TrimSpace(line) == "dtoverlay=disable-wifi" {
				lines[i] = "#dtoverlay=disable-wifi"
				changed = true
			}
		}
		if !changed {
			return false, nil
		}
		return true, os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644)
	}
	return false, nil
}

func setWiFiState(ctx context.Context, name string, enabled, powerSave bool) error {
	return defaultWiFiEnv().setWiFiState(ctx, name, enabled, powerSave)
}

func selectWiFiAdapter(ctx context.Context, name string, powerSave bool) error {
	return defaultWiFiEnv().selectAdapter(ctx, name, powerSave)
}

func setOnboardWiFi(ctx context.Context, enabled bool) error {
	return defaultWiFiEnv().setOnboard(ctx, enabled)
}
