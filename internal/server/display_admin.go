package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/displayprofile"
)

type displayConnectorStatus struct {
	ID          string   `json:"id"`
	Connected   bool     `json:"connected"`
	Enabled     bool     `json:"enabled"`
	Modes       []string `json:"modes"`
	CurrentMode string   `json:"current_mode,omitempty"`
	Rotation    int      `json:"rotation"`
	UIRotation  int      `json:"ui_rotation"`
}

type displayAdminStatus struct {
	Profiles               []displayprofile.Profile `json:"profiles"`
	ActiveProfile          string                   `json:"active_profile"`
	ProfileManaged         bool                     `json:"profile_managed"`
	ProfileDSI0            bool                     `json:"profile_dsi0"`
	LegacyProfile          bool                     `json:"legacy_profile"`
	ExternalDSIConfig      bool                     `json:"external_dsi_config"`
	ConfigPath             string                   `json:"config_path,omitempty"`
	KMSConfigured          bool                     `json:"kms_configured"`
	DietPiDisplay          bool                     `json:"dietpi_display_available"`
	TouchRotationAvailable bool                     `json:"touch_rotation_available"`
	TouchRotation          int                      `json:"touch_rotation"`
	TouchDriverAvailable   bool                     `json:"touch_driver_available"`
	TouchDriverEnabled     bool                     `json:"touch_driver_enabled"`
	Connectors             []displayConnectorStatus `json:"connectors"`
}

var drmCardConnector = regexp.MustCompile(`^card[0-9]+-(.+)$`)

// displayBootConfigPaths is a hook for tests.
var displayBootConfigPaths = []string{"/boot/firmware/config.txt", "/boot/config.txt"}

func currentDisplayBootConfig() (string, []string) {
	for _, path := range displayBootConfigPaths {
		raw, err := os.ReadFile(path)
		if err == nil {
			return path, strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
		}
	}
	return "", nil
}

func parseDisplayVideoSettings(raw string) map[string]displayConnectorStatus {
	settings := map[string]displayConnectorStatus{}
	for _, arg := range strings.Fields(raw) {
		if !strings.HasPrefix(arg, "video=") {
			continue
		}
		value := strings.TrimPrefix(arg, "video=")
		connector, params, ok := strings.Cut(value, ":")
		if !ok || connector == "" {
			continue
		}
		item := settings[connector]
		item.ID = connector
		item.Enabled = true
		parts := strings.Split(params, ",")
		mode := parts[0]
		// Kernel video=MODExxxe explicitly enables an output; trailing d
		// disables it. Neither suffix is part of the resolution.
		switch {
		case strings.HasSuffix(mode, "d"):
			mode = strings.TrimSuffix(mode, "d")
			item.Enabled = false
		case strings.HasSuffix(mode, "e"):
			mode = strings.TrimSuffix(mode, "e")
		case strings.HasSuffix(mode, "D"):
			mode = strings.TrimSuffix(mode, "D")
		}
		item.CurrentMode = mode
		for _, part := range parts[1:] {
			if strings.HasPrefix(part, "rotate=") {
				if rotation, err := strconv.Atoi(strings.TrimPrefix(part, "rotate=")); err == nil {
					item.Rotation = rotation
				}
			}
		}
		settings[connector] = item
	}
	return settings
}

