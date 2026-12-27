package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mupibox/internal/netguard"
)

// addEthernet gives the fixture a wired adapter with its own hardware address.
func (f *wifiFixture) addEthernet(t *testing.T, name, mac string) {
	t.Helper()
	base := filepath.Join(f.env.sysClassNet, name)
	if err := os.MkdirAll(filepath.Join(base, "device"), 0o755); err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{"address": mac, "type": "1", "carrier": "1"} {
		if err := os.WriteFile(filepath.Join(base, file), []byte(text+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *wifiFixture) conf(name string) string {
	raw, _ := os.ReadFile(filepath.Join(f.env.interfacesD, name+".conf"))
	return string(raw)
}

func TestAdditionalAdapterLeavesTheMainOneAlone(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.addEthernet(t, "eth0", "02:00:00:00:00:0E")
	f.enable(t, "wlan0")
	f.ipv4["wlan0"], f.ipv4["eth0"] = true, true
	ctx, before := context.Background(), f.conf("wlan0")

	connected, err := f.env.addAdapter(ctx, "eth0", false, adapterIPv4{})
	if err != nil || !connected {
		t.Fatal(connected, err)
	}
	if f.conf("wlan0") != before || !slices.Equal(*f.calls, []string{"restart eth0"}) {
		t.Fatalf("main adapter touched: %v\n%s", *f.calls, f.conf("wlan0"))
	}
	for _, want := range []string{"allow-hotplug eth0\n", "iface eth0 inet dhcp\n", "    metric 400\n", `= "02:00:00:00:00:0e"`} {
		if !strings.Contains(f.conf("eth0"), want) {
			t.Fatalf("missing %q in\n%s", want, f.conf("eth0"))
		}
	}
	// What the box does at every start must not switch it off or rewrite it.
	*f.calls = nil
	additional := f.conf("eth0")
	if err = f.env.selectNetworkAdapter(ctx, "wlan0", false); err != nil {
		t.Fatal(err)
	}
	if err = f.env.applyWiFiProfiles(nil, false); err != nil {
		t.Fatal(err)
	}
	if f.conf("eth0") != additional || slices.ContainsFunc(*f.calls, func(c string) bool { return strings.Contains(c, "eth0") }) {
		t.Fatalf("additional adapter lost: %v", *f.calls)
	}
	// Another adapter under the same name is not the one the parent chose.
	f.addEthernet(t, "eth0", "02:00:00:00:00:99")
	if f.env.isAdditional("eth0") {
		t.Fatal("marker counts for foreign hardware")
	}
}

func TestAdditionalWiFiUsesDHCPAndTheSavedNetworks(t *testing.T) {
	text := additionalInterfaceConfig("wlan1", "02:00:00:00:00:01", true, false, adapterIPv4{})
	for _, want := range []string{"inet dhcp", "wpa-conf /etc/wpa_supplicant/wpa_supplicant.conf", "metric 501", "power_save off"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "wpa-roam") {
		t.Fatal("two adapters would share the fixed address of a network")
	}
	seen := map[int]string{}
	for _, name := range []string{"eth0", "eth1", "wlan0", "wlan1"} {
		m := adapterMetric(name)
		if m < additionalMetric || seen[m] != "" {
			t.Fatalf("metric %d of %s", m, name)
		}
		seen[m] = name
	}
}

func TestAddAdapterRefusesBadAddressesAndReportsDamage(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.addEthernet(t, "eth0", "02:00:00:00:00:0e")
	f.enable(t, "wlan0")
	f.ipv4["wlan0"] = true
	ctx := context.Background()
	for _, ip := range []adapterIPv4{{Address: "x"}, {Address: "192.168.7.5"}, {"192.168.7.5/24", "192.168.8.1"}, {"192.168.7.5/24", "192.168.7.5"}, {"127.0.0.1/8", ""}} {
		if _, err := f.env.addAdapter(ctx, "eth0", false, ip); err == nil {
			t.Fatalf("accepted %+v", ip)
		}
	}
	f.env.addressUsed = func(address, except string) bool { return address == "192.168.7.5" && except == "eth0" }
	if _, err := f.env.addAdapter(ctx, "eth0", false, adapterIPv4{"192.168.7.5/24", "192.168.7.1"}); !errors.Is(err, errAddressUsed) {
		t.Fatal(err)
	}
	if f.conf("eth0") != "" {
		t.Fatal("written although refused")
	}
	f.env.restartNoWait = func(context.Context, string) error { f.ipv4["wlan0"] = false; return nil }
	if _, err := f.env.addAdapter(ctx, "eth0", false, adapterIPv4{}); !errors.Is(err, errMainAffected) {
		t.Fatalf("lost main connection not noticed: %v", err)
	}
}

func TestTheLastWorkingAdapterCannotBeSwitchedOff(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.addEthernet(t, "eth0", "02:00:00:00:00:0e")
	f.enable(t, "wlan0")
	f.enable(t, "eth0")
	f.ipv4["wlan0"] = true
	if err := f.env.removeAdapter(context.Background(), "wlan0"); !errors.Is(err, errLastPath) || len(*f.calls) != 0 {
		t.Fatalf("%v %v", err, *f.calls)
	}
	// An address alone is no way in.
	f.ipv4["eth0"] = true
	f.env.networkPathUsable = func(context.Context, string) error { return errors.New("gateway unreachable") }
	if err := f.env.removeAdapter(context.Background(), "wlan0"); !errors.Is(err, errLastPath) {
		t.Fatal(err)
	}
}

func TestMakeMainProvesTheNewAdapterFirst(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.addEthernet(t, "eth0", "02:00:00:00:00:0e")
	f.enable(t, "wlan0")
	f.ipv4["wlan0"] = true
	ctx := context.Background()
	if err := f.env.makeMain(ctx, "eth0", false, false); !errors.Is(err, errNoPath) || len(*f.calls) != 0 {
		t.Fatalf("%v %v", err, *f.calls)
	}
	f.ipv4["eth0"] = true
	if _, err := f.env.addAdapter(ctx, "eth0", false, adapterIPv4{}); err != nil {
		t.Fatal(err)
	}
	*f.calls = nil
	if err := f.env.makeMain(ctx, "eth0", false, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*f.calls, []string{"apply eth0 --enable --force", "restart wlan0"}) || !f.env.isAdditional("wlan0") || f.env.isAdditional("eth0") {
		t.Fatalf("%v\n%s", *f.calls, f.conf("wlan0"))
	}
}

// Both may use the fixed address of the same network: never at the same time.
func TestMakeMainBetweenTwoWiFiAdapters(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan0")
	f.ipv4["wlan0"], f.ipv4["wlan1"] = true, true
	f.env.restartIface = func(_ context.Context, name string) error {
		*f.calls = append(*f.calls, "roaming "+name)
		return nil
	}
	ctx := context.Background()
	if _, err := f.env.addAdapter(ctx, "wlan1", false, adapterIPv4{}); err != nil {
		t.Fatal(err)
	}
	*f.calls = nil
	if err := f.env.makeMain(ctx, "wlan1", false, true); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*f.calls, []string{"restart wlan0", "roaming wlan1"}) || !strings.Contains(f.conf("wlan1"), "wpa-roam") || !strings.Contains(f.conf("wlan0"), "inet dhcp") {
		t.Fatalf("%v", *f.calls)
	}
}

func TestJoinSavedWiFi(t *testing.T) {
	status := func(ssid string) string { return "bssid=02:00:00:00:00:01\nssid=" + ssid + "\nwpa_state=COMPLETED\n" }
	for name, c := range map[string]struct {
		first string
		list  string
		calls []string
		fails bool
	}{
		"back by itself":  {status("Caf\\xc3\\xa9"), "", nil, false},
		"another network": {status("Neighbour"), "network id / ssid / bssid / flags\n0\tNeighbour\tany\t[CURRENT]\n3\tCaf\\xc3\\xa9\tany\t\n", []string{"select_network 3", "enable_network all"}, false},
		"not saved":       {status("Neighbour"), "network id / ssid / bssid / flags\n0\tNeighbour\tany\t[CURRENT]\n", nil, true},
	} {
		now, calls := c.first, []string(nil)
		err := joinSavedWiFiWith(context.Background(), "Café", 20*time.Millisecond, time.Millisecond, func(_ context.Context, args ...string) (string, error) {
			switch args[0] {
			case "status":
				return now, nil
			case "list_networks":
				return c.list, nil
			}
			calls = append(calls, strings.Join(args, " "))
			now = status("Caf\\xc3\\xa9")
			return "OK\n", nil
		})
		if (err != nil) != c.fails || !slices.Equal(calls, c.calls) {
			t.Errorf("%s: %v %v", name, err, calls)
		}
	}
}

func TestStoredAddressOfAnAdapter(t *testing.T) {
	f := newWiFiFixture(t, nil)
	for text, want := range map[string]adapterIPv4{
		"iface eth0 inet dhcp\naddress 192.168.7.5/24\ngateway 192.168.7.1\n":                       {},
		"iface eth0 inet static\naddress 192.168.7.5/25\ngateway 192.168.7.1\n":                     {"192.168.7.5/25", "192.168.7.1"},
		"iface eth0 inet static\n  address 192.168.7.5\n  netmask 255.255.0.0\ngateway 192.168.1.1": {"192.168.7.5/16", "192.168.1.1"},
		"iface eth0 inet static\naddress nonsense\n":                                                {},
	} {
		if err := os.WriteFile(filepath.Join(f.env.interfacesD, "eth0.conf"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := f.env.storedIPv4("eth0"); got != want {
			t.Fatalf("%q: %+v", text, got)
		}
	}
}

func TestDefaultGatewayFromRoutes(t *testing.T) {
	for routes, want := range map[string]string{
		"default via 192.168.7.1 onlink \n":               "192.168.7.1", // filtered by dev: ip omits it
		"default via 192.168.7.1 dev eth0 metric 400\n":   "192.168.7.1",
		"default via 192.168.7.1 dev wlan0\n":             "",
		"default dev eth0 scope link\n":                   "",
		"default via fe80::1\ndefault via 192.168.7.9 \n": "192.168.7.9",
		"": "",
	} {
		if got := defaultGatewayFromRoutes(routes, "eth0"); got != want {
			t.Fatalf("%q: %q", routes, got)
		}
	}
}

func TestSnapshotAndRestoreOfTheNetworkFiles(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.addEthernet(t, "eth0", "02:00:00:00:00:0e")
	f.enable(t, "wlan0")
	wpa, resolv := filepath.Join(f.dir, "wpa.conf"), filepath.Join(f.dir, "resolv.conf")
	for path, text := range map[string]string{wpa: "psk=\"secret\"", resolv: "nameserver 192.168.7.1", f.env.mainFile: "auto lo\n"} {
		if err := os.WriteFile(path, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	addresses := map[string][]string{"wlan0": {"192.168.7.5/24"}}
	var calls []string
	ssid, joined := "Home", ""
	h := networkHost{sysClassNet: f.env.sysClassNet, interfacesD: f.env.interfacesD, mainFile: f.env.mainFile, wpaConfig: wpa, resolvConf: resolv,
		run: func(_ context.Context, name string, args ...string) error {
			if slices.Contains(args, "is-enabled") {
				return errors.New("disabled") // only asks
			}
			calls = append(calls, name+" "+strings.Join(args, " "))
			return nil
		},
		ipv4:     func(name string) []string { return addresses[name] },
		hasRoute: func(_ context.Context, name string) bool { return name == "wlan0" },
		usable: func(_ context.Context, name string) error {
			if len(addresses[name]) == 0 {
				return errors.New("no path")
			}
			return nil
		},
		ssid:     func(context.Context, string) string { return ssid },
		joinWiFi: func(_ context.Context, name, want string) error { joined = name + " " + want; ssid = want; return nil }}
	ctx, dir := context.Background(), t.TempDir()
	if err := h.snapshot(ctx, dir); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(dir)
	for _, file := range files {
		if info, _ := file.Info(); info.Mode().Perm() != 0o600 {
			t.Fatalf("%s is readable for others", file.Name())
		}
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, "copy.json")); strings.Contains(string(raw), "secret") {
		t.Fatal("key in the index")
	}

	// Only a new adapter: the main one is not restarted.
	if err := os.WriteFile(filepath.Join(h.interfacesD, "eth0.conf"), []byte("allow-hotplug eth0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resolv, []byte("nameserver 9.9.9.9"), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := h.restore(ctx, dir, false); err != nil {
		t.Fatal(err)
	}
	if f.conf("eth0") != "" || slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, "wlan0") }) {
		t.Fatalf("%v\n%s", calls, f.conf("eth0"))
	}
	if raw, _ := os.ReadFile(resolv); string(raw) != "nameserver 192.168.7.1" {
		t.Fatalf("DNS stays %s", raw)
	}

	// Other Wi-Fi networks: down with the new files, up with the old ones.
	calls = nil
	if err := os.WriteFile(wpa, []byte("psk=\"other\""), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := h.restore(ctx, dir, false); err != nil {
		t.Fatal(err)
	}
	if joined != "wlan0 Home" {
		t.Fatalf("joined %q", joined)
	}
	if want := []string{"systemctl stop mupibox-dietpi-network-*", "systemctl stop ifup@wlan0.service", "ifdown --force wlan0",
		"ip -4 addr flush dev wlan0", "systemctl start ifup@wlan0.service"}; !slices.Equal(calls, want) {
		t.Fatalf("%q", calls)
	}
	if raw, _ := os.ReadFile(wpa); string(raw) != "psk=\"secret\"" {
		t.Fatal("Wi-Fi networks not restored")
	}
	if info, _ := os.Stat(wpa); info.Mode().Perm() != 0o640 {
		t.Fatal("mode changed")
	}
	// The same files, but the supplicant sits in another saved network.
	ssid, joined, calls = "Neighbour", "", nil
	if err := h.proven(ctx, dir, 20*time.Millisecond, 5*time.Millisecond); !errors.Is(err, netguard.ErrUnproven) {
		t.Fatalf("another network counts as the previous one: %v", err)
	}
	if err := h.restore(ctx, dir, false); err != nil || joined != "wlan0 Home" {
		t.Fatalf("%v, joined %q", err, joined)
	}
	if err := h.proven(ctx, dir, 20*time.Millisecond, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}

	// The unit of an agent that died is stopped before the next one starts.
	calls = nil
	if err := h.restoreWith(ctx, "/agent", dir, 20*time.Millisecond, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if want := []string{"systemctl stop mupibox-network-restore.service",
		"systemd-run --quiet --wait --collect --pipe --unit mupibox-network-restore /agent --network-restore " + dir}; !slices.Equal(calls, want) {
		t.Fatalf("%q", calls)
	}
	addresses = nil
	if err := h.restoreWith(ctx, "/agent", dir, 20*time.Millisecond, 5*time.Millisecond); !errors.Is(err, netguard.ErrUnproven) || !strings.HasSuffix(calls[len(calls)-1], dir+" force") {
		t.Fatalf("%v %q", err, calls)
	}
	if err := h.proven(ctx, dir, 20*time.Millisecond, 5*time.Millisecond); !errors.Is(err, netguard.ErrUnproven) {
		t.Fatal(err)
	}
}

func TestNetworkOperationsDoNotMeetAnOpenChange(t *testing.T) {
	g := &netguard.Guard{Dir: t.TempDir(), Limit: time.Minute, Confirm: time.Minute,
		Snapshot: func(string) error { return nil }, Restore: func(context.Context, string) error { return nil },
		Uptime: func() time.Duration { return time.Hour }, BootID: func() string { return "a" }}
	nothing := func(context.Context) error { return nil }
	id, err := beginNetworkChange(g, "enable", "eth0")
	if err != nil {
		t.Fatal(err)
	}
	if err = networkOperation(g, "", time.Second, nothing); !errors.Is(err, netguard.ErrBusy) {
		t.Fatalf("operation beside the change: %v", err)
	}
	if err = networkOperation(g, "other", time.Second, nothing); !errors.Is(err, netguard.ErrUnknown) {
		t.Fatal(err)
	}
	// Taking the change back ends the work on it.
	err = networkOperation(g, id, time.Minute, func(ctx context.Context) error {
		if _, err := beginNetworkChange(g, "disable", "eth0"); !errors.Is(err, netguard.ErrBusy) {
			t.Errorf("second change: %v", err)
		}
		_ = g.TakeBack(id, "cancelled")
		<-ctx.Done()
		return ctx.Err()
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for range 200 {
		if !g.Busy() {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err = networkOperation(g, "", time.Second, nothing); err != nil {
		t.Fatal(err)
	}
}
