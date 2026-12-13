package server

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/bootconfig"
	"mupibox/internal/connectivity"
	"mupibox/internal/mupihat"
	"mupibox/internal/onoffshim"
	"mupibox/internal/powerbutton"
)

// Power button diagnostics. The MuPiHAT's overlays are often (partly) in
// config.txt outside MuPiBox's block -- the MuPiHAT installer appends them
// below "#--------MuPiHAT--------" -- or under a [section] filter, so the
// truth is what the running kernel loaded (/proc/device-tree, the input
// devices), not what MuPiBox wrote. MuPiBox never changes lines outside its
// own block. A small event log under /var/lib survives a hard power cut: a
// start without a preceding stop means the power was cut without a
// shutdown.

var (
	deviceTreeRoot     = "/proc/device-tree"
	powerCutDriverRoot = "/sys/bus/platform/drivers"
	powerEventLogPath  = "/var/lib/mupibox-ng/power-button.log"
	powerEventMu       sync.Mutex
)

const powerEventLogLines = 40

// powerCutGPIO finds the gpio-poweroff node the kernel actually loaded and
// returns its GPIO (-1 when the node has no readable gpios property).
func powerCutGPIO(root string) (int, bool) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return -1, false
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		compatible, err := os.ReadFile(filepath.Join(root, entry.Name(), "compatible"))
		if err != nil || !slices.Contains(strings.Split(string(compatible), "\x00"), "gpio-poweroff") {
			continue
		}
		// gpios = <&gpio PIN FLAGS>, big-endian cells.
		gpios, err := os.ReadFile(filepath.Join(root, entry.Name(), "gpios"))
		if err != nil || len(gpios) < 8 {
			return -1, true
		}
		return int(binary.BigEndian.Uint32(gpios[4:8])), true
	}
	return -1, false
}

// A loaded device-tree node is not proof that its platform driver probed.
// Read sysfs only; never drive the power-cut pin from the backend.
func powerCutDriverStatus(root string) string {
	// The platform driver name differs from the device-tree compatible
	// on newer kernels. Check both names, and require a bound OF device.
	unavailable := false
	for _, name := range []string{"poweroff-gpio", "gpio-poweroff"} {
		dir := filepath.Join(root, name)
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			unavailable = true
			continue
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink == 0 {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(dir, entry.Name(), "of_node", "compatible"))
			if err == nil && slices.Contains(strings.Split(string(raw), "\x00"), "gpio-poweroff") {
				return "bound"
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				unavailable = true
			}
		}
	}
	if unavailable {
		return "unavailable"
	}
	return "not-bound"
}

// keyGPIO reads the GPIO from a gpio-shutdown device name: the unit address
// is the pin in hex ("soc:shutdown_button@11" is GPIO17).
func keyGPIO(name string) int {
	at := strings.LastIndex(name, "@")
	if at < 0 {
		return -1
	}
	pin, err := strconv.ParseInt(name[at+1:], 16, 32)
	if err != nil {
		return -1
	}
	return int(pin)
}

type powerConfigLine struct {
	Line    string `json:"line"`
	Section string `json:"section,omitempty"` // config.txt filter such as [pi4]; empty is [all]
	Managed bool   `json:"managed"`           // inside MuPiBox's MuPiHAT or OnOff SHIM block
}

// powerConfigLines lists the active gpio-shutdown/gpio-poweroff lines of a
// config.txt with the filter section each one is under.
func powerConfigLines(raw string) []powerConfigLine {
	lines := strings.Split(raw, "\n")
	begin, end := bootconfig.FindBlock(lines, mupihat.CoreConfigBeginMarker, mupihat.CoreConfigEndMarker)
	shimBegin, shimEnd := bootconfig.FindBlock(lines, onoffshim.ConfigBeginMarker, onoffshim.ConfigEndMarker)
	buttonBegin, buttonEnd := bootconfig.FindBlock(lines, powerbutton.ConfigBeginMarker, powerbutton.ConfigEndMarker)
	section := ""
	out := []powerConfigLine{}
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			section = trimmed
			if section == "[all]" {
				section = ""
			}
			continue
		}
		key, ok := bootconfig.Key(trimmed)
		if !ok || (key != "dtoverlay:gpio-shutdown" && key != "dtoverlay:gpio-poweroff") {
			continue
		}
		managed := (begin != -1 && i > begin && i < end) || (shimBegin != -1 && i > shimBegin && i < shimEnd) || (buttonBegin != -1 && i > buttonBegin && i < buttonEnd)
		out = append(out, powerConfigLine{Line: trimmed, Section: section, Managed: managed})
	}
	return out
}

