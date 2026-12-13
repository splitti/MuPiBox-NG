package server

import "mupibox/internal/store"

// Publish a single primary action for home and nested browse views.
func musicAssistantAlbumCapabilities(cfg store.RemoteMediaProviderSettings, mediaType, uri string) MediaCapabilities {
	cap := externalCapabilities("music-assistant", mediaType)
	if mediaType == "album" && cfg.DirectAlbumTap(uri) {
		cap.CanBrowse = false
	}
	return cap
}
