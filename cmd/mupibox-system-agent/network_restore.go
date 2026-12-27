package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/netguard"
)

// The copy of the network configuration behind netguard, and putting it back.
// The agent's sandbox cannot write /etc/wpa_supplicant or /etc/resolv.conf, so
// the way back runs as a transient unit of its own, like DietPi's tools do.

const (
	networkRestoreUnit = "mupibox-network-restore"
	wifiMonitorUnit    = "dietpi-wifi-monitor.service"
)

type savedFile struct {
	Path string      `json:"path"`
	Copy string      `json:"copy"`
	Mode os.FileMode `json:"mode"`
	UID  int         `json:"uid"`
	GID  int         `json:"gid"`
}

type savedInterface struct {
	Name    string   `json:"name"`
	Enabled bool     `json:"enabled"`
	IPv4    []string `json:"ipv4,omitempty"`
	Default bool     `json:"default_route,omitempty"`
	// Usable: the gateway answered through this interface.
	Usable bool `json:"usable,omitempty"`
	// SSID: several saved networks may be in reach, and wpa_supplicant would
	// pick one by itself.
	SSID string `json:"ssid,omitempty"`
}

type networkCopy struct {
	Files      []savedFile      `json:"files"`
	Interfaces []savedInterface `json:"interfaces"`
	// WiFiMonitor: DietPi's reconnect service, which its tool switches off
	// together with any Wi-Fi adapter.
	WiFiMonitor bool `json:"wifi_monitor,omitempty"`
}

// networkHost is the part of the box that snapshot and restore touch.
type networkHost struct {
	sysClassNet, interfacesD, mainFile, wpaConfig, resolvConf string

	run      func(ctx context.Context, name string, args ...string) error
	ipv4     func(name string) []string
	hasRoute func(ctx context.Context, name string) bool
	usable   func(ctx context.Context, name string) error
	ssid     func(ctx context.Context, name string) string
	// joinWiFi connects to a saved network without changing what is saved.
	joinWiFi func(ctx context.Context, name, ssid string) error
}

func defaultNetworkHost() networkHost {
	return networkHost{
		sysClassNet: "/sys/class/net", interfacesD: connectivity.DefaultInterfacesDir, mainFile: connectivity.DefaultInterfacesFile,
		wpaConfig: "/etc/wpa_supplicant/wpa_supplicant.conf", resolvConf: "/etc/resolv.conf",
		run: runCommand, ipv4: interfaceIPv4,
		hasRoute: func(ctx context.Context, name string) bool {
			out, _ := exec.CommandContext(ctx, "ip", "-4", "route", "show", "default", "dev", name).Output()
			return strings.Contains(string(out), "default")
		},
		usable: checkIPv4Path, ssid: wifiSSID, joinWiFi: joinSavedWiFi,
	}
}

func wpaCLI(ctx context.Context, name string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "wpa_cli", append([]string{"-s", wpaClientSocketDir, "-i", name}, args...)...).Output()
	return string(out), err
}

func wifiSSID(ctx context.Context, name string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, _ := wpaCLI(ctx, name, "status")
	return connectedSSID(out)
}

func connectedSSID(status string) string {
	ssid, completed := "", false
	for line := range strings.Lines(status) {
		line = strings.TrimRight(line, "\r\n")
		completed = completed || line == "wpa_state=COMPLETED"
		if value, ok := strings.CutPrefix(line, "ssid="); ok {
			ssid, _ = connectivity.DecodeWPASSID(value)
		}
	}
	if !completed {
		return ""
	}
	return ssid
}

// joinSavedWiFi waits for the supplicant to find the network by itself and
// selects it otherwise. The selection is not saved.
func joinSavedWiFi(ctx context.Context, name, ssid string) error {
	return joinSavedWiFiWith(ctx, ssid, 15*time.Second, time.Second, func(ctx context.Context, args ...string) (string, error) {
		return wpaCLI(ctx, name, args...)
	})
}

func joinSavedWiFiWith(ctx context.Context, ssid string, wait, poll time.Duration, cli func(context.Context, ...string) (string, error)) error {
	connected := func(wait time.Duration) (string, bool) {
		current := ""
		for end := time.Now().Add(wait); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(poll) {
			out, _ := cli(ctx, "status")
			if current = connectedSSID(out); current != "" {
				return current, current == ssid
			}
		}
		return current, false
	}
	current, ok := connected(wait)
	if ok {
		return nil
	}
	list, err := cli(ctx, "list_networks")
	if err != nil {
		return err
	}
	id := ""
	for line := range strings.Lines(list) {
		if f := strings.Split(strings.TrimRight(line, "\r\n"), "\t"); len(f) > 1 {
			if saved, valid := connectivity.DecodeWPASSID(f[1]); valid && saved == ssid {
				id = f[0]
				break
			}
		}
	}
	if id == "" {
		return errors.New("previous Wi-Fi network is not saved")
	}
	// Whatever happens, the other networks stay available for roaming.
	defer func() { _, _ = cli(context.WithoutCancel(ctx), "enable_network", "all") }()
	if _, err = cli(ctx, "select_network", id); err != nil {
		return err
	}
	for end := time.Now().Add(2 * wait); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(poll) {
		out, _ := cli(ctx, "status")
		if connectedSSID(out) == ssid {
			return nil
		}
	}
	return fmt.Errorf("previous Wi-Fi network not reached, connected=%t", current != "")
}

