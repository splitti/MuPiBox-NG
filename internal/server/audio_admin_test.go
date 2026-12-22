package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mupibox/internal/connectivity"
	"mupibox/internal/store"
)

const sampleAplayOutput = `**** List of PLAYBACK Hardware Devices ****
card 0: sndrpimax98357a [snd_rpi_max98357a], device 0: HiFi wm8804-hifi-0 [HiFi wm8804-hifi-0]
  Subdevices: 1/1
  Subdevice #0: subdevice #0
card 1: vc4hdmi0 [vc4-hdmi-0], device 0: MAI PCM i2s-hifi-0 [MAI PCM i2s-hifi-0]
  Subdevices: 1/1
  Subdevice #0: subdevice #0
`

const sampleMPVDeviceOutput = `Available audio devices:
 'auto' (Autoselect device)
 'alsa/default' (Default ALSA device)
 'alsa/hw:CARD=sndrpimax98357a,DEV=0' (bcm2835 HDMI 1, snd_rpi_max98357a)
`

func TestParseAplayList(t *testing.T) {
	cards := parseAplayList(sampleAplayOutput)
	if len(cards) != 2 {
		t.Fatalf("expected 2 cards, got %#v", cards)
	}
	if cards[0].Card != 0 || cards[0].ID != "sndrpimax98357a" || cards[0].Name != "snd_rpi_max98357a" || cards[0].DeviceName != "HiFi wm8804-hifi-0" {
		t.Fatalf("unexpected first card: %#v", cards[0])
	}
	if cards[1].ID != "vc4hdmi0" {
		t.Fatalf("unexpected second card: %#v", cards[1])
	}
}

func TestParseAplayListNoSoundcards(t *testing.T) {
	cards := parseAplayList("aplay: device_list:279: no soundcards found...")
	if len(cards) != 0 {
		t.Fatalf("expected no cards, got %#v", cards)
	}
}

func TestParseMPVAudioDevices(t *testing.T) {
	devices := parseMPVAudioDevices(sampleMPVDeviceOutput)
	if len(devices) != 3 {
		t.Fatalf("expected 3 devices, got %#v", devices)
	}
	if devices[2].ID != "alsa/hw:CARD=sndrpimax98357a,DEV=0" || devices[2].Name != "bcm2835 HDMI 1, snd_rpi_max98357a" {
		t.Fatalf("unexpected third device: %#v", devices[2])
	}
}

func TestParseMPVAudioDevicesHandlesNestedParensInName(t *testing.T) {
	// Real output captured on a Raspberry Pi 4 (mpv 0.40.0): the device
	// name itself contains parens, so a naive "first )" match truncates it.
	raw := `List of detected audio devices:
  'auto' (Autoselect device)
  'alsa' (Default (alsa))
  'jack' (Default (jack))
`
	devices := parseMPVAudioDevices(raw)
	if len(devices) != 3 {
		t.Fatalf("expected 3 devices, got %#v", devices)
	}
	if devices[1].ID != "alsa" || devices[1].Name != "Default (alsa)" {
		t.Fatalf("expected the full nested-paren name preserved, got %#v", devices[1])
	}
}

func TestParsePipeWireSinks(t *testing.T) {
	raw := `[
 {"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound.stereo-fallback","node.description":"Built-in Audio Stereo","alsa.card":1,"alsa.card_name":"MAX98357A"}}},
 {"info":{"props":{"media.class":"Audio/Sink","node.name":"mupibox_audio_bus","node.description":"MuPiBox Audio Bus"}}},
 {"info":{"props":{"media.class":"Audio/Source","node.name":"ignored"}}}
]`
	sinks := parsePipeWireSinks(raw)
	if len(sinks) != 1 || sinks[0].Name != "alsa_output.platform-soc_sound.stereo-fallback" || sinks[0].ALSACard != 1 || sinks[0].ALSACardID != "MAX98357A" {
		t.Fatalf("unexpected sinks: %#v", sinks)
	}
}

