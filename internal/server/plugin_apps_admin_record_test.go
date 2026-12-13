package server

import (
	"encoding/json"
	"strings"
	"testing"
)

const captureTestCards = ` 0 [vc4hdmi0       ]: vc4-hdmi - vc4-hdmi-0
 1 [MAX98357A      ]: simple-card - MAX98357A
 2 [C960           ]: USB-Audio - HD Webcam eMeet C960
                      EMEET HD Webcam eMeet C960 at usb-0000:01:00.0-1.3, high speed
 3 [vc4hdmi1       ]: vc4-hdmi - vc4-hdmi-1
 4 [USBMic         ]: USB-Audio - USB microphone
`
const captureTestPCM = `00-00: HDMI : HDMI : playback 1
01-00: MAX98357A : MAX98357A : playback 1
02-00: USB Audio : USB Audio : capture 1
03-00: HDMI : HDMI : playback 1
04-01: USB Audio : USB Audio : playback 1 : capture 2
04-02: USB Audio : USB Audio : capture 0
`

func TestAdminCaptureDevicesInventory(t *testing.T) {
	devices := parseAdminCaptureDevices(captureTestPCM, captureTestCards)
	if len(devices) != 2 || devices[0].ID != "CARD=C960,DEV=0" || !strings.Contains(devices[0].Label, "HD Webcam eMeet C960") || devices[1].ID != "CARD=USBMic,DEV=1" {
		t.Fatalf("unexpected devices: %+v", devices)
	}
	for _, id := range []string{"02:00", "2:0", "02:0", "CARD=C960,DEV=0"} {
		if got, ok := resolveAdminCaptureDevice(devices, id); !ok || got != "plughw:CARD=C960,DEV=0" {
			t.Errorf("%q -> %q, %v", id, got, ok)
		}
	}
	for _, id := range []string{"", "0:0", "4:2", "CARD=vc4hdmi0,DEV=0", "CARD=C960,DEV=1", "default", "plughw:CARD=C960,DEV=0", "CARD=C960,DEV=0;anything", "65536:0"} {
		if got, ok := resolveAdminCaptureDevice(devices, id); ok {
			t.Errorf("accepted %q -> %q", id, got)
		}
	}
	raw, err := json.Marshal(devices)
	if err != nil || strings.Contains(string(raw), "plughw") || !strings.Contains(string(raw), `"id":"CARD=C960,DEV=0"`) {
		t.Fatalf("SDK JSON: %s %v", raw, err)
	}
}

func TestAdminCaptureDevicesRenumberedAndUnplugged(t *testing.T) {
	cards := strings.Replace(captureTestCards, "2 [C960", "7 [C960", 1)
	pcm := strings.Replace(captureTestPCM, "02-00", "07-00", 1)
	devices := parseAdminCaptureDevices(pcm, cards)
	if got, ok := resolveAdminCaptureDevice(devices, "CARD=C960,DEV=0"); !ok || got != "plughw:CARD=C960,DEV=0" {
		t.Fatalf("renumbered: %q %v", got, ok)
	}
	if _, ok := resolveAdminCaptureDevice(devices, "02:00"); ok {
		t.Fatal("stale numeric ID accepted")
	}
	devices = parseAdminCaptureDevices(strings.Replace(pcm, "07-00: USB Audio : USB Audio : capture 1", "", 1), cards)
	if _, ok := resolveAdminCaptureDevice(devices, "CARD=C960,DEV=0"); ok {
		t.Fatal("unplugged device accepted")
	}
}

func TestAdminCaptureDevicesNumericFallback(t *testing.T) {
	devices := parseAdminCaptureDevices(" 08-03: USB Audio : capture 1\n09-00: label capture 1 : playback 1\n", "")
	if len(devices) != 1 || devices[0].ID != "8:3" {
		t.Fatalf("fallback: %+v", devices)
	}
	if got, ok := resolveAdminCaptureDevice(devices, "08:03"); !ok || got != "plughw:8,3" {
		t.Fatalf("fallback: %q %v", got, ok)
	}
}
