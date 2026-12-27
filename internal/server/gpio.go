package server

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/core"
	"mupibox/internal/gpio"
	"mupibox/internal/store"
)

func (a *API) gpioBackend() gpio.Backend {
	if a.GPIOBackend != nil {
		return a.GPIOBackend
	}
	return gpio.ChardevBackend{}
}

// gpioChipPath is the default gpiochip character device for every
// currently supported Pi (3/4/5): they all expose their main GPIO
// controller as gpiochip0. Not configurable today -- only the per-action
// line OFFSET is (see docs "Pins NICHT fest verdrahten"), which is what
// actually varies between wiring choices.
const gpioChipPath = "/dev/gpiochip0"

func gpioButtonConfigs(settings store.ButtonSettings) []gpio.ButtonConfig {
	if !settings.Enabled {
		return nil
	}
	var configs []gpio.ButtonConfig
	for action, pin := range map[gpio.ButtonAction]store.GPIOButtonPin{
		gpio.ActionPlayPause: settings.PlayPause, gpio.ActionPrevious: settings.Previous,
		gpio.ActionNext: settings.Next, gpio.ActionVolumeUp: settings.VolumeUp, gpio.ActionVolumeDown: settings.VolumeDown, gpio.ActionOutputSwitch: settings.OutputSwitch,
	} {
		if pin.Disabled || pin.Pin == 0 {
			continue // individually disabled or not configured
		}
		pull := gpio.PullMode(pin.PullMode)
		if pull == "" {
			pull = gpio.PullUp
		}
		configs = append(configs, gpio.ButtonConfig{
			Action: action, ChipPath: gpioChipPath, Offset: pin.Pin,
			Pull: pull, ActiveLow: pin.ActiveLow, DebounceMS: pin.DebounceMS,
		})
	}
	return configs
}

// transportCommandForButtonAction is the one place a gpio.ButtonAction
// becomes a server.TransportCommand -- the two vocabularies are declared
// independently (internal/gpio has no dependency on internal/server) but
// must stay in lockstep; see gpio.ButtonAction's doc comment.
func transportCommandForButtonAction(action gpio.ButtonAction) TransportCommand {
	switch action {
	case gpio.ActionPlayPause:
		return CommandPlayPause
	case gpio.ActionPrevious:
		return CommandPrevious
	case gpio.ActionNext:
		return CommandNext
	case gpio.ActionVolumeUp:
		return CommandVolumeUp
	case gpio.ActionVolumeDown:
		return CommandVolumeDown
	default:
		return ""
	}
}

func (a *API) onButtonPress(action gpio.ButtonAction) {
	a.noteUIActivity()
	if action == gpio.ActionOutputSwitch {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		if err := a.switchLocalHeadphones(ctx); err != nil {
			log.Printf("headphone hardware button: %v", err)
		}
		return
	}
	cmd := transportCommandForButtonAction(action)
	if cmd == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = a.ExecuteTransport(ctx, cmd)
}

// StartButtonManager (re)starts the hardware-button subsystem from the
// given settings, replacing any previously running manager. Passing
// Enabled=false (or no configured pins) is a valid, supported state: it
// simply stops/skips button handling, since GPIO is an optional input
// module -- see Phase 6 "Parallelbetrieb" requirement.
func (a *API) StartButtonManager(settings store.ButtonSettings) error {
	a.StopButtonManager()
	configs := gpioButtonConfigs(settings)
	if len(configs) == 0 {
		return nil
	}
	manager, err := gpio.NewButtonManager(a.gpioBackend(), configs, a.onButtonPress)
	if err != nil {
		return err
	}
	a.gpioMu.Lock()
	a.gpioManager = manager
	a.gpioMu.Unlock()
	return nil
}

// StopButtonManager closes the active button manager, if any. Safe to call
// even if none is running.
func (a *API) StopButtonManager() {
	a.gpioMu.Lock()
	manager := a.gpioManager
	a.gpioManager = nil
	a.gpioMu.Unlock()
	if manager != nil {
		_ = manager.Close()
	}
}

// buttonManagerRunning reports whether a button manager is currently
// active, for the headless-diagnostics status (see headless.go).
func (a *API) buttonManagerRunning() bool {
	a.gpioMu.Lock()
	defer a.gpioMu.Unlock()
	return a.gpioManager != nil
}

func gpioLEDConfigs(settings store.ButtonSettings) []gpio.LEDConfig {
	var configs []gpio.LEDConfig
	if settings.PowerLED.Enabled && settings.PowerLED.Pin > 0 {
		configs = append(configs, gpio.LEDConfig{
			Name: "power", ChipPath: gpioChipPath, Offset: settings.PowerLED.Pin, ActiveLow: settings.PowerLED.ActiveLow,
		})
	}
	if !settings.Enabled {
		return configs
	}
	for name, pin := range map[string]store.GPIOButtonPin{
		"play_pause": settings.PlayPause, "previous": settings.Previous, "next": settings.Next,
		"volume_up": settings.VolumeUp, "volume_down": settings.VolumeDown,
	} {
		if pin.Disabled || pin.Pin <= 0 || !pin.LED.Enabled || pin.LED.Pin <= 0 {
			continue
		}
		configs = append(configs, gpio.LEDConfig{
			Name: name, ChipPath: gpioChipPath, Offset: pin.LED.Pin, ActiveLow: pin.LED.ActiveLow,
		})
	}
	return configs
}

