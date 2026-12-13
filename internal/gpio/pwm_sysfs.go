package gpio

import (
	"encoding/binary"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Hardware PWM through the kernel's sysfs PWM interface. On a Raspberry Pi
// 3/4 the PWM0 block drives GPIO12/GPIO18 (channel 0) and GPIO13/GPIO19
// (channel 1) once a device-tree overlay muxes the pins to it, for example
//
//	dtoverlay=pwm-2chan,pin=12,func=4,pin2=13,func2=4
//
// MuPiHAT+ wires its fan to GPIO12 and its power LED (J15) to GPIO13. The
// software PWM loops wake the server up to 200 times a second for a dimmed
// LED; a hardware channel needs one write per brightness change. Without
// such an overlay nothing here matches and every pin stays a plain GPIO.

// DutyLine is an OutputLine backed by a hardware PWM channel.
type DutyLine interface {
	OutputLine
	// SetDuty keeps the pin high for percent (0..100) of every period at hz.
	SetDuty(percent, hz int) error
}

// HardwarePWMBackend opens a pin as a sysfs PWM channel when the device tree
// muxes it to a PWM controller, and through Fallback otherwise.
type HardwarePWMBackend struct {
	Fallback OutputBackend
	// Root is prepended to /sys; empty means the real root. Tests point it at
	// a fake tree.
	Root string
}

// bcmPWMPins maps BCM GPIO numbers to their PWM0 channel and the pin
// function that selects it (4 = ALT0, 2 = ALT5).
var bcmPWMPins = map[int]struct{ channel, function uint32 }{
	12: {0, 4}, 13: {1, 4}, 18: {0, 2}, 19: {1, 2},
}

func (b HardwarePWMBackend) OpenOutputLine(chipPath string, offset int, initial bool) (OutputLine, error) {
	if chip, channel, ok := b.pwmChannel(offset); ok {
		line := &sysfsPWMLine{dir: filepath.Join(chip, "pwm"+strconv.Itoa(channel)), duty: -1}
		err := line.open(chip, channel, initial)
		if err == nil {
			return line, nil
		}
		// Fail safe: requesting the pin as a GPIO line muxes it back from
		// PWM to a plain output, so the fan keeps cooling (software PWM).
		log.Printf("gpio: hardware PWM for GPIO %d unavailable, using software PWM: %v", offset, err)
	}
	if b.Fallback == nil {
		return nil, errors.New("gpio output backend is required")
	}
	return b.Fallback.OpenOutputLine(chipPath, offset, initial)
}

// pwmChannel finds the PWM chip whose device-tree node muxes offset to one
// of its channels.
func (b HardwarePWMBackend) pwmChannel(offset int) (string, int, bool) {
	pin, ok := bcmPWMPins[offset]
	if !ok {
		return "", 0, false
	}
	sys := filepath.Join(b.Root, "/sys")
	chips, _ := filepath.Glob(filepath.Join(sys, "class", "pwm", "pwmchip*"))
	for _, chip := range chips {
		npwm, err := readInt(filepath.Join(chip, "npwm"))
		if err != nil || npwm <= int(pin.channel) {
			continue
		}
		node, err := filepath.EvalSymlinks(filepath.Join(chip, "device", "of_node"))
		if err != nil {
			continue
		}
		phandles := readCells(filepath.Join(node, "pinctrl-0"))
		if len(phandles) == 0 {
			continue
		}
		tree := filepath.Join(sys, "firmware", "devicetree", "base")
		for _, group := range findPhandleNodes(tree, phandles) {
			if groupMuxes(group, uint32(offset), pin.function) {
				return chip, int(pin.channel), true
			}
		}
	}
	return "", 0, false
}

// groupMuxes reports whether a brcm pinctrl group puts pin on function.
// brcm,function holds either one value for every pin or one per pin.
func groupMuxes(group string, pin, function uint32) bool {
	pins := readCells(filepath.Join(group, "brcm,pins"))
	functions := readCells(filepath.Join(group, "brcm,function"))
	for i, p := range pins {
		if p != pin {
			continue
		}
		switch {
		case len(functions) == 1:
			return functions[0] == function
		case i < len(functions):
			return functions[i] == function
		}
	}
	return false
}

func findPhandleNodes(tree string, phandles []uint32) []string {
	want := map[uint32]bool{}
	for _, p := range phandles {
		want[p] = true
	}
	var nodes []string
	_ = filepath.WalkDir(tree, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "phandle" {
			return nil
		}
		if cells := readCells(path); len(cells) == 1 && want[cells[0]] {
			nodes = append(nodes, filepath.Dir(path))
		}
		return nil
	})
	return nodes
}

