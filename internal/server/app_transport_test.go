package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/core"
)

func TestCompanionNowPlayingIncludesSpotify(t *testing.T) {
	a, _ := localTestAPI(t)
	manager := &fakeSpotifyManager{client: &fakeSpotifyClient{}}
	a.Spotify = manager
	manager.setStatus(spotifyPlayingTrack(true))
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/now-playing", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("Spotify now-playing endpoint: %d %s", rec.Code, rec.Body.String())
	}
	var got nowPlayingResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Source != "spotify" || got.State != "playing" || got.Title != "La-le-Lu" || got.Artist != "Benjamin Blümchen, Otto" {
		t.Fatalf("companion player did not get Spotify status: %+v", got)
	}
}

func TestCompanionTransportUsesActiveSpotifyPlayer(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := a.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{client: client}
	a.Spotify = manager
	manager.setStatus(spotifyPlayingTrack(true))
	handler := a.Handler()
	call := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/transport", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	rec := call("{\"action\":\"play_pause\"}")
	if rec.Code != http.StatusOK {
		t.Fatalf("Spotify transport: %d %s", rec.Code, rec.Body.String())
	}
	if client.pauseCallCount() != 1 {
		t.Fatal("Spotify did not receive Pause")
	}
	if a.Player.Status().State != "paused" {
		t.Fatal("Spotify control unexpectedly resumed local playback")
	}
	if !strings.Contains(rec.Body.String(), "\"source\":\"spotify\"") {
		t.Fatalf("transport did not return Spotify status: %s", rec.Body.String())
	}
	if rec := call("{\"action\":\"volume\"}"); rec.Code != http.StatusBadRequest {
		t.Fatalf("unexpected transport command accepted: %d %s", rec.Code, rec.Body.String())
	}
	if rec := call("{\"action\":\"next\",\"extra\":true}"); rec.Code != http.StatusBadRequest {
		t.Fatalf("extra field accepted: %d %s", rec.Code, rec.Body.String())
	}
}

func TestCompanionTransportControlsLocalPlayer(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/transport", strings.NewReader("{\"action\":\"play_pause\"}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || a.Player.Status().State != "paused" {
		t.Fatalf("local companion transport: response=%d state=%q body=%s", rec.Code, a.Player.Status().State, rec.Body.String())
	}
}

// When Spotify is only paused and local music has since taken over,
// the companion transport must follow the audible source.
func TestCompanionTransportPrefersPlayingLocalToPausedSpotify(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{client: client}
	manager.setStatus(spotifyPlayingTrack(false))
	a.Spotify = manager
	req := httptest.NewRequest(http.MethodPost, "/api/transport", strings.NewReader("{\"action\":\"play_pause\"}"))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || a.Player.Status().State != "paused" || client.pauseCallCount() != 0 {
		t.Fatalf("wrong backend targeted: status=%d local=%s spotify_pauses=%d body=%s", rec.Code, a.Player.Status().State, client.pauseCallCount(), rec.Body.String())
	}
}
