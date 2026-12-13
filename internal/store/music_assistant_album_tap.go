package store

import (
	"fmt"
	"net/url"
	"strings"
)

// MusicAssistantAlbumURI checks MA's provider://album/id identifier.
func MusicAssistantAlbumURI(uri string) bool {
	u, err := url.Parse(uri)
	return err == nil && u.Scheme != "" && u.Host == "album" && len(strings.Trim(u.Path, "/")) > 0
}

// DirectAlbumTap resolves per-album overrides before the global default.
// Missing settings preserve the existing browse-first behaviour.
func (v RemoteMediaProviderSettings) DirectAlbumTap(uri string) bool {
	if mode := v.AlbumTapOverrides[uri]; mode != "" {
		return mode == "direct"
	}
	return v.AlbumTapMode == "direct"
}

func validateMusicAssistantAlbumTap(v RemoteMediaProviderSettings) error {
	if v.AlbumTapMode != "" && v.AlbumTapMode != "list" && v.AlbumTapMode != "direct" {
		return fmt.Errorf("music_assistant.album_tap_mode must be list or direct")
	}
	if len(v.AlbumTapOverrides) > 1000 {
		return fmt.Errorf("music_assistant.album_tap_overrides exceeds 1000 entries")
	}
	for uri, mode := range v.AlbumTapOverrides {
		if len(uri) > 1024 || !MusicAssistantAlbumURI(uri) || (mode != "list" && mode != "direct") {
			return fmt.Errorf("invalid Music Assistant album tap override")
		}
	}
	return nil
}
