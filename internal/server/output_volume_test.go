package server

import (
	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/store"
	"testing"
)

func TestOutputTransitionVolumeIsRememberedAndSafe(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{Audio: store.AudioSettings{MaxVolume: 60}})
	for _, test := range []struct {
		target  string
		current int
		want    int
	}{
		{"bluetooth:AA:BB:CC:DD:EE:FF", 85, 30},
		{"local", 85, 35},
		{"local", 8, 8},
		{"bluetooth:AA:BB:CC:DD:EE:FF", 4, 4},
	} {
		if got := outputTransitionVolume(settings, test.current, test.target); got != test.want {
			t.Errorf("%s at %d got %d, want %d", test.target, test.current, got, test.want)
		}
	}
	settings.Output.VolumeByTarget = map[string]int{"local": 95, "bluetooth:AA:BB:CC:DD:EE:FF": 12}
	if got := outputTransitionVolume(settings, 2, "local"); got != 35 {
		t.Fatalf("speaker remembered 95 must be safety capped, got %d", got)
	}
	if got := outputTransitionVolume(settings, 80, "bluetooth:AA:BB:CC:DD:EE:FF"); got != 12 {
		t.Fatalf("headset volume not restored: %d", got)
	}
	settings.Audio.MaxVolume = 9
	if got := outputTransitionVolume(settings, 80, "local"); got != 9 {
		t.Fatalf("must obey global max volume, got %d", got)
	}
}

func TestOutputDeviceVolumesPersistAndRemainPerDevice(t *testing.T) {
	db := outputTargetTestStore(t)
	settings, _, err := db.LoadBoxSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.Output.VolumeByTarget = map[string]int{"local": 21, "bluetooth:AA:BB:CC:DD:EE:FF": 7}
	if err := db.SaveBoxSettings(settings); err != nil {
		t.Fatal(err)
	}
	saved, _, err := db.LoadBoxSettings()
	if err != nil || saved.Output.VolumeByTarget["local"] != 21 || saved.Output.VolumeByTarget["bluetooth:AA:BB:CC:DD:EE:FF"] != 7 {
		t.Fatalf("per-device levels lost: %v (%v)", saved.Output.VolumeByTarget, err)
	}
	saved.Output.VolumeByTarget["local"] = 80
	current, _, err := db.LoadBoxSettings()
	if err != nil || current.Output.VolumeByTarget["local"] != 21 {
		t.Fatalf("mutable map leaked into settings cache: %v %v", current.Output.VolumeByTarget, err)
	}
}

// Headphone ceilings are independent of the box's speaker maximum. In
// particular, startup must respect the persisted selected headphone target.
func TestHeadphoneMaximumAndSwitchCeiling(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{Audio: store.AudioSettings{MaxVolume: 80}})
	if got := store.EffectiveOutputMaxVolume(settings); got != 80 {
		t.Fatalf("speaker max = %d", got)
	}
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-DAC.analog-stereo"
	settings.Output.HeadphonesMaxVolume = 18
	settings.Output.TargetID = "local-headphones"
	if got := store.EffectiveOutputMaxVolume(settings); got != 18 {
		t.Fatalf("headphone max = %d", got)
	}
	if got := outputTransitionVolume(settings, 70, "local-headphones"); got != 18 {
		t.Fatalf("headphone switch must honor its own ceiling: %d", got)
	}
	settings.Output.TargetID = "local"
	if got := store.EffectiveOutputMaxVolume(settings); got != 80 {
		t.Fatalf("speaker max = %d", got)
	}
}

func TestElevatedHeadphoneLimitDoesNotRaiseSwitchCeiling(t *testing.T) {
	settings := store.NormalizeBoxSettings(store.BoxSettings{Audio: store.AudioSettings{MaxVolume: 100}})
	settings.Output.HeadphonesEnabled = true
	settings.Output.HeadphonesSink = "alsa_output.usb-DAC.analog-stereo"
	settings.Output.TargetID = "local-headphones"
	settings.Output.HeadphonesMaxVolume = 100
	settings.Output.VolumeByTarget = map[string]int{"local-headphones": 95, "local": 95}
	if got := store.EffectiveOutputMaxVolume(settings); got != 100 {
		t.Fatalf("max = %d", got)
	}
	if got := outputTransitionVolume(settings, 95, "local-headphones"); got != 50 {
		t.Fatalf("headphone switch = %d", got)
	}
	if got := outputTransitionVolume(settings, 95, "local"); got != 35 {
		t.Fatalf("speaker switch = %d", got)
	}
	settings.Audio.MaxVolume = 40
	if got := store.EffectiveOutputMaxVolume(settings); got != 40 {
		t.Fatalf("global max = %d", got)
	}
	if got := outputTransitionVolume(settings, 95, "local-headphones"); got != 40 {
		t.Fatalf("switch global max = %d", got)
	}
}

// A headphone that joins must not start at the level of the first one.
func TestHeadphonePairStartsAtASafeLevel(t *testing.T) {
	api, runner, saved := pairAPI(t, "bluetooth:"+pairFirst, false, pairFirst, pairSecond)
	player, err := core.New(&library.Library{}, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	api.Player = player
	set := func(level float64) {
		t.Helper()
		if err := api.Player.Execute(core.Command{Action: "volume", Value: level}); err != nil {
			t.Fatal(err)
		}
	}
	set(55)
	if _, err := api.selectOutputTarget(t.Context(), bluetoothPairTargetID); err != nil {
		t.Fatal(err)
	}
	if got := api.currentBoxVolume(); got != safeHeadsetSwitchVolume {
		t.Fatalf("volume %d, want %d", got, safeHeadsetSwitchVolume)
	}
	waitPair(t, api, runner, "01", "02")
	// Choosing the same pair again changes nothing.
	set(45)
	if _, err := api.selectOutputTarget(t.Context(), bluetoothPairTargetID); err != nil || api.currentBoxVolume() != 45 {
		t.Fatalf("volume %d, %v", api.currentBoxVolume(), err)
	}
	if saved().Output.VolumeByTarget["bluetooth:"+pairFirst] != 55 {
		t.Fatalf("remembered %v", saved().Output.VolumeByTarget)
	}
}