func collectDisplayConnectors() []displayConnectorStatus {
	bootVideo := parseDisplayVideoSettings(readFirst("/boot/firmware/cmdline.txt", "/boot/cmdline.txt", "/proc/cmdline"))
	_, configLines := currentDisplayBootConfig()
	profileID, _, managed := displayprofile.Selection(configLines)
	var recoveryDSIMode string
	if managed {
		if profile, ok := displayprofile.Get(profileID); ok && profile.Connection == "DSI" {
			recoveryDSIMode = strings.ReplaceAll(profile.Resolution, "×", "x")
		}
	}
	paths, _ := filepath.Glob("/sys/class/drm/card*-*/status")
	result := []displayConnectorStatus{}
	seen := map[string]bool{}
	for _, statusPath := range paths {
		base := filepath.Base(filepath.Dir(statusPath))
		match := drmCardConnector.FindStringSubmatch(base)
		if len(match) != 2 || seen[match[1]] {
			continue
		}
		id := match[1]
		seen[id] = true
		status := strings.TrimSpace(readFirst(statusPath))
		enabledText := strings.TrimSpace(readFirst(filepath.Join(filepath.Dir(statusPath), "enabled")))
		modesRaw := readFirst(filepath.Join(filepath.Dir(statusPath), "modes"))
		modes := []string{}
		modeSeen := map[string]bool{}
		for _, mode := range strings.Split(modesRaw, "\n") {
			mode = strings.TrimSpace(mode)
			if mode != "" && !modeSeen[mode] {
				modeSeen[mode] = true
				modes = append(modes, mode)
			}
		}
		// If DietPi accidentally wrote video=DSI-2:...d, the kernel can
		// expose a disconnected connector with an empty modes list. Offer the
		// configured panel's native resolution for recovery in Admin.
		if strings.HasPrefix(id, "DSI-") && recoveryDSIMode != "" && !modeSeen[recoveryDSIMode] {
			modes = append(modes, recoveryDSIMode)
		}
		item := displayConnectorStatus{
			ID: id, Connected: status == "connected",
			Enabled: enabledText == "enabled" || (enabledText == "" && status == "connected"),
			Modes:   modes,
		}
		if configured, ok := bootVideo[id]; ok {
			item.CurrentMode = configured.CurrentMode
			item.Rotation = configured.Rotation
			item.Enabled = configured.Enabled
		} else if len(modes) > 0 {
			item.CurrentMode = modes[0]
		}
		result = append(result, item)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Connected != result[j].Connected {
			return result[i].Connected
		}
		return result[i].ID < result[j].ID
	})
	return result
}

func availableDisplayProfiles() []displayprofile.Profile {
	profiles := displayprofile.List()
	available := make([]displayprofile.Profile, 0, len(profiles))
	for _, profile := range profiles {
		if profile.Overlay == "" {
			available = append(available, profile)
			continue
		}
		found := false
		for _, dir := range []string{"/boot/firmware/overlays", "/boot/overlays"} {
			if info, err := os.Stat(filepath.Join(dir, profile.Overlay+".dtbo")); err == nil && info.Mode().IsRegular() {
				found = true
				break
			}
		}
		if found {
			available = append(available, profile)
		}
	}
	return available
}

func collectDisplayAdminStatus() displayAdminStatus {
	path, lines := currentDisplayBootConfig()
	active, dsi0, managed := displayprofile.Selection(lines)
	legacy := false
	externalDSI := false
	if !managed {
		if id, ok := displayprofile.LegacySelection(lines); ok {
			active, legacy = id, true
		}
		for _, line := range lines {
			if strings.HasPrefix(strings.TrimSpace(line), "dtoverlay=vc4-kms-dsi-") {
				externalDSI = true
			}
		}
	}
	if active == "" {
		active = "auto"
	}
	kms := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "dtoverlay=vc4-kms-v3d") {
			kms = true
			break
		}
	}
	_, dietPiErr := os.Stat("/boot/dietpi/dietpi-display")
	touchAngle, touchAvailable := touchRotationInConfig(lines)
	return displayAdminStatus{
		Profiles: availableDisplayProfiles(), ActiveProfile: active, ProfileManaged: managed,
		TouchRotation: touchAngle, TouchRotationAvailable: touchAvailable, TouchDriverAvailable: active == waveshare43TouchProfile,
		ProfileDSI0: dsi0, LegacyProfile: legacy, ExternalDSIConfig: externalDSI && !managed && !legacy,
		ConfigPath: path, KMSConfigured: kms, DietPiDisplay: dietPiErr == nil,
		Connectors: collectDisplayConnectors(),
	}
}

