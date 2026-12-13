package gpio

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// OutputLine is the minimal primitive needed for a software-PWM fan.
type OutputLine interface {
	Set(bool) error
	Close() error
}

type OutputBackend interface {
	OpenOutputLine(chipPath string, offset int, initial bool) (OutputLine, error)
}

type FanConfig struct {
	ChipPath     string
	Offset       int
	Temp25       int
	Temp50       int
	Temp75       int
	Temp100      int
	PollInterval time.Duration
	PWMFrequency int
}

type FanStatus struct {
	TemperatureC float64   `json:"temperature_c"`
	DutyPercent  int       `json:"duty_percent"`
	UpdatedAt    time.Time `json:"updated_at"`
	LastError    string    `json:"last_error,omitempty"`
}

type FanManager struct {
	line OutputLine
	pwm  DutyLine // non-nil when the pin has a hardware PWM channel
	cfg  FanConfig
	temp func() (float64, error)

	mu        sync.RWMutex
	status    FanStatus
	stop      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
}

func NewFanManager(backend OutputBackend, cfg FanConfig, temperature func() (float64, error)) (*FanManager, error) {
	if backend == nil {
		return nil, errors.New("gpio output backend is required")
	}
	if temperature == nil {
		return nil, errors.New("temperature reader is required")
	}
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	if cfg.PWMFrequency <= 0 {
		cfg.PWMFrequency = 100
	}
	line, err := backend.OpenOutputLine(cfg.ChipPath, cfg.Offset, false)
	if err != nil {
		return nil, err
	}
	m := &FanManager{line: line, cfg: cfg, temp: temperature, stop: make(chan struct{})}
	if pwm, ok := line.(DutyLine); ok {
		// A hardware channel holds the duty cycle by itself; controlLoop
		// writes it after every temperature reading.
		m.pwm = pwm
		m.wg.Add(1)
		go m.controlLoop()
		return m, nil
	}
	m.wg.Add(2)
	go m.controlLoop()
	go m.pwmLoop()
	return m, nil
}

func fanDutyForTemperature(temp float64, cfg FanConfig) int {
	switch {
	case temp > float64(cfg.Temp100):
		return 100
	case temp > float64(cfg.Temp75):
		return 75
	case temp > float64(cfg.Temp50):
		return 50
	case temp > float64(cfg.Temp25):
		return 25
	default:
		return 0
	}
}

func (m *FanManager) update() {
	temp, err := m.temp()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status.UpdatedAt = time.Now()
	if err != nil {
		// Fail safe: if CPU temperature cannot be read, cool at full speed
		// instead of silently stopping the fan.
		m.status.DutyPercent = 100
		m.status.LastError = err.Error()
		return
	}
	m.status.TemperatureC = temp
	m.status.DutyPercent = fanDutyForTemperature(temp, m.cfg)
	m.status.LastError = ""
}

// applyHardwareDuty writes the current duty to a hardware PWM channel.
func (m *FanManager) applyHardwareDuty() {
	if m.pwm == nil {
		return
	}
	if err := m.pwm.SetDuty(m.duty(), m.cfg.PWMFrequency); err != nil {
		m.recordOutputError(err)
	}
}

func (m *FanManager) controlLoop() {
	defer m.wg.Done()
	m.update()
	m.applyHardwareDuty()
	ticker := time.NewTicker(m.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-m.stop:
			return
		case <-ticker.C:
			m.update()
			m.applyHardwareDuty()
		}
	}
}

func (m *FanManager) duty() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status.DutyPercent
}

func (m *FanManager) wait(duration time.Duration) bool {
	select {
	case <-m.stop:
		return false
	case <-time.After(duration):
		return true
	}
}

func (m *FanManager) recordOutputError(err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.status.LastError = fmt.Sprintf("fan gpio: %v", err)
	m.status.UpdatedAt = time.Now()
	m.mu.Unlock()
}

func (m *FanManager) pwmLoop() {
	defer m.wg.Done()
	period := time.Second / time.Duration(m.cfg.PWMFrequency)
	idle := 100 * time.Millisecond
	for {
		duty := m.duty()
		switch {
		case duty <= 0:
			m.recordOutputError(m.line.Set(false))
			if !m.wait(idle) {
				return
			}
		case duty >= 100:
			m.recordOutputError(m.line.Set(true))
			if !m.wait(idle) {
				return
			}
		default:
			on := period * time.Duration(duty) / 100
			off := period - on
			m.recordOutputError(m.line.Set(true))
			if !m.wait(on) {
				return
			}
			m.recordOutputError(m.line.Set(false))
			if !m.wait(off) {
				return
			}
		}
	}
}

// UsingHardwarePWM reports whether this running manager acquired the kernel PWM channel.
func (m *FanManager) UsingHardwarePWM() bool { return m.pwm != nil }

func (m *FanManager) Status() FanStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.status
}

func (m *FanManager) Close() error {
	var closeErr error
	m.closeOnce.Do(func() {
		close(m.stop)
		m.wg.Wait()
		_ = m.line.Set(false)
		closeErr = m.line.Close()
	})
	return closeErr
}
