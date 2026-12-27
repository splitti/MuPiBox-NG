package classicmigration

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"mupibox/internal/store"
)

func TestDeferredSpotifyResume(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const album = "ABCDEFGHIJKLMNOPQRSTUV"
	const track = "abcdefghijklmnopqrstuv"
	if err = s.SetSpotifyCache("album-tracks", album, `[{"id":"abcdefghijklmnopqrstuv","name":"Kapitel","track_number":2,"disc_number":1,"duration_ms":90000}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	report := []profileExport{{ClassicID: "main", Pending: []map[string]any{{"type": "spotify", "id": album, "title": "Book", "resumespotifytrack_number": float64(2), "resumespotifyprogress_ms": float64(30000), "resumespotifyduration_ms": float64(90000)}}}}
	raw, _ := json.Marshal(report)
	got, err := ResolveSpotifyReport(s, bytes.NewReader(raw), "main", "test-account")
	if err != nil || got.Imported != 1 {
		t.Fatalf("import: %+v %v", got, err)
	}
	p, found, err := s.LoadProgress("spotify", "test-account", "spotify:track:"+track)
	if err != nil || !found || p.PositionMS != 30000 || p.ContextID != "spotify:album:"+album {
		t.Fatalf("progress: %+v %v %v", p, found, err)
	}
	got, err = ResolveSpotifyReport(s, bytes.NewReader(raw), "main", "test-account")
	if err != nil || got.Imported != 0 || got.Conflicts != 1 {
		t.Fatalf("repeat: %+v %v", got, err)
	}
	if err = s.SetSpotifyCache("album-tracks", album, `[{"id":"abcdefghijklmnopqrstuv","track_number":2,"disc_number":1,"duration_ms":90000},{"id":"1234567890123456789012","track_number":2,"disc_number":2,"duration_ms":90000}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	got, err = ResolveSpotifyReport(s, bytes.NewReader(raw), "main", "another-account")
	if err != nil || got.Imported != 0 || got.Unresolved != 1 {
		t.Fatalf("ambiguity: %+v %v", got, err)
	}
}

// On a shared box the position belongs to the child's profile only.
func TestDeferredSpotifyResumeStaysInTheProfile(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "target.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	const album, uri = "ABCDEFGHIJKLMNOPQRSTUV", "spotify:track:abcdefghijklmnopqrstuv"
	if err = s.SetSpotifyCache("album-tracks", album, `[{"id":"abcdefghijklmnopqrstuv","name":"Kapitel","track_number":2,"disc_number":1,"duration_ms":90000}]`, time.Hour); err != nil {
		t.Fatal(err)
	}
	pending := []map[string]any{{"type": "spotify", "id": album, "resumespotifytrack_number": float64(2), "resumespotifyprogress_ms": float64(30000), "resumespotifyduration_ms": float64(90000)}}
	raw, _ := json.Marshal([]profileExport{{ClassicID: "main", NGID: "main", Pending: pending}, {ClassicID: "kid", NGID: "kid", Pending: pending}, {ClassicID: "old", Stored: true, Pending: pending}})
	if _, err = ResolveSpotifyReport(s, bytes.NewReader(raw), "kid", "account"); err == nil {
		t.Fatal("accepted a report of another database")
	}
	profile := func(name string) store.ParentalProfile {
		return store.NormalizeParentalProfile(store.ParentalProfile{Name: name})
	}
	if err = s.SaveParentalRuntime(store.ParentalRuntimeState{Profiles: map[string]store.ParentalProfile{"main": profile("Main"), "kid": profile("Kid")}}); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"kid", "main"} { // the second one is no conflict
		if got, err := ResolveSpotifyReport(s, bytes.NewReader(raw), user, "account"); err != nil || got.Imported != 1 {
			t.Fatalf("%s: %+v %v", user, got, err)
		}
		if p, found, err := s.LoadProgress("spotify", store.ProfileProgressAccount(user, "spotify", "account"), uri); err != nil || !found || p.PositionMS != 30000 {
			t.Fatalf("%s: %+v %v %v", user, p, found, err)
		}
	}
	if _, found, _ := s.LoadProgress("spotify", "account", uri); found {
		t.Fatal("position visible without a profile")
	}
	if _, err = ResolveSpotifyReport(s, bytes.NewReader(raw), "old", "account"); err == nil {
		t.Fatal("accepted a user who was not migrated")
	}
}
