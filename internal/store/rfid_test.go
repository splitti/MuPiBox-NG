package store

import (
	"errors"
	"testing"
	"time"
)

func openRFIDTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestCreateRFIDBindingNormalizesUIDAndPersists(t *testing.T) {
	s := openRFIDTestStore(t)
	b, err := s.CreateRFIDBinding("reader-1", " a1:b2-c3 ", "local-folder", "folder-xyz")
	if err != nil {
		t.Fatal(err)
	}
	if b.TagUID != "A1B2C3" {
		t.Fatalf("expected normalized UID A1B2C3, got %q", b.TagUID)
	}
	found, ok, err := s.GetRFIDBindingByTagUID("a1b2c3")
	if err != nil || !ok {
		t.Fatalf("expected to find the binding by a differently-cased UID, ok=%v err=%v", ok, err)
	}
	if found.TargetID != "folder-xyz" || found.TargetType != "local-folder" {
		t.Fatalf("unexpected binding: %#v", found)
	}
}

func TestCreateRFIDBindingRejectsDuplicateTagUID(t *testing.T) {
	s := openRFIDTestStore(t)
	if _, err := s.CreateRFIDBinding("reader-1", "AABBCC", "local-folder", "folder-1"); err != nil {
		t.Fatal(err)
	}
	// Same tag, different (conflicting) target -- must be rejected outright,
	// not silently overwrite the first binding.
	if _, err := s.CreateRFIDBinding("reader-1", "AABBCC", "local-folder", "folder-2"); err == nil {
		t.Fatal("expected an error creating a second binding for the same tag_uid")
	}
	binding, ok, err := s.GetRFIDBindingByTagUID("AABBCC")
	if err != nil || !ok || binding.TargetID != "folder-1" {
		t.Fatalf("expected the original binding to remain unchanged, got %#v ok=%v err=%v", binding, ok, err)
	}
}

func TestCreateRFIDBindingRejectsInvalidInput(t *testing.T) {
	s := openRFIDTestStore(t)
	cases := []struct{ tagUID, targetType, targetID string }{
		{"", "local-folder", "x"},
		{"AABBCC", "carrier-pigeon", "x"},
		{"AABBCC", "local-folder", ""},
		{"NOT-HEX-ZZZZ", "local-folder", "x"},
	}
	for _, c := range cases {
		if _, err := s.CreateRFIDBinding("", c.tagUID, c.targetType, c.targetID); err == nil {
			t.Fatalf("expected an error for %#v", c)
		}
	}
}

func TestUpdateRFIDBindingChangesTargetOnSameRow(t *testing.T) {
	s := openRFIDTestStore(t)
	created, err := s.CreateRFIDBinding("reader-1", "AABBCC", "local-folder", "folder-1")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := s.UpdateRFIDBinding(created.ID, "spotify-album", "album-42")
	if err != nil {
		t.Fatal(err)
	}
	if updated.ID != created.ID {
		t.Fatalf("expected the same row id, got %q vs %q", updated.ID, created.ID)
	}
	if updated.TargetType != "spotify-album" || updated.TargetID != "album-42" {
		t.Fatalf("unexpected updated binding: %#v", updated)
	}
	all, err := s.ListRFIDBindings()
	if err != nil || len(all) != 1 {
		t.Fatalf("expected exactly one binding after update, got %d err=%v", len(all), err)
	}
}

func TestUpdateRFIDBindingFailsForUnknownID(t *testing.T) {
	s := openRFIDTestStore(t)
	if _, err := s.UpdateRFIDBinding("rfid-does-not-exist", "local-folder", "x"); err == nil {
		t.Fatal("expected an error updating a nonexistent binding")
	}
}

func TestDeleteRFIDBindingRemovesItAndIsIdempotent(t *testing.T) {
	s := openRFIDTestStore(t)
	created, err := s.CreateRFIDBinding("reader-1", "AABBCC", "local-folder", "folder-1")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRFIDBinding(created.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.GetRFIDBindingByTagUID("AABBCC"); err != nil || ok {
		t.Fatalf("expected the binding to be gone, ok=%v err=%v", ok, err)
	}
	if err := s.DeleteRFIDBinding(created.ID); err != nil {
		t.Fatalf("deleting an already-deleted binding must be a no-op, got %v", err)
	}
}

func TestGetRFIDBindingByTagUIDReportsNotFoundForUnknownTag(t *testing.T) {
	s := openRFIDTestStore(t)
	_, ok, err := s.GetRFIDBindingByTagUID("DEADBEEF")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("expected found=false for an unbound tag")
	}
}

