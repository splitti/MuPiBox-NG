package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

type dietPiSoundCardOption struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	AutoDetected   bool   `json:"auto_detected,omitempty"`
	RequiresReboot bool   `json:"requires_reboot"`
}

type dietPiSoundCardStatus struct {
	Current string                  `json:"current"`
	Options []dietPiSoundCardOption `json:"options"`
}

var dietPiMenuPair = regexp.MustCompile(`'([^']+)'[[:space:]]+': ([^']+)'`)

func readShellValue(path, key string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	prefix := key + "="
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), "\"'")
		}
	}
	return ""
}

func dietPiRPiSoundCardOptions(text string, hwModel int) []dietPiSoundCardOption {
	soundCardMenu := strings.Index(text, "elif [[ $G_WHIP_RETURNED_VALUE == 'Sound card' ]]; then")
	if soundCardMenu < 0 {
		return nil
	}
	relativeStart := strings.Index(text[soundCardMenu:], "			# RPi")
	if relativeStart < 0 {
		return nil
	}
	start := soundCardMenu + relativeStart
	relativeEnd := strings.Index(text[start:], "			# Odroid C1/C2 legacy image")
	if relativeEnd < 0 {
		return nil
	}
	end := start + relativeEnd
	out := []dietPiSoundCardOption{}
	seen := map[string]bool{}
	for _, match := range dietPiMenuPair.FindAllStringSubmatch(text[start:end], -1) {
		id, name := match[1], match[2]
		if id == "" || seen[id] {
			continue
		}
		if hwModel == 5 && (id == "rpi-bcm2835-auto" || id == "rpi-bcm2835-3.5mm") {
			continue
		}
		if hwModel != 5 && id == "hifiberry-dac8x" {
			continue
		}
		seen[id] = true
		out = append(out, dietPiSoundCardOption{ID: id, Name: name, RequiresReboot: true})
	}
	return out
}

func dietPiSoundCards() (dietPiSoundCardStatus, error) {
	const configPath = "/boot/dietpi/dietpi-config"
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return dietPiSoundCardStatus{}, fmt.Errorf("read DietPi sound-card list: %w", err)
	}
	hwModel, _ := strconv.Atoi(readShellValue("/boot/dietpi/.hw_model", "G_HW_MODEL"))
	current := readShellValue("/boot/dietpi.txt", "CONFIG_SOUNDCARD")
	if current == "" {
		current = "none"
	}
	options := []dietPiSoundCardOption{{ID: "none", Name: "Audio disabled", RequiresReboot: true}}
	seen := map[string]bool{"none": true}

	if hwModel > 0 && hwModel < 10 {
		for _, option := range dietPiRPiSoundCardOptions(string(raw), hwModel) {
			if seen[option.ID] {
				continue
			}
			seen[option.ID] = true
			options = append(options, option)
		}
	}

	if !seen["usb-dac"] {
		seen["usb-dac"] = true
		options = append(options, dietPiSoundCardOption{ID: "usb-dac", Name: "USB Audio DAC (any)", RequiresReboot: false})
	}

	for card := 0; card <= 9; card++ {
		cardIDRaw, err := os.ReadFile(fmt.Sprintf("/proc/asound/card%d/id", card))
		if err != nil {
			continue
		}
		cardID := strings.TrimSpace(string(cardIDRaw))
		for device := 0; device <= 9; device++ {
			infoPath := fmt.Sprintf("/proc/asound/card%d/pcm%dp/info", card, device)
			infoRaw, err := os.ReadFile(infoPath)
			if err != nil {
				continue
			}
			name := cardID
			for _, line := range strings.Split(string(infoRaw), "\n") {
				if strings.HasPrefix(line, "name:") {
					name += " " + strings.TrimSpace(strings.TrimPrefix(line, "name:"))
					break
				}
			}
			id := fmt.Sprintf("hw:%d,%d", card, device)
			if seen[id] {
				continue
			}
			seen[id] = true
			options = append(options, dietPiSoundCardOption{ID: id, Name: name, AutoDetected: true, RequiresReboot: false})
		}
	}
	if current != "" && !seen[current] {
		options = append(options, dietPiSoundCardOption{ID: current, Name: current, RequiresReboot: !strings.HasPrefix(current, "hw:")})
	}
	sort.SliceStable(options[1:], func(i, j int) bool { return options[1:][i].Name < options[1:][j].Name })
	return dietPiSoundCardStatus{Current: current, Options: options}, nil
}

// dietPiOverlayCards are the sound cards DietPi activates with a device-tree
// overlay of the same name (Soundcard_Main in dietpi-set_hardware).
var dietPiOverlayCards = regexp.MustCompile(`^(hifiberry-|justboom-|allo-|rpi-|iqaudio-|applepi|dionaudio-loco|i-sabre-q2m$|i2c-dac$)`)

// soundCardOverlayMissing reports that a card is selected in dietpi.txt while
// the boot config does not load it. DietPi saves the selection before it
// writes the overlay, so an interrupted run leaves exactly this state, and
// selecting the same card again must repeat the setup. An unreadable boot
// config never counts as missing.
func soundCardOverlayMissing(id, bootConfig string) bool {
	// DietPi drops these suffixes before it writes the overlay.
	id = strings.TrimSuffix(strings.TrimSuffix(id, "-eq"), "-plug")
	if bootConfig == "" || strings.HasPrefix(id, "rpi-bcm2835-") || !dietPiOverlayCards.MatchString(id) {
		return false
	}
	for _, line := range strings.Split(bootConfig, "\n") {
		overlay, ok := strings.CutPrefix(strings.TrimSpace(line), "dtoverlay=")
		if !ok {
			continue
		}
		if name, _, _ := strings.Cut(overlay, ","); strings.TrimSpace(name) == id {
			return false
		}
	}
	return true
}

func readBootConfig() string {
	for _, path := range []string{"/boot/firmware/config.txt", "/boot/config.txt"} {
		if raw, err := os.ReadFile(path); err == nil {
			return string(raw)
		}
	}
	return ""
}

func setDietPiSoundCard(ctx context.Context, id string) (bool, dietPiSoundCardStatus, error) {
	id = strings.TrimSpace(id)
	status, err := dietPiSoundCards()
	if err != nil {
		return false, status, err
	}
	known := false
	for _, option := range status.Options {
		if option.ID == id {
			known = true
			break
		}
	}
	if !known {
		return false, status, errors.New("unknown DietPi sound card")
	}
	if status.Current == id && !soundCardOverlayMissing(id, readBootConfig()) {
		return false, status, nil
	}
	const setter = "/boot/dietpi/func/dietpi-set_hardware"
	if _, err := os.Stat(setter); err != nil {
		return false, status, fmt.Errorf("DietPi sound-card setter unavailable: %w", err)
	}
	// dietpi-set_hardware legitimately writes several /etc and /boot paths
	// (modprobe, asound.conf, boot config). The long-running system agent is
	// intentionally sandboxed with ProtectSystem=strict, so run this narrowly
	// validated DietPi operation in its own transient root unit instead of
	// weakening the agent sandbox for every request.
	if err := runCommand(ctx, "systemd-run", "--quiet", "--wait", "--pipe", "--collect", setter, "soundcard", id); err != nil {
		return false, status, err
	}
	updated, err := dietPiSoundCards()
	return true, updated, err
}

func dietPiSoundCardsJSON() (string, error) {
	status, err := dietPiSoundCards()
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(status)
	return string(raw), err
}
