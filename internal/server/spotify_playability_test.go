package server

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestSpotifyAlbumKnownUnplayableMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/albums/a1/tracks", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"items":[
            {"id":"ok","name":"Playable","uri":"spotify:track:ok","is_playable":true},
            {"id":"blocked","name":"Unavailable","uri":"spotify:track:blocked","is_playable":false},
            {"id":"unknown","name":"Unspecified","uri":"spotify:track:unknown"}
        ],"next":null}`))
	})
	api, _ := spotifyContentTestAPI(t, mux)
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/spotify/content/album/a1/children", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	var children spotifyChildrenResponse
	if err := json.Unmarshal(w.Body.Bytes(), &children); err != nil {
		t.Fatal(err)
	}
	if len(children.Items) != 3 {
		t.Fatalf("children=%#v", children.Items)
	}
	if children.Items[0].IsPlayable == nil || !*children.Items[0].IsPlayable || !children.Items[0].Capabilities.CanPlay {
		t.Fatalf("playable track metadata lost: %#v", children.Items[0])
	}
	if children.Items[1].IsPlayable == nil || *children.Items[1].IsPlayable || children.Items[1].Capabilities.CanPlay {
		t.Fatalf("blocked track must not advertise playable: %#v", children.Items[1])
	}
	if children.Items[2].IsPlayable != nil || !children.Items[2].Capabilities.CanPlay {
		t.Fatalf("unknown playability must not be guessed: %#v", children.Items[2])
	}
	w = ttsRequest(t, api.Handler(), http.MethodGet, "/api/content/browse?provider=spotify&type=album&id=a1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("browse status=%d body=%s", w.Code, w.Body.String())
	}
	var browse ProviderContentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &browse); err != nil {
		t.Fatal(err)
	}
	if len(browse.Items) != 3 {
		t.Fatalf("browse items=%#v", browse.Items)
	}
	if browse.Items[1].PlaybackTarget != nil || browse.Items[1].Capabilities.CanPlay || browse.Items[1].IsPlayable == nil || *browse.Items[1].IsPlayable {
		t.Fatalf("generic browse must respect unplayable metadata: %#v", browse.Items[1])
	}
	if browse.Items[0].PlaybackTarget == nil || browse.Items[2].PlaybackTarget == nil {
		t.Fatal("playable or unknown tracks lost their targets")
	}
}
