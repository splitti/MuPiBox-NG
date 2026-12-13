package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"mupibox/internal/store"
)

// The native browse API uses ProviderContentItem, while the listening-status
// resolver deliberately accepts only HomeItem. Sending a browse item directly
// used to produce HTTP 400 whenever an artist's albums were opened.
func TestListeningStatusResolveExpectsNormalizedBrowseItems(t *testing.T) {
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	handler := (&API{Store: db}).Handler()
	send := func(items any) *httptest.ResponseRecorder {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"items": items})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/listening-status/resolve", bytes.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	target := &PlaybackTarget{Provider: "spotify", Type: "spotify-album", URI: "spotify:album:fabi"}
	raw := map[string]any{
		"id": "fabi", "provider": "spotify", "display_name": "Fabi Fuchs",
		"provider_type": "album", "parent_id": "artist", "playback_target": target,
	}
	if got := send([]any{raw}); got.Code != http.StatusBadRequest {
		t.Fatalf("raw ProviderContentItem should be rejected, got %d: %s", got.Code, got.Body.String())
	}

	normalized := HomeItem{ID: "fabi", Provider: "spotify", Kind: "spotify-album",
		Title: "Fabi Fuchs", PlaybackTarget: target}
	got := send([]HomeItem{normalized})
	if got.Code != http.StatusOK {
		t.Fatalf("normalized HomeItem should resolve, got %d: %s", got.Code, got.Body.String())
	}
	var data struct {
		Statuses map[string]ListeningStatus `json:"statuses"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	key := favoriteKey(normalized)
	if value, ok := data.Statuses[key]; !ok || value.State != "unheard" {
		t.Fatalf("expected unheard status under %q; got %+v", key, data.Statuses)
	}
}
