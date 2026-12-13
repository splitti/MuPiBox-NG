package gpio

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePWMTree builds the sysfs and device-tree layout of a Pi 4 with
// dtoverlay=pwm-2chan,pin=12,func=4,pin2=13,func2=4 under a temp root.
func fakePWMTree(t *testing.T, pins, functions []uint32, exported ...int) string {
	t.Helper()
	root := t.TempDir()
	sys := filepath.Join(root, "sys")
	cells := func(values ...uint32) []byte {
		out := make([]byte, 4*len(values))
		for i, v := range values {
			binary.BigEndian.PutUint32(out[i*4:], v)
		}
		return out
	}
	write := func(path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	node := filepath.Join(sys, "firmware", "devicetree", "base", "soc", "pwm@7e20c000")
	write(filepath.Join(node, "pinctrl-0"), cells(0x55))
	group := filepath.Join(sys, "firmware", "devicetree", "base", "soc", "gpio@7e200000", "pwm_pins")
	write(filepath.Join(group, "phandle"), cells(0x55))
	write(filepath.Join(group, "brcm,pins"), cells(pins...))
	write(filepath.Join(group, "brcm,function"), cells(functions...))
	// An unrelated node with another phandle must not match.
	write(filepath.Join(sys, "firmware", "devicetree", "base", "soc", "gpio@7e200000", "i2c1", "phandle"), cells(0x12))

	device := filepath.Join(sys, "devices", "platform", "soc", "fe20c000.pwm")
	if err := os.MkdirAll(device, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(node, filepath.Join(device, "of_node")); err != nil {
		t.Fatal(err)
	}
	chip := filepath.Join(sys, "class", "pwm", "pwmchip0")
	write(filepath.Join(chip, "npwm"), []byte("2\n"))
	write(filepath.Join(chip, "export"), nil)
	if err := os.Symlink(device, filepath.Join(chip, "device")); err != nil {
		t.Fatal(err)
	}
	for _, channel := range exported {
		dir := filepath.Join(chip, "pwm"+string(rune('0'+channel)))
		for _, name := range []string{"period", "duty_cycle", "enable"} {
			write(filepath.Join(dir, name), []byte("0\n"))
		}
	}
	return root
}

func readTrim(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(raw))
}

func TestHardwarePWMBackendDrivesAMuxedPin(t *testing.T) {
	root := fakePWMTree(t, []uint32{12, 13}, []uint32{4, 4}, 0, 1)
	fallback := &SimulatedBackend{}
	backend := HardwarePWMBackend{Fallback: fallback, Root: root}
	line, err := backend.OpenOutputLine("/dev/gpiochip0", 13, true)
	if err != nil {
		t.Fatal(err)
	}
	pwm, ok := line.(DutyLine)
	if !ok {
		t.Fatalf("GPIO13 opened as %T, want a hardware PWM line", line)
	}
	if len(fallback.OutputLines()) != 0 {
		t.Fatal("a PWM pin must not also be requested as a GPIO line")
	}
	dir := filepath.Join(root, "sys", "class", "pwm", "pwmchip0", "pwm1")
	if got := readTrim(t, filepath.Join(dir, "period")); got != "1000000" {
		t.Fatalf("period=%s", got)
	}
	if got := readTrim(t, filepath.Join(dir, "duty_cycle")); got != "1000000" {
		t.Fatalf("initial ON duty_cycle=%s", got)
	}
	if got := readTrim(t, filepath.Join(dir, "enable")); got != "1" {
		t.Fatalf("enable=%s", got)
	}
	if err := pwm.SetDuty(20, 1000); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(dir, "duty_cycle")); got != "200000" {
		t.Fatalf("20%% duty_cycle=%s", got)
	}
	if err := pwm.SetDuty(50, 100); err != nil {
		t.Fatal(err)
	}
	if p, d := readTrim(t, filepath.Join(dir, "period")), readTrim(t, filepath.Join(dir, "duty_cycle")); p != "10000000" || d != "5000000" {
		t.Fatalf("100 Hz: period=%s duty_cycle=%s", p, d)
	}
	if err := line.Set(false); err != nil {
		t.Fatal(err)
	}
	if got := readTrim(t, filepath.Join(dir, "duty_cycle")); got != "0" {
		t.Fatalf("Set(false) duty_cycle=%s", got)
	}
}

