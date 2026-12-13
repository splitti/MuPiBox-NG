package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mupibox/internal/audio"
	"mupibox/internal/core"
	"mupibox/internal/library"
	"mupibox/internal/providers/spotify"
	"mupibox/internal/store"
)

func localTestAPI(t *testing.T) (*API, string) {
	t.Helper()
	dir := t.TempDir()
	booksDir := filepath.Join(dir, "books")
	if err := os.Mkdir(booksDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(booksDir, "track.wav"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(dir)
	if err != nil {
		t.Fatal(err)
	}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { player.Close() })
	folderID := lib.Folders[0].ID
	return &API{Player: player, Library: lib}, folderID
}

func TestExecutePlaybackTargetLocalFolderStartsPlayback(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folderID}); err != nil {
		t.Fatal(err)
	}
	if state := a.Player.Status().State; state != "playing" {
		t.Fatalf("expected playing, got %q", state)
	}
}

func TestExecutePlaybackTargetUnknownTypeFails(t *testing.T) {
	a, _ := localTestAPI(t)
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "carrier-pigeon", ID: "x"}); err == nil {
		t.Fatal("expected an error for an unknown target type")
	}
}

func TestExecutePlaybackTargetSpotifyPausesLocalFirst(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().State != "playing" {
		t.Fatal("expected local playback to have started as a precondition")
	}

	var calls []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		if r.URL.Path == "/status" {
			_, _ = w.Write([]byte(externallyPlayingStatus))
		}
	}))
	defer upstream.Close()
	a.Spotify = spotify.NewManager(upstream.URL)

	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "spotify-album", ID: "abc123"}); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().State == "playing" {
		t.Fatal("expected local playback to be paused before Spotify starts")
	}
	if !containsSuffix(calls, "/player/play") {
		t.Fatalf("expected a play call, got %v", calls)
	}
}

func TestSpotifyURIForTargetBuildsCorrectContextURIs(t *testing.T) {
	cases := []struct{ targetType, id, want string }{
		{"spotify-artist", "A1", "spotify:artist:A1"},
		{"spotify-album", "B2", "spotify:album:B2"},
		{"spotify-playlist", "C3", "spotify:playlist:C3"},
		{"spotify-show", "S4", "spotify:show:S4"},
		{"spotify-episode", "E5", "spotify:episode:E5"},
	}
	for _, c := range cases {
		got, ok := spotifyURIForTarget(PlaybackTarget{Type: c.targetType, ID: c.id})
		if !ok || got != c.want {
			t.Fatalf("spotifyURIForTarget(%q,%q) = %q,%v want %q", c.targetType, c.id, got, ok, c.want)
		}
	}
	if got, ok := spotifyURIForTarget(PlaybackTarget{Type: "spotify-track", ID: "ignored", URI: "spotify:episode:override"}); !ok || got != "spotify:episode:override" {
		t.Fatalf("explicit Spotify URI must win, got %q,%v", got, ok)
	}
	if _, ok := spotifyURIForTarget(PlaybackTarget{Type: "local-folder", ID: "x"}); ok {
		t.Fatal("expected local-folder not to resolve to a spotify uri")
	}
}

func containsSuffix(calls []string, suffix string) bool {
	for _, c := range calls {
		if strings.HasSuffix(c, suffix) {
			return true
		}
	}
	return false
}

// --- ExecuteTransport ---

func TestExecuteTransportRoutesToLocalWhenSpotifyInactive(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := a.ExecuteTransport(context.Background(), CommandPlayPause); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().State != "paused" {
		t.Fatalf("expected local toggle to pause, got %q", a.Player.Status().State)
	}
	startVolume := a.Player.Status().Volume
	if err := a.ExecuteTransport(context.Background(), CommandVolumeUp); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().Volume != startVolume+a.transportVolumeStep() {
		t.Fatalf("expected volume up by %d, got %d -> %d", a.transportVolumeStep(), startVolume, a.Player.Status().Volume)
	}
	if err := a.ExecuteTransport(context.Background(), CommandVolumeDown); err != nil {
		t.Fatal(err)
	}
	if a.Player.Status().Volume != startVolume {
		t.Fatalf("expected volume back to %d, got %d", startVolume, a.Player.Status().Volume)
	}
}

func TestExecuteTransportRoutesToSpotifyWhenActive(t *testing.T) {
	status := externallyPlayingStatus
	var nextCalls int
	base := spotifyFixtureServer(t, &status)
	mux := http.NewServeMux()
	mux.Handle("/", base.Config.Handler)
	mux.HandleFunc("/player/next", func(w http.ResponseWriter, r *http.Request) { nextCalls++ })
	upstream := httptest.NewServer(mux)
	defer upstream.Close()
	m := spotify.NewManager(upstream.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	waitForSpotifyStatus(t, m)

	a := &API{Spotify: m}
	if !a.spotifyActive() {
		t.Fatal("expected spotifyActive() true for a connected, playing status")
	}
	if err := a.ExecuteTransport(context.Background(), CommandNext); err != nil {
		t.Fatal(err)
	}
	if nextCalls != 1 {
		t.Fatalf("expected exactly one /player/next call, got %d", nextCalls)
	}
}

func waitForSpotifyStatus(t *testing.T, m *spotify.Manager) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if m.Status().Connected {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("spotify manager never picked up the initial status")
}

func TestExecuteTransportFailsWithoutAnyBackend(t *testing.T) {
	a := &API{}
	if err := a.ExecuteTransport(context.Background(), CommandPlayPause); err == nil {
		t.Fatal("expected an error with neither Player nor Spotify configured")
	}
}

func TestExecuteTransportUnknownCommandFails(t *testing.T) {
	a, folderID := localTestAPI(t)
	if err := a.Player.Execute(core.Command{Action: "folder", FolderID: folderID}); err != nil {
		t.Fatal(err)
	}
	if err := a.ExecuteTransport(context.Background(), TransportCommand("teleport")); err == nil {
		t.Fatal("expected an error for an unknown transport command")
	}
}

func TestExecutePlaybackTargetLocalFolderPreservesCustomCover(t *testing.T) {
	a, folderID := localTestAPI(t)
	want := "/api/artwork/custom-local.png"
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: "local-library", Type: "local-folder", ID: folderID, Cover: want}); err != nil {
		t.Fatal(err)
	}
	if got := a.Player.Status().Cover; got != want {
		t.Fatalf("custom local cover lost during generic playback: got %q want %q", got, want)
	}
}

