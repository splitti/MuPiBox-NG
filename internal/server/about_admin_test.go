package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestAboutInfoUsesShippedLegalDocuments(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"LICENSE":                 "# PolyForm Noncommercial License 1.0.0\n\nTest license body.",
		"NOTICE":                  "test notice",
		"THIRD_PARTY_NOTICES.txt": "test third party",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "LICENSES"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "LICENSES", "font.txt"), []byte("font license"), 0644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MUPIBOX_LEGAL_ROOT", dir)

	api := &API{Version: "0.1.0-alpha.1"}
	rec := httptest.NewRecorder()
	api.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/admin/about", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["version"] != "0.1.0-alpha.1" ||
		body["license_name"] != "PolyForm Noncommercial License 1.0.0" ||
		body["license"] != "# PolyForm Noncommercial License 1.0.0\n\nTest license body." || body["notice"] != "test notice" ||
		body["third_party_notices"] != "test third party" {
		t.Fatalf("unexpected about response: %#v", body)
	}
	sounds, ok := body["notification_sounds"].([]any)
	if !ok || len(sounds) != 6 {
		t.Fatalf("about page must enumerate all six notification licenses: %#v", body["notification_sounds"])
	}
	seen := make(map[string]bool)
	for _, item := range sounds {
		sound, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("invalid sound license entry: %#v", item)
		}
		id, _ := sound["id"].(string)
		if seen[id] || id == "" || sound["license"] != "CC0 1.0" || sound["author"] == "" {
			t.Fatalf("invalid or duplicate licensed sound: %#v", sound)
		}
		seen[id] = true
		if id == "notification_bubble_pop" && sound["source_url"] != "https://freesound.org/people/arttim/sounds/733264/" {
			t.Fatalf("missing original Freesound attribution: %#v", sound)
		}
	}
	licenseTexts, ok := body["license_texts"].(map[string]any)
	if !ok || licenseTexts["font.txt"] != "font license" {
		t.Fatalf("license texts missing from about response: %#v", body["license_texts"])
	}
}

func TestLicenseDisplayName(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"# PolyForm Noncommercial License 1.0.0\n\nTerms", "PolyForm Noncommercial License 1.0.0"},
		{"MuPiBox-NG Personal Use License 1.0\n\nTerms", "MuPiBox-NG Personal Use License 1.0"},
		{"  \n", "See LICENSE"},
	} {
		if got := licenseDisplayName(tc.text); got != tc.want {
			t.Fatalf("licenseDisplayName = %q, want %q", got, tc.want)
		}
	}
}