// notePowerEvent appends one line to the event log, keeping the newest
// powerEventLogLines. Synced: the next thing may be a power cut.
func notePowerEvent(event string) {
	powerEventMu.Lock()
	defer powerEventMu.Unlock()
	lines := readPowerEvents()
	lines = append(lines, time.Now().Format(time.RFC3339)+" "+event)
	if len(lines) > powerEventLogLines {
		lines = lines[len(lines)-powerEventLogLines:]
	}
	file, err := os.OpenFile(powerEventLogPath+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return
	}
	_, werr := file.WriteString(strings.Join(lines, "\n") + "\n")
	serr := file.Sync()
	if cerr := file.Close(); werr != nil || serr != nil || cerr != nil {
		_ = os.Remove(powerEventLogPath + ".tmp")
		return
	}
	_ = os.Rename(powerEventLogPath+".tmp", powerEventLogPath)
}

func readPowerEvents() []string {
	file, err := os.Open(powerEventLogPath)
	if err != nil {
		return nil
	}
	defer file.Close()
	var lines []string
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		if line := strings.TrimSpace(scanner.Text()); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func uptimeSeconds() int {
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return -1
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return -1
	}
	seconds, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return -1
	}
	return int(seconds)
}

// systemdStillRunning is intentionally conservative: unknown state is not
// permission to retrigger a transition.
var systemdStillRunning = func() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	state, _ := exec.CommandContext(ctx, "systemctl", "is-system-running").Output()
	switch strings.TrimSpace(string(state)) {
	case "running", "degraded":
		return true
	default:
		return false
	}
}

// noteBackendStopped records whether the backend stops for a system
// shutdown or only the service.
func noteBackendStopped() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "systemctl", "is-system-running").Output()
	state := strings.TrimSpace(string(raw))
	// is-system-running intentionally exits nonzero for stopping/degraded.
	// Keep its meaningful output; an absent response is not a hardware result.
	if state == "" {
		state = "unavailable"
	}
	event := "backend-stopped system=" + state
	if err != nil && (state == "unknown" || state == "unavailable") {
		event += " state-query-incomplete"
	}
	notePowerEvent(event)
}

// previousRunEnd tells from the event log how the previous run ended:
// "power_cut" when the box booted (low uptime) without the backend having
// been stopped, "clean" after a stop, "" when unknown. last is the final
// event before the cut.
func previousRunEnd(events []string) (end, last string) {
	start := -1
	for i := len(events) - 1; i >= 0; i-- {
		if strings.Contains(events[i], " backend-started") {
			start = i
			break
		}
	}
	if start <= 0 {
		return "", ""
	}
	before := events[start-1]
	if strings.Contains(before, " backend-stopped") {
		return "clean", before
	}
	uptime := -1
	if _, value, ok := strings.Cut(events[start], "uptime="); ok {
		if fields := strings.Fields(value); len(fields) > 0 {
			if seconds, err := strconv.Atoi(strings.TrimSuffix(fields[0], "s")); err == nil {
				uptime = seconds
			}
		}
	}
	if uptime >= 0 && uptime < 300 {
		return "power_cut", before
	}
	return "", before
}

type powerButtonDiagnostics struct {
	StandbyEnabled bool                          `json:"standby_enabled"`
	MuPiHATEnabled bool                          `json:"mupihat_enabled"`
	OnOffShim      bool                          `json:"onoff_shim_enabled"`
	Standalone     bool                          `json:"power_button_enabled"`
	Button         *powerButtonDevice            `json:"button"`
	PowerCut       bool                          `json:"power_cut"`
	PowerCutGPIO   int                           `json:"power_cut_gpio"`
	ConfigPath     string                        `json:"config_path"`
	ConfigLines    []powerConfigLine             `json:"config_lines"`
	Host           *connectivity.PowerButtonHost `json:"host,omitempty"`
	HostError      string                        `json:"host_error,omitempty"`
	OtherReaders   []string                      `json:"other_readers"`
	Events         []string                      `json:"events"`
	PreviousEnd    string                        `json:"previous_end,omitempty"`
	LastEvent      string                        `json:"last_event,omitempty"`
	Warnings       []string                      `json:"warnings"`
}

