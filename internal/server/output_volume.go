package server

import (
	"fmt"
	"strings"

	"mupibox/internal/core"
	"mupibox/internal/store"
)

const safeSpeakerSwitchVolume = 35
const safeHeadsetSwitchVolume = 30
const safeWiredHeadphoneSwitchVolume = 50

// outputTransitionVolume never amplifies an unknown output on the first
// switch, and limits the return to the local speaker after headset use.
func outputTransitionVolume(settings store.BoxSettings, current int, target string) int {
	maxVolume := settings.Audio.MaxVolume
	if maxVolume <= 0 || maxVolume > 100 {
		maxVolume = 100
	}
	level := current
	if stored, found := settings.Output.VolumeByTarget[target]; found {
		level = stored
	}
	limit := safeSpeakerSwitchVolume
	if target == "local-headphones" {
		limit = settings.Output.HeadphonesMaxVolume
		if limit < 1 || limit > 100 {
			limit = safeHeadsetSwitchVolume
		}
		// An elevated playback ceiling is not permission to switch at full volume.
		limit = min(limit, safeWiredHeadphoneSwitchVolume)
	} else if strings.HasPrefix(target, "bluetooth:") {
		limit = safeHeadsetSwitchVolume
	}
	if level > limit {
		level = limit
	}
	if level > maxVolume {
		level = maxVolume
	}
	if level < 0 {
		level = 0
	}
	return level
}

// switchOutputPlaybackLevel remembers the outgoing volume, then restores a
// safe level for the new output. It must be called only after the new route
// preference was persisted, and never starts or stops provider playback.
func (a *API) switchOutputPlaybackLevel(targetID string, volume int) error {
	if a.Player == nil {
		return nil
	}
	if err := a.Player.Execute(core.Command{Action: "volume", Value: float64(volume)}); err != nil {
		return fmt.Errorf("set safe output volume: %w", err)
	}
	a.pushBoxVolumeToSpotify("output device changed")
	if a.volumeFollowsMusicAssistant() {
		if err := a.lowerMusicAssistantVolume(volume); err != nil {
			return fmt.Errorf("set safe output volume: %w", err)
		}
	}
	return nil
}

// RestoreOutputVolume is used for automatic Bluetooth connect/fallback.
// It keeps the selected output preference unchanged; the monitor handles
// routing separately. There must never be an automatic volume increase above
// the per-output switch safety bound.
func (a *API) RestoreOutputVolume(targetID string) error {
	if a.Player == nil || a.Store == nil {
		return nil
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return err
	}
	level := outputTransitionVolume(settings, a.currentBoxVolume(), targetID)
	return a.switchOutputPlaybackLevel(targetID, level)
}

// RememberOutputVolume records the last real level of an active Bluetooth
// headset on disconnect, so reconnect does not revert to the first pairing
// volume. Only the monitor's confirmed previously-connected transition may
// call this; a headset absent at boot must not overwrite its remembered level.
func (a *API) RememberOutputVolume(targetID string) error {
	if a.Player == nil || a.Store == nil || !strings.HasPrefix(targetID, "bluetooth:") {
		return nil
	}
	settings, ok, err := a.Store.LoadBoxSettings()
	if err != nil || !ok {
		return err
	}
	if !strings.EqualFold(settings.Output.TargetID, targetID) {
		return nil
	}
	if settings.Output.VolumeByTarget == nil {
		settings.Output.VolumeByTarget = map[string]int{}
	}
	settings.Output.VolumeByTarget[targetID] = a.currentBoxVolume()
	return a.Store.SaveBoxSettings(settings)
}
