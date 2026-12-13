package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

type albumPlayCapture struct {
	mu    sync.Mutex
	plays []map[string]any
	seeks []int64
}

func (c *albumPlayCapture) snapshot() ([]map[string]any, []int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.plays...), append([]int64(nil), c.seeks...)
}

func newSpotifyAlbumResumeFixture(t *testing.T, username string) (*API, *store.Store, *albumPlayCapture, func()) {
	t.Helper()
	capture := &albumPlayCapture{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"username": username, "device_id": "box", "play_origin": "mupibox", "stopped": false, "paused": false,
				"buffering": false, "volume": 30, "volume_steps": 100,
				"track": map[string]any{"uri": "spotify:track:chapter7", "name": "Chapter 7", "album_name": "Fairy Tales",
					"artist_names": []string{"Author"}, "position": 90_000, "duration": 300_000},
			})
		case "/player/play":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("play decode: %v", err)
			}
			capture.mu.Lock()
			capture.plays = append(capture.plays, body)
			capture.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/player/seek":
			var body struct {
				Position int64 `json:"position"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("seek decode: %v", err)
			}
			capture.mu.Lock()
			capture.seeks = append(capture.seeks, body.Position)
			capture.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected spotify request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	db, err := store.Open(":memory:")
	if err != nil {
		upstream.Close()
		t.Fatal(err)
	}
	return &API{Store: db, Spotify: spotify.NewManager(upstream.URL)}, db, capture, func() { upstream.Close(); db.Close() }
}

func TestSpotifyAlbumTileResumesMostRecentChapterWithoutRestart(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "kid")
	defer done()
	checkpoint := store.Progress{Provider: "spotify", AccountID: "kid", MediaID: "spotify:track:chapter7",
		ContextID: "spotify:album:fairy", PositionMS: 90_000, DurationMS: 300_000,
		UpdatedAt: time.Now().Add(-2 * time.Minute)}
	if err := db.SaveProgress(checkpoint); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy",
	}); err != nil {
		t.Fatal(err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["uri"] != "spotify:album:fairy" ||
		plays[0]["skip_to_uri"] != "spotify:track:chapter7" {
		t.Fatalf("album resume must preserve chapter queue and select saved chapter: %v", plays)
	}
	if len(seeks) != 1 || seeks[0] != 90_000 {
		t.Fatalf("saved chapter must seek to 90s without resetting: %v", seeks)
	}
}

func TestSpotifyAlbumTileExplicitRestartStartsAtBeginning(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "kid")
	defer done()
	if err := db.SaveProgress(store.Progress{Provider: "spotify", AccountID: "kid",
		MediaID: "spotify:track:chapter7", ContextID: "spotify:album:fairy",
		PositionMS: 90_000, DurationMS: 300_000}); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy", Restart: true,
	}); err != nil {
		t.Fatal(err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["skip_to_uri"] != nil {
		t.Fatalf("explicit restart selected chapter: %v", plays)
	}
	if len(seeks) != 1 || seeks[0] != 0 {
		t.Fatalf("explicit restart did not seek zero: %v", seeks)
	}
}

func TestSpotifyAlbumTileNeverResumesForeignAccount(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "another-user")
	defer done()
	if err := db.SaveProgress(store.Progress{Provider: "spotify", AccountID: "kid",
		MediaID: "spotify:track:chapter7", ContextID: "spotify:album:fairy",
		PositionMS: 90_000, DurationMS: 300_000}); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy",
	}); err != nil {
		t.Fatal(err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["skip_to_uri"] != nil {
		t.Fatalf("must not use other account's chapter: %v", plays)
	}
	if len(seeks) != 1 || seeks[0] != 0 {
		t.Fatalf("must start at beginning: %v", seeks)
	}
}

// A Spotify Connect session can save the right chapter without an album
// context (e.g. when started from the Spotify app). The "Started" tab still
// detects the album via cached track membership, and "Resume" knows the
// chapter. A normal album tap must use that same checkpoint, not start at 0.
func TestSpotifyAlbumTileResumesProgressWithoutAlbumContext(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "kid")
	defer done()
	if err := db.SetSpotifyCache("album-tracks", "fairy",
		`[{"uri":"spotify:track:chapter1"},{"uri":"spotify:track:chapter7"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	p := store.Progress{Provider: "spotify", AccountID: "kid",
		MediaID: "spotify:track:chapter7", ContextID: "spotify:track:chapter7",
		PositionMS: 90000, DurationMS: 300000}
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy",
	}); err != nil {
		t.Fatal(err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["skip_to_uri"] != p.MediaID ||
		len(seeks) != 1 || seeks[0] != p.PositionMS {
		t.Fatalf("Started album should use the Resume checkpoint: plays=%v seeks=%v", plays, seeks)
	}
}

// Spotify can report an empty username while no active playback session has
// been established; "Fortsetzen" still has a saved account ID. Do not silently
// rewind when the matching album has exactly one candidate account.
func TestSpotifyAlbumTileResumesWhenCurrentSpotifyUsernameMissing(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "")
	defer done()
	p := store.Progress{Provider: "spotify", AccountID: "kid",
		MediaID: "spotify:track:chapter7", ContextID: "spotify:album:fairy",
		PositionMS: 90000, DurationMS: 300000}
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	if err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy",
	}); err != nil {
		t.Fatal(err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["skip_to_uri"] != p.MediaID ||
		len(seeks) != 1 || seeks[0] != p.PositionMS {
		t.Fatalf("missing active username must not discard unique saved checkpoint: plays=%v seeks=%v", plays, seeks)
	}
}

// End-to-end regression for the exact user report: the same Spotify chapter
// appears as "Angefangen" and in "Fortsetzen", but tapping the album card
// previously restarted it at 0:00 because its saved context was the track.
func TestStartedTabAndResumeRowUseSameSpotifyCheckpoint(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "kid")
	defer done()
	const albumURI = "spotify:album:fairy"
	if err := db.SetSpotifyCache("album-tracks", "fairy",
		`[{"uri":"spotify:track:chapter1"},{"uri":"spotify:track:chapter7"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	p := store.Progress{Provider: "spotify", AccountID: "kid",
		MediaID: "spotify:track:chapter7", ContextID: "spotify:track:chapter7",
		Title: "Kapitel 7", ContextTitle: "Hörspiel", PositionMS: 90000, DurationMS: 300000}
	if err := db.SaveProgress(p); err != nil {
		t.Fatal(err)
	}
	album := HomeItem{Title: "Hörspiel", Provider: "spotify",
		PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: albumURI}}
	history, err := db.ListListeningHistory()
	if err != nil {
		t.Fatal(err)
	}
	if got := selectListeningStatus(album, history, api.listeningTrackIDs(album)); got.State != "started" {
		t.Fatalf("album should appear in Angefangen; got %+v", got)
	}
	resumes := api.buildResumeItems(10)
	found := false
	for _, item := range resumes {
		if item.ResumeTarget != nil && item.ResumeTarget.MediaID == p.MediaID {
			found = true
			if item.ResumeTarget.ContextID != albumURI || item.ResumeTarget.PositionMS != 90000 {
				t.Fatalf("Fortsetzen target mismatch: %+v", item.ResumeTarget)
			}
		}
	}
	if !found {
		t.Fatalf("Fortsetzen does not show the stored checkpoint: %+v", resumes)
	}
	handler := api.Handler()
	payload, _ := json.Marshal(*album.PlaybackTarget)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/content/play", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tapping started album returned HTTP %d: %s", rec.Code, rec.Body.String())
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 1 || plays[0]["skip_to_uri"] != p.MediaID ||
		len(seeks) != 1 || seeks[0] != p.PositionMS {
		t.Fatalf("Angefangen must use Fortsetzen position, plays=%v seeks=%v", plays, seeks)
	}
}

func TestSpotifyAlbumTileRejectsAmbiguousAccountsWhenSpotifyUsernameMissing(t *testing.T) {
	api, db, capture, done := newSpotifyAlbumResumeFixture(t, "")
	defer done()
	for _, account := range []string{"child-one", "child-two"} {
		if err := db.SaveProgress(store.Progress{Provider: "spotify", AccountID: account,
			MediaID: "spotify:track:chapter7", ContextID: "spotify:album:fairy",
			PositionMS: 90000, DurationMS: 300000}); err != nil {
			t.Fatal(err)
		}
	}
	err := api.ExecutePlaybackTarget(context.Background(), PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fairy",
	})
	if err == nil || !strings.Contains(err.Error(), "Spotify account is not known") {
		t.Fatalf("ambiguous account must be rejected, got: %v", err)
	}
	plays, seeks := capture.snapshot()
	if len(plays) != 0 || len(seeks) != 0 {
		t.Fatalf("account ambiguity must not start from zero: plays=%v seeks=%v", plays, seeks)
	}
}
