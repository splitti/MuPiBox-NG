package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"mupibox/internal/store"
)

func TestHeadphoneContactRoutesAndPreservesManualControls(t *testing.T) {
	dir := t.TempDir()
	dump := "#!/bin/sh\n" + `printf '%s' '[{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.platform-soc_sound","alsa.card_name":"MAX98357A"}}},{"info":{"props":{"media.class":"Audio/Sink","node.name":"alsa_output.usb-USB_DAC.analog-stereo","alsa.card_name":"USB DAC"}}}]'` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "pw-dump"), []byte(dump), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	db := outputTargetTestStore(t)
	settings, _, _ := db.LoadBoxSettings()
	settings.Audio.Device = "alsa/dmix:CARD=MAX98357A,DEV=0"
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-USB_DAC.analog-stereo"
	settings.Output.HeadphonesMaxVolume = 30
	p := store.GPIOButtonPin{Pin: 22, PullMode: "up", DebounceMS: 50, ActiveLow: true}
	settings.Buttons.HeadphoneDetect = p
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	ctx := context.Background()
	check := func(want string) {
		t.Helper()
		got, _, err := db.LoadBoxSettings()
		if err != nil || got.Output.TargetID != want {
			t.Fatalf("route=%s err=%v want %s", got.Output.TargetID, err, want)
		}
	}
	contact := func(inserted bool) {
		t.Helper()
		if err := api.applyHeadphoneContact(ctx, p, inserted); err != nil {
			t.Fatal(err)
		}
	}
	contact(true)
	check("local-headphones")
	if err := api.switchLocalHeadphones(ctx); err != nil {
		t.Fatal(err)
	}
	check("local")
	contact(false)
	check("local")
	contact(true)
	check("local-headphones")
	contact(false)
	check("local")
	got, _, _ := db.LoadBoxSettings()
	got.Output.TargetID = "bluetooth:AA:BB:CC:DD:EE:FF"
	if err := db.SaveBoxSettings(got); err != nil {
		t.Fatal(err)
	}
	contact(true)
	check(got.Output.TargetID)
	got, _, _ = db.LoadBoxSettings()
	got.Output.TargetID = "local"
	got.Buttons.HeadphoneDetect.Disabled = true
	if err := db.SaveBoxSettings(got); err != nil {
		t.Fatal(err)
	}
	contact(true)
	check("local")
}
func TestHeadphoneContactRejectsMissingOutput(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pw-dump"), []byte("#!/bin/sh\nprintf '[]'\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	db := outputTargetTestStore(t)
	v, _, _ := db.LoadBoxSettings()
	v.Output.HeadphonesEnabled = true
	v.Output.HeadphonesSink = "alsa_output.missing"
	p := store.GPIOButtonPin{Pin: 22, PullMode: "up", DebounceMS: 50}
	v.Buttons.HeadphoneDetect = p
	if err := db.SaveBoxSettings(v); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	if err := a.applyHeadphoneContact(context.Background(), p, true); err == nil {
		t.Fatal("missing sink accepted")
	}
	v, _, _ = db.LoadBoxSettings()
	if v.Output.TargetID != "local" {
		t.Fatalf("unexpected route %s", v.Output.TargetID)
	}
}