// StartLEDManager owns the static button/backlight GPIOs. Button LEDs are
// treated as illumination: once enabled they remain lit while MuPiBox is
// running. The Power LED is independent from the hardware-button master
// switch so MuPiHAT+ J15 can work even when no transport buttons are used.
func (a *API) StartLEDManager(settings store.ButtonSettings) error {
	a.StopLEDManager()
	configs := gpioLEDConfigs(settings)
	if len(configs) == 0 {
		return nil
	}
	manager, err := gpio.NewLEDManager(a.gpioOutputBackend(), configs)
	if err != nil {
		return err
	}
	a.ledMu.Lock()
	a.ledManager = manager
	a.ledMu.Unlock()
	return nil
}

func (a *API) StopLEDManager() {
	a.ledMu.Lock()
	manager := a.ledManager
	a.ledManager = nil
	a.ledMu.Unlock()
	if manager != nil {
		_ = manager.Close()
	}
}

func (a *API) ledManagerRunning() bool {
	a.ledMu.Lock()
	defer a.ledMu.Unlock()
	return a.ledManager != nil
}

func (a *API) SetLEDBrightness(percent int) (bool, error) {
	a.ledMu.Lock()
	manager := a.ledManager
	a.ledMu.Unlock()
	if manager == nil {
		return false, nil
	}
	return true, manager.SetBrightness(percent)
}

// StartRotaryManager (re)starts the volume rotary encoder.
func (a *API) StartRotaryManager(settings store.RotarySettings) error {
	a.StopRotaryManager()
	if !settings.Enabled {
		return nil
	}
	pull := gpio.PullMode(settings.PullMode)
	if pull == "" {
		pull = gpio.PullUp
	}
	manager, err := gpio.NewRotaryManager(a.gpioBackend(), gpio.RotaryConfig{
		ChipPath: gpioChipPath, ClockOffset: settings.ClockPin, DataOffset: settings.DataPin,
		Pull: pull, InvertDirection: settings.InvertDirection, DebounceMS: settings.DebounceMS,
	}, a.onRotaryStep)
	if err != nil {
		return err
	}
	var press *gpio.ButtonManager
	if settings.PressPin != 0 && settings.PressAction != "" && settings.PressAction != "none" {
		pressPull := gpio.PullMode(settings.PressPullMode)
		if pressPull == "" {
			pressPull = gpio.PullUp
		}
		press, err = gpio.NewButtonManager(a.gpioBackend(), []gpio.ButtonConfig{{
			Action: gpio.ActionPlayPause, ChipPath: gpioChipPath, Offset: settings.PressPin,
			Pull: pressPull, ActiveLow: pressPull != gpio.PullDown,
			DebounceMS: settings.PressDebounceMS,
		}}, func(_ gpio.ButtonAction) { a.onRotaryPress(settings.PressAction) })
		if err != nil {
			_ = manager.Close()
			return err
		}
	}
	a.rotaryMu.Lock()
	a.rotaryPressManager = press
	a.rotaryManager = manager
	a.rotaryMu.Unlock()
	return nil
}

