package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestListeningStatusFromChapterHistoryAndManualCorrections(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	album := HomeItem{Provider: "spotify", Title: "Story", PlaybackTarget: &PlaybackTarget{
		Provider: "spotify", Type: "spotify-album", URI: "spotify:album:test"}}
	if err := db.SetSpotifyCache("album-tracks", "test",
		`[{"uri":"spotify:track:one"},{"uri":"spotify:track:two"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	handler := api.Handler()
	resolve := func() ListeningStatus {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"items": []HomeItem{album}})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/listening-status/resolve", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("resolve %d %s", rec.Code, rec.Body.String())
		}
		var payload struct {
			Statuses map[string]ListeningStatus `json:"statuses"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return payload.Statuses[favoriteKey(album)]
	}
	if got := resolve(); got.State != "unheard" || got.ManualStatus != "" {
		t.Fatalf("initial %+v", got)
	}
	for _, id := range []string{"spotify:track:one", "spotify:track:two"} {
		p := store.Progress{Provider: "spotify", MediaID: id, ContextID: "spotify:album:test", DurationMS: 100000}
		p.PositionMS = 50000
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
		if got := resolve(); got.State != "started" {
			t.Fatalf("partial %+v", got)
		}
		p.PositionMS = 100000
		p.Completed = true
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	if got := resolve(); got.State != "completed" || got.Percent != 100 {
		t.Fatalf("complete %+v", got)
	}
	if err := db.SaveProgress(store.Progress{Provider: "spotify", MediaID: "spotify:track:one",
		ContextID: "spotify:album:test", PositionMS: 1000, DurationMS: 100000}); err != nil {
		t.Fatal(err)
	}
	if got := resolve(); got.State != "completed" {
		t.Fatalf("repeat %+v", got)
	}
	mark := func(status string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"item": album, "status": status})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/listening-status/mark", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("mark %d %s", rec.Code, rec.Body.String())
		}
	}
	mark("unheard")
	if got := resolve(); got.State != "unheard" || got.ManualStatus != "unheard" {
		t.Fatalf("unheard override %+v", got)
	}
	mark("completed")
	if got := resolve(); got.State != "completed" || got.ManualStatus != "completed" {
		t.Fatalf("completed override %+v", got)
	}
	mark("")
	if got := resolve(); got.State != "completed" || got.ManualStatus != "" {
		t.Fatalf("automatic detection %+v", got)
	}
}

// Spotify Connect frequently reports the media URI but no album context.
// Known album track membership must still attribute that playback to the
// correct album, without inventing completion of unknown catalogues.
func TestListeningStatusRecognizesSpotifyConnectTracksWithoutAlbumContext(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = db.SetSpotifyCache("album-tracks", "known", `[{"uri":"spotify:track:one"},{"uri":"spotify:track:two"}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	h := api.Handler()
	makeAlbum := func(id string) HomeItem {
		return HomeItem{Provider: "spotify", Title: "Story", PlaybackTarget: &PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: "spotify:album:" + id}}
	}
	resolve := func(album HomeItem) ListeningStatus {
		payload, _ := json.Marshal(map[string]any{"items": []HomeItem{album}})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/api/listening-status/resolve", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		h.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("resolve: %d %s", rec.Code, rec.Body.String())
		}
		var data struct {
			Statuses map[string]ListeningStatus `json:"statuses"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		return data.Statuses[favoriteKey(album)]
	}
	for _, id := range []string{"one", "two"} {
		progress := store.Progress{Provider: "spotify", MediaID: "spotify:track:" + id, ContextID: "spotify:track:" + id, PositionMS: 98000, DurationMS: 100000}
		if err = db.SaveProgress(progress); err != nil {
			t.Fatal(err)
		}
		status := resolve(makeAlbum("known"))
		if id == "one" && (status.State != "started" || status.Percent <= 0) {
			t.Fatalf("first chapter not attributed to album: %+v", status)
		}
		if id == "two" && (status.State != "completed" || status.Percent != 100) {
			t.Fatalf("complete known chapter list not recognized: %+v", status)
		}
	}
	if status := resolve(makeAlbum("unknown")); status.State != "unheard" {
		t.Fatalf("unknown album must not inherit an unrelated track: %+v", status)
	}
}

// Episode status must not be mixed with other providers even when source IDs
// coincide. ARD's show reference is only the parent context, not a media ID.
func TestListeningStatusARDSoundsEpisodesRemainIndependent(t *testing.T) {
	history := []store.ListeningRecord{
		{Provider: "ard-sounds", MediaID: "episode-1", ContextID: "show-1", Completed: true},
		{Provider: "ard-sounds", MediaID: "episode-2", ContextID: "show-1", PositionMS: 20000, DurationMS: 100000},
		{Provider: "podcast", MediaID: "episode-2", ContextID: "other-show", Completed: true},
	}
	mk := func(id string) HomeItem {
		return HomeItem{Provider: "ard-sounds", Title: "Folge", PlaybackTarget: &PlaybackTarget{
			Provider: "ard-sounds", Type: "ard-sounds-episode", ID: id, ContextURI: "show-1"}}
	}
	if state := selectListeningStatus(mk("episode-1"), history, nil).State; state != "completed" {
		t.Fatalf("first episode: %s", state)
	}
	if state := selectListeningStatus(mk("episode-2"), history, nil).State; state != "started" {
		t.Fatalf("second episode: %s", state)
	}
	if state := selectListeningStatus(mk("episode-3"), history, nil).State; state != "unheard" {
		t.Fatalf("third unplayed episode: %s", state)
	}
}