func TestHardwarePWMBackendFallsBackForPlainPins(t *testing.T) {
	for name, tc := range map[string]struct {
		pins, functions []uint32
		offset          int
	}{
		"pin without PWM function": {[]uint32{12, 13}, []uint32{4, 4}, 17},
		"PWM pin not in the group": {[]uint32{12}, []uint32{4}, 13},
		"PWM pin muxed as GPIO":    {[]uint32{12, 13}, []uint32{4, 1}, 13},
		"single function for all":  {[]uint32{12, 13}, []uint32{1}, 12},
	} {
		t.Run(name, func(t *testing.T) {
			root := fakePWMTree(t, tc.pins, tc.functions, 0, 1)
			fallback := &SimulatedBackend{}
			line, err := HardwarePWMBackend{Fallback: fallback, Root: root}.OpenOutputLine("/dev/gpiochip0", tc.offset, false)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := line.(DutyLine); ok || len(fallback.OutputLines()) != 1 {
				t.Fatalf("GPIO %d should be a plain GPIO line, got %T", tc.offset, line)
			}
		})
	}
	// No PWM chip at all (no overlay): the real-box default today.
	fallback := &SimulatedBackend{}
	line, err := HardwarePWMBackend{Fallback: fallback, Root: t.TempDir()}.OpenOutputLine("/dev/gpiochip0", 12, false)
	if err != nil || len(fallback.OutputLines()) != 1 {
		t.Fatalf("without PWM chips: line=%T err=%v", line, err)
	}
}

