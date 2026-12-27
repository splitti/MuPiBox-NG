package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/connectivity"
)

// Additional adapters run next to the main connection. Their default route has
// a metric, so they never take over while the main one works, and deploy/
// dhclient-additional keeps their DHCP server away from the box's DNS.

// additionalMetric is the lowest metric of an additional adapter. Must match
// deploy/dhclient-additional.
const additionalMetric = 400

var (
	errLastPath     = errors.New("network_last_path")
	errMainAffected = errors.New("network_main_affected")
	errNoPath       = errors.New("network_no_path")
	errAddressUsed  = errors.New("network_address_used")
)

type adapterIPv4 struct{ Address, Gateway string } // empty: DHCP

// adapterMetric differs per adapter: the kernel refuses a second default route
// with the same metric.
func adapterMetric(name string) int {
	digits := strings.TrimLeft(name, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ")
	n, err := strconv.Atoi(digits)
	if err != nil || n < 0 || n > 98 {
		n = 99
	}
	if strings.HasPrefix(name, "wl") {
		n += 100
	}
	return additionalMetric + n
}

func (e wifiEnv) hardwareMAC(name string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(e.sysClassNet, name, "address"))
	if err != nil {
		return "", err
	}
	mac, err := net.ParseMAC(strings.TrimSpace(string(raw)))
	if err != nil || len(mac) != 6 {
		return "", fmt.Errorf("invalid hardware address of %s", name)
	}
	return mac.String(), nil
}

func additionalInterfaceConfig(name, mac string, wifi, powerSave bool, ip adapterIPv4) string {
	mode := "dhcp"
	if ip.Address != "" {
		mode = "static"
	}
	lines := []string{
		"# Managed by MuPiBox-NG: runs next to the main connection.",
		connectivity.AdditionalMarker + mac,
		"allow-hotplug " + name,
		"iface " + name + " inet " + mode,
		"    pre-up test \"$(cat /sys/class/net/" + name + "/address 2>/dev/null)\" = \"" + mac + "\"",
	}
	const ipv4 = "/proc/sys/net/ipv4/conf"
	lines = append(lines,
		// Without this the route of an unplugged cable stays in use.
		"    pre-up for f in "+ipv4+"/*/ignore_routes_with_linkdown; do echo 1 > \"$f\"; done || true",
		// Two adapters in one network: each answers for its own address only.
		// Otherwise the router may send the traffic of one to the other.
		"    pre-up echo 1 > "+ipv4+"/all/arp_ignore || true",
		"    pre-up echo 2 > "+ipv4+"/all/arp_announce || true")
	if mode == "static" {
		lines = append(lines, "    address "+ip.Address)
		if ip.Gateway != "" {
			lines = append(lines, "    gateway "+ip.Gateway)
		}
	}
	lines = append(lines, "    metric "+strconv.Itoa(adapterMetric(name)))
	if wifi {
		mode := "off"
		if powerSave {
			mode = "on"
		}
		lines = append(lines, "    wpa-conf /etc/wpa_supplicant/wpa_supplicant.conf",
			"    pre-up iw dev "+name+" set power_save "+mode+" || true",
			"    post-down iw dev "+name+" set power_save on || true")
	}
	return strings.Join(lines, "\n") + "\n"
}

// storedIPv4 reads the static address of an adapter's drop-in.
func (e wifiEnv) storedIPv4(name string) adapterIPv4 {
	raw, err := os.ReadFile(filepath.Join(e.interfacesD, name+".conf"))
	if err != nil {
		return adapterIPv4{}
	}
	var ip adapterIPv4
	netmask, static, inside := "", false, false
	for line := range strings.SplitSeq(string(raw), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "iface":
			inside = f[1] == name
			static = static || inside && len(f) > 3 && f[3] == "static"
		case "address":
			if inside {
				ip.Address = f[1]
			}
		case "netmask":
			if inside {
				netmask = f[1]
			}
		case "gateway":
			if inside {
				ip.Gateway = f[1]
			}
		}
	}
	if !static {
		return adapterIPv4{}
	}
	if !strings.Contains(ip.Address, "/") {
		ones := 24
		if mask := net.ParseIP(netmask).To4(); mask != nil {
			ones, _ = net.IPMask(mask).Size()
		}
		ip.Address += "/" + strconv.Itoa(ones)
	}
	if ip.check() != nil {
		return adapterIPv4{}
	}
	return ip
}

func (ip adapterIPv4) check() error {
	if ip.Address == "" {
		return nil
	}
	addr, network, err := net.ParseCIDR(ip.Address)
	if err != nil || addr.To4() == nil || !addr.IsGlobalUnicast() {
		return errors.New("invalid static IPv4 address")
	}
	if ip.Gateway == "" {
		return nil
	}
	if gateway := net.ParseIP(ip.Gateway); gateway == nil || gateway.To4() == nil || !network.Contains(gateway) || gateway.Equal(addr) {
		return errors.New("invalid IPv4 gateway")
	}
	return nil
}

func (e wifiEnv) isWiFi(name string) bool { return wifiInterfaceIn(e.sysClassNet, name) == nil }

func (e wifiEnv) knownAdapter(name string) error {
	if e.isWiFi(name) {
		return nil
	}
	return ethernetInterfaceIn(e.sysClassNet, name)
}

func (e wifiEnv) usable(ctx context.Context, name string) bool {
	if e.isWiFi(name) {
		return e.pathUsable(ctx, name) == nil
	}
	return e.networkPathUsable(ctx, name) == nil
}