func interfaceIPv4(name string) []string {
	iface, err := net.InterfaceByName(name)
	if err != nil {
		return nil
	}
	var out []string
	addrs, _ := iface.Addrs()
	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok && ipnet.IP.To4() != nil && ipnet.IP.IsGlobalUnicast() {
			out = append(out, ipnet.String())
		}
	}
	return out
}

// interfaces lists the physical adapters, by the same rule as the backend.
func (h networkHost) interfaces() []string {
	entries, _ := os.ReadDir(h.sysClassNet)
	var out []string
	for _, entry := range entries {
		if name := entry.Name(); interfaceName.MatchString(name) &&
			(wifiInterfaceIn(h.sysClassNet, name) == nil || ethernetInterfaceIn(h.sysClassNet, name) == nil) {
			out = append(out, name)
		}
	}
	return out
}

func (h networkHost) files() ([]string, error) {
	files := []string{h.mainFile, h.wpaConfig}
	// A symlink belongs to another resolver, which looks after itself.
	if info, err := os.Lstat(h.resolvConf); err == nil && info.Mode().IsRegular() {
		files = append(files, h.resolvConf)
	}
	entries, err := os.ReadDir(h.interfacesD)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			files = append(files, filepath.Join(h.interfacesD, entry.Name()))
		}
	}
	return files, nil
}

func (h networkHost) snapshot(ctx context.Context, dir string) error {
	files, err := h.files()
	if err != nil {
		return err
	}
	var saved networkCopy
	for i, path := range files {
		raw, err := os.ReadFile(path)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		f := savedFile{Path: path, Copy: fmt.Sprint(i), Mode: info.Mode().Perm()}
		if owner, ok := info.Sys().(*syscall.Stat_t); ok {
			f.UID, f.GID = int(owner.Uid), int(owner.Gid)
		}
		if err = netguard.WriteFile(filepath.Join(dir, f.Copy), raw, 0o600); err != nil {
			return err
		}
		saved.Files = append(saved.Files, f)
	}
	for _, name := range h.interfaces() {
		s := savedInterface{Name: name, Enabled: connectivity.DietPiInterfaceEnabled(h.interfacesD, h.mainFile, name), IPv4: h.ipv4(name)}
		if wifiInterfaceIn(h.sysClassNet, name) == nil && s.Enabled {
			s.SSID = h.ssid(ctx, name)
		}
		if len(s.IPv4) > 0 {
			s.Default = h.hasRoute(ctx, name)
			s.Usable = h.usable(ctx, name) == nil
		}
		saved.Interfaces = append(saved.Interfaces, s)
	}
	saved.WiFiMonitor = h.run(ctx, "systemctl", "is-enabled", "--quiet", wifiMonitorUnit) == nil
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	return netguard.WriteFile(filepath.Join(dir, "copy.json"), raw, 0o600)
}

func readNetworkCopy(dir string) (networkCopy, error) {
	var saved networkCopy
	raw, err := os.ReadFile(filepath.Join(dir, "copy.json"))
	if err == nil {
		err = json.Unmarshal(raw, &saved)
	}
	return saved, err
}

