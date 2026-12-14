package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mupibox/internal/artwork"
	"mupibox/internal/core"
	"mupibox/internal/providers/spotify"
)

func spotifyPlayingTrack(playing bool) spotify.Status {
	return spotify.Status{Connected: true, Paused: !playing, Volume: 30, Track: &spotify.Track{
		Name: "La-le-Lu", ArtistNames: []string{"Benjamin Blümchen", "Otto"}, AlbumName: "Schlaflieder",
		PositionMS: 61_000, DurationMS: 177_000,
	}}
}

func TestNowPlayingLocalTrack(t *testing.T) {
	a, folderID := localTestAPI(t)
	if got := a.nowPlaying(); got.Source != "" || got.State != "stopped" {
		t.Fatalf("idle box: %+v", got)
	}
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
		t.Fatal(err)
	}
	got := a.nowPlaying()
	if got.Source != "local" || got.State != "playing" || got.Title != "track" || got.Album != "books" || got.Live {
		t.Fatalf("local playback: %+v", got)
	}
}

func TestNowPlayingRadioShowsTheStation(t *testing.T) {
	a, _ := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "radio", StreamURL: "http://radio.example/stream", Title: "Die Maus", TrackID: "maus"}); err != nil {
		t.Fatal(err)
	}
	got := a.nowPlaying()
	if got.Source != "local" || got.Title != "Die Maus" || got.Album != "" || !got.Live || got.DurationMS != 0 {
		t.Fatalf("radio: %+v", got)
	}
}

func TestNowPlayingSpotifyAndTheLastActiveSource(t *testing.T) {
	a, folderID := localTestAPI(t)
	manager := &fakeSpotifyManager{client: &fakeSpotifyClient{}}
	a.Spotify = manager
	manager.setStatus(spotifyPlayingTrack(true))
	got := a.nowPlaying()
	if got.Source != "spotify" || got.State != "playing" || got.Title != "La-le-Lu" ||
		got.Artist != "Benjamin Blümchen, Otto" || got.Album != "Schlaflieder" || got.PositionMS != 61_000 || got.DurationMS != 177_000 {
		t.Fatalf("spotify: %+v", got)
	}
	// Local playback takes over (Spotify is paused by the arbitration) ...
	manager.setStatus(spotifyPlayingTrack(false))
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
		t.Fatal(err)
	}
	if got := a.nowPlaying(); got.Source != "local" {
		t.Fatalf("local playing: %+v", got)
	}
	// ... and stays the one shown when it is paused too.
	if err := a.Player.Execute(core.Command{Action: "pause"}); err != nil {
		t.Fatal(err)
	}
	if got := a.nowPlaying(); got.Source != "local" || got.State != "paused" {
		t.Fatalf("both paused after local: %+v", got)
	}
	manager.setStatus(spotifyPlayingTrack(true))
	_ = a.nowPlaying()
	manager.setStatus(spotifyPlayingTrack(false))
	if got := a.nowPlaying(); got.Source != "spotify" || got.State != "paused" {
		t.Fatalf("both paused after Spotify: %+v", got)
	}
}

// The Admin may only load images from the box (CSP img-src 'self'), so a
// Spotify CDN cover is served from the artwork cache once it is fetched.
func TestNowPlayingServesRemoteCoversFromTheBox(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\xff\xff?\x00\x05\xfe\x02\xfe\xa7\x35\x81\x84\x00\x00\x00\x00IEND\xaeB`\x82"))
	}))
	defer cdn.Close()
	a := &API{ArtworkCache: artwork.New(t.TempDir()), AllowInsecureArtworkURLs: true}
	a.ArtworkCache.Client = cdn.Client()
	manager := &fakeSpotifyManager{client: &fakeSpotifyClient{}}
	a.Spotify = manager
	status := spotifyPlayingTrack(true)
	status.Track.AlbumCoverURL = cdn.URL + "/cover.png"
	manager.setStatus(status)
	if got := a.nowPlaying(); got.Cover != "" {
		t.Fatalf("remote cover passed to the Admin: %q", got.Cover)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		got := a.nowPlaying()
		if strings.HasPrefix(got.Cover, "/api/artwork/") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("cover never cached: %+v", got)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestLibraryPlayerStateIsCompactAndAvailableWhileIdle(t *testing.T) {
	a, _ := localTestAPI(t)
	rec := ttsRequest(t, a.Handler(), http.MethodGet, "/api/library/player-state", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("player state: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"playback"`) || !strings.Contains(rec.Body.String(), `"max_volume"`) {
		t.Fatalf("missing player/volume metadata: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"queue"`) {
		t.Fatal("public player polls must not serialize the entire playback queue")
	}
}

func TestLibraryPlayerSeekRejectsInvalidAndIdle(t *testing.T) {
	a, _ := localTestAPI(t)
	h := a.Handler()
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{}`, http.StatusBadRequest},
		{`{"position_ms":-1}`, http.StatusBadRequest},
		{`{"position_ms":1000}`, http.StatusConflict},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/library/player-seek", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("body=%s status=%d want %d: %s", tc.body, rec.Code, tc.status, rec.Body.String())
		}
	}
}

func TestLibraryPlayerSeekUsesSpotifyWhenActive(t *testing.T) {
	a, _ := localTestAPI(t)
	client := &fakeSpotifyClient{}
	manager := &fakeSpotifyManager{client: client}
	a.Spotify = manager
	manager.setStatus(spotifyPlayingTrack(true))
	rec := ttsRequest(t, a.Handler(), http.MethodPost, "/api/library/player-seek", `{"position_ms":5000}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"position_ms":5000`) {
		t.Fatalf("spotify seek failed: %d %s", rec.Code, rec.Body.String())
	}
	rec = ttsRequest(t, a.Handler(), http.MethodPost, "/api/library/player-seek", `{"position_ms":999999}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"position_ms":177000`) {
		t.Fatalf("spotify seek should clamp to track duration: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLibraryPlayerSeekControlsLocalPlayback(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	// The normal runtime ticker fills the duration from the audio backend.
	// A direct controller test advances that ticker explicitly.
	a.Player.Tick()
	rec := ttsRequest(t, a.Handler(), http.MethodPost, "/api/library/player-seek", `{"position_ms":45000}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("local seek: %d %s", rec.Code, rec.Body.String())
	}
	if got := a.Player.Status().Position; got < 44.9 || got > 45.1 {
		t.Fatalf("local playback position should be 45s, got %v", got)
	}
}
