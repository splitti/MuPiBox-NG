package server

import (
	"testing"

	"mupibox/internal/store"
)

func TestMusicAssistantCannotBringBackADeniedService(t *testing.T) {
	db := parentalTestSettings(t, store.ParentalControlSettings{Enabled: true, AllowedStart: "00:00", AllowedEnd: "23:59", BlockedProviders: []string{"tidal"}})
	api := &API{Store: db}
	tidal := externalSearchItem{Source: "tidal--abc", ProviderURI: "tidal://album/1"}
	spotifyHit := externalSearchItem{Source: "library", ProviderURI: "spotify://album/1"}
	own := externalSearchItem{Source: "library", ProviderURI: "library://album/1"}
	if !api.musicAssistantSourceDenied(tidal) || api.musicAssistantSourceDenied(spotifyHit) || api.musicAssistantSourceDenied(own) {
		t.Fatal("blocked service filter")
	}
	runtime := store.NormalizeParentalRuntime(store.ParentalRuntimeState{ActiveProfile: "kid"})
	runtime.Profiles = map[string]store.ParentalProfile{"kid": store.NormalizeParentalProfile(store.ParentalProfile{Name: "Kid", SpotifyRestricted: true})}
	if err := db.SaveParentalRuntime(runtime); err != nil {
		t.Fatal(err)
	}
	api = &API{Store: db}
	if !api.musicAssistantSourceDenied(spotifyHit) || api.musicAssistantSourceDenied(own) {
		t.Fatal("selected Spotify items only")
	}
}

func TestExternalCatalogItemPlaysOrOpens(t *testing.T) {
	album := externalCatalogItem(externalSearchItem{Provider: "jellyfin", MediaType: "album", ProviderID: "a1", ProviderURI: "jellyfin://album/a1", Name: "Folge 1", Creator: "Hedda"}, externalCapabilities("jellyfin", "album"))
	track := externalCatalogItem(externalSearchItem{Provider: "jellyfin", MediaType: "track", ProviderID: "t1", ProviderURI: "jellyfin://track/t1", Name: "Lied", Creator: "Hedda"}, externalCapabilities("jellyfin", "track"))
	if album.BrowseTarget == nil && album.PlaybackTarget == nil {
		t.Fatalf("album has no target: %+v", album)
	}
	if track.PlaybackTarget == nil || track.PlaybackTarget.ID != "t1" || track.Creator != "Hedda" || track.Provider != "jellyfin" {
		t.Fatalf("track: %+v", track)
	}
}