func TestPhase28ExecutePlaybackTargetLocalPlaylist(t *testing.T) {
	root := t.TempDir()
	// The playlist collects tracks from two folders; a list of only its own
	// folder's files would just order that folder instead.
	for _, dir := range []string{"A", "B"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "A", "one.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "B", "two.mp3"), []byte("audio"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Mix.m3u"), []byte("B/two.mp3\nA/one.mp3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := library.Scan(root)
	if err != nil {
		t.Fatal(err)
	}
	playlistID := ""
	for _, folder := range lib.Folders {
		if folder.Kind == "playlist" {
			playlistID = folder.ID
			break
		}
	}
	if playlistID == "" {
		t.Fatal("playlist was not indexed")
	}
	player, err := core.New(lib, &audio.Simulated{}, 60)
	if err != nil {
		t.Fatal(err)
	}
	defer player.Close()
	a := &API{Library: lib, Player: player}
	if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Provider: "local-library", Type: "local-playlist", ID: playlistID}); err != nil {
		t.Fatal(err)
	}
	status := player.Status()
	if status.FolderID != playlistID || len(status.Queue) != 2 {
		t.Fatalf("playlist playback status=%#v", status)
	}
}

func TestExecutePlaybackTargetAudibleBookUsesProviderPlayback(t *testing.T) {
	a := &API{}
	err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "audible-book", ID: "B012TEST42"})
	if err == nil || err.Error() != "player unavailable" {
		t.Fatalf("expected Audible playback path (player unavailable), got %v", err)
	}
}

func TestLocalFolderUILaunchResumesSavedChapter(t *testing.T) {
	for _, tc := range []struct {
		name         string
		direct       bool
		restart      bool
		disabled     bool
		hardware     bool
		wantIndex    int
		wantPosition float64
	}{
		{"content", false, false, false, false, 1, 65},
		{"direct", true, false, false, false, 1, 65},
		{"explicit-restart", false, true, false, false, 0, 0},
		{"resume-disabled", false, false, true, false, 0, 0},
		{"hardware-unchanged", false, false, false, true, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"01.wav", "02.wav", "03.wav"} {
				if err := os.WriteFile(filepath.Join(dir, name), nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			lib, err := library.Scan(dir)
			if err != nil {
				t.Fatal(err)
			}
			player, err := core.New(lib, &audio.Simulated{}, 60)
			if err != nil {
				t.Fatal(err)
			}
			db, err := store.Open(":memory:")
			if err != nil {
				player.Close()
				t.Fatal(err)
			}
			defer db.Close()
			defer player.Close()
			player.SetProgressRepository(db)
			a := &API{Player: player, Library: lib, Store: db}
			folder := lib.Folders[0]
			if len(folder.Tracks) != 3 {
				t.Fatalf("expected 3 tracks, got %d", len(folder.Tracks))
			}
			// Stale saved index must not win over stable media identity.
			if err := db.SaveProgress(store.Progress{Provider: "local", ContextID: folder.ID, MediaID: folder.Tracks[1].ID, ItemIndex: 0, PositionMS: 65000, DurationMS: 180000}); err != nil {
				t.Fatal(err)
			}
			if tc.disabled {
				settings, err := db.EnsureBoxSettings(store.BoxSettings{Language: "de", AdminLanguage: "de", Audio: store.AudioSettings{StartupVolume: 20, MaxVolume: 60}, Display: store.DisplaySettings{Brightness: 80}, Theme: "modern-dark"})
				if err != nil {
					t.Fatal(err)
				}
				settings.Player.ResumePositions = "off"
				if err := db.SaveBoxSettings(settings); err != nil {
					t.Fatal(err)
				}
			}
			if tc.hardware {
				if err := a.ExecutePlaybackTarget(context.Background(), PlaybackTarget{Type: "local-folder", ID: folder.ID}); err != nil {
					t.Fatal(err)
				}
			} else {
				path := "/api/content/play"
				payload := fmt.Sprintf(`{"type":"local-folder","id":%q,"restart":%t}`, folder.ID, tc.restart)
				if tc.direct {
					path = "/api/command"
					payload = fmt.Sprintf(`{"action":"folder","folder_id":%q,"restart":%t}`, folder.ID, tc.restart)
				}
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
				req.Header.Set("Content-Type", "application/json")
				rec := httptest.NewRecorder()
				a.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
				}
			}
			st := player.Status()
			if st.Index != tc.wantIndex || st.Position != tc.wantPosition || len(st.Queue) != 3 {
				t.Fatalf("wrong resumed state: index=%d position=%g queue=%d", st.Index, st.Position, len(st.Queue))
			}
		})
	}
}