type powerButtonDevice struct {
	Name  string `json:"name"`
	Event string `json:"event"`
	GPIO  int    `json:"gpio"`
	Count int    `json:"count"` // more than one: several shutdown overlays
}

func findPowerButton() *powerButtonDevice {
	var button *powerButtonDevice
	for _, device := range listInputDevices() {
		if !device.isPowerButton() {
			continue
		}
		if button == nil {
			button = &powerButtonDevice{Name: device.Name, Event: device.Event, GPIO: keyGPIO(device.Name)}
		}
		button.Count++
	}
	return button
}

func (a *API) powerButtonDiagnostics(ctx context.Context) powerButtonDiagnostics {
	settings := a.standbySettings()
	diag := powerButtonDiagnostics{
		StandbyEnabled: settings.Power.StandbyEnabled,
		MuPiHATEnabled: settings.MuPiHAT.Enabled,
		OnOffShim:      settings.OnOffShim.Enabled,
		Standalone:     settings.PowerButton.Enabled,
		Button:         findPowerButton(),
		ConfigPath:     mupihatCoreConfigPath(),
		ConfigLines:    []powerConfigLine{},
		OtherReaders:   []string{},
		Events:         readPowerEvents(),
		Warnings:       []string{},
	}
	diag.PowerCutGPIO, diag.PowerCut = powerCutGPIO(deviceTreeRoot)
	if diag.ConfigPath != "" {
		if raw, err := os.ReadFile(diag.ConfigPath); err == nil {
			diag.ConfigLines = powerConfigLines(string(raw))
		}
	}
	if a.Connectivity != nil {
		event := ""
		if diag.Button != nil {
			event = diag.Button.Event
		}
		if host, err := a.Connectivity.PowerButtonHost(ctx, event); err != nil {
			diag.HostError = err.Error()
		} else {
			diag.Host = &host
			for _, reader := range host.Readers {
				// The backend reads the key and the button GPIOs itself,
				// logind watches every power key.
				if reader.Unit == "mupibox-ng.service" || reader.Unit == "systemd-logind.service" {
					continue
				}
				label := fmt.Sprintf("%s (PID %d", reader.Command, reader.PID)
				if reader.Unit != "" {
					label += ", " + reader.Unit
				}
				diag.OtherReaders = append(diag.OtherReaders, label+") → "+reader.Device)
			}
		}
	}
	diag.PreviousEnd, diag.LastEvent = previousRunEnd(diag.Events)
	diag.Warnings = powerButtonWarnings(diag)
	return diag
}

// powerButtonWarnings are codes the admin page translates.
func powerButtonWarnings(diag powerButtonDiagnostics) []string {
	warnings := []string{}
	add := func(code string, when bool) {
		if when {
			warnings = append(warnings, code)
		}
	}
	hasLine := func(overlay string) bool {
		for _, line := range diag.ConfigLines {
			if strings.HasPrefix(line.Line, "dtoverlay="+overlay) {
				return true
			}
		}
		return false
	}
	add("no_button", diag.Button == nil)
	add("several_buttons", diag.Button != nil && diag.Button.Count > 1)
	add("shutdown_line_not_loaded", diag.Button == nil && hasLine("gpio-shutdown"))
	add("poweroff_line_not_loaded", !diag.PowerCut && hasLine("gpio-poweroff"))
	add("mupihat_without_power_cut", diag.MuPiHATEnabled && !diag.PowerCut)
	add("onoff_shim_without_power_cut", diag.OnOffShim && !diag.PowerCut)
	add("power_cut_without_mupihat", !diag.MuPiHATEnabled && !diag.OnOffShim && diag.PowerCut)
	external := false
	for _, line := range diag.ConfigLines {
		external = external || !line.Managed
	}
	add("lines_outside_block", external)
	if diag.Host != nil {
		add("logind_handles_key", diag.StandbyEnabled && diag.Host.LogindActive && diag.Host.LogindPowerKey != "" && diag.Host.LogindPowerKey != "ignore")
	}
	add("other_readers", len(diag.OtherReaders) > 0)
	add("power_cut_detected", diag.PreviousEnd == "power_cut")
	return warnings
}

func (a *API) registerPowerButtonDiagnosticsRoute(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/standby/diagnostics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, a.powerButtonDiagnostics(ctx))
	})
}