func TestCreateRFIDBindingRejectsSpotifyArtistTarget(t *testing.T) {
	s := openRFIDTestStore(t)
	if _, err := s.CreateRFIDBinding("", "AABBCC", "spotify-artist", "artist-1"); err == nil {
		t.Fatal("expected an error creating a new binding targeting a spotify artist")
	}
}

func TestUpdateRFIDBindingRejectsRetargetToSpotifyArtist(t *testing.T) {
	s := openRFIDTestStore(t)
	created, err := s.CreateRFIDBinding("", "AABBCC", "local-folder", "folder-1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRFIDBinding(created.ID, "spotify-artist", "artist-1"); err == nil {
		t.Fatal("expected an error retargeting an existing binding to a spotify artist")
	}
	// The binding itself must be unchanged after the rejected update.
	unchanged, err := s.GetRFIDBindingByID(created.ID)
	if err != nil || unchanged.TargetType != "local-folder" || unchanged.TargetID != "folder-1" {
		t.Fatalf("expected the binding to remain untouched, got %#v err=%v", unchanged, err)
	}
}

func TestCreateRFIDBindingAllowsAlbumAndPlaylistButNotArtist(t *testing.T) {
	s := openRFIDTestStore(t)
	if _, err := s.CreateRFIDBinding("", "AAAA01", "spotify-album", "album-1"); err != nil {
		t.Fatalf("expected album to be bindable, got %v", err)
	}
	if _, err := s.CreateRFIDBinding("", "AAAA02", "spotify-playlist", "playlist-1"); err != nil {
		t.Fatalf("expected playlist to be bindable, got %v", err)
	}
	if _, err := s.CreateRFIDBinding("", "AAAA03", "spotify-artist", "artist-1"); err == nil {
		t.Fatal("expected artist to remain rejected")
	}
}

func TestBindableRFIDTargetType(t *testing.T) {
	cases := map[string]bool{
		"local-folder": true, "navigation-row": true, "spotify-album": true, "spotify-playlist": true,
		"radio-station": true, "ard-sounds-episode": true,
		"spotify-artist": false, "carrier-pigeon": false,
	}
	for target, want := range cases {
		if got := BindableRFIDTargetType(target); got != want {
			t.Fatalf("BindableRFIDTargetType(%q) = %v, want %v", target, got, want)
		}
	}
}

// TestLegacyArtistBindingRemainsReadable simulates a binding created before
// the artist-exclusion rule existed (inserted directly, bypassing
// CreateRFIDBinding's validation, the way a pre-existing database row
// would already be on disk). It must keep reading/resolving exactly as
// before -- only NEW artist bindings are rejected, see
// bindableRFIDTargetTypes' doc comment.
func TestLegacyArtistBindingRemainsReadable(t *testing.T) {
	s := openRFIDTestStore(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := s.db.Exec(`INSERT INTO rfid_bindings(id,reader_id,tag_uid,target_type,target_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`,
		"rfid-legacy", nil, "FEEDACE0", "spotify-artist", "artist-legacy", now, now); err != nil {
		t.Fatal(err)
	}
	found, ok, err := s.GetRFIDBindingByTagUID("FEEDACE0")
	if err != nil || !ok {
		t.Fatalf("expected the legacy artist binding to still resolve, ok=%v err=%v", ok, err)
	}
	if found.TargetType != "spotify-artist" || found.TargetID != "artist-legacy" {
		t.Fatalf("unexpected legacy binding: %#v", found)
	}
	all, err := s.ListRFIDBindings()
	if err != nil || len(all) != 1 {
		t.Fatalf("expected the legacy binding to still appear in the list, got %d err=%v", len(all), err)
	}
}

func TestValidateBoxSettingsRejectsConflictingGPIOPins(t *testing.T) {
	settings := defaultBoxSettingsForTest()
	settings.Buttons = ButtonSettings{
		Enabled:   true,
		PlayPause: GPIOButtonPin{Pin: 17, PullMode: "up", DebounceMS: 50},
		Next:      GPIOButtonPin{Pin: 17, PullMode: "up", DebounceMS: 50}, // same pin as PlayPause
	}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("expected an error for two actions sharing the same GPIO pin")
	}
}

func TestValidateBoxSettingsAcceptsDistinctGPIOPinsAndUnconfiguredZero(t *testing.T) {
	settings := defaultBoxSettingsForTest()
	settings.Buttons = ButtonSettings{
		Enabled:   true,
		PlayPause: GPIOButtonPin{Pin: 17, PullMode: "up", DebounceMS: 50},
		Next:      GPIOButtonPin{Pin: 27, PullMode: "up", DebounceMS: 50},
		// Previous/VolumeUp/VolumeDown left at Pin==0 -- "not configured", must not conflict with anything.
	}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("expected valid settings, got %v", err)
	}
}

