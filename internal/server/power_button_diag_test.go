package server

import (
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"mupibox/internal/connectivity"
)

// fakePowerCut creates the node the gpio-poweroff overlay adds to the
// running device tree.
func fakePowerCut(t *testing.T, root string, gpio uint32) {
	t.Helper()
	node := filepath.Join(root, "power_ctrl")
	if err := os.MkdirAll(node, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(node, "compatible"), []byte("gpio-poweroff\x00"), 0o644); err != nil {
		t.Fatal(err)
	}
	cells := make([]byte, 12)
	binary.BigEndian.PutUint32(cells[0:], 0x0d)
	binary.BigEndian.PutUint32(cells[4:], gpio)
	binary.BigEndian.PutUint32(cells[8:], 1)
	if err := os.WriteFile(filepath.Join(node, "gpios"), cells, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestPowerCutGPIOReadsTheLoadedOverlay(t *testing.T) {
	root := t.TempDir()
	if _, ok := powerCutGPIO(root); ok {
		t.Fatal("no gpio-poweroff node, no power cut")
	}
	if err := os.MkdirAll(filepath.Join(root, "leds"), 0o755); err != nil {
		t.Fatal(err)
	}
	fakePowerCut(t, root, 4)
	if gpio, ok := powerCutGPIO(root); !ok || gpio != 4 {
		t.Fatalf("gpio=%d ok=%t", gpio, ok)
	}
}

func TestKeyGPIOFromUnitAddress(t *testing.T) {
	for name, want := range map[string]int{"soc:shutdown_button@11": 17, "shutdown_button@3": 3, "gpio_keys": -1} {
		if got := keyGPIO(name); got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
}

func TestPowerConfigLinesFindExternalAndSectionLines(t *testing.T) {
	raw := strings.Join([]string{
		"dtparam=audio=on",
		"#dtoverlay=gpio-shutdown,gpio_pin=3",
		"#--------MuPiHAT--------",
		"dtoverlay=gpio-poweroff,gpiopin=4,active_low=1",
		"[pi4]",
		"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up",
		"[all]",
		"# BEGIN MUPIBOX-NG MUPIHAT CORE",
		"dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up",
		"# END MUPIBOX-NG MUPIHAT CORE",
	}, "\n")
	got := powerConfigLines(raw)
	want := []powerConfigLine{
		{Line: "dtoverlay=gpio-poweroff,gpiopin=4,active_low=1"},
		{Line: "dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up", Section: "[pi4]"},
		{Line: "dtoverlay=gpio-shutdown,gpio_pin=17,active_low=1,gpio_pull=up", Managed: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v", got)
	}
}

func TestPowerEventLogKeepsTheNewestLines(t *testing.T) {
	old := powerEventLogPath
	powerEventLogPath = filepath.Join(t.TempDir(), "power-button.log")
	t.Cleanup(func() { powerEventLogPath = old })
	for i := 0; i < powerEventLogLines+5; i++ {
		notePowerEvent(fmt.Sprintf("event-%d", i))
	}
	events := readPowerEvents()
	if len(events) != powerEventLogLines || !strings.HasSuffix(events[len(events)-1], fmt.Sprintf("event-%d", powerEventLogLines+4)) || !strings.HasSuffix(events[0], " event-5") {
		t.Fatalf("%d events, first %q", len(events), events[0])
	}
}

func TestPreviousRunEnd(t *testing.T) {
	ts := "2026-10-10T10:00:00+02:00 "
	cut := []string{ts + "backend-started uptime=9s", ts + "press", ts + "release", ts + "standby-on (power button)", ts + "backend-started uptime=11s"}
	if end, last := previousRunEnd(cut); end != "power_cut" || !strings.HasSuffix(last, "standby-on (power button)") {
		t.Fatalf("%q %q", end, last)
	}
	clean := []string{ts + "press (standby off: logind decides)", ts + "backend-stopped system=stopping", ts + "backend-started uptime=12s"}
	if end, _ := previousRunEnd(clean); end != "clean" {
		t.Fatalf("%q", end)
	}
	restart := []string{ts + "press", ts + "backend-started uptime=4000s"}
	if end, _ := previousRunEnd(restart); end != "" {
		t.Fatalf("a crash restart is not a power cut: %q", end)
	}
	if end, _ := previousRunEnd([]string{ts + "backend-started uptime=9s"}); end != "" {
		t.Fatalf("first start: %q", end)
	}
}

func TestPowerButtonWarnings(t *testing.T) {
	diag := powerButtonDiagnostics{
		StandbyEnabled: true,
		Button:         &powerButtonDevice{Name: "soc:shutdown_button@11", Event: "event0", GPIO: 17, Count: 1},
		PowerCut:       true,
		ConfigLines:    []powerConfigLine{{Line: "dtoverlay=gpio-poweroff,gpiopin=4,active_low=1"}},
		Host:           &connectivity.PowerButtonHost{LogindActive: true, LogindPowerKey: "poweroff"},
		OtherReaders:   []string{"python3 (PID 412, mupi_hat_control.service) → /dev/gpiomem"},
		PreviousEnd:    "power_cut",
	}
	got := powerButtonWarnings(diag)
	want := []string{"power_cut_without_mupihat", "lines_outside_block", "logind_handles_key", "other_readers", "power_cut_detected"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	diag = powerButtonDiagnostics{MuPiHATEnabled: true, ConfigLines: []powerConfigLine{{Line: "dtoverlay=gpio-shutdown,gpio_pin=17", Managed: true}, {Line: "dtoverlay=gpio-poweroff,gpiopin=4", Managed: true}}}
	got = powerButtonWarnings(diag)
	want = []string{"no_button", "shutdown_line_not_loaded", "poweroff_line_not_loaded", "mupihat_without_power_cut"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}

// With a loaded gpio-poweroff overlay, the backend still schedules the
// shutdown: the overlay cuts power after Linux halts, not after a key hold.
func TestLongPressWithLoadedPowerCutSchedulesShutdown(t *testing.T) {
	api, _ := standbyTestAPI(t, nil)
	fakePowerCut(t, deviceTreeRoot, 4)
	api.handlePowerButton(true)
	time.Sleep(3 * standbyLongPress)
	api.standby.mu.Lock()
	fired := api.standby.longFired
	api.standby.mu.Unlock()
	api.handlePowerButton(false)
	if !fired {
		t.Fatal("gpio-poweroff must not suppress long-press shutdown")
	}
	if api.StandbyActive() {
		t.Fatal("the release after a long hold must not toggle standby")
	}
	events := strings.Join(readPowerEvents(), "\n")
	for _, want := range []string{" press", " release", "long-press-shutdown"} {
		if !strings.Contains(events, want) {
			t.Fatalf("event log misses %q:\n%s", want, events)
		}
	}
}

func TestPowerCutDriverStatusRequiresBoundDevice(t *testing.T) {
	for _, name := range []string{"poweroff-gpio", "gpio-poweroff"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if got := powerCutDriverStatus(root); got != "not-bound" {
				t.Fatalf("missing driver: %s", got)
			}
			dir := filepath.Join(root, name)
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if got := powerCutDriverStatus(root); got != "not-bound" {
				t.Fatalf("empty driver: %s", got)
			}
			dev := t.TempDir()
			if err := os.MkdirAll(filepath.Join(dev, "of_node"), 0700); err != nil {
				t.Fatal(err)
			}
			compatible := filepath.Join(dev, "of_node", "compatible")
			if err := os.WriteFile(compatible, []byte("other-device\x00"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dev, filepath.Join(dir, "power_ctrl")); err != nil {
				t.Fatal(err)
			}
			if got := powerCutDriverStatus(root); got != "not-bound" {
				t.Fatalf("unrelated device: %s", got)
			}
			if err := os.WriteFile(compatible, []byte("gpio-poweroff\x00"), 0600); err != nil {
				t.Fatal(err)
			}
			if got := powerCutDriverStatus(root); got != "bound" {
				t.Fatalf("bound driver: %s", got)
			}
		})
	}
}