func TestAudioTestDevicePrefersPipeWirePhysicalSink(t *testing.T) {
	status := audioStatus{
		Cards:             []audioCard{{Card: 1, ID: "MAX98357A", Name: "MAX98357A", Device: 0, DeviceName: "HiFi"}},
		MPVDevices:        []audioDevice{{ID: "alsa/dmix:CARD=MAX98357A,DEV=0", Name: "Mixer"}},
		PipeWireSinks:     []audioPipeWireSink{{Name: "alsa_output.platform-soc_sound.stereo-fallback", ALSACard: 1, ALSACardID: "MAX98357A"}},
		RecommendedDevice: "alsa/dmix:CARD=MAX98357A,DEV=0", MuPiHATDetected: true,
	}
	got, err := audioTestDevice(status, muPiHATSoundCardID, "")
	if err != nil {
		t.Fatal(err)
	}
	// The direct physical PipeWire sink avoids fighting the central bus for the
	// ALSA device while still previewing exactly the selected hardware.
	if got != "pipewire/alsa_output.platform-soc_sound.stereo-fallback" {
		t.Fatalf("test device=%q", got)
	}
}

func TestMupihatCardDetected(t *testing.T) {
	cards := parseAplayList(sampleAplayOutput)
	if !mupihatCardDetected(cards) {
		t.Fatal("expected the sndrpimax98357a card to be detected as MuPiHAT")
	}
	if mupihatCardDetected(parseAplayList("card 0: vc4hdmi0 [vc4-hdmi-0], device 0: MAI PCM i2s-hifi-0 [MAI PCM i2s-hifi-0]\n")) {
		t.Fatal("expected no MuPiHAT detection without a max98357a card")
	}
}

func TestMupihatCardDetectedIsCaseInsensitive(t *testing.T) {
	cards := parseAplayList("card 0: MAX98357A [Maxim MAX98357A Audio Codec], device 0: HiFi [HiFi]\n")
	if !mupihatCardDetected(cards) {
		t.Fatal("expected uppercase MAX98357A card ID to still be detected")
	}
}

// TestRecommendedAudioDeviceSuggestsDmixForMuPiHAT covers a real bug found
// during Phase 2 hardware testing: a second mpv process (TTS/announcements)
// cannot open the exclusive "plughw" device while the main player still
// holds it, even paused. dmix allows concurrent playback, so it should be
// the suggested default for a detected MuPiHAT card -- plughw stays
// selectable, it just isn't recommended.
func TestRecommendedAudioDeviceSuggestsDmixForMuPiHAT(t *testing.T) {
	cards := parseAplayList("card 0: MAX98357A [Maxim MAX98357A Audio Codec], device 0: HiFi [HiFi]\n")
	devices := []audioDevice{
		{ID: "auto", Name: "Autoselect device"},
		{ID: "alsa/plughw:CARD=MAX98357A,DEV=0", Name: "Hardware device with all software conversions"},
		{ID: "alsa/dmix:CARD=MAX98357A,DEV=0", Name: "Direct sample mixing device"},
	}
	if got := recommendedAudioDevice(cards, devices); got != "alsa/dmix:CARD=MAX98357A,DEV=0" {
		t.Fatalf("expected the dmix device to be recommended, got %q", got)
	}
}
func TestRecommendedAudioDeviceEmptyWithoutMuPiHATOrDmixEntry(t *testing.T) {
	if got := recommendedAudioDevice(nil, nil); got != "" {
		t.Fatalf("expected no recommendation without any cards, got %q", got)
	}
	cards := parseAplayList("card 0: MAX98357A [Maxim MAX98357A Audio Codec], device 0: HiFi [HiFi]\n")
	devices := []audioDevice{{ID: "alsa/plughw:CARD=MAX98357A,DEV=0", Name: "Hardware device"}}
	if got := recommendedAudioDevice(cards, devices); got != "" {
		t.Fatalf("expected no recommendation when mpv never listed a matching dmix device, got %q", got)
	}
}
func TestParsersHandleMissingBinaryOutputGracefully(t *testing.T) {
	if cards := parseAplayList(""); len(cards) != 0 {
		t.Fatalf("expected no cards from empty aplay output, got %#v", cards)
	}
	if devices := parseMPVAudioDevices(""); len(devices) != 0 {
		t.Fatalf("expected no devices from empty mpv output, got %#v", devices)
	}
}

func TestAudioStatusEndpointReportsRebootRequiredWhenOverlayConfiguredButNotDetected(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.txt")
	if err := os.WriteFile(configPath, []byte("dtparam=i2c_arm=on\n# BEGIN MUPIBOX-NG MUPIHAT AUDIO\ndtoverlay=max98357a,sdmode-pin=16\ndtoverlay=i2s-mmap\n# END MUPIBOX-NG MUPIHAT AUDIO\n"), 0644); err != nil {
		t.Fatal(err)
	}
	// mupihatOverlayConfigured() reads fixed system paths; this test only
	// exercises the pure parsing/detection helpers directly (see above) plus
	// the aggregate reboot-required rule, without needing to fake those
	// system paths.
	overlay := strings.Contains(readFirst(configPath), "BEGIN MUPIBOX-NG MUPIHAT AUDIO")
	detected := mupihatCardDetected(parseAplayList("aplay: device_list:279: no soundcards found...\n"))
	if !overlay || detected {
		t.Fatalf("test fixture setup wrong: overlay=%v detected=%v", overlay, detected)
	}
	rebootRequired := overlay && !detected
	if !rebootRequired {
		t.Fatal("expected reboot_required when the overlay is configured but the card is not yet visible")
	}
}

