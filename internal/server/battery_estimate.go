package server

import (
	"encoding/json"
	"math"
	"os"
	"sync"
	"time"
)

// Battery state of charge from the terminal voltage alone jumps with the
// current: charging lifts VBAT above the resting voltage, the Pi's load
// pulls it below (a box showed 83 % on USB-C and 44 % a second after
// unplugging). The estimate therefore works on the open-circuit voltage
// OCV = VBAT - IBAT*R (IBAT positive while charging). R -- cells, protection,
// wiring -- differs per pack and is learned whenever external power comes or
// goes: the voltage step over the current step between two readings. The
// result is smoothed and only moves in the direction of the current (no
// rising percentage on battery), so the display stays calm.

const (
	batteryDefaultResistanceMOhm = 200.0
	batteryMinResistanceMOhm     = 30.0
	// A worn 2S pack with its wiring measured about 700 mOhm (.110).
	batteryMaxResistanceMOhm     = 1500.0
	batteryLearnMaxGap           = 20 * time.Second
	batteryLearnMinCurrentStepMA = 400
	batterySmoothing             = 45 * time.Second
	batterySmoothingResetGap     = 5 * time.Minute
	// A jump this large against the current's direction is a new battery or
	// a wrong estimate, not noise: follow it.
	batteryDirectionLockPercent = 8
	// IBAT readings beyond this are ADC glitches (a MuPiHAT box reported
	// 8192 mA between readings of 0), and the compensation never moves the
	// voltage further than batteryMaxCompensationMV.
	batteryMaxPlausibleCurrentMA = 5000
	batteryMaxCompensationMV     = 1200.0
)

var batteryEstimatePath = "/var/lib/mupibox-ng/battery-estimate.json"

type batteryEstimator struct {
	mu         sync.Mutex
	loaded     bool
	resistance float64 // mOhm
	learned    bool
	last       batterySample
	ocv        float64
	ocvAt      time.Time
	shown      int
	shownSet   bool
}

type batterySample struct {
	at        time.Time
	voltageMV int
	currentMA int
	external  bool
	// currentKnown: IBAT_ADC is plausible and measures this direction (on
	// battery only with the charger's discharge sensing, EN_IBAT, on).
	currentKnown bool
}

// batteryVoltagePlausible rejects VBAT glitches (a MuPiHAT box once read
// more than 10 V on a 2S pack): the reading has to lie near the profile.
func batteryVoltagePlausible(voltageMV, v0, v100 int) bool {
	return voltageMV >= v0-1500 && voltageMV <= v100+1000
}

// newBatterySample checks the current reading.
func newBatterySample(at time.Time, voltageMV, currentMA int, external, dischargeSensing bool) batterySample {
	known := currentMA <= batteryMaxPlausibleCurrentMA && currentMA >= -batteryMaxPlausibleCurrentMA &&
		(external || dischargeSensing)
	return batterySample{at: at, voltageMV: voltageMV, currentMA: currentMA, external: external, currentKnown: known}
}

type batteryEstimateFile struct {
	ResistanceMOhm float64 `json:"resistance_mohm"`
}

func (e *batteryEstimator) load() {
	if e.loaded {
		return
	}
	e.loaded = true
	e.resistance = batteryDefaultResistanceMOhm
	raw, err := os.ReadFile(batteryEstimatePath)
	if err != nil {
		return
	}
	var saved batteryEstimateFile
	if json.Unmarshal(raw, &saved) == nil && saved.ResistanceMOhm >= batteryMinResistanceMOhm && saved.ResistanceMOhm <= batteryMaxResistanceMOhm {
		e.resistance, e.learned = saved.ResistanceMOhm, true
	}
}

func (e *batteryEstimator) save() {
	raw, err := json.Marshal(batteryEstimateFile{ResistanceMOhm: math.Round(e.resistance)})
	if err != nil {
		return
	}
	if os.WriteFile(batteryEstimatePath+".tmp", raw, 0o600) == nil {
		_ = os.Rename(batteryEstimatePath+".tmp", batteryEstimatePath)
	}
}

// learn takes the internal resistance from a plug/unplug step.
func (e *batteryEstimator) learn(sample batterySample) {
	prev := e.last
	if prev.at.IsZero() || sample.at.Sub(prev.at) > batteryLearnMaxGap || sample.external == prev.external ||
		!prev.currentKnown || !sample.currentKnown {
		return
	}
	step := sample.currentMA - prev.currentMA
	if step < batteryLearnMinCurrentStepMA && step > -batteryLearnMinCurrentStepMA {
		return
	}
	r := float64(sample.voltageMV-prev.voltageMV) / float64(step) * 1000
	if r < batteryMinResistanceMOhm || r > batteryMaxResistanceMOhm {
		return
	}
	if e.learned {
		r = (e.resistance + r) / 2
	}
	e.resistance, e.learned = r, true
	e.save()
}

// update returns the smoothed open-circuit voltage for a reading.
func (e *batteryEstimator) update(sample batterySample) float64 {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.load()
	e.learn(sample)
	e.last = sample
	ocv := float64(sample.voltageMV)
	if sample.currentKnown {
		compensation := float64(sample.currentMA) * e.resistance / 1000
		ocv -= math.Max(-batteryMaxCompensationMV, math.Min(batteryMaxCompensationMV, compensation))
	}
	gap := sample.at.Sub(e.ocvAt)
	if e.ocvAt.IsZero() || gap <= 0 || gap > batterySmoothingResetGap {
		e.ocv = ocv
	} else {
		alpha := 1 - math.Exp(-gap.Seconds()/batterySmoothing.Seconds())
		e.ocv += alpha * (ocv - e.ocv)
	}
	e.ocvAt = sample.at
	return e.ocv
}

// display applies the direction lock: on battery the percentage only falls,
// while charging it only rises; with a full battery on external power
// (charging done) it follows the estimate.
func (e *batteryEstimator) display(percent int, external, charging bool) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.shownSet {
		switch {
		case !external && percent > e.shown && percent-e.shown < batteryDirectionLockPercent:
			percent = e.shown
		case charging && percent < e.shown && e.shown-percent < batteryDirectionLockPercent:
			percent = e.shown
		}
	}
	e.shown, e.shownSet = percent, true
	return percent
}

func (e *batteryEstimator) lastShown() (int, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.shown, e.shownSet
}

func (e *batteryEstimator) resistanceMOhm() (float64, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.load()
	return e.resistance, e.learned
}