func TestValidateBoxSettingsRejectsInvalidGPIOPullMode(t *testing.T) {
	settings := defaultBoxSettingsForTest()
	settings.Buttons = ButtonSettings{Enabled: true, PlayPause: GPIOButtonPin{Pin: 17, PullMode: "sideways"}}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("expected an error for an invalid pull_mode")
	}
}

func TestValidateBoxSettingsRejectsOutOfRangeGPIOPin(t *testing.T) {
	settings := defaultBoxSettingsForTest()
	settings.Buttons = ButtonSettings{Enabled: true, PlayPause: GPIOButtonPin{Pin: 999, PullMode: "up"}}
	if err := ValidateBoxSettings(settings); err == nil {
		t.Fatal("expected an error for an out-of-range GPIO pin")
	}
}

func TestValidateBoxSettingsIgnoresGPIOWhenButtonsDisabled(t *testing.T) {
	settings := defaultBoxSettingsForTest()
	settings.Buttons = ButtonSettings{Enabled: false, PlayPause: GPIOButtonPin{Pin: 17, PullMode: "sideways"}}
	if err := ValidateBoxSettings(settings); err != nil {
		t.Fatalf("expected disabled buttons to skip GPIO validation entirely, got %v", err)
	}
}

func defaultBoxSettingsForTest() BoxSettings {
	return NormalizeBoxSettings(BoxSettings{
		Language: "de", AdminLanguage: "de",
		Audio:   AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display: DisplaySettings{Brightness: 80, UISize: "normal"},
		Theme:   "modern-dark",
	})
}

func TestCreateRFIDBindingAcceptsARDSoundsEpisodeTargetType(t *testing.T) {
	s := openRFIDTestStore(t)
	binding, err := s.CreateRFIDBinding("", "A1B2C3D4", "ard-sounds-episode", "urn:ard:episode:06ac57c24341a1b7")
	if err != nil {
		t.Fatalf("expected ARD Sounds episode RFID binding to be accepted, got %v", err)
	}
	if binding.TargetType != "ard-sounds-episode" || binding.TargetID != "urn:ard:episode:06ac57c24341a1b7" {
		t.Fatalf("unexpected binding: %#v", binding)
	}
}

func TestRebindRFIDBindingMovesToNewCard(t *testing.T) {
	s := openRFIDTestStore(t)
	created, err := s.CreateRFIDBinding("", "AABBCC", "local-folder", "folder-1")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.CreateRFIDBinding("", "DDEEFF", "local-folder", "folder-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RebindRFIDBinding(created.ID, "DDEEFF", "local-folder", "folder-1"); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("rebind onto a bound card: err=%v", err)
	}
	moved, err := s.RebindRFIDBinding(created.ID, "11:22:33", "local-folder", "folder-3")
	if err != nil {
		t.Fatal(err)
	}
	if moved.TagUID != "112233" || moved.ID != "rfid-112233" || moved.TargetID != "folder-3" {
		t.Fatalf("moved=%+v", moved)
	}
	if _, found, _ := s.GetRFIDBindingByTagUID("AABBCC"); found {
		t.Fatal("old card must be free after the move")
	}
	if _, err := s.CreateRFIDBinding("", "AABBCC", "local-folder", "folder-4"); err != nil {
		t.Fatalf("old card must be bindable again: %v", err)
	}
	if b, _ := s.GetRFIDBindingByID(other.ID); b.TargetID != "folder-2" {
		t.Fatalf("other binding changed: %+v", b)
	}
	if _, err := s.CreateRFIDBinding("", "DDEEFF", "local-folder", "x"); !errors.Is(err, ErrRFIDTagAlreadyBound) {
		t.Fatalf("duplicate create: err=%v", err)
	}
}

func TestCreateRFIDBindingAllowsAudibleBook(t *testing.T) {
	s := openRFIDTestStore(t)
	binding, err := s.CreateRFIDBinding("", "ABCDEF12", "audible-book", "B0TEST1234")
	if err != nil {
		t.Fatalf("expected a single Audible book to be bindable: %v", err)
	}
	if binding.TargetType != "audible-book" || binding.TargetID != "B0TEST1234" {
		t.Fatalf("unexpected Audible binding: %#v", binding)
	}
	found, ok, err := s.GetRFIDBindingByTagUID("ABCDEF12")
	if err != nil || !ok || found.TargetID != "B0TEST1234" {
		t.Fatalf("saved Audible book binding not found: %#v, %v", found, err)
	}
}