// nativeUIRotation is the scene rotation for portrait-native DSI panels.
// Linux video=...,rotate= changes the boot console, not Qt Quick/EGLFS.
// Only a connected portrait DSI panel needs the QML scene transform; do
// not rotate a separate HDMI output or a panel already in landscape.
func nativeUIRotation(cmdline string, connectors []displayConnectorStatus, activeProfile string) int {
	// QML's first fullscreen EGLFS window is not tied to a connector by the
	// admin setting. Do not turn an attached HDMI monitor sideways.
	for _, connector := range connectors {
		if connector.Connected && !strings.HasPrefix(connector.ID, "DSI-") {
			return 0
		}
	}
	configured := parseDisplayVideoSettings(cmdline)
	for _, connector := range connectors {
		if !connector.Connected || !strings.HasPrefix(connector.ID, "DSI-") {
			continue
		}
		nativePortrait := false
		for _, mode := range connector.Modes {
			size := strings.SplitN(mode, "@", 2)[0]
			parts := strings.SplitN(size, "x", 2)
			if len(parts) != 2 {
				continue
			}
			w, e1 := strconv.Atoi(parts[0])
			h, e2 := strconv.Atoi(parts[1])
			if e1 == nil && e2 == nil && h > w {
				nativePortrait = true
				break
			}
		}
		if !nativePortrait {
			continue
		}
		// For the official Touch Display 2, 90° QML rotation is the
		// tested landscape default, independently of the kernel framebuffer
		// rotation: a working installation used video=...,rotate=270 with
		// QML rotation=90. Never infer the QML angle from that boot flag.
		if strings.HasPrefix(activeProfile, "raspberry-touch-2-") {
			return 90
		}
		selected, ok := configured[connector.ID]
		if ok {
			if selected.Enabled {
				return selected.Rotation
			}
			continue
		}
	}
	return 0
}

func (a *API) selectedNativeUIRotation(connectors []displayConnectorStatus, profileID string) int {
	rotation := nativeUIRotation(readFirst("/proc/cmdline"), connectors, profileID)
	// A disabled DSI connector can report "disconnected" after DietPi
	// accidentally wrote ...d. Recovery in Admin must still show the 90°
	// native-landscape default, not silently save 0° (portrait).
	hasPortraitDSI := false
	for _, connector := range connectors {
		if connector.Connected && !strings.HasPrefix(connector.ID, "DSI-") {
			return 0 // never rotate an HDMI screen using a DSI preference
		}
		if !strings.HasPrefix(connector.ID, "DSI-") {
			continue
		}
		for _, mode := range connector.Modes {
			parts := strings.SplitN(strings.SplitN(mode, "@", 2)[0], "x", 2)
			if len(parts) != 2 {
				continue
			}
			w, e1 := strconv.Atoi(parts[0])
			h, e2 := strconv.Atoi(parts[1])
			if e1 == nil && e2 == nil && h > w {
				hasPortraitDSI = true
				break
			}
		}
	}
	// Explicit user rotation applies to landscape DSI as well: a Waveshare
	// 800x480 configured at 180 degrees must survive reboot and be shown in Admin.
	if a.Store != nil {
		settings, exists, err := a.Store.LoadBoxSettings()
		if err == nil && exists && settings.Display.NativeUIRotationConfigured {
			value := settings.Display.NativeUIRotation
			if value == 0 || value == 90 || value == 180 || value == 270 {
				// Prior versions intentionally bypassed Qt's 180° rotation
				// for Waveshare 5-inch to avoid flipping existing installations.
				// Keep that legacy behaviour until an administrator re-confirms
				// the angle with the v2 display settings. After re-confirmation
				// the saved angle explicitly controls the Qt scene, independently
				// from the Linux console rotation.
				if profileID == "waveshare-5-dsi-800x480" && value == 180 &&
					settings.Display.NativeUIRotationPolicyVersion < 2 {
					return 0
				}
				return value
			}
		}
	}
	if !hasPortraitDSI {
		return rotation
	}
	if strings.HasPrefix(profileID, "raspberry-touch-2-") {
		return 90
	}
	return rotation
}

