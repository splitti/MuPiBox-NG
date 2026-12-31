package store

import (
	"fmt"
	"strings"
)

// musicAssistantURI checks MA's provider://kind/id identifier. Names of
// providers may contain an underscore (apple_music, filesystem_local), which
// net/url does not accept as a scheme.
func musicAssistantURI(uri, kind string) bool {
	provider, media, ok := strings.Cut(uri, "://")
	if !ok || provider == "" || strings.ContainsAny(provider, "/?# ") {
		return false
	}
	id, ok := strings.CutPrefix(media, kind+"/")
	return ok && strings.Trim(id, "/") != ""
}

// MusicAssistantAlbumURI reports whether uri is the address of an album.
func MusicAssistantAlbumURI(uri string) bool { return musicAssistantURI(uri, "album") }

// MusicAssistantTrackURI reports whether uri is the address of a single title.
func MusicAssistantTrackURI(uri string) bool { return musicAssistantURI(uri, "track") }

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
