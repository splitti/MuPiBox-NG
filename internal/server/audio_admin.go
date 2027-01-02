package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"mupibox/internal/gpio"
	"mupibox/internal/store"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mupibox/internal/connectivity"
)

// audioCard is one playback device as reported by `aplay -l`.
type audioCard struct {
	Card       int    `json:"card"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	Device     int    `json:"device"`
	DeviceName string `json:"device_name"`
}

// audioDevice is one mpv --audio-device candidate.
type audioDevice struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type audioPipeWireSink struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	ALSACard    int    `json:"alsa_card,omitempty"`
	ALSACardID  string `json:"alsa_card_id,omitempty"`
}

type audioPipeWireDevice struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Profile     string `json:"profile,omitempty"`
}

type audioStatus struct {
	EqualizerActive          bool                           `json:"equalizer_active"`
	AplayInstalled           bool                           `json:"aplay_installed"`
	MPVInstalled             bool                           `json:"mpv_installed"`
	Cards                    []audioCard                    `json:"cards"`
	MPVDevices               []audioDevice                  `json:"mpv_devices"`
	HeadphoneDetector        gpio.DetectorStatus            `json:"headphone_detector"`
	HeadphoneCandidates      []audioPipeWireSink            `json:"headphone_candidates,omitempty"`
	PipeWireSinks            []audioPipeWireSink            `json:"pipewire_sinks,omitempty"`
	PipeWireDevices          []audioPipeWireDevice          `json:"pipewire_devices,omitempty"`
	AudioRecoveryAttempts    int                            `json:"audio_recovery_attempts"`
	AudioRecoveryLimit       int                            `json:"audio_recovery_limit"`
	ConfiguredDevice         string                         `json:"configured_device"`
	RecommendedDevice        string                         `json:"recommended_device,omitempty"`
	SystemSoundCard          string                         `json:"system_sound_card,omitempty"`
	SoundCards               []connectivity.SoundCardOption `json:"sound_cards,omitempty"`
	AdafruitStereoConfigured bool                           `json:"adafruit_stereo_configured"`
	AdafruitStereoDetected   bool                           `json:"adafruit_stereo_detected"`
	MuPiHATEnabled           bool                           `json:"mupihat_enabled"`
	MuPiHATOverlayConfigured bool                           `json:"mupihat_overlay_configured"`
	MuPiHATDetected          bool                           `json:"mupihat_detected"`
	RebootRequired           bool                           `json:"reboot_required"`
	OnboardAudioOff          bool                           `json:"onboard_audio_off"`
	CollectedAt              time.Time                      `json:"collected_at"`
}

const muPiHATSoundCardID = "mupihat-max98357a"
const adafruitStereoSoundCardID = "adafruit-stereo-max98357a"

var aplayCardLine = regexp.MustCompile(`^card (\d+): (\S+) \[([^\]]*)\], device (\d+): (.+?) \[([^\]]*)\]$`)
var audioProfileToken = regexp.MustCompile(`[a-z0-9]+`)

func parseAplayList(raw string) []audioCard {
	out := []audioCard{}
	for _, line := range strings.Split(raw, "\n") {
		match := aplayCardLine.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		card, _ := strconv.Atoi(match[1])
		device, _ := strconv.Atoi(match[4])
		out = append(out, audioCard{Card: card, ID: match[2], Name: match[3], Device: device, DeviceName: match[6]})
	}
	return out
}

// Greedy .* (not [^)]*) is deliberate: real mpv output nests parens in the
// name itself, e.g. "'alsa' (Default (alsa))" -- matching to the *last*
// ')' on the line is what actually captures the full name.
var mpvDeviceLine = regexp.MustCompile(`^\s*'([^']+)'\s*\((.*)\)\s*$`)

func parseMPVAudioDevices(raw string) []audioDevice {
	out := []audioDevice{}
	for _, line := range strings.Split(raw, "\n") {
		match := mpvDeviceLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		out = append(out, audioDevice{ID: match[1], Name: match[2]})
	}
	return out
}