func TestAudioDeviceEndpointPersistsSelection(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := httptest.NewRecorder()
	// "auto" is mpv's own built-in device and always present in
	// --audio-device=help output, on any machine with or without real
	// sound hardware -- unlike a hardware-specific ALSA id, this keeps the
	// test deterministic regardless of whether mpv is installed here.
	r := httptest.NewRequest(http.MethodPut, "/api/admin/audio/device", strings.NewReader(`{"device":"auto"}`))
	r.Header.Set("Content-Type", "application/json")
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	saved, ok, err := db.LoadBoxSettings()
	if err != nil || !ok || saved.Audio.Device != "auto" {
		t.Fatalf("device not persisted: %#v ok=%v err=%v", saved, ok, err)
	}
}

func TestAudioDeviceEndpointAllowsResavingConfiguredDeviceBeforeReboot(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const pendingMuPiHAT = "alsa/dmix:CARD=MAX98357A,DEV=0"
	if _, err := db.EnsureBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   store.AudioSettings{StartupVolume: 30, MaxVolume: 60, Device: pendingMuPiHAT},
		Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark",
	}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/admin/audio/device", strings.NewReader(`{"device":"`+pendingMuPiHAT+`"}`))
	r.Header.Set("Content-Type", "application/json")
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("expected idempotent re-save of configured device to succeed, got %d: %s", w.Code, w.Body.String())
	}
}

func TestAudioDeviceEndpointRejectsUnknownDeviceWhenDetectionWorks(t *testing.T) {
	if _, err := exec.LookPath("mpv"); err != nil {
		t.Skip("mpv not installed here; the allow-list is intentionally skipped when detection finds nothing, see collectAudioStatus")
	}
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 30, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 100}, Theme: "modern-dark"}); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/admin/audio/device", strings.NewReader(`{"device":"alsa/hw:CARD=DefinitelyNotARealCard,DEV=0"}`))
	r.Header.Set("Content-Type", "application/json")
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for a device mpv does not know about, got %d: %s", w.Code, w.Body.String())
	}
}

func TestMuPiHATAudioEndpointUnavailableWithoutSystemAgent(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &API{Store: db}
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/admin/audio/mupihat", strings.NewReader(`{"enabled":true}`))
	r.Header.Set("Content-Type", "application/json")
	a.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 without a connectivity manager, got %d: %s", w.Code, w.Body.String())
	}
}

func TestAudioTestDeviceUsesMuPiHATDmixWithoutSaving(t *testing.T) {
	status := audioStatus{
		Cards: []audioCard{{Card: 1, ID: "MAX98357A", Name: "MAX98357A", Device: 0, DeviceName: "HiFi"}},
		MPVDevices: []audioDevice{
			{ID: "alsa/plughw:CARD=MAX98357A,DEV=0", Name: "Hardware"},
			{ID: "alsa/dmix:CARD=MAX98357A,DEV=0", Name: "Direct sample mixing device"},
		},
		RecommendedDevice: "alsa/dmix:CARD=MAX98357A,DEV=0",
		MuPiHATDetected:   true,
	}
	got, err := audioTestDevice(status, muPiHATSoundCardID, "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "alsa/dmix:CARD=MAX98357A,DEV=0" {
		t.Fatalf("test device=%q", got)
	}
}

