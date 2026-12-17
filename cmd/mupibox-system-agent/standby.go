package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Standby, host side. In standby mode the backend owns the power button, so
// systemd-logind must ignore KEY_POWER; entering standby turns the display
// backlight off, freezes the touchscreen UI (no CPU, no polling), switches
// the Pi's own LEDs off, the CPU governor to powersave and Wi-Fi to power
// save. Leaving standby restores all of it.

var (
	logindDropInPath  = "/etc/systemd/logind.conf.d/50-mupibox-standby.conf"
	standbyLEDState   = "/run/mupibox-system-agent/standby-leds.json"
	standbyLEDNames   = []string{"ACT", "PWR"}
	sysClassLEDs      = "/sys/class/leds"
	standbyUIUnit     = "mupibox-ui.service"
	standbySystemctl  = func(ctx context.Context, args ...string) error { return runCommand(ctx, "systemctl", args...) }
	standbySetWiFiPS  = setWiFiPowerSave
	standbyBacklight  = setDisplayBacklightOnHost
	standbyGovernor   = setPerformanceMode
	standbyWiFiIfaces = func() []string { return defaultWiFiEnv().wifiInterfaces() }
	standbyUnitActive = func(ctx context.Context, unit string) bool {
		return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run() == nil
	}
)

// standbyFreezeUnits are background services nobody needs while the box
// sleeps. Freezing them saved about 0.2 W on box .110 (2026-10-14). Not on
// the list: the audio stack (wake and shutdown sounds), Spotify Connect
// (session must survive), Samba (file copies), avahi (discovery) and SSH.
var standbyFreezeUnits = []string{
	"mupibox-sendspin.service",
	"wsdd2.service",
	"nmbd.service",
}

// setStandbyServices freezes or thaws the active units of standbyFreezeUnits.
// Frozen units still report "active", so thawing uses the same filter.
func setStandbyServices(ctx context.Context, freeze bool) error {
	var active []string
	for _, unit := range standbyFreezeUnits {
		if standbyUnitActive(ctx, unit) {
			active = append(active, unit)
		}
	}
	if len(active) == 0 {
		return nil
	}
	verb := "thaw"
	if freeze {
		verb = "freeze"
	}
	return standbySystemctl(ctx, append([]string{verb}, active...)...)
}

const logindStandbyDropIn = `# Managed by MuPiBox-NG: in standby mode the MuPiBox backend handles the
# power button (short press: standby/wake, long press: shutdown).
[Login]
HandlePowerKey=ignore
HandlePowerKeyLongPress=ignore
`

