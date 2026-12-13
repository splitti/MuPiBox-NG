package telemetry

import (
	"mupibox/internal/store"
	"strings"
)

// Only aggregate buckets are transmitted; never device names, addresses or
// arbitrary output IDs.
type soundSetup struct {
	Route     string
	Primary   string
	MuPiHAT   string
	HiFiBerry string
	OnOffSHIM string
}

func groupAudioRoute(target string) string {
	switch {
	case target == "" || target == "local":
		return "local"
	case strings.HasPrefix(target, "bluetooth:"):
		return "bluetooth"
	case strings.HasPrefix(target, "ma:"):
		return "music-assistant"
	default:
		return "unknown"
	}
}

// configuredLocalAudioDevice makes the *persisted* local soundcard authoritative
// even if the user currently plays over Bluetooth or Music Assistant.
// Do not send the original ALSA identifier, which could include personal data.
func configuredLocalAudioDevice(device string, mupihatAudio bool, fallback string) string {
	value := strings.ToLower(strings.TrimSpace(device))
	switch {
	case strings.Contains(value, "max98357a"):
		if mupihatAudio {
			return "mupihat"
		}
		return "i2s-other"
	case strings.Contains(value, "hifiberry"):
		return "hifiberry"
	case strings.Contains(value, "hdmi"):
		return "hdmi"
	case strings.Contains(value, "headphone") || strings.Contains(value, "bcm2835"):
		return "analog"
	case strings.Contains(value, "usb"):
		return "usb"
	default:
		return fallback
	}
}

func configuredAudioCategory(primary, fallback string) string {
	switch primary {
	case "mupihat", "hifiberry", "adafruit", "i2s-other":
		return "i2s"
	case "usb", "hdmi", "analog":
		return primary
	case "none":
		return "unknown"
	default:
		return fallback
	}
}

func dietpiConfiguredSoundCard(raw string) string {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "CONFIG_SOUNDCARD=") {
			return strings.ToLower(strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, "CONFIG_SOUNDCARD=")), "\"'"))
		}
	}
	return ""
}

func activeOverlay(boot, prefix string) bool {
	for _, line := range strings.Split(strings.ToLower(boot), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "dtoverlay="+prefix) {
			return true
		}
	}
	return false
}

// classifyPrimarySoundCard inspects the configured output (DietPi selection
// and active DT overlays), never the union of all available ALSA cards.
func classifyPrimarySoundCard(dietpi, boot string, mupihatAudio bool) string {
	boot = strings.ToLower(boot)
	dietpi = strings.ToLower(dietpi)
	if mupihatAudio || strings.Contains(boot, "# begin mupibox-ng mupihat audio") {
		return "mupihat"
	}
	switch {
	case strings.Contains(dietpi, "hifiberry"):
		return "hifiberry"
	case strings.Contains(dietpi, "usb-dac"):
		return "usb"
	case strings.Contains(dietpi, "hdmi"):
		return "hdmi"
	case strings.Contains(dietpi, "3.5mm"):
		return "analog"
	case strings.Contains(dietpi, "adafruit"):
		return "adafruit"
	case strings.Contains(dietpi, "max98357"):
		return "i2s-other"
	case strings.Contains(dietpi, "i2s") || strings.Contains(dietpi, "dac"):
		return "i2s-other"
	case dietpi == "none":
		return "none"
	}
	if activeOverlay(boot, "hifiberry-") {
		return "hifiberry"
	}
	if strings.Contains(boot, "# begin mupibox-ng adafruit") {
		return "adafruit"
	}
	if activeOverlay(boot, "max98357a") {
		return "i2s-other"
	}
	return "unknown"
}

// hardwareSwitchStates reads the same persistent switches as NG's Hardware UI.
// No GPIO detection or second user declaration is required.
func hardwareSwitchStates(config store.BoxSettings) (shim string, hat string) {
	shim, hat = "no", "no"
	if config.OnOffShim.Enabled {
		shim = "yes"
	}
	if config.MuPiHAT.Enabled {
		hat = "yes"
	}
	return shim, hat
}
func (s *Service) soundSetup() soundSetup {
	out := soundSetup{Route: "unknown", Primary: "unknown", MuPiHAT: "unknown", HiFiBerry: "unknown", OnOffSHIM: "unknown"}
	var config store.BoxSettings
	haveSettings := false
	if s.settings != nil {
		v, ok, err := s.settings.LoadBoxSettings()
		if err == nil && ok {
			config = v
			haveSettings = true
		}
	}
	if haveSettings {
		out.Route = groupAudioRoute(config.Output.TargetID)
		// These two switches are already explicitly configured under
		// Hardware in NG. Report their enabled state without a second prompt.
		out.OnOffSHIM, out.MuPiHAT = hardwareSwitchStates(config)
	}
	dietpi := dietpiConfiguredSoundCard(readText("/boot/dietpi.txt"))
	boot := readText("/boot/firmware/config.txt")
	if boot == "" {
		boot = readText("/boot/config.txt")
	}
	primary := classifyPrimarySoundCard(dietpi, boot, haveSettings && config.MuPiHAT.AudioEnabled)
	if haveSettings {
		primary = configuredLocalAudioDevice(config.Audio.Device, config.MuPiHAT.AudioEnabled, primary)
	}
	// A configured soundcard is a separate dimension. Don't infer the
	// MuPiHAT hardware toggle from a leftover ALSA/device-tree overlay.
	alsa := strings.ToLower(readText("/proc/asound/cards"))
	if primary == "hifiberry" || strings.Contains(alsa, "hifiberry") || activeOverlay(boot, "hifiberry-") {
		out.HiFiBerry = "yes"
	}
	// Selected Bluetooth/MA playback is orthogonal to the configured local
	// soundcard. This field must never depend on the active audio route.
	out.Primary = primary
	return out
}
