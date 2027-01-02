package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mupibox/internal/connectivity"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
	"mupibox/internal/systemtime"
)

// hostnameLabel mirrors cmd/mupibox-system-agent's own validation (a
// single RFC 1123 DNS label) -- checked here too for a fast, clear 400
// before ever dialing the privileged agent, not as a substitute for its
// own check.
var hostnameLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

type bootUnit struct {
	Unit       string `json:"unit"`
	DurationMS int64  `json:"duration_ms"`
}

type bootAnalysis struct {
	TotalMS     int64      `json:"total_ms"`
	FirmwareMS  int64      `json:"firmware_ms,omitempty"`
	LoaderMS    int64      `json:"loader_ms,omitempty"`
	KernelMS    int64      `json:"kernel_ms,omitempty"`
	InitrdMS    int64      `json:"initrd_ms,omitempty"`
	UserspaceMS int64      `json:"userspace_ms,omitempty"`
	TopUnits    []bootUnit `json:"top_units"`
	Raw         string     `json:"raw,omitempty"`
}

type interfaceStatus struct {
	Name      string   `json:"name"`
	Up        bool     `json:"up"`
	Addresses []string `json:"addresses"`
}

type adminSystemStatus struct {
	Boot                 bootAnalysis      `json:"boot"`
	SwapActive           bool              `json:"swap_active"`
	WaitOnline           string            `json:"wait_online"`
	CPUGovernors         []string          `json:"cpu_governors"`
	InitialTurboSeconds  int               `json:"initial_turbo_seconds"`
	SDOverclockMHz       int               `json:"sd_overclock_mhz"`
	SDOverclockSupported bool              `json:"sd_overclock_supported"`
	Model                string            `json:"model,omitempty"`
	NetworkBackend       string            `json:"network_backend"`
	Interfaces           []interfaceStatus `json:"interfaces"`
	StaticApplySupported bool              `json:"static_apply_supported"`
	StaticApplyNotice    string            `json:"static_apply_notice,omitempty"`
	CollectedAt          time.Time         `json:"collected_at"`
}

