package gpio

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// LEDConfig describes one GPIO-driven indicator/backlight.
// ActiveLow inverts the physical output level while the logical brightness
// contract always remains 0=off, 100=fully on.
type LEDConfig struct {
	Name      string
	ChipPath  string
	Offset    int
	ActiveLow bool
}

type managedLED struct {
	line     OutputLine
	pwm      DutyLine // non-nil when the pin has a hardware PWM channel
	pwmDuty  int      // last logical brightness written to pwm, -1 = none
	active   bool
	inactive bool
	name     string
	offset   int
	lastSet  bool
	hasLast  bool
}

// LEDManager owns one output line per configured LED. The initial GPIO request
// uses the logical ON level, avoiding a visible boot flash. Brightness changes
// fade smoothly in software on the existing digital GPIO abstraction; 0/100
// use stable levels without PWM. Close always drives every LED off.
type LEDManager struct {
	mu        sync.RWMutex
	leds      []managedLED
	digital   int // LEDs without hardware PWM, dimmed by outputLoop
	current   int
	target    int
	lastErr   error
	update    chan struct{}
	fadeKick  chan struct{} // wakes fadeLoop only when a fade has work to do
	stop      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

func NewLEDManager(backend OutputBackend, configs []LEDConfig) (*LEDManager, error) {
	if backend == nil {
		return nil, errors.New("gpio output backend is required")
	}
	m := &LEDManager{
		current:  100,
		target:   100,
		update:   make(chan struct{}, 1),
		fadeKick: make(chan struct{}, 1),
		stop:     make(chan struct{}),
	}
	for _, cfg := range configs {
		if cfg.Offset <= 0 {
			m.Close()
			return nil, fmt.Errorf("LED %s has invalid GPIO offset %d", cfg.Name, cfg.Offset)
		}
		active := !cfg.ActiveLow
		line, err := backend.OpenOutputLine(cfg.ChipPath, cfg.Offset, active)
		if err != nil {
			m.Close()
			return nil, fmt.Errorf("open LED %s on GPIO %d: %w", cfg.Name, cfg.Offset, err)
		}
		led := managedLED{
			line: line, active: active, inactive: cfg.ActiveLow, name: cfg.Name, offset: cfg.Offset,
			lastSet: active, hasLast: true, pwmDuty: -1,
		}
		if pwm, ok := line.(DutyLine); ok {
			led.pwm = pwm
		} else {
			m.digital++
		}
		m.leds = append(m.leds, led)
	}
	if len(m.leds) > 0 {
		m.wg.Add(2)
		go m.fadeLoop()
		go m.outputLoop()
	}
	return m, nil
}

func (m *LEDManager) Count() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.leds)
}

func (m *LEDManager) Brightness() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

func (m *LEDManager) TargetBrightness() int {
	if m == nil {
		return 0
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.target
}

func (m *LEDManager) LastError() error {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.lastErr
}

func (m *LEDManager) SetBrightness(percent int) error {
	if m == nil {
		return nil
	}
	if percent < 0 || percent > 100 {
		return errors.New("LED brightness must be 0..100")
	}
	m.mu.Lock()
	m.target = percent
	m.mu.Unlock()
	select {
	case m.fadeKick <- struct{}{}:
	default:
	}
	m.signalUpdate()
	return nil
}

func (m *LEDManager) signalUpdate() {
	select {
	case m.update <- struct{}{}:
	default:
	}
}

func (m *LEDManager) wait(duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-m.stop:
		return false
	case <-m.update:
		return true
	case <-timer.C:
		return true
	}
}

func (m *LEDManager) fadeLoop() {
	defer m.wg.Done()
	for {
		m.mu.RLock()
		idle := m.current == m.target
		m.mu.RUnlock()
		if idle {
			// No fade pending: sleep until SetBrightness changes the target
			// instead of waking 40 times per second forever.
			select {
			case <-m.stop:
				return
			case <-m.fadeKick:
			}
			continue
		}
		select {
		case <-m.stop:
			return
		case <-time.After(25 * time.Millisecond):
		}
		m.mu.Lock()
		before := m.current
		switch {
		case m.current < m.target:
			m.current += 4
			if m.current > m.target {
				m.current = m.target
			}
		case m.current > m.target:
			m.current -= 4
			if m.current < m.target {
				m.current = m.target
			}
		}
		changed := before != m.current
		m.mu.Unlock()
		if changed {
			m.signalUpdate()
		}
	}
}

func (m *LEDManager) brightness() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.current
}

// ledPWMHz is the hardware PWM frequency for LEDs, well above visible
// flicker and camera banding.
const ledPWMHz = 1000

// setHardwareDuty moves every hardware-PWM LED to brightness percent.
func (m *LEDManager) setHardwareDuty(percent int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.leds {
		led := &m.leds[i]
		if led.pwm == nil || led.pwmDuty == percent {
			continue
		}
		duty := percent
		if !led.active { // active-low: the LED is lit while the pin is low
			duty = 100 - percent
		}
		if err := led.pwm.SetDuty(duty, ledPWMHz); err != nil {
			if m.lastErr == nil {
				m.lastErr = fmt.Errorf("set LED %s on GPIO %d: %w", led.name, led.offset, err)
			}
			continue
		}
		led.pwmDuty = percent
	}
}

func (m *LEDManager) setAll(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.leds {
		led := &m.leds[i]
		if led.pwm != nil {
			continue // dimmed by setHardwareDuty
		}
		value := led.inactive
		if on {
			value = led.active
		}
		if led.hasLast && led.lastSet == value {
			continue
		}
		if err := led.line.Set(value); err != nil {
			if m.lastErr == nil {
				m.lastErr = fmt.Errorf("set LED %s on GPIO %d: %w", led.name, led.offset, err)
			}
			continue
		}
		led.lastSet = value
		led.hasLast = true
	}
}

func (m *LEDManager) outputLoop() {
	defer m.wg.Done()
	const pwmPeriod = 10 * time.Millisecond // 100 Hz, above visible flicker.
	for {
		duty := m.brightness()
		m.setHardwareDuty(duty)
		if m.digital == 0 {
			// Every LED has a hardware PWM channel: nothing to toggle, so
			// sleep until the brightness changes.
			select {
			case <-m.stop:
				return
			case <-m.update:
			}
			continue
		}
		switch {
		case duty <= 0:
			m.setAll(false)
			if !m.wait(100 * time.Millisecond) {
				return
			}
		case duty >= 100:
			m.setAll(true)
			if !m.wait(100 * time.Millisecond) {
				return
			}
		default:
			on := pwmPeriod * time.Duration(duty) / 100
			off := pwmPeriod - on
			m.setAll(true)
			if !m.wait(on) {
				return
			}
			m.setAll(false)
			if !m.wait(off) {
				return
			}
		}
	}
}

func (m *LEDManager) Close() error {
	if m == nil {
		return nil
	}
	var firstErr error
	m.closeOnce.Do(func() {
		close(m.stop)
		m.wg.Wait()
		m.mu.Lock()
		defer m.mu.Unlock()
		for i := range m.leds {
			led := &m.leds[i]
			if err := led.line.Set(led.inactive); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("turn off LED %s on GPIO %d: %w", led.name, led.offset, err)
			}
			if err := led.line.Close(); err != nil && firstErr == nil {
				firstErr = fmt.Errorf("close LED %s on GPIO %d: %w", led.name, led.offset, err)
			}
		}
		m.leds = nil
	})
	return firstErr
}
