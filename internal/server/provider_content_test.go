package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"mupibox/internal/core"
)

func TestNormalizeHomeItemTargetsCoversProviderSpecificLegacyFields(t *testing.T) {
	cases := []struct {
		name           string
		item           HomeItem
		browseProvider string
		playProvider   string
		playType       string
	}{
		{name: "spotify browse", item: HomeItem{SpotifyBrowse: &SpotifyBrowseTarget{ProviderType: "show", ProviderID: "s1"}}, browseProvider: "spotify"},
		{name: "podcast browse", item: HomeItem{PodcastBrowse: &PodcastBrowseTarget{FeedURL: "https://example.test/feed.xml"}}, browseProvider: "podcast"},
		{name: "ard browse", item: HomeItem{ARDSoundsBrowse: &ARDSoundsBrowseTarget{ShowRef: "show1"}}, browseProvider: "ard-sounds"},
		{name: "nas browse", item: HomeItem{NASBrowse: &NASBrowseTarget{SourceRef: "nas1", Path: "kids"}}, browseProvider: "nas-library"},
		{name: "local folder", item: HomeItem{Provider: "local-library", Command: core.Command{Action: "folder", FolderID: "f1"}}, playProvider: "local-library", playType: "local-folder"},
		{name: "radio", item: HomeItem{Command: core.Command{Action: "radio", TrackID: "r1"}}, playProvider: "radio", playType: "radio-station"},
		{name: "audible", item: HomeItem{AudiblePlayASIN: "A1"}, playProvider: "audible", playType: "audible-book"},
		{name: "external", item: HomeItem{ExternalPlay: &ExternalPlayTarget{Provider: "jellyfin", MediaType: "track", ProviderID: "j1", ProviderURI: "jellyfin://j1"}}, playProvider: "jellyfin", playType: "track"},
		{name: "spotify play", item: HomeItem{SpotifyPlayURI: "spotify:album:a1"}, playProvider: "spotify", playType: "spotify-album"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := tc.item
			normalizeHomeItemTargets(&item)
			if tc.browseProvider != "" {
				if item.BrowseTarget == nil || item.BrowseTarget.Provider != tc.browseProvider {
					t.Fatalf("browse target=%#v want provider %q", item.BrowseTarget, tc.browseProvider)
				}
			}
			if tc.playProvider != "" {
				if item.PlaybackTarget == nil || item.PlaybackTarget.Provider != tc.playProvider || item.PlaybackTarget.Type != tc.playType {
					t.Fatalf("playback target=%#v want provider/type %q/%q", item.PlaybackTarget, tc.playProvider, tc.playType)
				}
			}
		})
	}
}

func TestProviderNeutralSpotifyShowBrowseReturnsEpisodePlaybackTarget(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/shows/show1/episodes", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[{"id":"ep1","name":"Folge 1","uri":"spotify:episode:ep1","duration_ms":123000,"release_date":"2026-10-05","images":[{"url":"https://img.example/ep1.jpg","width":300}]}],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	path := "/api/content/browse?provider=spotify&type=show&id=show1&uri=" + url.QueryEscape("spotify:show:show1")
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var response ProviderContentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.ParentProvider != "spotify" || response.ParentType != "show" || len(response.Items) != 1 {
		t.Fatalf("unexpected response: %#v", response)
	}
	item := response.Items[0]
	if item.Provider != "spotify" || item.Type != "episode" || item.DisplayName != "Folge 1" {
		t.Fatalf("unexpected normalized item: %#v", item)
	}
	if item.PlaybackTarget == nil || item.PlaybackTarget.Provider != "spotify" || item.PlaybackTarget.Type != "spotify-episode" || item.PlaybackTarget.URI != "spotify:episode:ep1" || item.PlaybackTarget.ContextURI != "spotify:show:show1" {
		t.Fatalf("episode playback target lost show context: %#v", item.PlaybackTarget)
	}
	if !item.Capabilities.CanPlay || item.ProviderType != "episode" || item.Name != "Folge 1" {
		t.Fatalf("compatibility/capabilities missing: %#v", item)
	}
}

func TestContentFromHomeItemPreservesCompatibilityAndGenericTargets(t *testing.T) {
	home := HomeItem{
		ID: "radio1", Kind: "radio-station", Title: "Radio Eins", Subtitle: "Radio", Provider: "radio",
		OfflineAvailable: false, DisplayMode: "vertical", Capabilities: CapabilitiesForKind("radio-station"),
		SpeechSourceType: "radio-station", SpeechSourceRef: "radio1",
		Command: core.Command{Action: "radio", TrackID: "radio1"},
	}
	item := contentFromHomeItem("row1", home)
	if item.Provider != "radio" || item.Type != "radio-station" || item.DisplayName != "Radio Eins" || item.ProviderType != "radio-station" || item.Name != "Radio Eins" {
		t.Fatalf("normalized/compatibility fields disagree: %#v", item)
	}
	if item.PlaybackTarget == nil || item.PlaybackTarget.Type != "radio-station" || item.PlaybackTarget.ID != "radio1" {
		t.Fatalf("missing generic playback target: %#v", item.PlaybackTarget)
	}
	if item.SpeechSource == nil || item.SpeechSource.Type != "radio-station" || item.DisplayMode != "vertical" {
		t.Fatalf("speech/display metadata lost: %#v", item)
	}
}
