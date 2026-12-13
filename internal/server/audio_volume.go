package server

// currentBoxVolume is the single provider-neutral volume source for media,
// TTS and short system sounds. Spotify volume changes are mirrored into the
// core Controller by WireSpotifyArbitration, so the Controller remains the
// authoritative box volume regardless of which provider is currently active.
func (a *API) currentBoxVolume() int {
	if a != nil && a.Player != nil {
		volume, maximum := a.Player.VolumeLevels()
		if volume < 0 {
			volume = 0
		}
		if maximum > 0 && volume > maximum {
			volume = maximum
		}
		if volume > 100 {
			volume = 100
		}
		return volume
	}
	// This path is only for reduced/test configurations without a Controller.
	// Prefer persisted startup volume over inventing a separate announcement
	// level so the fallback still follows the box's audio policy.
	if a != nil && a.Store != nil {
		if settings, ok, err := a.Store.LoadBoxSettings(); err == nil && ok {
			volume := settings.Audio.StartupVolume
			if volume < 0 {
				volume = 0
			}
			if settings.Audio.MaxVolume > 0 && volume > settings.Audio.MaxVolume {
				volume = settings.Audio.MaxVolume
			}
			if volume > 100 {
				volume = 100
			}
			return volume
		}
	}
	return 0
}
