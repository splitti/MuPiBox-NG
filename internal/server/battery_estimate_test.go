package server

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestBatteryEstimator(t *testing.T) *batteryEstimator {
	t.Helper()
	old := batteryEstimatePath
	batteryEstimatePath = filepath.Join(t.TempDir(), "battery-estimate.json")
	t.Cleanup(func() { batteryEstimatePath = old })
	return &batteryEstimator{}
}

// The field case: 83 % on USB-C, 44 % right after unplugging. Both readings
// describe the same resting voltage once the learned resistance is applied.
func TestBatteryEstimatorLearnsResistanceOnUnplug(t *testing.T) {
	e := newTestBatteryEstimator(t)
	start := time.Unix(1_700_000_000, 0)
	e.update(newBatterySample(start, 7860, 1500, true, true))
	ocv := e.update(newBatterySample(start.Add(5*time.Second), 7260, -1000, false, true))
	r, learned := e.resistanceMOhm()
	if !learned || math.Abs(r-240) > 0.5 {
		t.Fatalf("resistance = %.1f learned=%v, want 240", r, learned)
	}
	if ocv < 7490 || ocv > 7570 {
		t.Fatalf("smoothed ocv = %.0f, want between the two estimates", ocv)
	}
	// Settled: the compensated voltage is the resting voltage.
	ocv = e.update(newBatterySample(start.Add(5*time.Minute), 7260, -1000, false, true))
	if math.Abs(ocv-7500) > 1 {
		t.Fatalf("settled ocv = %.0f, want 7500", ocv)
	}
	raw, err := os.ReadFile(batteryEstimatePath)
	if err != nil || string(raw) != `{"resistance_mohm":240}` {
		t.Fatalf("saved estimate = %q, %v", raw, err)
	}
	reloaded := &batteryEstimator{}
	if r, learned := reloaded.resistanceMOhm(); !learned || r != 240 {
		t.Fatalf("reloaded resistance = %.0f learned=%v", r, learned)
	}
}

func TestBatteryEstimatorIgnoresImplausibleSteps(t *testing.T) {
	e := newTestBatteryEstimator(t)
	start := time.Unix(1_700_000_000, 0)
	cases := []struct {
		name string
		next batterySample
	}{
		{"too late", newBatterySample(start.Add(time.Minute), 7260, -1000, false, true)},
		{"small current step", newBatterySample(start.Add(5*time.Second), 7800, 1200, false, true)},
		{"resistance out of range", newBatterySample(start.Add(5*time.Second), 3000, -1000, false, true)},
	}
	for _, tc := range cases {
		e.last = batterySample{}
		e.update(newBatterySample(start, 7860, 1500, true, true))
		e.update(tc.next)
		if _, learned := e.resistanceMOhm(); learned {
			t.Fatalf("%s: learned a resistance", tc.name)
		}
	}
}

func TestBatteryEstimatorDisplayDirectionLock(t *testing.T) {
	e := newTestBatteryEstimator(t)
	steps := []struct {
		percent            int
		external, charging bool
		want               int
	}{
		{60, false, false, 60},
		{62, false, false, 60}, // on battery: never rises from noise
		{58, false, false, 58},
		{75, false, false, 75}, // a big jump is followed (new pack)
		{74, true, true, 75},   // charging: never falls from noise
		{77, true, true, 77},
		{70, true, false, 70}, // charging done: follows
	}
	for i, step := range steps {
		if got := e.display(step.percent, step.external, step.charging); got != step.want {
			t.Fatalf("step %d: display(%d) = %d, want %d", i, step.percent, got, step.want)
		}
	}
}

func TestPolicyPercentFallsToZeroWhenLoadedVoltageIsEmpty(t *testing.T) {
	estimate, raw := 18, 0
	status := MuPiHATStatus{BatteryPercent: &estimate, BatteryPercentRaw: &raw}
	if got := policyPercent(status); got != 0 {
		t.Fatalf("policyPercent = %d, want 0", got)
	}
	raw = 3
	if got := policyPercent(status); got != 18 {
		t.Fatalf("policyPercent = %d, want 18", got)
	}
}

// Without the charger's discharge sensing (EN_IBAT off) IBAT reads about 0
// on battery: no compensation, no learning. Glitched currents are ignored.
func TestBatteryEstimatorIgnoresUnknownCurrents(t *testing.T) {
	e := newTestBatteryEstimator(t)
	start := time.Unix(1_700_000_000, 0)
	e.update(newBatterySample(start, 7860, 1500, true, false))
	ocv := e.update(newBatterySample(start.Add(5*time.Second), 7260, -1, false, false))
	if _, learned := e.resistanceMOhm(); learned {
		t.Fatal("learned from an unmeasured discharge current")
	}
	if ocv > 7560 {
		t.Fatalf("ocv = %.0f", ocv)
	}
	glitch := newBatterySample(start.Add(10*time.Minute), 7454, 8192, true, false)
	if glitch.currentKnown {
		t.Fatal("8192 mA must count as a glitch")
	}
	if ocv := e.update(glitch); ocv != 7454 {
		t.Fatalf("glitch ocv = %.0f, want the plain voltage", ocv)
	}
}

func TestBatteryVoltagePlausible(t *testing.T) {
	for voltage, want := range map[int]bool{7600: true, 5300: true, 9000: true, 10667: false, 0: false, 65535: false} {
		if got := batteryVoltagePlausible(voltage, 6700, 8100); got != want {
			t.Errorf("%d mV: %v, want %v", voltage, got, want)
		}
	}
}

// The .110 field case: charging at +116 mA, 7662 mV; 2 s after unplugging
// -874 mA, 6958 mV -- about 711 mOhm.
func TestBatteryEstimatorLearnsAWornPack(t *testing.T) {
	e := newTestBatteryEstimator(t)
	start := time.Unix(1_700_000_000, 0)
	e.update(newBatterySample(start, 7662, 116, true, true))
	e.update(newBatterySample(start.Add(2*time.Second), 6958, -874, false, true))
	if r, learned := e.resistanceMOhm(); !learned || r < 700 || r > 720 {
		t.Fatalf("resistance = %.0f learned=%v", r, learned)
	}
}