// restore puts the copy back. Only interfaces that differ from it are
// restarted; with force all that were in use.
func (h networkHost) restore(ctx context.Context, dir string, force bool) error {
	saved, err := readNetworkCopy(dir)
	if err != nil {
		return err
	}
	// DietPi's tool may still be running for a change whose caller is gone.
	_ = h.run(ctx, "systemctl", "stop", "mupibox-dietpi-network-*")

	before := map[string]savedFile{}
	content := map[string][]byte{}
	for _, f := range saved.Files {
		before[f.Path] = f
		if content[f.Path], err = os.ReadFile(filepath.Join(dir, f.Copy)); err != nil {
			return err
		}
	}
	current, err := h.files()
	if err != nil {
		return err
	}
	changed := map[string]bool{}
	for _, path := range slices.Concat(current, slices.Collect(mapKeys(before))) {
		raw, readErr := os.ReadFile(path)
		_, had := before[path]
		changed[path] = had != (readErr == nil) || string(raw) != string(content[path])
	}
	shared := changed[h.mainFile]
	sharedWiFi := changed[h.wpaConfig] || changed[filepath.Join(h.interfacesD, wifiProfilesFile)]

	var affected []savedInterface
	for _, name := range h.interfaces() {
		i := slices.IndexFunc(saved.Interfaces, func(s savedInterface) bool { return s.Name == name })
		s := savedInterface{Name: name}
		if i >= 0 {
			s = saved.Interfaces[i]
		}
		now := h.ipv4(name)
		lost := slices.ContainsFunc(s.IPv4, func(a string) bool { return !slices.Contains(now, a) })
		wifi := wifiInterfaceIn(h.sysClassNet, name) == nil
		if changed[filepath.Join(h.interfacesD, name+".conf")] || lost || s.SSID != "" && h.ssid(ctx, name) != s.SSID || !s.Enabled && len(s.IPv4) == 0 && len(now) > 0 ||
			s.Default && !h.hasRoute(ctx, name) || (shared || wifi && sharedWiFi || force) && (s.Enabled || len(s.IPv4) > 0) {
			affected = append(affected, s)
		}
	}
	// Down while the configuration they were brought up with is still there.
	for _, s := range affected {
		// The unit first: an ifup that is still waiting for DHCP holds the lock.
		_ = h.run(ctx, "systemctl", "stop", "ifup@"+s.Name+".service")
		_ = h.run(ctx, "ifdown", "--force", s.Name)
		_ = h.run(ctx, "ip", "-4", "addr", "flush", "dev", s.Name)
	}
	put := func(path string) error {
		f := before[path]
		if !changed[path] {
			// dhclient may have rewritten it in the meantime.
			if raw, err := os.ReadFile(path); err == nil && string(raw) == string(content[path]) {
				return nil
			}
		}
		if err := netguard.WriteFile(path, content[path], f.Mode); err != nil {
			return err
		}
		return os.Chown(path, f.UID, f.GID)
	}
	var errs []error
	for path := range changed {
		if _, had := before[path]; had {
			errs = append(errs, put(path))
		} else if filepath.Dir(path) == filepath.Clean(h.interfacesD) {
			errs = append(errs, os.Remove(path))
		}
	}
	for _, s := range affected {
		if !s.Enabled {
			_ = h.run(ctx, "ip", "link", "set", s.Name, "down")
			continue
		}
		// ifup@ only handles hotplug interfaces.
		if connectivity.InterfaceIsHotplug(h.interfacesD, h.mainFile, s.Name) {
			errs = append(errs, h.run(ctx, "systemctl", "start", "ifup@"+s.Name+".service"))
		} else {
			errs = append(errs, h.run(ctx, "ifup", s.Name))
		}
	}
	for _, s := range affected {
		if s.Enabled && s.SSID != "" {
			if err := h.joinWiFi(ctx, s.Name, s.SSID); err != nil {
				// The files are back; whether the box is reachable is checked next.
				log.Printf("%s: %v", s.Name, err)
			}
		}
	}
	if saved.WiFiMonitor && h.run(ctx, "systemctl", "is-enabled", "--quiet", wifiMonitorUnit) != nil {
		_ = h.run(ctx, "systemctl", "enable", "--now", wifiMonitorUnit)
	}
	if _, had := before[h.resolvConf]; had {
		errs = append(errs, put(h.resolvConf))
	}
	return errors.Join(errs...)
}

func mapKeys[K comparable, V any](m map[K]V) func(func(K) bool) {
	return func(yield func(K) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// proven waits until one of the paths that worked before works again.
func (h networkHost) proven(ctx context.Context, dir string, wait, poll time.Duration) error {
	saved, err := readNetworkCopy(dir)
	if err != nil {
		return err
	}
	var before []savedInterface
	for _, s := range saved.Interfaces {
		if s.Usable {
			before = append(before, s)
		}
	}
	if len(before) == 0 {
		return nil // nothing worked before either
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	for {
		for _, s := range before {
			if s.SSID != "" && h.ssid(ctx, s.Name) != s.SSID {
				err = fmt.Errorf("%s is in another network", s.Name)
			} else if err = h.usable(ctx, s.Name); err == nil {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %v", netguard.ErrUnproven, err)
		case <-time.After(poll):
		}
	}
}

// restoreNetwork is netguard's way back.
func restoreNetwork(ctx context.Context, dir string) error {
	// The work on the change has been cancelled; wait until it has let go.
	release, err := networkSlot.take(ctx)
	if err != nil {
		return err
	}
	defer release()
	h := defaultNetworkHost()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	return h.restoreWith(ctx, self, dir, 45*time.Second, 2*time.Second)
}

// restoreWith tries it gently first and then restarts everything.
func (h networkHost) restoreWith(ctx context.Context, self, dir string, wait, poll time.Duration) error {
	var err error
	for _, force := range []string{"", "force"} {
		args := []string{"--quiet", "--wait", "--collect", "--pipe", "--unit", networkRestoreUnit, self, "--network-restore", dir}
		if force != "" {
			args = append(args, force)
		}
		// A previous agent may have died while its unit still runs, and a
		// second one of that name would be refused.
		_ = h.run(ctx, "systemctl", "stop", networkRestoreUnit+".service")
		if err = h.run(ctx, "systemd-run", args...); err != nil {
			continue
		}
		if err = h.proven(ctx, dir, wait, poll); err == nil {
			return nil
		}
	}
	return err
}

func runNetworkRestore(args []string) error {
	if len(args) == 0 || len(args) > 2 || len(args) == 2 && args[1] != "force" {
		return errors.New("invalid restore command")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	return defaultNetworkHost().restore(ctx, args[0], len(args) == 2)
}
