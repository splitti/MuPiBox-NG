package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
)

type wifiFixture struct {
	env   wifiEnv
	calls *[]string
	ipv4  map[string]bool
	dir   string
}

// newWiFiFixture builds a fake sysfs (interface -> hardware bus) plus an empty
// DietPi interfaces.d. The recording tool stands in for dietpi-network and, like
// the real one, writes/updates the drop-in so later state checks see it.
func newWiFiFixture(t *testing.T, buses map[string]string) *wifiFixture {
	t.Helper()
	dir := t.TempDir()
	sys := filepath.Join(dir, "net")
	for name, bus := range buses {
		if err := os.MkdirAll(filepath.Join(sys, name, "wireless"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(sys, name, "device"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sys, name, "address"), []byte("02:00:00:00:00:01\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("/sys/bus/"+bus, filepath.Join(sys, name, "device", "subsystem")); err != nil {
			t.Fatal(err)
		}
	}
	interfacesD := filepath.Join(dir, "interfaces.d")
	if err := os.MkdirAll(interfacesD, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := []string{}
	f := &wifiFixture{calls: &calls, ipv4: map[string]bool{}, dir: dir}
	f.env = wifiEnv{
		sysClassNet:  sys,
		interfacesD:  interfacesD,
		mainFile:     filepath.Join(dir, "interfaces"),
		bootConfigs:  []string{filepath.Join(dir, "config.txt")},
		unblockRF:    func(context.Context) {},
		setPowerSave: func(context.Context, string, bool) error { return nil },
		hasIPv4:      func(name string) bool { return f.ipv4[name] },
		pathUsable: func(_ context.Context, name string) error {
			if f.ipv4[name] {
				return nil
			}
			return errors.New("no path")
		},
		networkPathUsable: func(_ context.Context, name string) error {
			if f.ipv4[name] {
				return nil
			}
			return errors.New("no path")
		},
		restartNoWait: func(_ context.Context, name string) error { *f.calls = append(*f.calls, "restart "+name); return nil },
		addressUsed:   func(string, string) bool { return false },
		ensureRoute:   func(context.Context, string) error { return nil },
		otherLink:     func(name string) bool { return false },
		pollEvery:     5 * time.Millisecond,
		connectWait:   60 * time.Millisecond,
	}
	f.env.runTool = func(_ context.Context, args ...string) error {
		*f.calls = append(*f.calls, strings.Join(args, " "))
		if len(args) >= 3 && args[0] == "apply" {
			name := args[1]
			fp := filepath.Join(interfacesD, name+".conf")
			switch args[2] {
			case "--enable":
				return os.WriteFile(fp, []byte("allow-hotplug "+name+"\niface "+name+" inet dhcp\n"), 0o644)
			case "--disable":
				return os.WriteFile(fp, []byte("iface "+name+" inet dhcp\n"), 0o644)
			}
		}
		return nil
	}
	return f
}

func (f *wifiFixture) enable(t *testing.T, name string) {
	t.Helper()
	fp := filepath.Join(f.env.interfacesD, name+".conf")
	if err := os.WriteFile(fp, []byte("allow-hotplug "+name+"\niface "+name+" inet dhcp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// Adapters are identified by hardware bus, never by wlanN number or driver:
// with the numbers swapped the onboard chip is still the onboard one.
func TestOnboardAdapterIsIdentifiedByBusNotInterfaceName(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "usb", "wlan1": "sdio"})
	if f.env.isOnboard("wlan0") || !f.env.isOnboard("wlan1") {
		t.Fatalf("expected wlan1 (sdio) to be onboard and wlan0 (usb) external")
	}
}

func TestEnableAdapterIsIdempotentAndUsesDietPiOnly(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	var restarted []string
	f.env.restartIface = func(_ context.Context, name string) error { restarted = append(restarted, name); return nil }
	if err := f.env.enableAdapter(context.Background(), "wlan0", false); err != nil {
		t.Fatal(err)
	}
	if len(restarted) != 1 || restarted[0] != "wlan0" {
		t.Fatalf("the interface must be restarted after migration so roaming/static IP takes effect immediately: %v", restarted)
	}
	if got := *f.calls; len(got) != 1 || got[0] != "apply wlan0 --enable --force --dhcp" {
		t.Fatalf("unexpected first enable calls: %v", got)
	}
	raw, err := os.ReadFile(filepath.Join(f.env.interfacesD, "wlan0.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if content := string(raw); !strings.Contains(content, "iface wlan0 inet manual") || !strings.Contains(content, "wpa-roam /etc/wpa_supplicant/wpa_supplicant.conf") {
		t.Fatalf("enabled Wi-Fi must be migrated to roaming mode for the next boot: %s", content)
	} else if !strings.Contains(content, `pre-up test "$(cat /sys/class/net/wlan0/address 2>/dev/null)" = "02:00:00:00:00:01"`) {
		t.Fatalf("enabled Wi-Fi must be guarded by hardware MAC so wlanN renames cannot activate the wrong adapter: %s", content)
	}
	f.ipv4["wlan0"] = true
	// Already enabled and online in DietPi: no second apply (an apply reconnects the interface).
	if err := f.env.enableAdapter(context.Background(), "wlan0", false); err != nil {
		t.Fatal(err)
	}
	if len(*f.calls) != 1 {
		t.Fatalf("enabling an already enabled adapter must be a no-op, calls: %v", *f.calls)
	}
}

func TestEnableAdapterMigratesLegacyAdapterIPToRoaming(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	// A legacy adapter-bound static stanza counts as existing config, so
	// DietPi must not be told to replace it with DHCP. MuPiBox then migrates
	// the adapter itself to manual+wpa-roam; per-SSID IP now lives separately.
	if err := os.WriteFile(filepath.Join(f.env.interfacesD, "wlan0.conf"), []byte("iface wlan0 inet static\naddress 10.0.0.5/24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.env.enableAdapter(context.Background(), "wlan0", false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains((*f.calls)[0], "--dhcp") {
		t.Fatalf("existing configuration must not be replaced by DietPi DHCP first, got: %v", *f.calls)
	}
	raw, err := os.ReadFile(filepath.Join(f.env.interfacesD, "wlan0.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if content := string(raw); !strings.Contains(content, "iface wlan0 inet manual") || strings.Contains(content, "address 10.0.0.5/24") {
		t.Fatalf("legacy adapter-bound IP configuration was not migrated to roaming: %s", content)
	}
}

func TestDietPiEnabledIgnoresCommentedLinesAndFindsMultiNameLines(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	if err := os.WriteFile(filepath.Join(f.env.interfacesD, "wlan0.conf"), []byte("#allow-hotplug wlan0\niface wlan0 inet dhcp\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if f.env.dietpiEnabled("wlan0") {
		t.Fatal("a commented allow-hotplug line must not count as enabled")
	}
	if err := os.WriteFile(f.env.mainFile, []byte("auto lo wlan0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !f.env.dietpiEnabled("wlan0") {
		t.Fatal("expected wlan0 to be enabled through a multi-name auto line in the main file")
	}
}

// The switch must never trade a working adapter for an unproven one.
func TestSelectAdapterKeepsOldAdapterUntilNewOneIsConnected(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan0")
	f.ipv4["wlan0"] = true

	err := f.env.selectAdapter(context.Background(), "wlan1", false)
	if err == nil || !strings.Contains(err.Error(), "previous adapter was kept active") {
		t.Fatalf("expected the switch to fail without an address on wlan1, got %v", err)
	}
	for _, call := range *f.calls {
		if strings.Contains(call, "wlan0") {
			t.Fatalf("wlan0 must not be touched when wlan1 never connected: %v", *f.calls)
		}
	}
	if !f.env.dietpiEnabled("wlan0") {
		t.Fatal("previous adapter was disabled although the new one never connected")
	}
	if f.env.dietpiEnabled("wlan1") {
		t.Fatal("failed target adapter must be disabled again")
	}

	// Once the new adapter has an address it is re-enabled and the old one is
	// disabled only after the new path has been proven.
	f.ipv4["wlan1"] = true
	*f.calls = nil
	if err = f.env.selectAdapter(context.Background(), "wlan1", false); err != nil {
		t.Fatal(err)
	}
	if len(*f.calls) != 2 || (*f.calls)[0] != "apply wlan1 --enable --force" || (*f.calls)[1] != "apply wlan0 --disable" {
		t.Fatalf("expected target enable followed by old adapter disable, got %v", *f.calls)
	}
}

// A failed USB preferred-adapter recovery can leave the onboard Wi-Fi
// address alive even though DietPi no longer marks it as boot-enabled.
// When the preferred adapter reconnects, the old address must be removed.
func TestSelectAdapterClearsStaleUnconfiguredIPv4AfterProvingNewLink(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan1")
	f.ipv4["wlan1"] = true
	f.ipv4["wlan0"] = true
	called := []string{}
	f.env.clearStaleIPv4 = func(_ context.Context, name string) error {
		called = append(called, name)
		f.ipv4[name] = false
		return nil
	}
	if f.env.dietpiEnabled("wlan0") {
		t.Fatal("fixture stale adapter must not be DietPi-enabled")
	}
	if err := f.env.selectAdapter(context.Background(), "wlan1", false); err != nil {
		t.Fatal(err)
	}
	if len(called) != 1 || called[0] != "wlan0" || f.ipv4["wlan0"] {
		t.Fatalf("old adapter IP must be cleared once preferred link is proven: called=%v ipv4=%v", called, f.ipv4)
	}
	if !f.ipv4["wlan1"] {
		t.Fatal("selected connection must remain active")
	}
}

func TestSelectAdapterPreservesStaleIPv4IfPreferredNotReady(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan1")
	f.ipv4["wlan0"] = true
	f.env.clearStaleIPv4 = func(_ context.Context, name string) error {
		t.Fatalf("stale adapter %s touched without a proven preferred network", name)
		return nil
	}
	if err := f.env.selectAdapter(context.Background(), "wlan1", false); err == nil {
		t.Fatal("switch must fail while preferred path is unusable")
	}
	if !f.ipv4["wlan0"] {
		t.Fatal("fallback must be preserved")
	}
}

func TestSelectAdapterWithoutOtherEnabledAdaptersDoesNotWait(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	// With no previous network to preserve, selection must not enter the
	// path-probing loop. Check the actual behavior rather than elapsed wall
	// time, which also includes filesystem writes and runner scheduling.
	f.env.pathUsable = func(_ context.Context, name string) error {
		t.Fatalf("unexpected Wi-Fi path probe for %s", name)
		return errors.New("unexpected Wi-Fi path probe")
	}
	f.env.networkPathUsable = func(_ context.Context, name string) error {
		t.Fatalf("unexpected network path probe for %s", name)
		return errors.New("unexpected network path probe")
	}
	f.env.ensureRoute = func(_ context.Context, name string) error {
		t.Fatalf("unexpected route change for %s", name)
		return errors.New("unexpected route change")
	}
	if err := f.env.selectAdapter(context.Background(), "wlan1", false); err != nil {
		t.Fatal(err)
	}
	if !f.env.dietpiEnabled("wlan1") || f.env.dietpiEnabled("wlan0") {
		t.Fatal("only the requested adapter must be enabled")
	}
	if got := *f.calls; len(got) != 1 || got[0] != "apply wlan1 --enable --force --dhcp" {
		t.Fatalf("unexpected adapter changes: %v", got)
	}
}

func TestDisablingTheOnlyNetworkLinkIsRefused(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.enable(t, "wlan0")
	err := f.env.setWiFiState(context.Background(), "wlan0", false, false)
	if err == nil || !strings.Contains(err.Error(), "only network connection") {
		t.Fatalf("expected refusal, got %v", err)
	}
	f.env.otherLink = func(string) bool { return true }
	if err = f.env.setWiFiState(context.Background(), "wlan0", false, false); err != nil {
		t.Fatalf("disabling is fine when another link exists: %v", err)
	}
}

// Regression for the real lockout: disabling onboard Wi-Fi used to be possible
// while the USB adapter had no connection at all.
func TestDisableOnboardRequiresAnotherConnectedAdapter(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan0")
	f.enable(t, "wlan1") // enabled but NOT connected
	if err := f.env.setOnboard(context.Background(), false); err == nil {
		t.Fatal("onboard Wi-Fi must not be disabled while the external adapter has no address")
	}
	if !f.env.dietpiEnabled("wlan0") {
		t.Fatal("onboard adapter was disabled although the external one is not connected")
	}
	f.ipv4["wlan1"] = true
	if err := f.env.setOnboard(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if f.env.dietpiEnabled("wlan0") || !f.env.dietpiEnabled("wlan1") {
		t.Fatal("only the onboard adapter may be disabled; the USB adapter must stay enabled")
	}
	// Ethernet is never touched: every tool call names a wireless interface.
	for _, call := range *f.calls {
		if strings.Contains(call, "eth") {
			t.Fatalf("unexpected call touching Ethernet: %s", call)
		}
	}
}

func TestDisableOnboardWorksWithSwappedInterfaceNumbers(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "usb", "wlan1": "sdio"})
	f.enable(t, "wlan0")
	f.enable(t, "wlan1")
	f.ipv4["wlan0"] = true
	if err := f.env.setOnboard(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if !f.env.dietpiEnabled("wlan0") || f.env.dietpiEnabled("wlan1") {
		t.Fatal("the sdio (onboard) adapter wlan1 should be disabled, not wlan0")
	}
}

func TestReEnablingOnboardEnablesOnlyOnboardAndClearsLegacyOverlay(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan1")
	if err := f.env.setOnboard(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if !f.env.dietpiEnabled("wlan0") {
		t.Fatal("expected the onboard adapter to be enabled")
	}
	// A hardware-level overlay left by older versions is commented out and the
	// user is told a reboot is needed (the adapter cannot exist before that).
	cfg := f.env.bootConfigs[0]
	if err := os.WriteFile(cfg, []byte("dtparam=audio=off\ndtoverlay=disable-wifi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := f.env.setOnboard(context.Background(), true)
	if err == nil || !strings.Contains(err.Error(), "reboot") {
		t.Fatalf("expected a reboot notice, got %v", err)
	}
	raw, _ := os.ReadFile(cfg)
	if strings.Contains(string(raw), "\ndtoverlay=disable-wifi") || !strings.Contains(string(raw), "#dtoverlay=disable-wifi") {
		t.Fatalf("legacy overlay not commented out: %s", raw)
	}
}

func TestDisablingOnboardNeverWritesTheHardwareOverlay(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan0")
	f.enable(t, "wlan1")
	f.ipv4["wlan1"] = true
	cfg := f.env.bootConfigs[0]
	if err := os.WriteFile(cfg, []byte("dtparam=audio=off\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := f.env.setOnboard(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(cfg)
	if strings.Contains(string(raw), "disable-wifi") {
		t.Fatalf("onboard disable must be a reversible DietPi-level disable, not a boot overlay: %s", raw)
	}
}

func TestUnknownOrInvalidAdaptersAreRejected(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	for _, name := range []string{"eth0", "wlan9", "wlan0;reboot", "../x", ""} {
		if err := f.env.selectAdapter(context.Background(), name, false); err == nil {
			t.Errorf("expected %q to be rejected", name)
		}
	}
}

func TestDietPiToolFailureIsSurfaced(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio"})
	f.env.runTool = func(context.Context, ...string) error { return errDietPiNetworkMissing }
	err := f.env.enableAdapter(context.Background(), "wlan0", false)
	if !errors.Is(err, errDietPiNetworkMissing) {
		t.Fatalf("expected the DietPi requirement error to surface, got %v", err)
	}
}

// Structural regression for the real-hardware root cause: the agent must never
// start or configure wpa_supplicant itself again. DietPi/ifupdown owns it.
func TestAgentNeverSpawnsItsOwnWPASupplicant(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	forbidden := regexp.MustCompile(`"wpa_supplicant"|wpa_supplicant-[a-z]|\-C", "/run/wpa_supplicant|wpa-\"\+name`)
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if loc := forbidden.FindIndex(raw); loc != nil {
			t.Fatalf("%s starts/configures its own wpa_supplicant near %q -- DietPi owns Wi-Fi", file, raw[loc[0]:loc[1]])
		}
	}
}

// Regression (hardware round): applyIPv4 used to pass --hotplug, which DietPi
// 10.7.2 writes as a bare "hotplug <if>" line that ifupdown ignores, so the
// interface no longer came up after a reboot.
func TestRenderWiFiProfilesUsesLogicalPerSSIDStanzas(t *testing.T) {
	content, err := renderWiFiProfiles([]connectivity.WiFiProfileConfig{
		{SSID: "Home", Mode: "dhcp"},
		{SSID: "DemoNe", Mode: "static", Address: "192.168.249.77/23", Gateway: "192.168.249.1", DNS: []string{"192.168.249.6", "1.1.1.1"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	homeID := connectivity.WiFiProfileID("Home")
	studioID := connectivity.WiFiProfileID("DemoNe")
	for _, want := range []string{
		"iface default inet dhcp",
		"iface " + homeID + " inet dhcp",
		"iface " + studioID + " inet static",
		"address 192.168.249.77/23",
		"gateway 192.168.249.1",
		"dns-nameservers 192.168.249.6 1.1.1.1",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("missing %q in profile file:\n%s", want, content)
		}
	}
	if strings.Contains(content, "iface Home ") || strings.Contains(content, "iface DemoNe ") {
		t.Fatalf("raw SSIDs must never become interface names: %s", content)
	}
}

func TestApplyWiFiProfilesMigratesOnlyEnabledWiFi(t *testing.T) {
	f := newWiFiFixture(t, map[string]string{"wlan0": "sdio", "wlan1": "usb"})
	f.enable(t, "wlan0")
	if err := f.env.applyWiFiProfiles([]connectivity.WiFiProfileConfig{{SSID: "Home", Mode: "dhcp"}}, false); err != nil {
		t.Fatal(err)
	}
	profiles, err := os.ReadFile(filepath.Join(f.env.interfacesD, wifiProfilesFile))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(profiles), "iface "+connectivity.WiFiProfileID("Home")+" inet dhcp") {
		t.Fatalf("missing Home DHCP profile: %s", profiles)
	}
	enabled, err := os.ReadFile(filepath.Join(f.env.interfacesD, "wlan0.conf"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(enabled), "wpa-roam") || !strings.Contains(string(enabled), "inet manual") {
		t.Fatalf("enabled adapter was not prepared for roaming: %s", enabled)
	}
	if _, err = os.Stat(filepath.Join(f.env.interfacesD, "wlan1.conf")); !os.IsNotExist(err) {
		t.Fatalf("disabled adapter must not be configured by profile migration, err=%v", err)
	}
}

func TestRenderWiFiProfilesRejectsInvalidStaticData(t *testing.T) {
	for _, profile := range []connectivity.WiFiProfileConfig{
		{SSID: "", Mode: "dhcp"},
		{SSID: "Home", Mode: "static", Address: "bad", Gateway: "192.168.249.1"},
		{SSID: "Home", Mode: "static", Address: "192.168.249.77/23", Gateway: "bad"},
		{SSID: "Home", Mode: "static", Address: "192.168.249.77/23", Gateway: "192.168.249.1", DNS: []string{"bad"}},
	} {
		if _, err := renderWiFiProfiles([]connectivity.WiFiProfileConfig{profile}); err == nil {
			t.Fatalf("expected validation error for %+v", profile)
		}
	}
}

func TestIPv4ApplyNeverPassesHotplug(t *testing.T) {
	for _, in := range []request{
		{Interface: "wlan0", IPv4Mode: "dhcp"},
		{Interface: "eth0", IPv4Mode: "static", IPv4Address: "192.168.249.50/23", IPv4Gateway: "192.168.249.1", IPv4DNS: []string{"192.168.249.1"}},
	} {
		args, err := ipv4ApplyArgs(in)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range args {
			if a == "--hotplug" || a == "--auto" {
				t.Fatalf("boot mode must be left to DietPi (allow-hotplug default), got %v", args)
			}
		}
		if args[0] != "apply" || args[2] != "--enable" {
			t.Fatalf("unexpected args %v", args)
		}
	}
	if args, _ := ipv4ApplyArgs(request{Interface: "wlan0", IPv4Mode: "dhcp"}); strings.Join(args, " ") != "apply wlan0 --enable --force --dhcp" {
		t.Fatalf("DHCP must use the non-interactive DietPi call, got %v", args)
	}
	for _, bad := range []request{{Interface: "-x", IPv4Mode: "dhcp"}, {Interface: "wlan0", IPv4Mode: "static", IPv4Address: "bad", IPv4Gateway: "1.1.1.1"}, {Interface: "wlan0", IPv4Mode: "x"}} {
		if _, err := ipv4ApplyArgs(bad); err == nil {
			t.Fatalf("expected validation error for %+v", bad)
		}
	}
}
