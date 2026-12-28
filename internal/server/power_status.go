package server

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PowerStatus is the Pi's own report about its supply. It exists only where the
// kernel offers it (driver rpi_volt); elsewhere nothing is claimed.
type PowerStatus struct {
	Now bool `json:"now"` // under-voltage at this moment
	// Recent holds for a short while, so a dip is still seen.
	Recent bool `json:"recent"`
	// SinceStart: at least one dip since the box software started.
	SinceStart bool `json:"since_start"`
}

const powerWarningHold = time.Minute

var powerHwmonDir = "/sys/class/hwmon"

type powerWatch struct {
	mu   sync.Mutex
	last time.Time
}

// readUnderVoltage returns the alarm of the rpi_volt sensor, if there is one.
func readUnderVoltage(dir string) (alarm, ok bool) {
	sensors, _ := filepath.Glob(filepath.Join(dir, "hwmon*"))
	for _, sensor := range sensors {
		name, err := os.ReadFile(filepath.Join(sensor, "name"))
		if err != nil || strings.TrimSpace(string(name)) != "rpi_volt" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(sensor, "in0_lcrit_alarm"))
		if err != nil {
			return false, false
		}
		return strings.TrimSpace(string(raw)) == "1", true
	}
	return false, false
}

// status is read whenever the system status is asked for; the display does that
// every few seconds, so no timer of its own is needed.
func (p *powerWatch) status(now time.Time) *PowerStatus {
	alarm, ok := readUnderVoltage(powerHwmonDir)
	if !ok {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if alarm {
		p.last = now
	}
	return &PowerStatus{Now: alarm, Recent: !p.last.IsZero() && now.Sub(p.last) < powerWarningHold, SinceStart: !p.last.IsZero()}
}