func pipeWireEqualizerActive(raw string) bool {
	var objects []struct {
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if json.Unmarshal([]byte(raw), &objects) != nil {
		return false
	}
	for _, object := range objects {
		props := object.Info.Props
		if props["node.name"] == "mupibox_audio_bus_output" && props["node.description"] == "MuPiBox EQ Output" {
			return true
		}
	}
	return false
}

// equalizerCaptureNodeID only returns the input node belonging to the MuPiBox
// filter-chain. A plain pw-loopback has the same bus name but never the EQ
// output description, so unrelated playback nodes cannot be modified.
func equalizerCaptureNodeID(raw string) (int, error) {
	var objects []struct {
		ID   int `json:"id"`
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal([]byte(raw), &objects); err != nil {
		return 0, fmt.Errorf("invalid PipeWire graph: %w", err)
	}
	var capture int
	foundOutput := false
	for _, object := range objects {
		props := object.Info.Props
		if props["node.name"] == "mupibox_audio_bus_output" && props["node.description"] == "MuPiBox EQ Output" {
			foundOutput = true
		}
		if props["node.name"] == "mupibox_audio_bus" && props["node.description"] == "MuPiBox Audio Bus" {
			capture = object.ID
		}
	}
	if !foundOutput || capture <= 0 {
		return 0, errors.New("MuPiBox equalizer filter is not running")
	}
	return capture, nil
}

func validateEqualizerProfile(profile store.EqualizerProfile) error {
	if math.IsNaN(profile.Preamp) || math.IsInf(profile.Preamp, 0) || profile.Preamp < -18 || profile.Preamp > 6 {
		return errors.New("preamp outside -18..6 dB")
	}
	for _, gain := range profile.Bands {
		if math.IsNaN(gain) || math.IsInf(gain, 0) || gain < -12 || gain > 12 {
			return errors.New("band outside -12..12 dB")
		}
	}
	return nil
}

func equalizerProps(profile store.EqualizerProfile) string {
	var b strings.Builder
	b.WriteString("{ params = [ ")
	fmt.Fprintf(&b, `"preamp:Mult" %g `, math.Pow(10, equalizerEffectivePreamp(profile)/20))
	for i, gain := range profile.Bands {
		fmt.Fprintf(&b, `"band%d:Gain" %g `, i+1, gain)
	}
	b.WriteString("] }")
	return b.String()
}

// applyEqualizerLive changes all DSP controls together without recreating any
// PipeWire nodes. This leaves active streams and playback positions intact.
func applyEqualizerLive(ctx context.Context, profile store.EqualizerProfile) error {
	if err := validateEqualizerProfile(profile); err != nil {
		return err
	}
	dump, err := exec.CommandContext(ctx, "pw-dump").Output()
	if err != nil {
		return fmt.Errorf("read PipeWire graph: %w", err)
	}
	id, err := equalizerCaptureNodeID(string(dump))
	if err != nil {
		return err
	}
	output, err := exec.CommandContext(ctx, "pw-cli", "set-param", strconv.Itoa(id), "Props", equalizerProps(profile)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("change PipeWire EQ controls: %v: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

// parsePipeWireDevices distinguishes a discovered ALSA/PipeWire card from the
// playable Audio/Sink node that WirePlumber must create for it.
func parsePipeWireDevices(raw string) []audioPipeWireDevice {
	var objects []struct {
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal([]byte(raw), &objects); err != nil {
		return []audioPipeWireDevice{}
	}
	out := []audioPipeWireDevice{}
	for _, object := range objects {
		props := object.Info.Props
		if props["media.class"] != "Audio/Device" {
			continue
		}
		name, _ := props["device.name"].(string)
		description, _ := props["device.description"].(string)
		profile, _ := props["device.profile.name"].(string)
		if name != "" {
			out = append(out, audioPipeWireDevice{Name: name, Description: description, Profile: profile})
		}
	}
	return out
}

func readAudioRecoveryAttempts(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	attempts, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || attempts < 0 {
		return 0
	}
	return attempts
}

func parsePipeWireSinks(raw string) []audioPipeWireSink {
	var objects []struct {
		Info struct {
			Props map[string]any `json:"props"`
		} `json:"info"`
	}
	if err := json.Unmarshal([]byte(raw), &objects); err != nil {
		return []audioPipeWireSink{}
	}
	out := []audioPipeWireSink{}
	for _, object := range objects {
		props := object.Info.Props
		if fmt.Sprint(props["media.class"]) != "Audio/Sink" {
			continue
		}
		name := strings.TrimSpace(fmt.Sprint(props["node.name"]))
		if name == "" || name == "<nil>" || name == "mupibox_audio_bus" {
			continue
		}
		card := -1
		switch value := props["alsa.card"].(type) {
		case float64:
			card = int(value)
		case string:
			if parsed, err := strconv.Atoi(value); err == nil {
				card = parsed
			}
		}
		cardID := strings.TrimSpace(fmt.Sprint(props["alsa.card_name"]))
		if cardID == "" || cardID == "<nil>" {
			cardID = strings.TrimSpace(fmt.Sprint(props["api.alsa.card.name"]))
		}
		description := strings.TrimSpace(fmt.Sprint(props["node.description"]))
		if description == "<nil>" {
			description = ""
		}
		out = append(out, audioPipeWireSink{Name: name, Description: description, ALSACard: card, ALSACardID: cardID})
	}
	return out
}

// mupihatOverlayConfigured reports whether the managed MuPiHAT audio block
// (see cmd/mupibox-system-agent's setMuPiHATAudioBlock) is currently present
// in the Raspberry Pi boot config -- read-only, no root required.
func mupihatOverlayConfigured() bool {
	content := readFirst("/boot/firmware/config.txt", "/boot/config.txt")
	return strings.Contains(content, "BEGIN MUPIBOX-NG MUPIHAT AUDIO")
}

// The Adafruit stereo overlay is tracked independently of MuPiHAT, even
// though the resulting Linux ALSA codec ID is likewise MAX98357A.
func adafruitStereoOverlayConfigured() bool {
	content := readFirst("/boot/firmware/config.txt", "/boot/config.txt")
	return strings.Contains(content, "BEGIN MUPIBOX-NG ADAFRUIT STEREO AUDIO")
}

// muPiHATShouldClaimAudio reports whether enabling MuPiHAT may switch the
// output to its MAX98357A: only when DietPi has no card or the Pi's onboard
// audio selected and the player device is unset or onboard as well.
func muPiHATShouldClaimAudio(dietPiCurrent, playerDevice string) bool {
	current := strings.TrimSpace(dietPiCurrent)
	if current != "" && current != "none" && !strings.HasPrefix(current, "rpi-bcm2835-") {
		return false
	}
	device := strings.ToLower(strings.TrimSpace(playerDevice))
	if device == "" || device == "auto" {
		return true
	}
	for _, onboard := range []string{"card=headphones", "card=vc4hdmi", "bcm2835", "max98357a"} {
		if strings.Contains(device, onboard) {
			return true
		}
	}
	return false
}

func mupihatCardDetected(cards []audioCard) bool {
	for _, card := range cards {
		if strings.Contains(strings.ToLower(card.ID), "max98357a") {
			return true
		}
	}
	return false
}

// recommendedAudioDevice prefers a "dmix" playback device for a detected
// MuPiHAT (MAX98357A) card over the default "plughw" one: plughw is
// exclusive, so a second mpv process (TTS/announcements) cannot open it
// while the main player still holds it, even paused -- observed for real
// on Pi 4/MuPiHAT V3.1 hardware. dmix allows both to play concurrently.
// plughw stays selectable directly, it just isn't the suggested default.
func recommendedAudioDevice(cards []audioCard, devices []audioDevice) string {
	for _, card := range cards {
		if !strings.Contains(strings.ToLower(card.ID), "max98357a") {
			continue
		}
		want := "alsa/dmix:CARD=" + card.ID + ",DEV=" + strconv.Itoa(card.Device)
		for _, device := range devices {
			if device.ID == want {
				return want
			}
		}
	}
	return ""
}

// onboardJackDisabled reports that this Raspberry Pi has a 3.5 mm jack which
// the boot config switches off. DietPi does that whenever another sound card is
// selected, so the jack is missing as a second output without any error.
func onboardJackDisabled(model, bootConfig string, cards []audioCard) bool {
	hasJack := false
	for _, prefix := range []string{"Raspberry Pi 2 Model B", "Raspberry Pi 3 Model ", "Raspberry Pi 4 Model B"} {
		hasJack = hasJack || strings.HasPrefix(model, prefix)
	}
	if !hasJack {
		return false
	}
	for _, card := range cards {
		if strings.Contains(strings.ToLower(card.ID+" "+card.Name), "headphones") {
			return false
		}
	}
	state := ""
	for _, line := range strings.Split(bootConfig, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "dtparam=audio="); ok {
			state = strings.TrimSpace(value)
		}
	}
	return state == "off"
}

func collectAudioStatus(ctx context.Context, configuredDevice string) audioStatus {
	_, aplayErr := exec.LookPath("aplay")
	_, mpvErr := exec.LookPath("mpv")
	cards := parseAplayList(commandText(ctx, "aplay", "-l"))
	devices := parseMPVAudioDevices(commandText(ctx, "mpv", "--audio-device=help"))
	pipeWireDump := commandText(ctx, "pw-dump")
	sinks := parsePipeWireSinks(pipeWireDump)
	overlay := mupihatOverlayConfigured()
	adafruit := adafruitStereoOverlayConfigured()
	detected := mupihatCardDetected(cards)
	return audioStatus{
		AplayInstalled: aplayErr == nil, MPVInstalled: mpvErr == nil,
		Cards: cards, MPVDevices: devices, PipeWireSinks: sinks, PipeWireDevices: parsePipeWireDevices(pipeWireDump),
		AudioRecoveryAttempts: readAudioRecoveryAttempts("/run/mupibox-pipewire/wireplumber-audio-retries"),
		AudioRecoveryLimit:    2, ConfiguredDevice: configuredDevice, EqualizerActive: pipeWireEqualizerActive(pipeWireDump),
		RecommendedDevice:        recommendedAudioDevice(cards, devices),
		MuPiHATOverlayConfigured: overlay, MuPiHATDetected: detected && overlay,
		AdafruitStereoConfigured: adafruit, AdafruitStereoDetected: detected && adafruit,
		RebootRequired: (overlay || adafruit) && !detected,
		OnboardAudioOff: onboardJackDisabled(readFirst("/proc/device-tree/model", "/sys/firmware/devicetree/base/model"),
			readFirst("/boot/firmware/config.txt", "/boot/config.txt"), cards),
		CollectedAt: time.Now().UTC(),
	}
}

func audioStatusWithDietPi(a *API, ctx context.Context, settingsDevice string, mupihatEnabled bool, mupihatAudioEnabled bool) audioStatus {
	status := collectAudioStatus(ctx, settingsDevice)
	status.MuPiHATEnabled = mupihatEnabled
	if a != nil && a.Connectivity != nil {
		if dietPi, soundErr := a.Connectivity.DietPiSoundCards(ctx); soundErr == nil {
			status.SystemSoundCard = dietPi.Current
			status.SoundCards = append(status.SoundCards, dietPi.Options...)
		}
	}
	// The standalone Adafruit card is a supported selection even before
	// the first reboot (when it cannot yet appear in aplay -l).
	if a != nil && a.Connectivity != nil {
		status.SoundCards = append(status.SoundCards, connectivity.SoundCardOption{
			ID: adafruitStereoSoundCardID, Name: "Adafruit I²S 3W Stereo Speaker Bonnet (MAX98357A)",
			RequiresReboot: true,
		})
	}
	if status.AdafruitStereoConfigured {
		status.SystemSoundCard = adafruitStereoSoundCardID
	}
	if mupihatEnabled {
		status.SoundCards = append([]connectivity.SoundCardOption{{
			ID: muPiHATSoundCardID, Name: "MuPiHAT (MAX98357A)", RequiresReboot: true,
		}}, status.SoundCards...)
	}
	if mupihatAudioEnabled || status.MuPiHATOverlayConfigured {
		status.SystemSoundCard = muPiHATSoundCardID
	}
	return status
}

func audioMPVDeviceKnown(devices []audioDevice, id string) bool {
	for _, device := range devices {
		if device.ID == id {
			return true
		}
	}
	return false
}

func audioPipeWireDeviceForCard(sinks []audioPipeWireSink, cardNumber int, cardID string) string {
	for _, sink := range sinks {
		if sink.ALSACard == cardNumber {
			return "pipewire/" + sink.Name
		}
	}
	cardID = strings.ToLower(strings.TrimSpace(cardID))
	if cardID != "" {
		for _, sink := range sinks {
			if strings.Contains(strings.ToLower(sink.ALSACardID+" "+sink.Description+" "+sink.Name), cardID) {
				return "pipewire/" + sink.Name
			}
		}
	}
	return ""
}

func audioDeviceForCard(cards []audioCard, devices []audioDevice, sinks []audioPipeWireSink, cardNumber, deviceNumber int) string {
	for _, card := range cards {
		if card.Card != cardNumber || card.Device != deviceNumber {
			continue
		}
		if pipewire := audioPipeWireDeviceForCard(sinks, card.Card, card.ID); pipewire != "" {
			return pipewire
		}
		candidates := []string{
			"alsa/dmix:CARD=" + card.ID + ",DEV=" + strconv.Itoa(card.Device),
			"alsa/plughw:CARD=" + card.ID + ",DEV=" + strconv.Itoa(card.Device),
			"alsa/sysdefault:CARD=" + card.ID,
			"alsa/hw:CARD=" + card.ID + ",DEV=" + strconv.Itoa(card.Device),
		}
		for _, candidate := range candidates {
			if audioMPVDeviceKnown(devices, candidate) {
				return candidate
			}
		}
	}
	return ""
}

func audioDeviceForCardHint(cards []audioCard, devices []audioDevice, sinks []audioPipeWireSink, hint string) string {
	hint = strings.ToLower(strings.TrimSpace(hint))
	if hint == "" {
		return ""
	}
	for _, card := range cards {
		haystack := strings.ToLower(strings.Join([]string{card.ID, card.Name, card.DeviceName}, " "))
		if !strings.Contains(haystack, hint) {
			continue
		}
		if device := audioDeviceForCard(cards, devices, sinks, card.Card, card.Device); device != "" {
			return device
		}
	}
	return ""
}

func audioDeviceForProfile(cards []audioCard, devices []audioDevice, sinks []audioPipeWireSink, id, name string) string {
	combined := strings.ToLower(id + " " + name)
	tokens := audioProfileToken.FindAllString(combined, -1)
	ignore := map[string]bool{
		"rpi": true, "bcm2835": true, "audio": true, "sound": true, "card": true,
		"onboard": true, "default": true, "auto": true, "device": true,
	}
	bestScore := 0
	bestDevice := ""
	for _, card := range cards {
		haystack := strings.ToLower(strings.Join([]string{card.ID, card.Name, card.DeviceName}, " "))
		score := 0
		for _, token := range tokens {
			if len(token) < 4 || ignore[token] {
				continue
			}
			if strings.Contains(haystack, token) {
				score++
			}
		}
		if score > bestScore {
			if device := audioDeviceForCard(cards, devices, sinks, card.Card, card.Device); device != "" {
				bestScore, bestDevice = score, device
			}
		}
	}
	return bestDevice
}

func audioTestDevice(status audioStatus, soundCardID, explicitDevice string) (string, error) {
	explicitDevice = strings.TrimSpace(explicitDevice)
	if explicitDevice != "" {
		if !audioMPVDeviceKnown(status.MPVDevices, explicitDevice) {
			return "", fmt.Errorf("audio test device %q is not currently available", explicitDevice)
		}
		return explicitDevice, nil
	}

	soundCardID = strings.TrimSpace(soundCardID)
	if soundCardID == "" {
		soundCardID = strings.TrimSpace(status.SystemSoundCard)
	}
	if soundCardID == "" || soundCardID == "none" {
		return "", errors.New("select an active audio output before testing")
	}

	if soundCardID == adafruitStereoSoundCardID {
		if !status.AdafruitStereoDetected {
			return "", errors.New("Adafruit stereo audio is not active yet; apply the selection and reboot before testing")
		}
		if device := audioDeviceForCardHint(status.Cards, status.MPVDevices, status.PipeWireSinks, "max98357a"); device != "" {
			return device, nil
		}
	}
	if soundCardID == muPiHATSoundCardID {
		if !status.MuPiHATDetected {
			return "", errors.New("MuPiHAT audio is not active yet; apply the selection and reboot before testing")
		}
		if device := audioDeviceForCardHint(status.Cards, status.MPVDevices, status.PipeWireSinks, "max98357a"); device != "" {
			return device, nil
		}
		if status.RecommendedDevice != "" && audioMPVDeviceKnown(status.MPVDevices, status.RecommendedDevice) {
			return status.RecommendedDevice, nil
		}
	}

	if strings.HasPrefix(soundCardID, "hw:") {
		parts := strings.Split(strings.TrimPrefix(soundCardID, "hw:"), ",")
		if len(parts) == 2 {
			cardNumber, cardErr := strconv.Atoi(parts[0])
			deviceNumber, deviceErr := strconv.Atoi(parts[1])
			if cardErr == nil && deviceErr == nil {
				if device := audioDeviceForCard(status.Cards, status.MPVDevices, status.PipeWireSinks, cardNumber, deviceNumber); device != "" {
					return device, nil
				}
			}
		}
	}

	if soundCardID == status.SystemSoundCard {
		if configured := strings.TrimSpace(status.ConfiguredDevice); configured != "" && audioMPVDeviceKnown(status.MPVDevices, configured) {
			return configured, nil
		}
		hint := ""
		switch {
		case strings.Contains(soundCardID, "3.5mm"):
			hint = "headphones"
		case strings.Contains(soundCardID, "hdmi"):
			hint = "hdmi"
		case soundCardID == "usb-dac":
			hint = "usb"
		}
		if hint != "" {
			if device := audioDeviceForCardHint(status.Cards, status.MPVDevices, status.PipeWireSinks, hint); device != "" {
				return device, nil
			}
		}
		profileName := ""
		for _, option := range status.SoundCards {
			if option.ID == soundCardID {
				profileName = option.Name
				break
			}
		}
		if device := audioDeviceForProfile(status.Cards, status.MPVDevices, status.PipeWireSinks, soundCardID, profileName); device != "" {
			return device, nil
		}
	}

	for _, option := range status.SoundCards {
		if option.ID != soundCardID {
			continue
		}
		if option.RequiresReboot || soundCardID != status.SystemSoundCard {
			step := ""
			if option.RequiresReboot {
				step = " and reboot"
			}
			return "", fmt.Errorf("%s is not active yet; apply the selection%s before testing", option.Name, step)
		}
	}
	return "", fmt.Errorf("no playable device was found for %q", soundCardID)
}

func audioTestAsset() (systemSoundAsset, error) {
	for _, id := range []string{"startup_soft_retro", "classic_startup"} {
		if asset, err := resolveSystemSound(id); err == nil {
			return asset, nil
		}
	}
	for _, asset := range systemSoundCatalog() {
		if !asset.Custom {
			return asset, nil
		}
	}
	return systemSoundAsset{}, errors.New("no bundled test sound is installed")
}

// equalizerTargets omits the pair: both headphones play with the equalizer of
// the first one, because there is one filter for the whole bus.
func (a *API) equalizerTargets(ctx context.Context) ([]outputTarget, error) {
	targets, err := a.outputTargets(ctx)
	return slices.DeleteFunc(targets, func(target outputTarget) bool { return target.ID == bluetoothPairTargetID }), err
}

func (a *API) registerAudioRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/audio/equalizer", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		targets, err := a.equalizerTargets(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		profiles := settings.Audio.EqualizerProfiles
		if profiles == nil {
			profiles = map[string]store.EqualizerProfile{}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"targets": targets, "profiles": profiles, "selected": settings.Output.TargetID, "dsp_active": pipeWireEqualizerActive(commandText(ctx, "pw-dump")), "effective_preamp": equalizerEffectivePreamp(settings.Audio.EqualizerProfiles[settings.Output.TargetID])})
	})
	// A non-persistent live preview: only the currently selected and already
	// enabled local/BT filter may be adjusted.
	mux.HandleFunc("POST /api/admin/audio/equalizer/preview", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			TargetID string                 `json:"target_id"`
			Profile  store.EqualizerProfile `json:"profile"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		if input.TargetID != settings.Output.TargetID || strings.HasPrefix(input.TargetID, "ma:") ||
			!input.Profile.Enabled || !settings.Audio.EqualizerProfiles[input.TargetID].Enabled {
			problem(w, http.StatusConflict, errors.New("live preview requires the active, enabled local or Bluetooth equalizer"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		if err := applyEqualizerLive(ctx, input.Profile); err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"applied": true, "effective_preamp": equalizerEffectivePreamp(input.Profile)})
	})
	mux.HandleFunc("PUT /api/admin/audio/equalizer", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			TargetID string                 `json:"target_id"`
			Profile  store.EqualizerProfile `json:"profile"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		targets, err := a.equalizerTargets(ctx)
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		found := false
		for _, target := range targets {
			if target.ID == input.TargetID {
				found = true
				break
			}
		}
		if !found {
			problem(w, http.StatusBadRequest, errors.New("unknown output target"))
			return
		}
		if math.IsNaN(input.Profile.Preamp) || math.IsInf(input.Profile.Preamp, 0) || input.Profile.Preamp < -18 || input.Profile.Preamp > 6 {
			problem(w, http.StatusBadRequest, errors.New("preamp outside -18..6 dB"))
			return
		}
		for _, gain := range input.Profile.Bands {
			if math.IsNaN(gain) || math.IsInf(gain, 0) || gain < -12 || gain > 12 {
				problem(w, http.StatusBadRequest, errors.New("band outside -12..12 dB"))
				return
			}
		}
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		if settings.Audio.EqualizerProfiles == nil {
			settings.Audio.EqualizerProfiles = make(map[string]store.EqualizerProfile)
		}
		settings.Audio.EqualizerProfiles[input.TargetID] = input.Profile
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		localDSP := (input.TargetID == "local" || input.TargetID == "local-headphones") || strings.HasPrefix(input.TargetID, "bluetooth:")
		refreshed := false
		if localDSP && input.TargetID == settings.Output.TargetID {
			// An already-running DSP graph accepts all control values live.
			// Enabling/disabling still requires a graph rebuild.
			applied := false
			if input.Profile.Enabled {
				liveCtx, liveCancel := context.WithTimeout(context.Background(), 5*time.Second)
				applied = applyEqualizerLive(liveCtx, input.Profile) == nil
				liveCancel()
			}
			if !applied && a.Connectivity != nil {
				restartCtx, restartCancel := context.WithTimeout(context.Background(), 20*time.Second)
				if err := a.Connectivity.RestartAudioBus(restartCtx); err != nil {
					log.Printf("equalizer: saved profile, deferred audio bus refresh: %v", err)
				} else {
					refreshed = true
				}
				restartCancel()
			}
		}
		statusCtx, statusCancel := context.WithTimeout(context.Background(), 4*time.Second)
		dspActive := pipeWireEqualizerActive(commandText(statusCtx, "pw-dump"))
		statusCancel()
		jsonResponse(w, http.StatusOK, map[string]any{"saved": true, "target_id": input.TargetID, "dsp_supported": localDSP, "refresh_requested": refreshed, "dsp_active": dspActive, "effective_preamp": equalizerEffectivePreamp(input.Profile)})
	})

	mux.HandleFunc("PUT /api/admin/audio/knisterschutz", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			Mode             string `json:"mode"`
			DisableOnBattery bool   `json:"disable_on_battery"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Mode != "off" && input.Mode != "auto" && input.Mode != "always" {
			problem(w, http.StatusBadRequest, errors.New("mode must be off, auto or always"))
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
		settings.Audio.KnisterschutzMode = input.Mode
		settings.Audio.KnisterschutzAllowBattery = !input.DisableOnBattery
		if err := a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"mode":               settings.Audio.KnisterschutzMode,
			"disable_on_battery": !settings.Audio.KnisterschutzAllowBattery,
			"saved":              true,
		})
	})

	mux.HandleFunc("GET /api/admin/audio/status", func(w http.ResponseWriter, r *http.Request) {
		settings, err := a.currentSettings()
		if err != nil {
			problem(w, http.StatusInternalServerError, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		defer cancel()
		status := audioStatusWithDietPi(a, ctx, settings.Audio.Device, settings.MuPiHAT.Enabled, settings.MuPiHAT.AudioEnabled)
		status.HeadphoneDetector = a.headphoneDetectorStatus()
		status.HeadphoneCandidates = secondaryAudioCandidates(settings, status.PipeWireSinks)
		jsonResponse(w, http.StatusOK, status)
	})

	mux.HandleFunc("POST /api/admin/audio/test", func(w http.ResponseWriter, r *http.Request) {
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			SoundCardID string `json:"sound_card_id"`
			Device      string `json:"device"`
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
		ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
		status := audioStatusWithDietPi(a, ctx, settings.Audio.Device, settings.MuPiHAT.Enabled, settings.MuPiHAT.AudioEnabled)
		cancel()
		device, err := audioTestDevice(status, input.SoundCardID, input.Device)
		if err != nil {
			problem(w, http.StatusConflict, err)
			return
		}
		asset, err := audioTestAsset()
		if err != nil {
			problem(w, http.StatusServiceUnavailable, err)
			return
		}
		volume := a.currentBoxVolume()
		if volume <= 0 {
			volume = settings.Audio.StartupVolume
		}
		if volume <= 0 {
			volume = 30
		}
		if settings.Audio.MaxVolume > 0 && volume > settings.Audio.MaxVolume {
			volume = settings.Audio.MaxVolume
		}
		if volume > 50 {
			volume = 50
		}
		playCtx, playCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := a.systemSoundPlayer().startOnDevice(playCtx, asset, volume, false, device); err != nil {
			playCancel()
			problem(w, http.StatusBadGateway, err)
			return
		}
		go func() {
			<-playCtx.Done()
			playCancel()
		}()
		jsonResponse(w, http.StatusAccepted, map[string]any{"playing": true, "device": device, "sound_card_id": strings.TrimSpace(input.SoundCardID), "sound": asset.ID})
	})

	mux.HandleFunc("PUT /api/admin/audio/soundcard", func(w http.ResponseWriter, r *http.Request) {
		a.cppPolicyMu.Lock()
		defer a.cppPolicyMu.Unlock()
		if a.cppLabSelected() {
			problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before changing audio hardware"))
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("audio hardware management unavailable"))
			return
		}
		var input struct {
			ID string `json:"id"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		id := strings.TrimSpace(input.ID)
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 125*time.Second)
		defer cancel()
		rebootRequired := false

		// Avoid changing any other hardware configuration for an invalid ID.
		if id != muPiHATSoundCardID && id != adafruitStereoSoundCardID {
			known := false
			if cards, cardErr := a.Connectivity.DietPiSoundCards(ctx); cardErr == nil {
				for _, card := range cards.Options {
					if card.ID == id {
						known = true
						break
					}
				}
			} else {
				problem(w, http.StatusBadGateway, cardErr)
				return
			}
			if !known {
				problem(w, http.StatusBadRequest, errors.New("unknown sound card"))
				return
			}
		}
		if id == muPiHATSoundCardID && !settings.MuPiHAT.Enabled {
			problem(w, http.StatusBadRequest, errors.New("enable MuPiHAT before selecting MuPiHAT audio"))
			return
		}
		// Moving away from the Adafruit device removes ONLY its own managed
		// overlay, never the MuPiHAT block or unrelated DietPi audio config.
		if id != adafruitStereoSoundCardID && adafruitStereoOverlayConfigured() {
			changed, _, disableErr := a.Connectivity.SetAdafruitStereoAudio(ctx, false)
			if disableErr != nil {
				problem(w, http.StatusBadGateway, disableErr)
				return
			}
			rebootRequired = rebootRequired || changed
		}
		if id == adafruitStereoSoundCardID {
			if settings.MuPiHAT.AudioEnabled || mupihatOverlayConfigured() {
				problem(w, http.StatusConflict, errors.New("MuPiHAT audio is already configured; disable MuPiHAT audio before selecting Adafruit stereo"))
				return
			}
			if cards, cardErr := a.Connectivity.DietPiSoundCards(ctx); cardErr == nil {
				current := strings.TrimSpace(cards.Current)
				if current != "" && current != "none" && !strings.HasPrefix(current, "rpi-bcm2835-") {
					_, changed, setErr := a.Connectivity.SetDietPiSoundCard(ctx, "rpi-bcm2835-hdmi")
					if setErr != nil {
						problem(w, http.StatusBadGateway, setErr)
						return
					}
					rebootRequired = rebootRequired || changed
				}
			}
			audioChanged, rateChanged, setErr := a.Connectivity.SetAdafruitStereoAudio(ctx, true)
			if setErr != nil {
				problem(w, http.StatusBadGateway, setErr)
				return
			}
			settings.MuPiHAT.AudioEnabled = false
			settings.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
			rebootRequired = rebootRequired || audioChanged
			if rateChanged {
				restartCtx, restartCancel := context.WithTimeout(context.Background(), 8*time.Second)
				if restartErr := a.Connectivity.RestartSpotifyService(restartCtx); restartErr != nil {
					log.Printf("Spotify service restart after Adafruit ALSA rate change failed: %v", restartErr)
				}
				restartCancel()
			}
		} else if id == muPiHATSoundCardID {
			// Do not use DietPi's "none" as an intermediate state: DietPi
			// intentionally uninstalls alsa-utils for that choice. If a
			// non-onboard DietPi card was configured, reset its overlays via
			// the Pi HDMI profile first, then add the MuPiHAT MAX98357A block.
			dietPiChanged := false
			if dietPiStatus, statusErr := a.Connectivity.DietPiSoundCards(ctx); statusErr == nil {
				current := strings.TrimSpace(dietPiStatus.Current)
				if current != "" && current != "none" && !strings.HasPrefix(current, "rpi-bcm2835-") {
					_, changed, setErr := a.Connectivity.SetDietPiSoundCard(ctx, "rpi-bcm2835-hdmi")
					if setErr != nil {
						problem(w, http.StatusBadGateway, setErr)
						return
					}
					dietPiChanged = changed
				}
			}
			audioChanged, asoundChanged, setErr := a.Connectivity.SetMuPiHATAudio(ctx, true)
			if setErr != nil {
				problem(w, http.StatusBadGateway, setErr)
				return
			}
			settings.MuPiHAT.AudioEnabled = true
			settings.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
			rebootRequired = dietPiChanged || audioChanged
			if asoundChanged {
				restartCtx, restartCancel := context.WithTimeout(context.Background(), 8*time.Second)
				if restartErr := a.Connectivity.RestartSpotifyService(restartCtx); restartErr != nil {
					log.Printf("spotify service restart after ALSA dmix-rate fix failed, continuing: %v", restartErr)
				}
				restartCancel()
			}
		} else {
			audioChanged, _, setErr := a.Connectivity.SetMuPiHATAudio(ctx, false)
			if setErr != nil {
				problem(w, http.StatusBadGateway, setErr)
				return
			}
			dietPiStatus, dietPiChanged, setErr := a.Connectivity.SetDietPiSoundCard(ctx, id)
			if setErr != nil {
				problem(w, http.StatusBadGateway, setErr)
				return
			}
			requiresDietPiReboot := false
			for _, option := range dietPiStatus.Options {
				if option.ID == id {
					requiresDietPiReboot = option.RequiresReboot
					break
				}
			}
			settings.MuPiHAT.AudioEnabled = false
			settings.Audio.Device = ""
			rebootRequired = audioChanged || (dietPiChanged && requiresDietPiReboot)
		}
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{
			"id": id, "reboot_required": rebootRequired, "audio": settings.Audio,
		})
	})

	mux.HandleFunc("PUT /api/admin/audio/device", func(w http.ResponseWriter, r *http.Request) {
		a.cppPolicyMu.Lock()
		defer a.cppPolicyMu.Unlock()
		if a.cppLabSelected() {
			problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before changing audio hardware"))
			return
		}
		if a.Store == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("persistent store unavailable"))
			return
		}
		var input struct {
			Device string `json:"device"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		device := strings.TrimSpace(input.Device)
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		if device != "" && device != strings.TrimSpace(settings.Audio.Device) {
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			detected := collectAudioStatus(ctx, "")
			cancel()
			// Only enforce the allow-list when detection actually found
			// something: an empty result usually means mpv/aplay are
			// missing or unreachable right now, and rejecting a value the
			// admin knows is correct just because detection failed would
			// lock them out of fixing the configuration. Re-saving the
			// already configured device is also always allowed: this is
			// important immediately after selecting MuPiHAT audio, because
			// the MAX98357A only appears in mpv after the required reboot.
			if len(detected.MPVDevices) > 0 {
				known := false
				for _, candidate := range detected.MPVDevices {
					if candidate.ID == device {
						known = true
						break
					}
				}
				if !known {
					problem(w, http.StatusBadRequest, fmt.Errorf("device %q was not found by mpv --audio-device=help", device))
					return
				}
			}
		}
		settings.Audio.Device = device
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if a.Connectivity != nil {
			restartCtx, restartCancel := context.WithTimeout(context.Background(), 20*time.Second)
			restartErr := a.Connectivity.RestartAudioBus(restartCtx)
			restartCancel()
			if restartErr != nil {
				log.Printf("audio bus restart after device selection deferred: %v", restartErr)
			}
		}
		jsonResponse(w, http.StatusOK, map[string]any{"settings": settings.Audio, "restart_required": false})
	})

	mux.HandleFunc("PUT /api/admin/audio/mupihat", func(w http.ResponseWriter, r *http.Request) {
		a.cppPolicyMu.Lock()
		defer a.cppPolicyMu.Unlock()
		if a.cppLabSelected() {
			problem(w, http.StatusConflict, errors.New("Switch Sendspin to Go before changing audio hardware"))
			return
		}
		if a.Store == nil || a.Connectivity == nil {
			problem(w, http.StatusServiceUnavailable, errors.New("MuPiHAT audio management unavailable"))
			return
		}
		var input struct {
			Enabled bool `json:"enabled"`
		}
		if err := decode(w, r, &input); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		if input.Enabled && adafruitStereoOverlayConfigured() {
			problem(w, http.StatusConflict, errors.New("Adafruit I2S stereo audio is already configured; switch away from Adafruit first"))
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		changed, asoundRateChanged, err := a.Connectivity.SetMuPiHATAudio(ctx, input.Enabled)
		cancel()
		if err != nil {
			problem(w, http.StatusBadGateway, err)
			return
		}
		// §1: the ALSA dmix-rate fix only needs mupibox-spotify
		// restarted, not the reboot the boot-config overlay change
		// needs -- best-effort, same "log and continue" pattern as
		// the hostname-change Spotify-config regeneration.
		if asoundRateChanged {
			restartCtx, restartCancel := context.WithTimeout(context.Background(), 8*time.Second)
			if restartErr := a.Connectivity.RestartSpotifyService(restartCtx); restartErr != nil {
				log.Printf("spotify service restart after ALSA dmix-rate fix failed, continuing: %v", restartErr)
			}
			restartCancel()
		}
		settings, ok, err := a.Store.LoadBoxSettings()
		if err != nil || !ok {
			if err == nil {
				err = errors.New("settings not initialized")
			}
			problem(w, http.StatusInternalServerError, err)
			return
		}
		settings.MuPiHAT.AudioEnabled = input.Enabled
		if err = a.Store.SaveBoxSettings(settings); err != nil {
			problem(w, http.StatusBadRequest, err)
			return
		}
		jsonResponse(w, http.StatusOK, map[string]any{"enabled": input.Enabled, "reboot_required": changed})
	})
}
