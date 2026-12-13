package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"mupibox/internal/bootconfig"
	"mupibox/internal/displayprofile"
)

var displayConnectorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]*$`)
var displayModeName = regexp.MustCompile(`^[0-9]{2,5}x[0-9]{2,5}(?:@[0-9]{1,3})?$`)

type displayProfileApplyStatus struct {
	ProfileID  string                  `json:"profile_id"`
	DSI0       bool                    `json:"dsi0"`
	ConfigPath string                  `json:"config_path"`
	Lines      []bootconfig.LineStatus `json:"lines"`
	Conflicts  []bootconfig.LineStatus `json:"conflicts"`
}

func writeBootConfigAtomic(path string, original, lines []string) error {
	if strings.Join(lines, "\n") == strings.Join(original, "\n") {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".mupibox-display-*")
	if err != nil {
		return fmt.Errorf("prepare Raspberry Pi boot config: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if _, err = temporary.WriteString(strings.Join(lines, "\n") + "\n"); err == nil {
		err = temporary.Chmod(info.Mode().Perm())
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(temporaryPath, path); err != nil {
		return fmt.Errorf("replace Raspberry Pi boot config: %w", err)
	}
	return nil
}

func setDisplayProfileBlock(path, profileID string, dsi0 bool) (bool, displayProfileApplyStatus, error) {
	profile, ok := displayprofile.Get(strings.TrimSpace(profileID))
	if !ok {
		return false, displayProfileApplyStatus{}, errors.New("unknown display profile")
	}
	if dsi0 && !profile.SupportsDSI0 {
		return false, displayProfileApplyStatus{}, errors.New("selected display profile does not support DSI0")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return false, displayProfileApplyStatus{}, fmt.Errorf("read Raspberry Pi boot config: %w", err)
	}
	original := strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n")
	stripped := bootconfig.StripBlock(original, displayprofile.BeginMarker, displayprofile.EndMarker)
	stripped, _ = displayprofile.StripLegacy(stripped)
	desired := displayprofile.ConfigLines(profile, dsi0)
	// Reapplying an existing Waveshare 5" profile must not undo a user's
	// independent 180° touch calibration or generate a duplicate overlay.
	if profile.Overlay == "vc4-kms-dsi-7inch" {
		if angle, ok := touchRotationInBootLines(original); ok && angle == 180 {
			if revised, err := setTouchRotationBootLines(desired, 180); err == nil {
				desired = revised
			}
		}
	}
	if profile.ID != "auto" {
		for _, line := range stripped {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "dtoverlay=vc4-kms-dsi-") {
				return false, displayProfileApplyStatus{
					ProfileID: profile.ID, DSI0: dsi0, ConfigPath: path,
				}, errors.New("an external DSI panel overlay is already configured")
			}
		}
	}
	statuses := bootconfig.ComputeStatus(stripped, displayprofile.BeginMarker, displayprofile.EndMarker, desired)
	conflicts := bootconfig.Conflicts(statuses)
	status := displayProfileApplyStatus{
		ProfileID: profile.ID, DSI0: dsi0, ConfigPath: path,
		Lines: statuses, Conflicts: conflicts,
	}
	if len(conflicts) > 0 {
		return false, status, errors.New("display profile conflicts with existing boot configuration")
	}

	lines := stripped
	if profile.ID != "auto" {
		missing := make([]string, 0, len(desired))
		for _, line := range statuses {
			if line.Status == bootconfig.StatusMissing {
				missing = append(missing, line.Expected)
			}
		}
		block := []string{
			displayprofile.BeginMarker,
			displayprofile.ProfileTag + profile.ID,
			displayprofile.DSI0Tag + strconv.FormatBool(dsi0),
		}
		block = append(block, missing...)
		block = append(block, displayprofile.EndMarker)
		lines = append(lines, block...)
	}

	changed := strings.Join(lines, "\n") != strings.Join(original, "\n")
	if changed {
		if err := writeBootConfigAtomic(path, original, lines); err != nil {
			return false, status, err
		}
	}
	finalStatuses := bootconfig.ComputeStatus(lines, displayprofile.BeginMarker, displayprofile.EndMarker, desired)
	status.Lines = finalStatuses
	status.Conflicts = bootconfig.Conflicts(finalStatuses)
	return changed, status, nil
}

func displayOverlayAvailable(overlay string) bool {
	if overlay == "" {
		return true
	}
	for _, dir := range []string{"/boot/firmware/overlays", "/boot/overlays"} {
		if info, err := os.Stat(filepath.Join(dir, overlay+".dtbo")); err == nil && info.Mode().IsRegular() {
			return true
		}
	}
	return false
}

func setDisplayProfileOnHost(profileID string, dsi0 bool) (bool, displayProfileApplyStatus, error) {
	profile, ok := displayprofile.Get(strings.TrimSpace(profileID))
	if !ok {
		return false, displayProfileApplyStatus{}, errors.New("unknown display profile")
	}
	if !displayOverlayAvailable(profile.Overlay) {
		return false, displayProfileApplyStatus{}, errors.New("display profile is not supported by the installed Raspberry Pi kernel")
	}
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return setDisplayProfileBlock(path, profileID, dsi0)
		}
	}
	return false, displayProfileApplyStatus{}, errors.New("Raspberry Pi boot config was not found")
}

func displayConnectorExists(connector string) bool {
	matches, _ := filepath.Glob("/sys/class/drm/card*-" + connector)
	return len(matches) > 0
}

func displayModeSupported(connector, mode string) bool {
	matches, _ := filepath.Glob("/sys/class/drm/card*-" + connector + "/modes")
	for _, path := range matches {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		for _, candidate := range strings.Split(string(raw), "\n") {
			if strings.TrimSpace(candidate) == mode {
				return true
			}
		}
	}
	return false
}

// A selected DSI panel can have no advertised modes when a stale video=...d
// disabled it on the previous reboot. Recover the native mode from the
// explicitly selected, matching panel profile instead of blocking recovery.
func displayModeSupportedOrSelectedPanel(connector, mode string) bool {
	if displayModeSupported(connector, mode) {
		return true
	}
	if !strings.HasPrefix(connector, "DSI-") {
		return false
	}
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		profileID, _, managed := displayprofile.Selection(strings.Split(string(raw), "\n"))
		if !managed {
			return false
		}
		profile, ok := displayprofile.Get(profileID)
		return ok && profile.Connection == "DSI" && strings.ReplaceAll(profile.Resolution, "×", "x") == mode
	}
	return false
}

func applyDietPiDisplay(ctx context.Context, connector, mode string, rotation int, enabled bool) error {
	connector = strings.TrimSpace(connector)
	mode = strings.TrimSpace(mode)
	if !displayConnectorName.MatchString(connector) || !displayConnectorExists(connector) {
		return errors.New("unknown display connector")
	}
	if !displayModeName.MatchString(mode) || !displayModeSupportedOrSelectedPanel(connector, mode) {
		return errors.New("unsupported display mode")
	}
	switch rotation {
	case 0, 90, 180, 270:
	default:
		return errors.New("display rotation must be 0, 90, 180 or 270")
	}
	// The admin panel's main DSI display must never go black because a
	// disable checkbox was accidentally toggled. Use Display Power for off.
	if strings.HasPrefix(connector, "DSI-") && !enabled {
		return errors.New("cannot disable the MuPiBox DSI display here; use Display Power for standby")
	}
	var bootCmdlinePath string
	var priorBootCmdline []byte
	if strings.HasPrefix(connector, "DSI-") && enabled {
		var err error
		bootCmdlinePath, err = raspberryPiCmdlinePath()
		if err != nil {
			return err
		}
		priorBootCmdline, err = os.ReadFile(bootCmdlinePath)
		if err != nil {
			return fmt.Errorf("read boot cmdline before DietPi update: %w", err)
		}
	}
	const dietPiDisplay = "/boot/dietpi/dietpi-display"
	if info, err := os.Stat(dietPiDisplay); err != nil || !info.Mode().IsRegular() {
		return errors.New("dietpi-display is not available")
	}
	args := []string{
		"--display", connector,
		"--mode", mode,
		"--rotation", strconv.Itoa(rotation),
	}
	if enabled {
		args = append(args, "--enable")
	} else {
		args = append(args, "--disable")
	}
	args = append(args, "apply")
	command := exec.CommandContext(ctx, dietPiDisplay, args...)
	command.Env = append(os.Environ(), "G_INTERACTIVE=0")
	output, err := command.CombinedOutput()
	if err != nil {
		// dietpi-display can update cmdline.txt even before failing. Never
		// leave an accidental disable flag that blacks out a working panel.
		if bootCmdlinePath != "" {
			if after, readErr := os.ReadFile(bootCmdlinePath); readErr == nil && string(after) != string(priorBootCmdline) {
				if rollbackErr := writeDisplayCmdlineAtomic(bootCmdlinePath, string(priorBootCmdline)); rollbackErr != nil {
					return fmt.Errorf("dietpi-display: %w; cmdline rollback failed: %v", err, rollbackErr)
				}
			}
		}
		return fmt.Errorf("dietpi-display: %w: %s", err, strings.TrimSpace(string(output)))
	}
	if bootCmdlinePath != "" {
		if err := repairEnabledDSIVideo(bootCmdlinePath, connector, mode, rotation); err != nil {
			return fmt.Errorf("ensure DSI output stays enabled: %w", err)
		}
	}
	return nil
}