// workingAdapters lists the adapters other than except whose gateway answers.
func (e wifiEnv) workingAdapters(ctx context.Context, except string) []string {
	var out []string
	for _, name := range e.networkInterfaces() {
		if name != except && e.hasIPv4(name) && e.usable(ctx, name) {
			out = append(out, name)
		}
	}
	return out
}

// stillWorking waits until all of them work (again).
func (e wifiEnv) stillWorking(ctx context.Context, names []string) error {
	for _, name := range names {
		if e.waitForNetworkPath(ctx, name, e.isWiFi(name)) != nil {
			return fmt.Errorf("%w: %s", errMainAffected, name)
		}
	}
	return nil
}

// addAdapter switches an adapter on without touching any other one. It reports
// whether the adapter found a network; none is not an error.
func (e wifiEnv) addAdapter(ctx context.Context, name string, powerSave bool, ip adapterIPv4) (bool, error) {
	if err := errors.Join(e.knownAdapter(name), ip.check()); err != nil {
		return false, err
	}
	wifi := e.isWiFi(name)
	if wifi {
		ip = adapterIPv4{} // its networks may each need another address
		e.unblockRF(ctx)
	}
	if own, _, err := net.ParseCIDR(ip.Address); err == nil && e.addressUsed(own.String(), name) {
		return false, errAddressUsed
	}
	mac, err := e.hardwareMAC(name)
	if err != nil {
		return false, err
	}
	working := e.workingAdapters(ctx, name)
	if err = os.MkdirAll(e.interfacesD, 0o755); err != nil {
		return false, err
	}
	if _, err = writeFileIfChanged(filepath.Join(e.interfacesD, name+".conf"), additionalInterfaceConfig(name, mac, wifi, powerSave, ip)); err != nil {
		return false, err
	}
	if err = e.restartNoWait(ctx, name); err != nil {
		return false, err
	}
	connected := e.waitForNewAdapter(ctx, name)
	return connected, e.stillWorking(ctx, working)
}

// waitForNewAdapter gives up early when no cable is plugged in.
func (e wifiEnv) waitForNewAdapter(ctx context.Context, name string) bool {
	ctx, cancel := context.WithTimeout(ctx, e.connectWait)
	defer cancel()
	started := time.Now()
	for {
		if e.hasIPv4(name) && e.usable(ctx, name) {
			return true
		}
		if !e.isWiFi(name) && time.Since(started) > e.connectWait/5 {
			if raw, err := os.ReadFile(filepath.Join(e.sysClassNet, name, "carrier")); err != nil || strings.TrimSpace(string(raw)) != "1" {
				return false
			}
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(e.pollEvery):
		}
	}
}

// removeAdapter switches one adapter off. Another one must work before and
// after; there is no way around that.
func (e wifiEnv) removeAdapter(ctx context.Context, name string) error {
	if err := e.knownAdapter(name); err != nil {
		return err
	}
	working := e.workingAdapters(ctx, name)
	if len(working) == 0 {
		return errLastPath
	}
	if err := e.disableNetworkAdapter(ctx, name); err != nil {
		return err
	}
	return e.stillWorking(ctx, working)
}

// makeMain turns an adapter that already works into the main connection. The
// previous one stays on as an additional adapter or is switched off.
func (e wifiEnv) makeMain(ctx context.Context, name string, powerSave, keepPrevious bool) error {
	if err := e.knownAdapter(name); err != nil {
		return err
	}
	if !e.hasIPv4(name) || !e.usable(ctx, name) {
		return errNoPath
	}
	var previous []string
	for _, other := range e.networkInterfaces() {
		if other != name && e.dietpiEnabled(other) && !e.isAdditional(other) {
			previous = append(previous, other)
		}
	}
	promote := func() error {
		if !e.isAdditional(name) {
			return nil
		}
		var err error
		if e.isWiFi(name) {
			if err = e.ensureRoamingConfig(name, powerSave); err == nil {
				err = e.restartIface(ctx, name)
			}
		} else {
			// DietPi's tool keeps the address and drops marker and metric.
			err = e.runTool(ctx, "apply", name, "--enable", "--force")
		}
		if err != nil {
			return err
		}
		if err = e.waitForNetworkPath(ctx, name, e.isWiFi(name)); err != nil {
			return fmt.Errorf("%w: %v", errNoPath, err)
		}
		return nil
	}
	demote := func(other string) error {
		if !keepPrevious {
			return e.disableNetworkAdapter(ctx, other)
		}
		mac, err := e.hardwareMAC(other)
		if err != nil {
			return err
		}
		wifi, ip := e.isWiFi(other), adapterIPv4{}
		if !wifi {
			ip = e.storedIPv4(other)
		}
		if _, err = writeFileIfChanged(filepath.Join(e.interfacesD, other+".conf"), additionalInterfaceConfig(other, mac, wifi, powerSave, ip)); err != nil {
			return err
		}
		if err = e.restartNoWait(ctx, other); err != nil {
			return err
		}
		e.waitForNewAdapter(ctx, other)
		return nil
	}
	// Two Wi-Fi adapters may share the fixed address of a network: the old one
	// has to give it up first. The new one already works with an address of its
	// own, so there is a way in all the time.
	last := previous[:0:0]
	for _, other := range previous {
		if !e.isWiFi(name) || !e.isWiFi(other) {
			last = append(last, other)
		} else if err := demote(other); err != nil {
			return err
		}
	}
	if err := promote(); err != nil {
		return err
	}
	for _, other := range last {
		if err := demote(other); err != nil {
			return err
		}
	}
	if err := e.ensureRoute(ctx, name); err != nil {
		return err
	}
	return e.stillWorking(ctx, []string{name})
}
