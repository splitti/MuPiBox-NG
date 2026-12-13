package store

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func rawSetting(t *testing.T, s *Store, key string) map[string]any {
	t.Helper()
	var raw string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var value map[string]any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

// A newer release (or another branch) wrote settings this build does not
// know. Saving from here must keep them, nested ones included.
func TestSavingBoxSettingsKeepsFieldsOfNewerReleases(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SaveBoxSettings(defaultBoxSettingsForTest()); err != nil {
		t.Fatal(err)
	}
	doc := rawSetting(t, s, "box.settings")
	doc["gallery_future"] = map[string]any{"immich_url": "http://fixture-media.local:2283", "albums": []any{"a1", "a2"}, "big": json.Number("9007199254740993")}
	doc["display"].(map[string]any)["screensaver_future_album"] = "immich:a1"
	raw, _ := json.Marshal(doc)
	if _, err := s.db.Exec(`UPDATE settings SET value=? WHERE key='box.settings'`, string(raw)); err != nil {
		t.Fatal(err)
	}
	s.invalidateBoxSettingsCache()

	loaded, ok, err := s.LoadBoxSettings()
	if err != nil || !ok {
		t.Fatalf("load: %v %v", ok, err)
	}
	loaded.Language = "en"
	if err := s.SaveBoxSettings(loaded); err != nil {
		t.Fatal(err)
	}
	stored := rawSetting(t, s, "box.settings")
	if stored["language"] != "en" {
		t.Fatalf("known change lost: %v", stored["language"])
	}
	future, _ := stored["gallery_future"].(map[string]any)
	if future == nil || future["immich_url"] != "http://fixture-media.local:2283" || len(future["albums"].([]any)) != 2 {
		t.Fatalf("unknown top-level section lost: %#v", stored["gallery_future"])
	}
	if stored["display"].(map[string]any)["screensaver_future_album"] != "immich:a1" {
		t.Fatalf("unknown nested field lost: %#v", stored["display"])
	}
	var exact string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key='box.settings'`).Scan(&exact)
	if !strings.Contains(exact, "9007199254740993") {
		t.Fatal("large number changed while being preserved")
	}
}

func TestSavingNASMountsKeepsUnknownFieldsPerShareOnly(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mounts := []NASMount{
		{ID: "nas-a", Name: "A", Server: "nas", Share: "Musik", AuthMode: "guest", Enabled: true, MediaPaths: []string{"Hörbücher"}},
		{ID: "nas-b", Name: "B", Server: "nas", Share: "Fotos", AuthMode: "guest", Enabled: true},
	}
	if err := s.SaveNASMounts(mounts); err != nil {
		t.Fatal(err)
	}
	var list []map[string]any
	var raw string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, nasMountsSettingsKey).Scan(&raw)
	_ = json.Unmarshal([]byte(raw), &list)
	list[0]["future_photo_dirs"] = []any{"Fotos/2026"}
	list[1]["future_photo_dirs"] = []any{"Urlaub"}
	updated, _ := json.Marshal(list)
	_, _ = s.db.Exec(`UPDATE settings SET value=? WHERE key=?`, string(updated), nasMountsSettingsKey)

	loaded, err := s.LoadNASMounts()
	if err != nil {
		t.Fatal(err)
	}
	// Remove share B, clear A's music folders (a known omitempty field).
	loaded = loaded[:1]
	loaded[0].MediaPaths = nil
	if err := s.SaveNASMounts(loaded); err != nil {
		t.Fatal(err)
	}
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, nasMountsSettingsKey).Scan(&raw)
	list = nil
	_ = json.Unmarshal([]byte(raw), &list)
	if len(list) != 1 {
		t.Fatalf("removed share resurrected: %s", raw)
	}
	if dirs, _ := list[0]["future_photo_dirs"].([]any); len(dirs) != 1 || dirs[0] != "Fotos/2026" {
		t.Fatalf("unknown share field lost: %s", raw)
	}
	if _, present := list[0]["media_paths"]; present {
		t.Fatalf("deliberately cleared known field came back: %s", raw)
	}
}

func TestPreserveUnknownJSONLeavesDocumentsWithoutExtrasUntouched(t *testing.T) {
	type doc struct {
		A string `json:"a"`
		B int    `json:"b,omitempty"`
	}
	next := []byte(`{"a":"x"}`)
	if got := preserveUnknownJSON([]byte(`{"a":"old","b":3}`), next, reflect.TypeOf(doc{})); string(got) != string(next) {
		t.Fatalf("known-only document rewritten: %s", got)
	}
	if got := preserveUnknownJSON([]byte(`kaputt`), next, reflect.TypeOf(doc{})); string(got) != string(next) {
		t.Fatalf("corrupt previous document must be replaced: %s", got)
	}
	// Case-insensitive like encoding/json: "A" is the known field a.
	if got := preserveUnknownJSON([]byte(`{"A":"old"}`), next, reflect.TypeOf(doc{})); string(got) != string(next) {
		t.Fatalf("differently cased known key duplicated: %s", got)
	}
}