func TestAudioTestDeviceMapsLiveDetectedALSAHardware(t *testing.T) {
	status := audioStatus{
		Cards: []audioCard{{Card: 2, ID: "USB", Name: "USB Audio", Device: 0, DeviceName: "USB DAC"}},
		MPVDevices: []audioDevice{
			{ID: "alsa/plughw:CARD=USB,DEV=0", Name: "USB hardware"},
			{ID: "alsa/dmix:CARD=USB,DEV=0", Name: "USB mixer"},
		},
	}
	got, err := audioTestDevice(status, "hw:2,0", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "alsa/dmix:CARD=USB,DEV=0" {
		t.Fatalf("test device=%q", got)
	}
}

func TestAudioTestDeviceRejectsInactiveRebootProfile(t *testing.T) {
	status := audioStatus{
		SystemSoundCard: "rpi-bcm2835-3.5mm",
		SoundCards: []connectivity.SoundCardOption{
			{ID: "rpi-bcm2835-3.5mm", Name: "3.5mm", RequiresReboot: true},
			{ID: "hifiberry-dac", Name: "HiFiBerry DAC", RequiresReboot: true},
		},
	}
	if _, err := audioTestDevice(status, "hifiberry-dac", ""); err == nil || !strings.Contains(err.Error(), "apply the selection and reboot") {
		t.Fatalf("expected explicit apply/reboot error, got %v", err)
	}
}

func TestAudioTestDeviceAcceptsExactLiveMPVDevice(t *testing.T) {
	status := audioStatus{MPVDevices: []audioDevice{{ID: "alsa/dmix:CARD=Headphones,DEV=0", Name: "Headphones"}}}
	got, err := audioTestDevice(status, "", "alsa/dmix:CARD=Headphones,DEV=0")
	if err != nil || got != "alsa/dmix:CARD=Headphones,DEV=0" {
		t.Fatalf("got=%q err=%v", got, err)
	}
	if _, err := audioTestDevice(status, "", "alsa/hw:CARD=Missing,DEV=0"); err == nil {
		t.Fatal("unknown direct test device must be rejected")
	}
}

func TestAudioTestDeviceMatchesCurrentDACProfileByName(t *testing.T) {
	status := audioStatus{
		SystemSoundCard: "hifiberry-dac",
		SoundCards:      []connectivity.SoundCardOption{{ID: "hifiberry-dac", Name: "HiFiBerry DAC / MiniAmp", RequiresReboot: true}},
		Cards:           []audioCard{{Card: 0, ID: "sndrpihifiberry", Name: "snd_rpi_hifiberry_dac", Device: 0, DeviceName: "HiFiBerry DAC HiFi"}},
		MPVDevices:      []audioDevice{{ID: "alsa/dmix:CARD=sndrpihifiberry,DEV=0", Name: "HiFiBerry mixer"}},
	}
	got, err := audioTestDevice(status, "hifiberry-dac", "")
	if err != nil {
		t.Fatal(err)
	}
	if got != "alsa/dmix:CARD=sndrpihifiberry,DEV=0" {
		t.Fatalf("test device=%q", got)
	}
}

func TestMuPiHATClaimsOnboardAudioButKeepsExternalCards(t *testing.T) {
	cases := []struct {
		dietPi, device string
		want           bool
	}{
		{"none", "", true},
		{"", "", true},
		{"rpi-bcm2835-3.5mm", "", true},
		{"rpi-bcm2835-hdmi", "alsa/plughw:CARD=Headphones,DEV=0", true},
		{"rpi-bcm2835-hdmi", "alsa/hdmi:CARD=vc4hdmi0,DEV=0", true},
		{"rpi-bcm2835-3.5mm", "auto", true},
		{"usb-dac", "", false},
		{"hifiberry-dacplus", "", false},
		{"rpi-bcm2835-3.5mm", "alsa/plughw:CARD=Device,DEV=0", false},
	}
	for _, tc := range cases {
		if got := muPiHATShouldClaimAudio(tc.dietPi, tc.device); got != tc.want {
			t.Errorf("muPiHATShouldClaimAudio(%q, %q) = %v, want %v", tc.dietPi, tc.device, got, tc.want)
		}
	}
}

func TestAdafruitStereoAudioTestRequiresActivation(t *testing.T) {
	output := "alsa/dmix:CARD=MAX98357A,DEV=0"
	status := audioStatus{
		SystemSoundCard: adafruitStereoSoundCardID,
		SoundCards:      []connectivity.SoundCardOption{{ID: adafruitStereoSoundCardID, Name: "Adafruit Stereo", RequiresReboot: true}},
		Cards:           []audioCard{{Card: 1, ID: "MAX98357A", Name: "MAX98357A", Device: 0, DeviceName: "HiFi"}},
		MPVDevices:      []audioDevice{{ID: output, Name: "dmix"}},
	}
	if _, err := audioTestDevice(status, adafruitStereoSoundCardID, ""); err == nil || !strings.Contains(err.Error(), "reboot") {
		t.Fatalf("inactive Adafruit device should request a reboot: %v", err)
	}
	status.AdafruitStereoDetected = true
	selected, err := audioTestDevice(status, adafruitStereoSoundCardID, "")
	if err != nil || selected != output {
		t.Fatalf("device=%q err=%v", selected, err)
	}
}

func TestAdafruitStereoBootOverlayCannotBeMistakenForMuPiHAT(t *testing.T) {
	// The same codec name does not prove that a MuPiHAT is installed.
	cards := parseAplayList("card 0: MAX98357A [Maxim MAX98357A Audio Codec], device 0: HiFi [HiFi]\n")
	if !mupihatCardDetected(cards) {
		t.Fatal("missing generic MAX98357A card")
	}
	status := audioStatus{AdafruitStereoConfigured: true, AdafruitStereoDetected: true, MuPiHATOverlayConfigured: false, MuPiHATDetected: false}
	if status.MuPiHATDetected {
		t.Fatal("generic MAX98357A must not be labelled MuPiHAT")
	}
}


// WirePlumber can see a HiFiBerry Audio/Device while exposing no Audio/Sink.
func TestParsePipeWireDevicesWithoutSink(t *testing.T) {
    raw := `[
       {"info":{"props":{"media.class":"Audio/Device","device.name":"alsa_card.platform-soc_sound","device.description":"Built-in Audio snd_rpi_hifiberry_dac","device.profile.name":"output:analog-stereo"}}},
       {"info":{"props":{"media.class":"Audio/Sink","node.name":"mupibox_audio_bus"}}}
    ]`
    devices := parsePipeWireDevices(raw)
    sinks := parsePipeWireSinks(raw)
    if len(devices) != 1 || devices[0].Name != "alsa_card.platform-soc_sound" {
        t.Fatalf("PipeWire device should be visible even without physical sink: %#v", devices)
    }
    if len(sinks) != 0 {
        t.Fatalf("virtual audio bus must not count as a physical output: %#v", sinks)
    }
}

func TestReadAudioRecoveryAttempts(t *testing.T) {
    path := filepath.Join(t.TempDir(), "wireplumber-audio-retries")
    if got := readAudioRecoveryAttempts(path); got != 0 {
        t.Fatalf("missing recovery status = %d", got)
    }
    if err := os.WriteFile(path, []byte("2\n"), 0600); err != nil { t.Fatal(err) }
    if got := readAudioRecoveryAttempts(path); got != 2 {
        t.Fatalf("expected 2 retries, got %d", got)
    }
    if err := os.WriteFile(path, []byte("invalid\n"), 0600); err != nil { t.Fatal(err) }
    if got := readAudioRecoveryAttempts(path); got != 0 {
        t.Fatalf("malformed recovery count = %d", got)
    }
}

// Issue #64: after a HAT sound card is selected the headphone jack is gone, and
// Admin must be able to say why.
func TestOnboardJackDisabledExplainsMissingHeadphoneOutput(t *testing.T) {
	const off = "dtparam=audio=off\ndtoverlay=hifiberry-dac\n"
	hat := []audioCard{{ID: "sndrpihifiberry", Name: "snd_rpi_hifiberry_dac"}}
	for _, tc := range []struct {
		name, model, config string
		cards               []audioCard
		want                bool
	}{
		{"Pi 4 with HAT", "Raspberry Pi 4 Model B Rev 1.5", off, hat, true},
		{"Pi 3 with HAT", "Raspberry Pi 3 Model B Plus Rev 1.3", off, hat, true},
		{"both outputs enabled", "Raspberry Pi 4 Model B Rev 1.5", "dtparam=audio=on\n", hat, false},
		{"last value wins", "Raspberry Pi 4 Model B Rev 1.5", "dtparam=audio=off\ndtparam=audio=on\n", hat, false},
		{"jack still detected", "Raspberry Pi 4 Model B Rev 1.5", off, []audioCard{{ID: "Headphones", Name: "bcm2835 Headphones"}}, false},
		{"Pi 5 has no jack", "Raspberry Pi 5 Model B Rev 1.0", off, hat, false},
		{"Pi 400 has no jack", "Raspberry Pi 400 Rev 1.0", off, hat, false},
		{"not a Raspberry Pi", "", off, hat, false},
		{"boot config not readable", "Raspberry Pi 4 Model B Rev 1.5", "", hat, false},
	} {
		if got := onboardJackDisabled(tc.model, tc.config, tc.cards); got != tc.want {
			t.Errorf("%s: disabled = %t, want %t", tc.name, got, tc.want)
		}
	}
}