func (a *API) registerDisplayRoutes(mux *http.ServeMux) {
	a.registerDisplayOutputRoutes(mux, collectDisplayConnectors)
	// Read-only and local-only: the native QML kiosk has no admin session.
	// It needs the boot-time scene orientation before showing the player.
	mux.HandleFunc("GET /api/ui/display-orientation", func(w http.ResponseWriter, r *http.Request) {
		if !requestIsLoopback(r) {
			problem(w, http.StatusForbidden, errors.New("display orientation is local-only"))
			return
		}
		// /proc/cmdline is the active boot, avoiding a premature rotation
		// when DietPi has saved a change but the box has not rebooted yet.
		_, lines := currentDisplayBootConfig()
		profileID, _, managed := displayprofile.Selection(lines)
		if !managed {
			profileID, _ = displayprofile.LegacySelection(lines)
		}
		rotation := a.selectedNativeUIRotation(collectDisplayConnectors(), profileID)
		jsonResponse(w, http.StatusOK, map[string]int{"rotation": rotation})
	})
	mux.HandleFunc("GET /api/admin/display", func(w http.ResponseWriter, r *http.Request) {
		status := collectDisplayAdminStatus()
		if a.Store != nil {
			if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
				status.TouchDriverEnabled = settings.Display.Waveshare43TouchDriver
			}
		}
		uiRotation := a.selectedNativeUIRotation(status.Connectors, status.ActiveProfile)
		for i := range status.Connectors {
			if strings.HasPrefix(status.Connectors[i].ID, "DSI-") {
				status.Connectors[i].UIRotation = uiRotation
			}
		}
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("PUT /api/admin/display/profile", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("display hardware management unavailable"))
			return
		}
		var input struct {
			ProfileID string `json:"profile_id"`
			DSI0      bool   `json:"dsi0"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		profile, ok := displayprofile.Get(strings.TrimSpace(input.ProfileID))
		if !ok {
			problem(w, http.StatusBadRequest, errors.New("unknown display profile"))
			return
		}
		if input.DSI0 && !profile.SupportsDSI0 {
			problem(w, http.StatusBadRequest, errors.New("selected display profile does not support DSI0"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		result, changed, err := a.Connectivity.ApplyDisplayProfile(ctx, profile.ID, input.DSI0)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"changed": changed, "reboot_required": changed, "profile": result,
		})
	})

	mux.HandleFunc("PUT /api/admin/display/touch-rotation", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("display hardware management unavailable"))
			return
		}
		var input struct {
			Rotation int `json:"rotation"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Rotation != 0 && input.Rotation != 180 {
			problem(w, http.StatusBadRequest, errors.New("touch rotation must be 0 or 180"))
			return
		}
		_, lines := currentDisplayBootConfig()
		if _, ok := touchRotationInConfig(lines); !ok {
			problem(w, http.StatusConflict, errors.New("this DSI display does not use the supported vc4-kms-dsi-7inch touch overlay"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		changed, err := a.Connectivity.ApplyTouchRotation(ctx, input.Rotation)
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"changed": changed, "reboot_required": changed})
	})

	// The opt-in userspace touch driver for the Waveshare 4.3" DSI panel
	// (classic #187). Enabling requires that display profile; a failed start
	// is undone and not saved.
	mux.HandleFunc("PUT /api/admin/display/touch-driver", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("box settings unavailable"))
			return
		}
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		settings, exists, err := a.Store.LoadBoxSettings()
		if err != nil || !exists {
			problem(w, http.StatusInternalServerError, errors.New("cannot load box settings for the touch driver"))
			return
		}
		if input.Enabled && collectDisplayAdminStatus().ActiveProfile != waveshare43TouchProfile {
			problem(w, http.StatusConflict, errors.New("the touch driver is only for the Waveshare 4.3\" DSI display profile"))
			return
		}
		if !input.Enabled {
			settings.Display.Waveshare43TouchDriver = false
			if err := a.Store.SaveBoxSettings(settings); err != nil {
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		changed, status, agentErr := a.applyWaveshare43Touch(r.Context(), input.Enabled)
		if agentErr != nil {
			if input.Enabled {
				_, _, _ = a.applyWaveshare43Touch(context.Background(), false)
			}
			problem(w, http.StatusBadGateway, agentErr)
			return
		}
		if input.Enabled {
			settings.Display.Waveshare43TouchDriver = true
			if err := a.Store.SaveBoxSettings(settings); err != nil {
				_, _, _ = a.applyWaveshare43Touch(context.Background(), false)
				problem(w, http.StatusInternalServerError, err)
				return
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"changed": changed, "status": status, "enabled": input.Enabled})
	})

	// Only changes the Qt scene. Unlike /mode, this endpoint does not
	// change DietPi/KMS resolution, output rotation or the touch controller.
	// This is essential on landscape Waveshare panels where the system and
	// Qt rotation requirements differ between installations.
	mux.HandleFunc("PUT /api/admin/display/ui-rotation", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("box settings unavailable"))
			return
		}
		var input struct {
			Rotation int `json:"rotation"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		switch input.Rotation {
		case 0, 90, 180, 270:
		default:
			problem(w, http.StatusBadRequest, errors.New("Qt UI rotation must be 0, 90, 180 or 270"))
			return
		}
		settings, exists, err := a.Store.LoadBoxSettings()
		if err != nil || !exists {
			problem(w, http.StatusInternalServerError, errors.New("cannot load box settings for Qt UI rotation"))
			return
		}
		settings.Display.NativeUIRotation = input.Rotation
		settings.Display.NativeUIRotationConfigured = true
		settings.Display.NativeUIRotationPolicyVersion = 3
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"changed": true, "reboot_required": true})
	})

	mux.HandleFunc("PUT /api/admin/display/mode", func(w http.ResponseWriter, r *http.Request) {
		if a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("display hardware management unavailable"))
			return
		}
		var input struct {
			Connector string `json:"connector"`
			Mode      string `json:"mode"`
			Rotation  int    `json:"rotation"`
			Enabled   bool   `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		found := false
		for _, connector := range collectDisplayConnectors() {
			if connector.ID != input.Connector {
				continue
			}
			found = true
			modeFound := false
			for _, mode := range connector.Modes {
				if mode == input.Mode {
					modeFound = true
					break
				}
			}
			if !modeFound {
				problem(w, http.StatusBadRequest, errors.New("selected display mode is not advertised by this connector"))
				return
			}
			break
		}
		if !found {
			problem(w, http.StatusBadRequest, errors.New("unknown display connector"))
			return
		}
		if strings.HasPrefix(input.Connector, "DSI-") && !input.Enabled {
			problem(w, http.StatusBadRequest, errors.New("DSI displays cannot be disabled in Display Settings; use Display Power instead"))
			return
		}
		switch input.Rotation {
		case 0, 90, 180, 270:
		default:
			problem(w, http.StatusBadRequest, errors.New("display rotation must be 0, 90, 180 or 270"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
		defer cancel()
		if err := a.Connectivity.ApplyDietPiDisplay(ctx, input.Connector, input.Mode, input.Rotation, input.Enabled); err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		// Preserve the historical combined-output behaviour for existing
		// installations. After Qt's independent rotation has been configured,
		// future DietPi/KMS mode changes must not silently overwrite it.
		if strings.HasPrefix(input.Connector, "DSI-") && a.Store != nil {
			settings, exists, err := a.Store.LoadBoxSettings()
			if err != nil || !exists {
				problem(w, http.StatusInternalServerError, errors.New("cannot load box settings to save display rotation"))
				return
			}
			if settings.Display.NativeUIRotationPolicyVersion < 3 {
				settings.Display.NativeUIRotation = input.Rotation
				settings.Display.NativeUIRotationConfigured = true
				settings.Display.NativeUIRotationPolicyVersion = 2
				if err := a.Store.SaveBoxSettings(settings); err != nil {
					problem(w, http.StatusInternalServerError, err)
					return
				}
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"changed": true, "reboot_required": true})
	})
}

const waveshare43TouchProfile = "waveshare-4.3-dsi-800x480"

// applyWaveshare43Touch hands the touch driver choice to the system agent.
func (a *API) applyWaveshare43Touch(ctx context.Context, enabled bool) (bool, string, error) {
	if a.Connectivity == nil {
		return false, "", errors.New("system agent unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return a.Connectivity.SetWaveshare43Touch(ctx, enabled)
}

// syncWaveshare43Touch aligns the agent with the saved choice at start, also
// after a backup restore. The agent starts a remembered driver on its own at
// boot, before the UI needs touch.
func (a *API) syncWaveshare43Touch() {
	if a.Store == nil {
		return
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return
	}
	enabled := settings.Display.Waveshare43TouchDriver
	_, status, err := a.applyWaveshare43Touch(context.Background(), enabled)
	switch {
	case err != nil:
		log.Printf("display: Waveshare 4.3 touch driver (enabled=%t) not applied: %v", enabled, err)
	case enabled:
		log.Printf("display: Waveshare 4.3 touch driver: %s", status)
	}
}
