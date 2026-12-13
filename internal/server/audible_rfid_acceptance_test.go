package server

import (
	"mupibox/internal/store"
	"net/http"
	"testing"
)

func TestAudibleRFIDCanAssignAndResolveSelectedBook(t *testing.T) {
	a, _ := spotifyContentTestAPI(t, http.NewServeMux())
	a.audibleLibrary = []audibleSyncItem{{ASIN: "B012TEST42", Title: "Nachtland"}}
	w := ttsRequest(t, a.Handler(), http.MethodPost, "/api/admin/rfid/bindings", "{\"tag_uid\":\"ABCDEF12\",\"target_type\":\"audible-book\",\"target_id\":\"B012TEST42\"}")
	if w.Code != http.StatusOK {
		t.Fatalf("RFID binding returned %d: %s", w.Code, w.Body.String())
	}
	label, found := a.resolveRFIDBindingLabel(store.RFIDBinding{TargetType: "audible-book", TargetID: "B012TEST42"})
	if !found || label != "Audible · Nachtland" {
		t.Fatalf("label %q, resolved %t", label, found)
	}
	target, err := a.resolveRFIDTarget(store.RFIDBinding{TargetType: "audible-book", TargetID: "B012TEST42"})
	if err != nil || target.Type != "audible-book" || target.ID != "B012TEST42" {
		t.Fatalf("unexpected target %#v: %v", target, err)
	}
	if cap := CapabilitiesForKind("audible-book"); !cap.CanBindRFID || !cap.CanPlay {
		t.Fatalf("book capabilities %#v", cap)
	}
	if cap := CapabilitiesForKind("audible-collection"); cap.CanBindRFID {
		t.Fatal("collections must not be RFID-bindable")
	}
}