// readCells reads a device-tree property of big-endian 32-bit cells.
func readCells(path string) []uint32 {
	raw, err := os.ReadFile(path)
	if err != nil || len(raw)%4 != 0 {
		return nil
	}
	cells := make([]uint32, len(raw)/4)
	for i := range cells {
		cells[i] = binary.BigEndian.Uint32(raw[i*4:])
	}
	return cells
}

func readInt(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(raw)))
}

// sysfsPWMLine is one exported channel, e.g. /sys/class/pwm/pwmchip0/pwm1.
type sysfsPWMLine struct {
	mu       sync.Mutex
	dir      string
	periodNS int64
	duty     int // last written percent, -1 = unknown
}

// defaultPWMHz is used by Set and as the initial frequency.
const defaultPWMHz = 1000

// pwmExportWait bounds how long open waits for the exported channel and for
// udev to hand its files to the gpio group.
var pwmExportWait = 2 * time.Second

func (l *sysfsPWMLine) open(chip string, channel int, initial bool) error {
	if _, err := os.Stat(l.dir); err != nil {
		// EBUSY means the channel is exported already; the wait below
		// decides whether it is usable.
		if err := writeSysfs(filepath.Join(chip, "export"), strconv.Itoa(channel)); err != nil && !errors.Is(err, syscall.EBUSY) {
			return err
		}
	}
	initialDuty := 0
	if initial {
		initialDuty = 100
	}
	deadline := time.Now().Add(pwmExportWait)
	for {
		err := l.SetDuty(initialDuty, defaultPWMHz)
		if err == nil {
			err = writeSysfs(filepath.Join(l.dir, "enable"), "1")
		}
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return err
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (l *sysfsPWMLine) Set(on bool) error {
	if on {
		return l.SetDuty(100, 0)
	}
	return l.SetDuty(0, 0)
}

// SetDuty writes the duty cycle; hz <= 0 keeps the current frequency.
func (l *sysfsPWMLine) SetDuty(percent, hz int) error {
	percent = max(0, min(100, percent))
	l.mu.Lock()
	defer l.mu.Unlock()
	period := l.periodNS
	if hz > 0 {
		period = int64(time.Second) / int64(hz)
	}
	if period <= 0 {
		period = int64(time.Second) / defaultPWMHz
	}
	if period != l.periodNS {
		// The kernel rejects a period below the current duty cycle.
		if err := writeSysfs(filepath.Join(l.dir, "duty_cycle"), "0"); err != nil {
			return err
		}
		if err := writeSysfs(filepath.Join(l.dir, "period"), strconv.FormatInt(period, 10)); err != nil {
			return err
		}
		l.periodNS, l.duty = period, -1
	}
	if percent == l.duty {
		return nil
	}
	if err := writeSysfs(filepath.Join(l.dir, "duty_cycle"), strconv.FormatInt(period*int64(percent)/100, 10)); err != nil {
		return err
	}
	l.duty = percent
	return nil
}

// Close leaves the channel exported and at its last duty cycle, like a
// released GPIO line keeps its level; managers drive it off before closing.
func (l *sysfsPWMLine) Close() error { return nil }

func writeSysfs(path, value string) error {
	// O_TRUNC like a shell redirect; sysfs parses every write whole.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(value)
	cerr := f.Close()
	if werr != nil {
		return werr
	}
	return cerr
}
