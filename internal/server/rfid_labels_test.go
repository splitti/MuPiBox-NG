package server

import (
	"net/http"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestRFIDBindingCreateAcceptsSpotifyAlbumAndPlaylist(t *testing.T) {
	a, _ := spotifyContentTestAPI(t, http.NewServeMux())
	for i, targetType := range []string{"spotify-album", "spotify-playlist"} {
		body := `{"tag_uid":"AAAA0` + string(rune('1'+i)) + `","target_type":"` + targetType + `","target_id":"id-` + targetType + `"}`
		w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", body)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", targetType, w.Code, w.Body.String())
		}
	}
}

func TestRFIDBindingCreateRejectsSpotifyArtistTargetViaHTTP(t *testing.T) {
	a, _ := spotifyContentTestAPI(t, http.NewServeMux())
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", `{"tag_uid":"AABBCC","target_type":"spotify-artist","target_id":"artist-1"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 rejecting a new artist rfid target, got %d: %s", w.Code, w.Body.String())
	}
}

func TestResolveRFIDBindingLabelLocalFolder(t *testing.T) {
	a, folderID := localTestAPI(t)
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "local-folder", TargetID: folderID})
	if !resolvable || !strings.HasPrefix(label, "Lokal · ") {
		t.Fatalf("expected a resolved local label, got %q resolvable=%v", label, resolvable)
	}
}

func TestResolveRFIDBindingLabelFallsBackForUnknownLocalFolder(t *testing.T) {
	a, _ := localTestAPI(t)
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "local-folder", TargetID: "does-not-exist"})
	if resolvable {
		t.Fatal("expected an unknown folder id to be unresolvable")
	}
	if label != "Lokal · does-not-exist" {
		t.Fatalf("expected the raw id in the fallback label, got %q", label)
	}
}

func TestResolveRFIDBindingLabelSpotifyAlbumUsesAddedItemDisplayName(t *testing.T) {
	a, db := spotifyContentTestAPI(t, http.NewServeMux())
	item, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "row-1", ProviderType: "album", ProviderID: "album-42", ProviderName: "Original Name", DisplayName: "Die drei Fragezeichen Kids",
	})
	if err != nil {
		t.Fatal(err)
	}
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "spotify-album", TargetID: item.ProviderID})
	if !resolvable || label != "Spotify · Die drei Fragezeichen Kids" {
		t.Fatalf("expected the human-readable spotify label, got %q resolvable=%v", label, resolvable)
	}
}

func TestResolveRFIDBindingLabelSpotifyFallsBackWhenNeverAdded(t *testing.T) {
	a, _ := spotifyContentTestAPI(t, http.NewServeMux())
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "spotify-playlist", TargetID: "unknown-playlist"})
	if resolvable {
		t.Fatal("expected an unresolvable spotify target when never added as content")
	}
	if label != "Spotify · unknown-playlist" {
		t.Fatalf("expected the raw id fallback, got %q", label)
	}
}

// TestResolveRFIDBindingLabelResolvesLegacyArtistTargetTypeByLabel covers
// the server-side label resolver for a binding shaped exactly like the
// legacy (pre-exclusion-rule) rows internal/store's
// TestLegacyArtistBindingRemainsReadable persists directly -- an artist
// target_type is still labelled correctly here, it is only rejected at
// creation/retarget time (see resolveRFIDBindingLabel and
// bindableRFIDTargetTypes).
func TestResolveRFIDBindingLabelResolvesLegacyArtistTargetTypeByLabel(t *testing.T) {
	a, db := spotifyContentTestAPI(t, http.NewServeMux())
	if _, err := db.InsertSpotifyContentItem(store.SpotifyContentItem{
		RowID: "row-1", ProviderType: "artist", ProviderID: "artist-legacy", ProviderName: "Die drei ??? Kids", DisplayName: "Die drei Fragezeichen Kids",
	}); err != nil {
		t.Fatal(err)
	}
	label, resolvable := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "spotify-artist", TargetID: "artist-legacy"})
	if !resolvable || label != "Spotify · Die drei Fragezeichen Kids" {
		t.Fatalf("unexpected legacy artist binding label: %q resolvable=%v", label, resolvable)
	}
}

func TestAudibleRFIDBindingResolvesToBookAndDisplaysTitle(t *testing.T) {
	a, _ := spotifyContentTestAPI(t, http.NewServeMux())
	a.audibleLibrary = []audibleSyncItem{{ASIN: "B012TEST42", Title: "Nachtland"}}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", `{"tag_uid":"ABCDEF12","target_type":"audible-book","target_id":"B012TEST42"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected Audible RFID binding to be accepted, got %d: %s", w.Code, w.Body.String())
	}
	label, ok := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "audible-book", TargetID: "B012TEST42"})
	if !ok || label != "Audible · Nachtland" {
		t.Fatalf("expected resolved Audible book title, got %q, %v", label, ok)
	}
	target, err := a.resolveRFIDTarget(store.RFIDBinding{TargetType: "audible-book", TargetID: "B012TEST42"})
	if err != nil || target.Type != "audible-book" || target.ID != "B012TEST42" {
		t.Fatalf("unexpected Audible playback target: %#v, %v", target, err)
	}
	missing, ok := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "audible-book", TargetID: "UNKNOWN"})
	if ok || missing != "Audible · UNKNOWN" {
		t.Fatalf("expected fallback for missing book, got %q, %v", missing, ok)
	}
}
