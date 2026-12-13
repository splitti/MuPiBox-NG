package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"mupibox/internal/library"
	"mupibox/internal/store"
)

// A NAS album's 42 MP3s are already in the library index, even when the
// listening table has just 17 entries. The denominator must not be 17.
func TestListeningHistoryNASUsesFullCatalogueNotJustPlayedChapters(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	folder := library.Folder{ID: "nas-book", Name: "Wetterelefant", Source: "nas:media:"}
	for i := 1; i <= 42; i++ {
		id := fmt.Sprintf("chapter-%03d", i)
		folder.Tracks = append(folder.Tracks, library.Track{ID: id, Title: id})
		if i > 17 {
			continue
		}
		p := store.Progress{Provider: "nas", MediaID: id, ContextID: folder.ID, ContextTitle: folder.Name, DurationMS: 60000, PositionMS: 30000}
		if i <= 16 {
			p.PositionMS = 60000
			p.Completed = true
		}
		if err := db.SaveProgress(p); err != nil {
			t.Fatal(err)
		}
	}
	contexts, err := db.ListListeningContexts(20)
	if err != nil || len(contexts) != 1 || contexts[0].Tracks != 17 || contexts[0].Completed != 16 {
		t.Fatalf("raw history %+v: %v", contexts, err)
	}
	records, err := db.ListListeningHistory()
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: &library.Library{Folders: []library.Folder{folder}}}
	contexts = api.listeningContextsWithCatalogue(contexts, records)
	if got := contexts[0]; got.Tracks != 42 || got.Completed != 16 || !got.TotalKnown {
		t.Fatalf("history must show 16 of 42 real MP3s, got %+v", got)
	}
}

// Sticky album completion must not outlive discovery of more unplayed chapters.
func TestListeningStatusInvalidatesPrematureNASCompletion(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	folder := library.Folder{ID: "nas-book", Source: "nas:media:"}
	for i := 1; i <= 42; i++ {
		id := fmt.Sprintf("chapter-%03d", i)
		folder.Tracks = append(folder.Tracks, library.Track{ID: id})
		if i <= 17 {
			if err := db.SaveProgress(store.Progress{Provider: "nas", MediaID: id, ContextID: folder.ID, PositionMS: 60000, DurationMS: 60000, Completed: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	item := HomeItem{Provider: "nas-library", Title: "Book", PlaybackTarget: &PlaybackTarget{Provider: "nas-library", Type: "local-folder", ID: folder.ID}}
	key := favoriteKey(item)
	if err := db.RememberCompletedAlbum(key); err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db, Library: &library.Library{Folders: []library.Folder{folder}}}
	h := api.Handler()
	payload, _ := json.Marshal(map[string]any{"items": []HomeItem{item}})
	req := httptest.NewRequest(http.MethodPost, "/api/listening-status/resolve", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp := httptest.NewRecorder()
	h.ServeHTTP(resp, req)
	if resp.Code != 200 {
		t.Fatalf("resolve: %d %s", resp.Code, resp.Body.String())
	}
	var result struct {
		Statuses map[string]ListeningStatus `json:"statuses"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if got := result.Statuses[key]; got.State != "started" || got.Percent == 100 {
		t.Fatalf("premature green completion: %+v", got)
	}
	sticky, err := db.ListeningCompletedAlbums()
	if err != nil || sticky[key] {
		t.Fatalf("stale completion survived: %v %v", sticky, err)
	}
}

func TestListeningContextUnknownCatalogueIsNotMarkedComplete(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveProgress(store.Progress{Provider: "nas", MediaID: "chapter-1", ContextID: "missing-library-folder", PositionMS: 50000, DurationMS: 50000, Completed: true}); err != nil {
		t.Fatal(err)
	}
	contexts, err := db.ListListeningContexts(10)
	if err != nil {
		t.Fatal(err)
	}
	api := &API{Store: db}
	got := api.listeningContextsWithCatalogue(contexts, nil)[0]
	if got.Tracks != 1 || got.Completed != 1 || got.TotalKnown {
		t.Fatalf("unverified total was presented as catalogue: %+v", got)
	}
}