func (a *API) onRotaryStep(step int) {
	a.noteUIActivity()
	cmd := CommandVolumeUp
	if step < 0 {
		cmd = CommandVolumeDown
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = a.ExecuteTransport(ctx, cmd)
}

// The push switch is independent of quadrature volume events.
func (a *API) onRotaryPress(action string) {
	if a.stopRingingAlarm() {
		return
	}
	a.noteUIActivity()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var err error
	switch action {
	case "play_pause":
		err = a.ExecuteTransport(ctx, CommandPlayPause)
	case "next":
		err = a.ExecuteTransport(ctx, CommandNext)
	case "forward":
		if a.spotifyActive() {
			status := a.Spotify.Status()
			if status.Track == nil {
				return
			}
			target := status.Track.PositionMS + 15000
			if status.Track.DurationMS > 0 && target > status.Track.DurationMS {
				target = status.Track.DurationMS
			}
			err = a.Spotify.Client().Seek(ctx, target)
		} else if a.Player != nil {
			status := a.Player.Status()
			if status.Duration > 0 {
				target := status.Position + 15
				if target > status.Duration {
					target = status.Duration
				}
				err = a.Player.Execute(core.Command{Action: "seek", Value: target})
			}
		}
	case "output_switch":
		err = a.switchLocalHeadphones(ctx)
	case "standby":
		a.toggleStandby("rotary button")
	case "poweroff":
		if a.Connectivity == nil {
			return
		}
		if soundErr := a.PlayShutdownSoundOnceBlocking(25 * time.Second); soundErr != nil {
			log.Printf("rotary shutdown sound: %v", soundErr)
		}
		// Shutdown sound may take up to 25 seconds; the original transport
		// timeout is no longer usable after it. Create a fresh deadline.
		powerCtx, powerCancel := context.WithTimeout(context.Background(), 8*time.Second)
		err = a.schedulePowerWithReason(powerCtx, "poweroff", "button")
		powerCancel()
		if err != nil {
			a.resetShutdownSoundGuard()
		}
	}
	if err != nil {
		log.Printf("rotary button %s: %v", action, err)
	}
}

func (a *API) StopRotaryManager() {
	a.rotaryMu.Lock()
	manager := a.rotaryManager
	press := a.rotaryPressManager
	a.rotaryManager = nil
	a.rotaryPressManager = nil
	a.rotaryMu.Unlock()
	if press != nil {
		_ = press.Close()
	}
	if manager != nil {
		_ = manager.Close()
	}
}

func (a *API) gpioOutputBackend() gpio.OutputBackend {
	if a.GPIOBackend != nil {
		backend, _ := a.GPIOBackend.(gpio.OutputBackend)
		return backend
	}
	// MuPiHAT+ fan (GPIO12) and power LED (GPIO13) use the hardware PWM
	// channels when an overlay muxes the pins to them; otherwise, and for
	// every other pin, this is the plain chardev backend.
	return gpio.HardwarePWMBackend{Fallback: gpio.ChardevBackend{}}
}

func readCPUTemperature() (float64, error) {
	paths := []string{
		"/sys/class/thermal/thermal_zone0/temp",
		"/sys/devices/virtual/thermal/thermal_zone0/temp",
	}
	var lastErr error
	for _, path := range paths {
		raw, err := os.ReadFile(path)
		if err != nil {
			lastErr = err
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(string(raw)), 64)
		if err != nil {
			lastErr = err
			continue
		}
		if value > 1000 {
			value /= 1000
		}
		return value, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no CPU thermal zone found")
	}
	return 0, fmt.Errorf("read CPU temperature: %w", lastErr)
}

// readFanTemperature preserves the classic MuPiBox rule: when MuPiHAT is
// active, fan control uses whichever is hotter, CPU or charger IC. A failed
// HAT read is ignored; a failed CPU read remains a fail-safe error so the
// FanManager switches to 100 percent.
func (a *API) readFanTemperature() (float64, error) {
	cpu, err := readCPUTemperature()
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	hat := a.MuPiHATStatus(ctx)
	if hat.Enabled && hat.HardwareAvailable && hat.TemperatureC != nil && *hat.TemperatureC > cpu {
		return *hat.TemperatureC, nil
	}
	return cpu, nil
}

// StartFanManager starts the classic MuPiBox four-step temperature fan curve.
func (a *API) StartFanManager(settings store.FanSettings) error {
	a.StopFanManager()
	if !settings.Enabled {
		return nil
	}
	manager, err := gpio.NewFanManager(a.gpioOutputBackend(), gpio.FanConfig{
		ChipPath: gpioChipPath, Offset: settings.Pin,
		Temp25: settings.Temp25, Temp50: settings.Temp50,
		Temp75: settings.Temp75, Temp100: settings.Temp100,
	}, a.readFanTemperature)
	if err != nil {
		return err
	}
	a.fanMu.Lock()
	a.fanManager = manager
	a.fanMu.Unlock()
	return nil
}

func (a *API) StopFanManager() {
	a.fanMu.Lock()
	manager := a.fanManager
	a.fanManager = nil
	a.fanMu.Unlock()
	if manager != nil {
		_ = manager.Close()
	}
}

func (a *API) registerGPIOHardwareRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/fan/status", func(w http.ResponseWriter, r *http.Request) {
		a.fanMu.Lock()
		manager := a.fanManager
		a.fanMu.Unlock()
		if manager == nil {
			jsonResponse(w, http.StatusOK, map[string]any{"running": false})
			return
		}
		status := manager.Status()
		payload := map[string]any{
			"running": true, "temperature_c": status.TemperatureC,
			"duty_percent": status.DutyPercent, "updated_at": status.UpdatedAt,
			"last_error": status.LastError,
		}
		if cpu, cpuErr := readCPUTemperature(); cpuErr == nil {
			payload["cpu_temperature_c"] = cpu
		}
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		hat := a.MuPiHATStatus(ctx)
		cancel()
		if hat.Enabled && hat.HardwareAvailable && hat.TemperatureC != nil {
			payload["hat_temperature_c"] = *hat.TemperatureC
		}
		jsonResponse(w, http.StatusOK, payload)
	})
}
