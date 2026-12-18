package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// preflightRun executes scripts/dietpi-network-preflight.sh against a fixture
// instead of the real /boot/dietpi (the script's absolute paths are rewritten),
// so the DietPi version gate and the Wi-Fi country logic are tested as behavior.
func preflightRun(t *testing.T, fixture func(root string), call string) (string, error) {
	t.Helper()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash unavailable")
	}
	raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", "dietpi-network-preflight.sh"))
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	script := strings.ReplaceAll(string(raw), "/boot/dietpi.txt", root+"/boot/dietpi.txt")
	script = strings.ReplaceAll(script, "/boot/dietpi/", root+"/boot/dietpi/")
	path := filepath.Join(root, "preflight.sh")
	if err = os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture(root)
	out, err := exec.Command("bash", "-c", "source "+path+"; "+call).CombinedOutput()
	return string(out), err
}

func writeDietPi(t *testing.T, root, core, sub string, withApply bool) {
	t.Helper()
	dir := filepath.Join(root, "boot", "dietpi")
	if err := os.MkdirAll(filepath.Join(dir, "func"), 0o755); err != nil {
		t.Fatal(err)
	}
	version := "G_DIETPI_VERSION_CORE=" + core + "\nG_DIETPI_VERSION_SUB=" + sub + "\nG_DIETPI_VERSION_RC=2\n"
	if err := os.WriteFile(filepath.Join(dir, ".version"), []byte(version), 0o644); err != nil {
		t.Fatal(err)
	}
	usage := "echo 'Usage: dietpi-network [<command>]'\n"
	if withApply {
		usage += "echo '  apply <ifname> [<options>...]   Apply interface config'\n"
	}
	if err := os.WriteFile(filepath.Join(dir, "dietpi-network"), []byte("#!/bin/sh\n"+usage), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDietPiVersionGateEnforcesTheDocumentedMinimum(t *testing.T) {
	cases := []struct {
		core, sub string
		apply     bool
		ok        bool
	}{
		{"10", "6", true, false}, // predates dietpi-network apply
		{"9", "99", true, false},
		{"10", "7", true, true},
		{"10", "07", true, true}, // leading zero must not be parsed as octal
		{"10", "12", true, true},
		{"11", "0", true, true},
		{"10", "7", false, false}, // right version but tool lacks `apply`
	}
	for _, c := range cases {
		out, err := preflightRun(t, func(root string) { writeDietPi(t, root, c.core, c.sub, c.apply) }, "mupibox_require_dietpi_network")
		if (err == nil) != c.ok {
			t.Errorf("DietPi %s.%s apply=%v: ok=%v want %v (%s)", c.core, c.sub, c.apply, err == nil, c.ok, out)
		}
	}
}

func TestNonDietPiSystemOnlyWarns(t *testing.T) {
	out, err := preflightRun(t, func(string) {}, "mupibox_require_dietpi_network")
	if err != nil || !strings.Contains(out, "not a DietPi system") {
		t.Fatalf("a non-DietPi Debian must only warn, got err=%v out=%s", err, out)
	}
}

func TestWiFiCountryDefaultsToDEOnlyWhenNothingDeliberateIsSet(t *testing.T) {
	for _, c := range []struct {
		name, current, explicit, want string
	}{
		{"stock DietPi default becomes DE", "GB", "", "DE"},
		{"unset becomes DE", "", "", "DE"},
		{"00 becomes DE", "00", "", "DE"},
		{"a deliberate choice is kept", "US", "", ""},
		{"an explicit request always wins", "US", "nl", "NL"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var recorded string
			out, err := preflightRun(t, func(root string) {
				writeDietPi(t, root, "10", "7", true)
				if err := os.WriteFile(filepath.Join(root, "boot", "dietpi.txt"), []byte("AUTO_SETUP_NET_WIFI_COUNTRY_CODE="+c.current+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				recorded = filepath.Join(root, "recorded")
				tool := "#!/bin/sh\necho \"$@\" > " + recorded + "\n"
				if err := os.WriteFile(filepath.Join(root, "boot", "dietpi", "func", "dietpi-set_hardware"), []byte(tool), 0o755); err != nil {
					t.Fatal(err)
				}
			}, "mupibox_configure_wifi_country '"+c.explicit+"'")
			if err != nil {
				t.Fatalf("unexpected failure: %v %s", err, out)
			}
			raw, _ := os.ReadFile(recorded)
			got := strings.TrimSpace(strings.TrimPrefix(string(raw), "wificountrycode"))
			if got != c.want {
				t.Fatalf("country applied = %q, want %q", got, c.want)
			}
		})
	}
}

func TestInvalidWiFiCountryIsRejected(t *testing.T) {
	_, err := preflightRun(t, func(root string) {
		writeDietPi(t, root, "10", "7", true)
		if err := os.WriteFile(filepath.Join(root, "boot", "dietpi", "func", "dietpi-set_hardware"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}, "mupibox_configure_wifi_country 'GERMANY'")
	if err == nil {
		t.Fatal("expected a non two-letter country to be rejected")
	}
}

// The installers must follow the DietPi-native model: DietPi's own tools only,
// no competing supplicant, no masking of DietPi services.
func TestInstallersFollowTheDietPiNativeNetworkModel(t *testing.T) {
	for _, name := range []string{"install-from-release.sh", "dietpi-network-preflight.sh"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		for _, forbidden := range []string{"wpa_supplicant -B", "wpa_supplicant@", "mask --now dietpi-wifi-monitor", "dietpi-wifi-monitor.service.disabled", "ln -s /dev/null"} {
			if strings.Contains(text, forbidden) {
				t.Errorf("%s must not contain %q (DietPi owns Wi-Fi; MuPiBox must not create competing services or mask DietPi's)", name, forbidden)
			}
		}
		if name != "dietpi-network-preflight.sh" && !strings.Contains(text, "10.7") {
			t.Errorf("%s must state the DietPi 10.7 minimum explicitly", name)
		}
	}
	installer, _ := os.ReadFile(filepath.Join("..", "..", "scripts", "install-from-release.sh"))
	for _, want := range []string{"dietpi-network-preflight.sh", "mupibox_require_dietpi_network", "mupibox_configure_wifi_country"} {
		if !strings.Contains(string(installer), want) {
			t.Errorf("install-from-release.sh must call %s", want)
		}
	}
}

// Hardware crash round: a stale QT_IM_MODULE=qtvirtualkeyboard in the UI unit made
// focusing the Wi-Fi password field abort mupibox-ui under EGLFS. The unit must
// keep the input method unset, be part of the allowlisted runtime deployed by
// deploy-pi, and the QML must open the keyboard explicitly instead of from a
// focus handler.
func TestUIUnitNeverEnablesQtInputMethodAndIsDeployed(t *testing.T) {
	unit, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ui.service"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unit), "\nEnvironment=QT_IM_MODULE") || !strings.Contains(string(unit), "\nUnsetEnvironment=QT_IM_MODULE") {
		t.Fatal("mupibox-ui.service must not set QT_IM_MODULE and must unset it")
	}
	stageRuntime, err := os.ReadFile(filepath.Join("..", "..", "release", "runtime-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stageRuntime), "mupibox-ui.service") {
		t.Fatal("runtime-inputs.json must include mupibox-ui.service in the runtime allowlist")
	}
	deploy, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install-from-release.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(deploy), `"$RELEASE_DIR"/deploy/*.service`) {
		t.Fatal("fresh installer must install services from the allowlisted runtime release")
	}
	qml, err := os.ReadFile(filepath.Join("..", "..", "ui", "qtquick", "Main.qml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(qml), "VirtualKeyboard") {
		t.Fatal("Main.qml must not use QtQuick.VirtualKeyboard")
	}
	for _, line := range strings.Split(string(qml), "\n") {
		if strings.Contains(line, "onActiveFocusChanged") && strings.Contains(line, "mupiKeyboard.target = activeFocus") {
			t.Fatal("the keyboard must be opened explicitly (openWifiKeyboard), not from an activeFocus handler")
		}
	}
}

// SRV-002: a systemd unit that merely restarts at a fixed, fast cadence
// forever has two failure modes -- it never backs off a sustained crash
// loop, and (verified on real hardware against the deployed systemd
// version) if it ever does hit its StartLimitBurst/IntervalSec, systemd
// does not retry starting it again on its own, ever. mupibox-ui.service
// must have an explicit, backed-off restart policy (not bare systemd
// defaults) and a paired watchdog timer that can bring it back without a
// manual `systemctl reset-failed`, deployed the same way every other
// allowlisted runtime unit is.
func TestUIRestartPolicyBacksOffAndSelfHeals(t *testing.T) {
	unit, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ui.service"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"\nRestart=always",
		"\nRestartSec=2",
		"\nRestartSteps=",
		"\nRestartMaxDelaySec=",
		"\nStartLimitIntervalSec=",
		"\nStartLimitBurst=",
		// Hardware round 2: qmlscene exits 1 (not 0) on a plain SIGTERM
		// stop, which without this put even an intentional stop into
		// ActiveState=failed -- indistinguishable from a real crash by the
		// watchdog's is-failed check below. Confirmed reproducible 3/3 on
		// hardware; a real crash (SIGSEGV/SIGABRT/SIGKILL) terminates via a
		// signal, a different exit-status class this does not touch.
		"\nSuccessExitStatus=1",
	} {
		if !strings.Contains(string(unit), want) {
			t.Fatalf("mupibox-ui.service missing expected directive %q", want)
		}
	}
	// StartLimit* belongs in [Unit], not [Service] -- systemd silently
	// ignores it there (verified with systemd-analyze verify), which would
	// make this whole policy a no-op.
	if idx := strings.Index(string(unit), "[Service]"); idx >= 0 && strings.Index(string(unit), "StartLimitIntervalSec=") > idx {
		t.Fatal("StartLimitIntervalSec must be in [Unit], not [Service]")
	}

	watchdogService, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ui-watchdog.service"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(watchdogService), "systemctl start mupibox-ui.service") {
		t.Fatal("mupibox-ui-watchdog.service must start mupibox-ui.service")
	}
	// Hardware round 2: without this gate, the watchdog resurrected an
	// intentionally stopped UI (admin stop, deploy/update window, shutdown)
	// because a plain "not active" check (or no check at all) cannot tell
	// an intentional stop apart from an exhausted crash backstop. Only
	// systemd's own "failed" ActiveState (reached via a real crash/
	// StartLimitBurst trip, never via a clean stop now that
	// SuccessExitStatus=1 is set above) may trigger recovery.
	if !strings.Contains(string(watchdogService), "\nExecCondition=/usr/bin/systemctl is-failed --quiet mupibox-ui.service") {
		t.Fatal("mupibox-ui-watchdog.service must only act when mupibox-ui.service is actually failed, never on a merely inactive/stopped unit")
	}
	if strings.Index(string(watchdogService), "ExecCondition=") > strings.Index(string(watchdogService), "ExecStart=") {
		t.Fatal("mupibox-ui-watchdog.service's ExecCondition must be ordered before its ExecStart lines to actually gate them")
	}
	watchdogTimer, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ui-watchdog.timer"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(watchdogTimer), "Unit=mupibox-ui-watchdog.service") ||
		!strings.Contains(string(watchdogTimer), "WantedBy=timers.target") {
		t.Fatal("mupibox-ui-watchdog.timer must target the watchdog service and be installable")
	}

	stageRuntime, err := os.ReadFile(filepath.Join("..", "..", "release", "runtime-inputs.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(stageRuntime), "mupibox-ui-watchdog.service") ||
		!strings.Contains(string(stageRuntime), "mupibox-ui-watchdog.timer") {
		t.Fatal("runtime-inputs.json must include the UI watchdog in the runtime allowlist")
	}

	installer, err := os.ReadFile(filepath.Join("..", "..", "scripts", "install-from-release.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(installer), "mupibox-ui-watchdog.timer") {
		t.Fatal("install-from-release.sh must install and enable the UI watchdog timer on a fresh install")
	}

	syncSystemd, err := os.ReadFile(filepath.Join("..", "..", "scripts", "sync-runtime-systemd.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(syncSystemd), "ensure_enabled mupibox-ui-watchdog.timer --now") {
		t.Fatal("sync-runtime-systemd.sh must enable the UI watchdog timer for existing installs updating to this release")
	}
}

// Boot-time regression: mupibox-ui/-ng were ordered (directly or through
// systemd-user-sessions.service) after network.target, which waits for every
// ifup@<if> DHCP attempt -- a broken Wi-Fi adapter held the touchscreen back by
// ~44 s. The player and touchscreen must never wait for the network.
func TestUIAndPlayerDoNotWaitForTheNetwork(t *testing.T) {
	for _, name := range []string{"mupibox-ui.service", "mupibox-ng.service"} {
		raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", name))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(line, "After=") && !strings.HasPrefix(line, "Requires=") && !strings.HasPrefix(line, "Wants=") {
				continue
			}
			for _, forbidden := range []string{"network.target", "network-online.target", "systemd-user-sessions.service", "networking.service"} {
				if strings.Contains(line, forbidden) {
					t.Errorf("%s: %q must not appear in %q (it pulls the unit behind DHCP)", name, forbidden, line)
				}
			}
		}
	}
}

// A persistent backend start failure used to restart every 3 s forever
// (the default 5-per-10 s start limit never trips at that pace), each time
// with a full library scan. The ramp keeps the fast first retry, caps the
// rate, and must not add a start limit that leaves the backend down.
func TestBackendRestartPolicyBacksOffWithoutGivingUp(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "deploy", "mupibox-ng.service"))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(raw)
	for _, want := range []string{"\nRestart=on-failure", "\nRestartSec=3\n", "\nRestartSteps=", "\nRestartMaxDelaySec="} {
		if !strings.Contains(unit, want) {
			t.Fatalf("mupibox-ng.service is missing %q", strings.TrimSpace(want))
		}
	}
	for _, forbidden := range []string{"\nStartLimitBurst=", "\nStartLimitIntervalSec="} {
		if strings.Contains(unit, forbidden) {
			t.Fatalf("mupibox-ng.service must not set %q: an exhausted start limit leaves the backend down without a watchdog", strings.TrimSpace(forbidden))
		}
	}
}
