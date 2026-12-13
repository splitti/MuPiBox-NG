package server

import (
	"net/http"
	"strings"
	"testing"

	"mupibox/internal/store"
)

func TestRFIDNavigationRowNeverBindsCollection(t *testing.T) {
	a, _ := rfidTestAPIWithFactory(t)
	nav := store.Navigation{Categories: []store.Category{{
		ID: "stories", Labels: map[string]string{"de": "Hörspiele"},
		Rows: []store.Row{
			{ID: "nemo", Provider: "local-library", SourceType: "path", SourceRef: "Findet Nemo"},
			{ID: "mixed", Provider: "mixed-collection", SourceType: "rows", SourceRef: `["nemo"]`, Collection: true, Labels: map[string]string{"de": "Nemos Abenteuer"}},
			{ID: "wrapped", Provider: "local-library", SourceType: "path", SourceRef: "Findet Nemo", Collection: true, Labels: map[string]string{"de": "Lokale Sammlung"}},
			{ID: "podcast", Provider: "podcast", SourceType: "feed", SourceRef: "https://example.com/podcast.xml"},
			{ID: "root", Provider: "local-library", SourceType: "library"},
			{ID: "resume", Provider: "resume-list", SourceType: "limit", SourceRef: "10"},
		},
	}}}
	if err := a.Store.SaveNavigation(nav); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"mixed", "wrapped", "root", "resume"} {
		t.Run(target, func(t *testing.T) {
			if _, err := a.resolveNavigationRowTarget(target); err == nil {
				t.Fatalf("navigation-row %q was incorrectly accepted", target)
			}
			body := `{"tag_uid":"A1B2C3","target_type":"navigation-row","target_id":"` + target + `"}`
			w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", body)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected HTTP 400 for %s, got %d: %s", target, w.Code, w.Body.String())
			}
		})
	}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings",
		`{"tag_uid":"A1B2C3","target_type":"mixed-collection","target_id":"mixed"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("direct collection target must be rejected, got %d: %s", w.Code, w.Body.String())
	}

	// A podcast is an individual, explicitly supported navigational target.
	w = ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings",
		`{"tag_uid":"A1B2C3","target_type":"navigation-row","target_id":"podcast"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("podcast binding must be allowed, got %d: %s", w.Code, w.Body.String())
	}
	target, err := a.resolveRFIDTarget(store.RFIDBinding{TargetType: "navigation-row", TargetID: "podcast"})
	if err != nil || target.Type != "podcast-feed" {
		t.Fatalf("expected single podcast feed target, got %#v err=%v", target, err)
	}
	// PUT must enforce the same restriction and preserve a good binding.
	w = ttsRequest(t, a.Handler(), http.MethodPut, "/api/admin/rfid/bindings/rfid-A1B2C3",
		`{"target_type":"navigation-row","target_id":"mixed"}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 on collection retarget, got %d: %s", w.Code, w.Body.String())
	}
	stored, found, err := a.Store.GetRFIDBindingByTagUID("A1B2C3")
	if err != nil || !found || stored.TargetID != "podcast" {
		t.Fatalf("rejected PUT changed binding: %#v, found=%t, err=%v", stored, found, err)
	}

	// An old binding pointing at a collection must not be accidentally
	// interpreted as an album/path or bypass restrictions when scanned.
	if _, err := a.Store.CreateRFIDBinding("", "D1E2F3", "navigation-row", "mixed"); err != nil {
		t.Fatal(err)
	}
	if _, err := a.resolveRFIDTarget(store.RFIDBinding{TargetType: "navigation-row", TargetID: "mixed"}); err == nil || !strings.Contains(err.Error(), "collection") {
		t.Fatalf("legacy mixed-collection binding unexpectedly playable: %v", err)
	}
}