func TestHardwarePWMBackendExportsAndWaitsForTheChannel(t *testing.T) {
	root := fakePWMTree(t, []uint32{12, 13}, []uint32{4, 4})
	chip := filepath.Join(root, "sys", "class", "pwm", "pwmchip0")
	// Stand in for the kernel and udev: the channel files appear a moment
	// after the export write.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 200; i++ {
			if raw, _ := os.ReadFile(filepath.Join(chip, "export")); strings.TrimSpace(string(raw)) == "0" {
				time.Sleep(30 * time.Millisecond)
				dir := filepath.Join(chip, "pwm0")
				_ = os.MkdirAll(dir, 0755)
				for _, name := range []string{"period", "duty_cycle", "enable"} {
					_ = os.WriteFile(filepath.Join(dir, name), []byte("0\n"), 0644)
				}
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	line, err := HardwarePWMBackend{Fallback: &SimulatedBackend{}, Root: root}.OpenOutputLine("/dev/gpiochip0", 12, false)
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := line.(DutyLine); !ok {
		t.Fatalf("GPIO12 opened as %T after export", line)
	}
	if got := readTrim(t, filepath.Join(chip, "pwm0", "enable")); got != "1" {
		t.Fatalf("enable=%s", got)
	}
}

func TestHardwarePWMBackendFallsBackWhenTheChannelIsUnusable(t *testing.T) {
	old := pwmExportWait
	pwmExportWait = 100 * time.Millisecond
	t.Cleanup(func() { pwmExportWait = old })
	// Muxed to PWM, but the channel never becomes writable (no export
	// result, e.g. missing permissions): keep the fan running as a GPIO.
	root := fakePWMTree(t, []uint32{12, 13}, []uint32{4, 4})
	fallback := &SimulatedBackend{}
	line, err := HardwarePWMBackend{Fallback: fallback, Root: root}.OpenOutputLine("/dev/gpiochip0", 12, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := line.(DutyLine); ok || len(fallback.OutputLines()) != 1 {
		t.Fatalf("unusable channel should fall back to GPIO, got %T", line)
	}
}

// recordingDutyLine is a DutyLine for manager tests.
type recordingDutyLine struct {
	mu    sync.Mutex
	duty  int
	hz    int
	calls int
}

func (l *recordingDutyLine) SetDuty(percent, hz int) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.duty, l.calls = percent, l.calls+1
	if hz > 0 {
		l.hz = hz
	}
	return nil
}
func (l *recordingDutyLine) Set(on bool) error {
	if on {
		return l.SetDuty(100, 0)
	}
	return l.SetDuty(0, 0)
}
func (l *recordingDutyLine) Close() error { return nil }
func (l *recordingDutyLine) snapshot() (int, int, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.duty, l.hz, l.calls
}

type dutyBackend struct{ lines map[int]*recordingDutyLine }

func (b dutyBackend) OpenOutputLine(_ string, offset int, initial bool) (OutputLine, error) {
	line := b.lines[offset]
	_ = line.Set(initial)
	return line, nil
}

func waitDuty(t *testing.T, line *recordingDutyLine, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if duty, _, _ := line.snapshot(); duty == want {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	duty, _, _ := line.snapshot()
	t.Fatalf("duty=%d want %d", duty, want)
}

func TestLEDManagerDimsHardwarePWMWithoutToggling(t *testing.T) {
	high, low := &recordingDutyLine{}, &recordingDutyLine{}
	manager, err := NewLEDManager(dutyBackend{lines: map[int]*recordingDutyLine{13: high, 12: low}}, []LEDConfig{
		{Name: "power", Offset: 13},
		{Name: "inverted", Offset: 12, ActiveLow: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.SetBrightness(20); err != nil {
		t.Fatal(err)
	}
	waitLEDTarget(t, manager, 20)
	waitDuty(t, high, 20)
	waitDuty(t, low, 80) // active-low: lit while the pin is low
	if _, hz, _ := high.snapshot(); hz != ledPWMHz {
		t.Fatalf("LED PWM frequency %d, want %d", hz, ledPWMHz)
	}
	// Steady brightness: no software PWM writes.
	_, _, before := high.snapshot()
	time.Sleep(150 * time.Millisecond)
	if _, _, after := high.snapshot(); after != before {
		t.Fatalf("%d writes at steady brightness, want 0", after-before)
	}
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if duty, _, _ := high.snapshot(); duty != 0 {
		t.Fatalf("active-high LED left at duty %d after Close", duty)
	}
	if duty, _, _ := low.snapshot(); duty != 100 {
		t.Fatalf("active-low LED left at duty %d after Close, want 100 (pin high = off)", duty)
	}
}

func TestFanManagerWritesTheCurveToHardwarePWM(t *testing.T) {
	line := &recordingDutyLine{}
	temp := 42.0
	var mu sync.Mutex
	manager, err := NewFanManager(dutyBackend{lines: map[int]*recordingDutyLine{12: line}}, FanConfig{
		Offset: 12, Temp25: 30, Temp50: 40, Temp75: 45, Temp100: 50, PollInterval: 20 * time.Millisecond, PWMFrequency: 100,
	}, func() (float64, error) { mu.Lock(); defer mu.Unlock(); return temp, nil })
	if err != nil {
		t.Fatal(err)
	}
	waitDuty(t, line, 50)
	if _, hz, _ := line.snapshot(); hz != 100 {
		t.Fatalf("fan PWM frequency %d, want 100", hz)
	}
	mu.Lock()
	temp = 55
	mu.Unlock()
	waitDuty(t, line, 100)
	if err := manager.Close(); err != nil {
		t.Fatal(err)
	}
	if duty, _, _ := line.snapshot(); duty != 0 {
		t.Fatalf("fan left at duty %d after Close", duty)
	}
}