// setPowerKeyMode hands the power button to the backend (standby) or back to
// logind (shut down on press). logind is reloaded only when this changed.
func setPowerKeyMode(ctx context.Context, standby bool) (bool, error) {
	changed := false
	if standby {
		if err := os.MkdirAll(filepath.Dir(logindDropInPath), 0o755); err != nil {
			return false, err
		}
		var err error
		if changed, err = writeFileIfChanged(logindDropInPath, logindStandbyDropIn); err != nil {
			return false, err
		}
	} else if err := os.Remove(logindDropInPath); err == nil {
		changed = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if changed {
		if err := standbySystemctl(ctx, "reload", "systemd-logind.service"); err != nil {
			return true, err
		}
	}
	// The backend applies the mode on every start. If it restarted while the
	// box was in standby, no wake follows, so undo what standby changed: the
	// UI, the board LEDs, the frozen background services and the Bluetooth
	// radio. Each step only restores what standby itself changed (frozen
	// units, the Bluetooth snapshot); a service or radio that was off before
	// standby stays off. The other callers run while the box is awake, where
	// these steps are no-ops.
	_ = freezeUI(ctx, false)
	_ = switchPiLEDs(true)
	if err := setStandbyServices(ctx, false); err != nil {
		log.Printf("standby recovery: thaw services: %v", err)
	}
	if err := setStandbyBluetooth(false); err != nil {
		log.Printf("standby recovery: restore Bluetooth: %v", err)
	}
	return changed, nil
}

type standbyHostRequest struct {
	Active            bool
	PerformanceMode   string
	DisplayBrightness int
	WiFiPowerSave     bool
	USBWiFiOff        bool // detach USB Wi-Fi sticks while in standby
	BluetoothOff      bool // disable Bluetooth radio in standby; restore on wake
	SignalOff         bool // stop the display signal instead of freezing the UI
}

// Display signal. Some panels (Waveshare DSI 4.3" and 5") stay lit at
// backlight 0 / bl_power 4 and only go dark once the DSI link stops. The
// link stops only when nobody holds the DRM master: the UI is stopped (a
// frozen UI keeps it) and the console's framebuffer is blanked, which
// powers the output down. Waking starts the UI again (about 1.7 s on a Pi 4).
var (
	fbBlankPath        = "/sys/class/graphics/fb0/blank"
	displaySignalRetry = 100 * time.Millisecond
	// displaySignalMarker remembers that the agent stopped the UI for the
	// display signal: only then does waking start it (a box without a
	// display has its UI stopped on purpose).
	displaySignalMarker = "/run/mupibox-system-agent/display-signal-off"
	// Rapid sleep/wake requests must not interleave "systemctl stop" and
	// "systemctl start"; the marker describes the actual UI ownership.
	displaySignalMu sync.Mutex
)

// displaySignalAvailable: without a framebuffer console the output cannot
// be powered down this way, and a stopped UI would leave the console text
// on screen; callers then freeze the UI as before.
func displaySignalAvailable() bool {
	_, err := os.Stat(fbBlankPath)
	return err == nil
}

// setDisplaySignal switches the display signal off (UI stopped, output
// powered down) or on again (output on, UI started).
func setDisplaySignal(ctx context.Context, on bool) error {
	displaySignalMu.Lock()
	defer displaySignalMu.Unlock()
	if on {
		_ = os.WriteFile(fbBlankPath, []byte("0"), 0o644)
		if _, err := os.Stat(displaySignalMarker); err != nil {
			return nil
		}
		if err := standbySystemctl(ctx, "start", standbyUIUnit); err != nil {
			return err
		}
		return os.Remove(displaySignalMarker)
	}
	if !displaySignalAvailable() {
		return errors.New("no framebuffer console to power the display down")
	}
	// Mark intent BEFORE stopping Qt, so even an interrupted stop or a
	// failed fb blank has a reliable recovery path on the next wake.
	if err := os.MkdirAll(filepath.Dir(displaySignalMarker), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(displaySignalMarker, nil, 0o644); err != nil {
		return err
	}
	if err := standbySystemctl(ctx, "stop", standbyUIUnit); err != nil {
		// Keep the marker: the unit might already be stopped despite the
		// command's error or timeout, and a later wake must restart it.
		return err
	}
	// The console takes the output back once the UI has gone; blank it.
	var err error
	for attempt := 0; attempt < 10; attempt++ {
		if err = os.WriteFile(fbBlankPath, []byte("4"), 0o644); err == nil {
			return nil
		}
		time.Sleep(displaySignalRetry)
	}
	return fmt.Errorf("power the display down: %w", err)
}

func setStandbyHost(ctx context.Context, req standbyHostRequest) error {
	var errs []string
	note := func(step string, err error) {
		if err != nil {
			errs = append(errs, step+": "+err.Error())
		}
	}
	brightness := req.DisplayBrightness
	if brightness < 1 || brightness > 100 {
		brightness = 100
	}
	if req.Active {
		_, err := standbyBacklight("off", brightness)
		note("backlight", err)
		if req.SignalOff && displaySignalAvailable() {
			note("display signal", setDisplaySignal(ctx, false))
		} else {
			note("freeze UI", freezeUI(ctx, true))
		}
		note("freeze services", setStandbyServices(ctx, true))
		note("LEDs", switchPiLEDs(false))
		note("governor", standbyGovernor("powersave"))
		for _, iface := range standbyWiFiIfaces() {
			note("Wi-Fi power save", standbySetWiFiPS(ctx, iface, true))
		}
		if req.BluetoothOff {
			note("Bluetooth", setStandbyBluetooth(true))
		}
		if req.USBWiFiOff {
			note("USB Wi-Fi", detachUSBWiFi(ctx, standbyWiFiIfaces()))
		}
	} else {
		// Restore regardless of settings changed while asleep.
		// Controllers can reconnect before UI resumes.
		note("Bluetooth", setStandbyBluetooth(false))
		mode := req.PerformanceMode
		if mode == "" {
			mode = "balanced"
		}
		// Re-attach first so the stick reconnects while the rest wakes up;
		// it is absent from standbyWiFiIfaces() until it has re-appeared.
		note("USB Wi-Fi", reattachUSBWiFi(req.WiFiPowerSave))
		note("governor", standbyGovernor(mode))
		note("LEDs", switchPiLEDs(true))
		for _, iface := range standbyWiFiIfaces() {
			note("Wi-Fi power save", standbySetWiFiPS(ctx, iface, req.WiFiPowerSave))
		}
		note("thaw services", setStandbyServices(ctx, false))
		note("thaw UI", freezeUI(ctx, false))
		// A UI stopped for the display signal comes back; for a thawed one
		// this is a no-op.
		note("display signal", setDisplaySignal(ctx, true))
		_, err := standbyBacklight("on", brightness)
		note("backlight", err)
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// freezeUI freezes the UI's cgroup: Qt keeps its state (instant wake) but
// gets no CPU time. A UI that is not running is not an error.
func freezeUI(ctx context.Context, freeze bool) error {
	verb := "thaw"
	if freeze {
		verb = "freeze"
	}
	if err := standbySystemctl(ctx, verb, standbyUIUnit); err != nil {
		if exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", standbyUIUnit).Run() != nil {
			return nil
		}
		return err
	}
	return nil
}

// switchPiLEDs turns the board's ACT/PWR LEDs off (remembering their
// triggers in the runtime directory) or restores them.
func switchPiLEDs(on bool) error {
	if on {
		raw, err := os.ReadFile(standbyLEDState)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var triggers map[string]string
		if err := json.Unmarshal(raw, &triggers); err != nil {
			return err
		}
		for name, trigger := range triggers {
			if !validLEDTrigger(trigger) {
				continue
			}
			if err := os.WriteFile(filepath.Join(sysClassLEDs, name, "trigger"), []byte(trigger), 0o644); err != nil {
				return err
			}
		}
		return os.Remove(standbyLEDState)
	}
	triggers := map[string]string{}
	if raw, err := os.ReadFile(standbyLEDState); err == nil {
		_ = json.Unmarshal(raw, &triggers) // already in standby: keep the original triggers
	}
	for _, name := range standbyLEDNames {
		dir := filepath.Join(sysClassLEDs, name)
		raw, err := os.ReadFile(filepath.Join(dir, "trigger"))
		if err != nil {
			continue // board without this LED
		}
		if _, saved := triggers[name]; !saved {
			triggers[name] = activeLEDTrigger(string(raw))
		}
		if err := os.WriteFile(filepath.Join(dir, "trigger"), []byte("none"), 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "brightness"), []byte("0"), 0o644); err != nil {
			return err
		}
	}
	raw, err := json.Marshal(triggers)
	if err != nil {
		return err
	}
	return os.WriteFile(standbyLEDState, raw, 0o600)
}

// activeLEDTrigger picks "[mmc0]" out of "none [mmc0] timer ...".
func activeLEDTrigger(list string) string {
	for _, field := range strings.Fields(list) {
		if strings.HasPrefix(field, "[") && strings.HasSuffix(field, "]") {
			return strings.Trim(field, "[]")
		}
	}
	return "none"
}

func validLEDTrigger(trigger string) bool {
	if trigger == "" || len(trigger) > 64 {
		return false
	}
	for _, r := range trigger {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == ':' || r == '.') {
			return false
		}
	}
	return true
}

func setWiFiPowerSave(ctx context.Context, iface string, on bool) error {
	if !interfaceName.MatchString(iface) {
		return errors.New("invalid Wi-Fi interface")
	}
	if state, err := os.ReadFile(filepath.Join("/sys/class/net", iface, "operstate")); err != nil || strings.TrimSpace(string(state)) != "up" {
		return nil
	}
	mode := "off"
	if on {
		mode = "on"
	}
	return runCommand(ctx, "iw", "dev", iface, "set", "power_save", mode)
}