var systemdTimePart = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?(?:ms|s|min)) \((firmware|loader|kernel|initrd|userspace)\)`)
var systemdTotalPart = regexp.MustCompile(`= ([0-9]+(?:\.[0-9]+)?(?:ms|s|min))`)
var blameLine = regexp.MustCompile(`^\s*([0-9]+(?:\.[0-9]+)?(?:ms|s|min))\s+(.+?)\s*$`)

func durationMillis(value string) int64 {
	value = strings.TrimSpace(value)
	multiplier := float64(1000)
	switch {
	case strings.HasSuffix(value, "ms"):
		multiplier = 1
		value = strings.TrimSuffix(value, "ms")
	case strings.HasSuffix(value, "min"):
		multiplier = 60000
		value = strings.TrimSuffix(value, "min")
	case strings.HasSuffix(value, "s"):
		value = strings.TrimSuffix(value, "s")
	default:
		return 0
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return 0
	}
	return int64(parsed*multiplier + 0.5)
}

func parseBootTime(raw string) bootAnalysis {
	result := bootAnalysis{Raw: strings.TrimSpace(raw), TopUnits: []bootUnit{}}
	for _, match := range systemdTimePart.FindAllStringSubmatch(raw, -1) {
		value := durationMillis(match[1])
		switch match[2] {
		case "firmware":
			result.FirmwareMS = value
		case "loader":
			result.LoaderMS = value
		case "kernel":
			result.KernelMS = value
		case "initrd":
			result.InitrdMS = value
		case "userspace":
			result.UserspaceMS = value
		}
	}
	if match := systemdTotalPart.FindStringSubmatch(raw); len(match) == 2 {
		result.TotalMS = durationMillis(match[1])
	}
	if result.TotalMS == 0 {
		result.TotalMS = result.FirmwareMS + result.LoaderMS + result.KernelMS + result.InitrdMS + result.UserspaceMS
	}
	return result
}

func parseBootBlame(raw string, limit int) []bootUnit {
	result := []bootUnit{}
	for _, line := range strings.Split(raw, "\n") {
		match := blameLine.FindStringSubmatch(line)
		if len(match) != 3 {
			continue
		}
		result = append(result, bootUnit{Unit: strings.TrimSpace(match[2]), DurationMS: durationMillis(match[1])})
		if len(result) >= limit {
			break
		}
	}
	return result
}

func commandText(ctx context.Context, name string, args ...string) string {
	path, err := exec.LookPath(name)
	if err != nil {
		return ""
	}
	output, _ := exec.CommandContext(ctx, path, args...).CombinedOutput()
	return strings.TrimSpace(string(output))
}

func readFirst(paths ...string) string {
	for _, path := range paths {
		if value, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(value)) != "" {
			return strings.TrimSpace(string(value))
		}
	}
	return ""
}

func currentGovernors() []string {
	paths, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_governor")
	seen := map[string]bool{}
	for _, path := range paths {
		if value := readFirst(path); value != "" {
			seen[value] = true
		}
	}
	values := make([]string, 0, len(seen))
	for value := range seen {
		values = append(values, value)
	}
	sort.Strings(values)
	return values
}

func parseInitialTurbo(raw string) int {
	value := 0
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || !strings.HasPrefix(line, "initial_turbo=") {
			continue
		}
		parsed, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "initial_turbo=")))
		if err == nil && parsed >= 1 && parsed <= 60 {
			value = parsed
		}
	}
	return value
}

func currentInitialTurbo() int {
	return parseInitialTurbo(readFirst("/boot/firmware/config.txt", "/boot/config.txt"))
}

// parseSDOverclock returns the sd_overclock dtparam (MHz) set in config.txt, 0 when unset.
func parseSDOverclock(raw string) int {
	value := 0
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "dtparam=sd_overclock=") {
			continue
		}
		parsed, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "dtparam=sd_overclock=")))
		if err == nil && parsed > 0 {
			value = parsed
		}
	}
	return value
}

func currentSDOverclock() int {
	return parseSDOverclock(readFirst("/boot/firmware/config.txt", "/boot/config.txt"))
}

// sdOverclockSupported is deliberately an allow-list: dtparam=sd_overclock
// targets the older SD controllers used by Pi 2, Pi 3 and Pi Zero models.
// Pi 4 boots its card through emmc2, where the parameter has no effect.
func sdOverclockSupported(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(model, "raspberry pi 2") ||
		strings.Contains(model, "raspberry pi 3") ||
		strings.Contains(model, "raspberry pi zero")
}

func currentInterfaces() []interfaceStatus {
	interfaces, _ := net.Interfaces()
	result := []interfaceStatus{}
	for _, item := range interfaces {
		if item.Flags&net.FlagLoopback != 0 {
			continue
		}
		addresses, _ := item.Addrs()
		values := make([]string, 0, len(addresses))
		for _, address := range addresses {
			values = append(values, address.String())
		}
		result = append(result, interfaceStatus{Name: item.Name, Up: item.Flags&net.FlagUp != 0, Addresses: values})
	}
	return result
}

// networkBackendCache memoizes detectNetworkBackend's result for this
// process's lifetime (Phase 11 hardware-acceptance round 3, §10): which
// network backend is actually installed (nmcli vs. systemd-networkd vs.
// ifupdown/DietPi) is an install-time fact that only changes via a
// package (un)install and a service restart -- never during ordinary
// operation -- yet this was being freshly recomputed on every single
// GET /api/admin/system. Measured on real hardware: exec.LookPath("nmcli")
// alone took ~1.08s on this box (nmcli not installed, so the PATH scan
// runs to completion every time) and, after collectAdminSystemStatus's
// commands were parallelized, was the single call bounding the whole
// handler's wall time. sync.Once means the (up to) ~1s cost is paid once
// per process, not once per Admin page load.
var (
	networkBackendOnce            sync.Once
	networkBackendName            string
	networkBackendStaticSupported bool
	networkBackendNotice          string
)

func detectNetworkBackend(ctx context.Context) (string, bool, string) {
	networkBackendOnce.Do(func() {
		networkBackendName, networkBackendStaticSupported, networkBackendNotice = detectNetworkBackendUncached(ctx)
	})
	return networkBackendName, networkBackendStaticSupported, networkBackendNotice
}

func detectNetworkBackendUncached(ctx context.Context) (string, bool, string) {
	if _, err := exec.LookPath("nmcli"); err == nil {
		return "NetworkManager", false, "networkmanager"
	}
	if strings.TrimSpace(commandText(ctx, "systemctl", "is-active", "systemd-networkd.service")) == "active" {
		return "systemd-networkd", false, "networkd"
	}
	if _, err := os.Stat("/etc/network/interfaces"); err == nil {
		_, dietPiErr := os.Stat("/boot/dietpi/dietpi-network")
		return "ifupdown/DietPi", dietPiErr == nil, "ifupdown"
	}
	return "unknown", false, "unknown"
}

// bootAnalysisCache memoizes systemd-analyze time/blame for this process's
// lifetime (Phase 11 round 3, §10): a boot's timing is fixed the moment
// boot completes and cannot change without an actual reboot, yet this was
// recomputed on every GET /api/admin/system. Measured on the real box:
// initial parallelization (concurrent instead of sequential exec calls,
// see collectAdminSystemStatus) only reduced the handler from ~2s to
// ~1.3s, because the true dominant cost turned out to be
// `systemd-analyze blame` itself under this service's actual sandbox
// (ProtectHome=true + the cgroup delegation systemd-analyze/dbus for the
// "tts" child cgroup rely on, see mupibox-ng.service's Delegate=yes) --
// ~1.2s alone there, reproduced directly via `systemd-run` with the same
// unit hardening settings, vs. ~30ms in an unrestricted shell. Caching
// this (like detectNetworkBackend below) turns that into a one-time
// per-process cost.
var (
	bootAnalysisOnce sync.Once
	bootAnalysisData bootAnalysis
)

func collectBootAnalysis(ctx context.Context) bootAnalysis {
	bootAnalysisOnce.Do(func() {
		boot := parseBootTime(commandText(ctx, "systemd-analyze", "time"))
		boot.TopUnits = parseBootBlame(commandText(ctx, "systemd-analyze", "blame", "--no-pager"), 15)
		bootAnalysisData = boot
	})
	return bootAnalysisData
}

func collectAdminSystemStatus(ctx context.Context) adminSystemStatus {
	// Phase 11 hardware-acceptance round 3, §10: measured on real
	// hardware, this handler alone took ~2s end to end -- by far the
	// single biggest contributor to slow Admin bootstrap -- because it
	// ran 4-5 external commands (each its own process spawn, and for
	// systemd-analyze a dbus round trip to systemd) one after another.
	// None of them depend on each other's result, so the ones not
	// already cached above run concurrently instead; commandText/
	// detectNetworkBackend are pure (no shared mutable state), so this
	// is a plain fan-out/fan-in with no synchronization needed beyond
	// the WaitGroup itself.
	var boot bootAnalysis
	var backend, notice string
	var staticSupported bool
	waitStates := make([]string, 2)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() { defer wg.Done(); boot = collectBootAnalysis(ctx) }()
	go func() { defer wg.Done(); backend, staticSupported, notice = detectNetworkBackend(ctx) }()
	go func() {
		defer wg.Done()
		units := []string{"systemd-networkd-wait-online.service", "NetworkManager-wait-online.service"}
		for i, unit := range units {
			waitStates[i] = commandText(ctx, "systemctl", "is-enabled", unit)
		}
	}()
	wg.Wait()
	waitState := "disabled"
	for _, state := range waitStates {
		if state == "enabled" || state == "static" {
			waitState = "enabled"
			break
		}
		if state == "masked" && waitState == "disabled" {
			waitState = "masked"
		}
	}
	model := readFirst("/proc/device-tree/model", "/sys/firmware/devicetree/base/model")
	return adminSystemStatus{
		Boot:                 boot,
		SwapActive:           len(strings.Split(strings.TrimSpace(readFirst("/proc/swaps")), "\n")) > 1,
		WaitOnline:           waitState,
		CPUGovernors:         currentGovernors(),
		InitialTurboSeconds:  currentInitialTurbo(),
		SDOverclockMHz:       currentSDOverclock(),
		SDOverclockSupported: sdOverclockSupported(model),
		Model:                model,
		NetworkBackend:       backend,
		Interfaces:           currentInterfaces(),
		StaticApplySupported: staticSupported,
		StaticApplyNotice:    notice,
		CollectedAt:          time.Now().UTC(),
	}
}

func sambaRuntimeStatus(ctx context.Context, shareName string) map[string]any {
	_, installedErr := exec.LookPath("smbd")
	active := commandText(ctx, "systemctl", "is-active", "smbd.service") == "active"
	enabled := commandText(ctx, "systemctl", "is-enabled", "smbd.service") == "enabled"
	_, discoveryInstalledErr := exec.LookPath("wsdd2")
	discoveryActive := commandText(ctx, "systemctl", "is-active", "wsdd2.service") == "active"
	hostname, _ := os.Hostname()
	hostname = strings.TrimSpace(hostname)
	shareName = strings.TrimSpace(shareName)
	uncPath := ""
	fileURL := ""
	if hostname != "" && shareName != "" {
		uncPath = "\\\\" + hostname + "\\" + shareName
		fileURL = "file://" + hostname + "/" + shareName
	}
	return map[string]any{
		"installed":           installedErr == nil,
		"active":              active,
		"enabled_at_boot":     enabled,
		"discovery_installed": discoveryInstalledErr == nil,
		"discovery_active":    discoveryActive,
		"hostname":            hostname,
		"unc_path":            uncPath,
		"file_url":            fileURL,
	}
}

// regenerateSpotifyConfigForHostname rewrites go-librespot's config.yml
// with the box's current audio device and the new hostname as its Spotify
// Connect device name -- go-librespot itself never stores an independent
// name (see docs/spotify.md's "one source of truth" rule). Best effort:
// logs and returns without error if Spotify Connect was never installed
// (SpotifyConfigDir unset) or the store is unavailable.
func (a *API) regenerateSpotifyConfigForHostname(ctx context.Context, hostname string) {
	if a.SpotifyConfigDir == "" || a.Store == nil {
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		log.Printf("spotify config regeneration skipped: settings unavailable: %v", err)
		return
	}
	if err := spotify.WriteConfig(spotify.Config{
		ConfigDir: a.SpotifyConfigDir, AudioDevice: settings.Audio.Device, DeviceName: hostname,
		APIPort: spotify.DefaultAPIPort, PersistCredentials: true,
	}); err != nil {
		log.Printf("spotify config regeneration for new hostname failed: %v", err)
	}
}

func (a *API) registerSystemRoutes(mux *http.ServeMux) {
	a.registerSDControllerRoutes(mux)
	a.registerAdditionalHostnameRoutes(mux)
	a.registerBoxIdentityRoute(mux)
	a.registerCertificateRoutes(mux)
	mux.HandleFunc("GET /api/admin/system", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, collectAdminSystemStatus(ctx))
	})
	mux.HandleFunc("GET /api/admin/system/metrics", func(w http.ResponseWriter, r *http.Request) {
		jsonResponse(w, http.StatusOK, collectSystemMetrics())
	})
	mux.HandleFunc("POST /api/admin/system/power", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Action string `json:"action"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Action != "reboot" && input.Action != "poweroff" {
			problem(w, http.StatusBadRequest, errors.New("action must be reboot or poweroff"))
			return
		}
		if input.Action == "poweroff" || input.Action == "reboot" {
			// Block the power transition until the configured shutdown sound has
			// finished. The systemd guard below the application layer calls the
			// same one-shot method for GPIO/logind/manual shutdown or reboot.
			if err := a.PlayShutdownSoundOnceBlocking(25 * time.Second); err != nil {
				log.Printf("shutdown sound unavailable, continuing with %s: %v", input.Action, err)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		if err := a.schedulePowerWithReason(ctx, input.Action, "admin"); err != nil {
			if input.Action == "poweroff" || input.Action == "reboot" {
				a.resetShutdownSoundGuard()
			}
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusAccepted, map[string]any{"scheduled": true, "action": input.Action})
	})
	mux.HandleFunc("GET /api/admin/system/hostname", func(w http.ResponseWriter, r *http.Request) {
		hostname, err := os.Hostname()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]string{"hostname": hostname})
	})
	mux.HandleFunc("PUT /api/admin/system/hostname", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Hostname string `json:"hostname"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		hostname := strings.TrimSpace(input.Hostname)
		if !hostnameLabel.MatchString(hostname) {
			problem(w, http.StatusBadRequest, errors.New("hostname must be 1-63 letters, digits or hyphens, and cannot start or end with a hyphen"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		changed, err := a.Connectivity.SetHostname(ctx, hostname)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if changed {
			// The Spotify Connect device name follows the hostname (see
			// docs/mupihat.md/spotify.md's "one source of truth" rule):
			// go-librespot never gets an independently stored name. Best
			// effort -- a box without go-librespot installed/enabled must
			// not fail the hostname change over this.
			a.regenerateSpotifyConfigForHostname(ctx, hostname)
			if restartErr := a.Connectivity.RestartSpotifyService(ctx); restartErr != nil {
				log.Printf("spotify service restart after hostname change failed, continuing: %v", restartErr)
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"hostname": hostname, "changed": changed, "reboot_required": false})
	})
	mux.HandleFunc("GET /api/admin/system/bootloader", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		status, err := a.Connectivity.BootloaderStatus(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, status)
	})
	mux.HandleFunc("PUT /api/admin/system/bootloader", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Order string `json:"order"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Order != "sd-first" && input.Order != "usb-first" {
			problem(w, http.StatusBadRequest, errors.New("order must be sd-first or usb-first"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 110*time.Second)
		defer cancel()
		status, changed, err := a.Connectivity.SetBootOrder(ctx, input.Order)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"status": status, "changed": changed, "reboot_required": changed})
	})
	mux.HandleFunc("GET /api/admin/system/timezone", func(w http.ResponseWriter, r *http.Request) {
		timezone, err := systemtime.Current()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		timezones, err := systemtime.List()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		localTime, err := systemtime.LocalTimeISO(timezone)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"timezone":   timezone,
			"timezones":  timezones,
			"local_time": localTime,
		})
	})
	mux.HandleFunc("PUT /api/admin/system/timezone", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		var input struct {
			Timezone string `json:"timezone"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		timezone := strings.TrimSpace(input.Timezone)
		if err := systemtime.Validate(timezone); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		changed, err := a.Connectivity.SetTimezone(ctx, timezone)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		localTime, err := systemtime.LocalTimeISO(timezone)
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"timezone":   timezone,
			"local_time": localTime,
			"changed":    changed,
		})
	})
	mux.HandleFunc("PUT /api/admin/system/password", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("system agent unavailable"))
			return
		}
		_, protected, err := a.adminPasswordHash()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if !protected {
			problem(w, http.StatusConflict, errors.New("set an Admin password before changing system account passwords"))
			return
		}
		var input struct {
			Accounts []string `json:"accounts"`
			Password string   `json:"password"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if len(input.Password) < 8 || len(input.Password) > 100 || strings.ContainsAny(input.Password, ":\r\n") || strings.IndexByte(input.Password, 0) >= 0 {
			problem(w, http.StatusBadRequest, errors.New("system password must contain 8..100 bytes and cannot contain colon or line breaks"))
			return
		}
		if len(input.Accounts) < 1 || len(input.Accounts) > 2 {
			problem(w, http.StatusBadRequest, errors.New("choose root, dietpi or both system accounts"))
			return
		}
		seen := map[string]bool{}
		accounts := make([]string, 0, len(input.Accounts))
		for _, account := range input.Accounts {
			if account != "root" && account != "dietpi" {
				problem(w, http.StatusBadRequest, errors.New("only root and dietpi system accounts can be changed"))
				return
			}
			if !seen[account] {
				seen[account] = true
				accounts = append(accounts, account)
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := a.Connectivity.SetSystemPassword(ctx, accounts, input.Password); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"changed": true, "accounts": accounts})
	})
	mux.HandleFunc("GET /api/admin/screenshot", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		image, err := a.captureTouchscreenScreenshot(ctx)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(image)
	})
	mux.HandleFunc("GET /api/admin/samba", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, map[string]any{"settings": settings.Samba, "runtime": sambaRuntimeStatus(ctx, settings.Samba.ShareName)})
	})
	mux.HandleFunc("PUT /api/admin/samba", func(w http.ResponseWriter, r *http.Request) {
		if !a.requireAdminProtected(w, r) {
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("Samba management unavailable"))
			return
		}
		var input struct {
			Enabled   bool   `json:"enabled"`
			Mode      string `json:"mode"`
			ShareName string `json:"share_name"`
			Workgroup string `json:"workgroup"`
			Password  string `json:"password"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings.Samba = store.SambaSettings{Enabled: input.Enabled, Mode: input.Mode, ShareName: strings.TrimSpace(input.ShareName), Workgroup: strings.ToUpper(strings.TrimSpace(input.Workgroup))}
		settings = store.NormalizeBoxSettings(settings)
		if err = store.ValidateBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 65*time.Second)
		err = a.Connectivity.ApplySamba(ctx, connectivity.SambaConfig{Enabled: settings.Samba.Enabled, Mode: settings.Samba.Mode, ShareName: settings.Samba.ShareName, Workgroup: settings.Samba.Workgroup, Password: input.Password})
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		ctx, cancel = context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		jsonResponse(w, http.StatusOK, map[string]any{"settings": settings.Samba, "runtime": sambaRuntimeStatus(ctx, settings.Samba.ShareName)})
	})
}
