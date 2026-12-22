package server

import (
	"context"
	"testing"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

// A Music Assistant title keeps playing while the output changes. It has to
// reach the new output at the same safe level as every other source.
func TestOutputSwitchLowersARunningMusicAssistantTitle(t *testing.T) {
	start := func(t *testing.T, m *startVolumeMA, playerID string, playing bool) *API {
		api := newStartVolumeAPI(t, m, playerID)
		if playing {
			m.mu.Lock()
			m.state = "playing"
			m.mu.Unlock()
		}
		settings, err := api.currentSettings()
		if err != nil {
			t.Fatal(err)
		}
		settings.Audio.MaxVolume = 80
		settings.Output = store.OutputSettings{TargetID: "local-headphones", HeadphonesEnabled: true,
			HeadphonesSink: "alsa_output.headphones", HeadphonesMaxVolume: 80}
		if err := api.Store.SaveBoxSettings(settings); err != nil {
			t.Fatal(err)
		}
		if err := api.Player.SetMaxVolume(80); err != nil {
			t.Fatal(err)
		}
		if err := api.Player.Execute(core.Command{Action: "volume", Value: 70}); err != nil {
			t.Fatal(err)
		}
		if api.sendspinSessionActive(true) != playing {
			t.Fatal("unexpected Music Assistant session")
		}
		return api
	}
	target := func(t *testing.T, api *API) string {
		settings, err := api.currentSettings()
		if err != nil {
			t.Fatal(err)
		}
		return settings.Output.TargetID
	}

	t.Run("before the new route is saved", func(t *testing.T) {
		m := &startVolumeMA{volume: 70}
		api := start(t, m, musicAssistantLocalPlayerID, true)
		m.onWrite = func() {
			if got := target(t, api); got != "local-headphones" {
				t.Errorf("route %q was saved while the title was still loud", got)
			}
		}
		if _, err := api.selectOutputTarget(context.Background(), "local"); err != nil {
			t.Fatal(err)
		}
		if m.level() != safeSpeakerSwitchVolume || api.currentBoxVolume() != safeSpeakerSwitchVolume {
			t.Errorf("Music Assistant %d, box %d, want both %d", m.level(), api.currentBoxVolume(), safeSpeakerSwitchVolume)
		}
		if got := target(t, api); got != "local" {
			t.Errorf("output is %q", got)
		}
	})
	t.Run("headset connected again", func(t *testing.T) {
		m := &startVolumeMA{volume: 70}
		api := start(t, m, musicAssistantLocalPlayerID, true)
		if err := api.RestoreOutputVolume("bluetooth:02:99:00:00:00:07"); err != nil {
			t.Fatal(err)
		}
		if m.level() != safeHeadsetSwitchVolume {
			t.Errorf("Music Assistant plays at %d, want %d", m.level(), safeHeadsetSwitchVolume)
		}
	})
	t.Run("a quieter title stays quiet", func(t *testing.T) {
		m := &startVolumeMA{volume: 10}
		api := start(t, m, musicAssistantLocalPlayerID, true)
		if _, err := api.selectOutputTarget(context.Background(), "local"); err != nil {
			t.Fatal(err)
		}
		if len(m.written) != 0 {
			t.Errorf("volume was changed: %v", m.written)
		}
	})
	t.Run("nothing playing", func(t *testing.T) {
		m := &startVolumeMA{volume: 70}
		api := start(t, m, musicAssistantLocalPlayerID, false)
		if _, err := api.selectOutputTarget(context.Background(), "local"); err != nil {
			t.Fatal(err)
		}
		if len(m.written) != 0 {
			t.Errorf("volume of a stopped player was changed: %v", m.written)
		}
	})
	t.Run("refused volume keeps the output", func(t *testing.T) {
		m := &startVolumeMA{volume: 70, refuseVolume: true}
		api := start(t, m, musicAssistantLocalPlayerID, true)
		if _, err := api.selectOutputTarget(context.Background(), "local"); err == nil {
			t.Error("switched although the title is still loud")
		}
		if got := target(t, api); got != "local-headphones" {
			t.Errorf("output is %q", got)
		}
	})
}
