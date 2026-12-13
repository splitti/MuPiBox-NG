package webui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
)

func TestAdminVersionedHTMLAndAssets(t *testing.T) {
	h := Handler()
	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		recorder := httptest.NewRecorder()
		h.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != 200 {
			t.Fatalf("GET %s: %d", path, recorder.Code)
		}
		return recorder
	}
	version := strings.TrimSpace(get("/admin/version").Body.String())
	if !regexp.MustCompile(`^[a-f0-9]{16}$`).MatchString(version) {
		t.Fatalf("bad build version %q", version)
	}
	if get("/admin/version").Header().Get("Cache-Control") != "no-store" {
		t.Fatal("version endpoint must not be cached")
	}
	for _, path := range []string{"/admin/", "/admin/index.html"} {
		response := get(path)
		page := response.Body.String()
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s must not be cached", path)
		}
		if !strings.Contains(page, `<meta name="mupibox-admin-version" content="`+version+`">`) {
			t.Errorf("%s does not advertise the running version", path)
		}
		for _, file := range []string{"admin.js", "effects-preview.js", "gpio-inventory.js", "gpio-inventory.css", "donations.js", "classic-navigation.js", "battery-history.js", "admin.css", "themes.css", "appearance.css", "classic-navigation.css", "manifest.webmanifest"} {
			if !strings.Contains(page, `"/admin/`+file+`?v=`+version+`"`) {
				t.Errorf("%s not versioned: %s", path, file)
			}
		}
	}
	for _, path := range []string{"/admin/admin.js?v=" + version, "/admin/effects-preview.js?v=" + version, "/admin/gpio-inventory.js?v=" + version, "/admin/gpio-inventory.css?v=" + version, "/admin/donations.js?v=" + version, "/admin/classic-navigation.css?v=" + version, "/admin/sw.js"} {
		if get(path).Body.Len() == 0 {
			t.Errorf("empty asset %s", path)
		}
	}
}

// Spotify does not expose an Autoplay preference endpoint. Keep the UI
// informative instead of suggesting that we can detect or change the setting.
func TestSpotifyAutoplaySetupInformationInAllLanguages(t *testing.T) {
	h := Handler()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/admin/index.html", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin HTML: %d", rec.Code)
	}
	page := rec.Body.String()
	for _, marker := range []string{
		`class="spotify-autoplay-info"`,
		`data-i18n="spotify_autoplay_status"`,
		`data-i18n="spotify_autoplay_check"`,
		`data-i18n="spotify_autoplay_scope"`,
		`https://support.spotify.com/article/autoplay/`,
	} {
		if !strings.Contains(page, marker) {
			t.Errorf("missing Spotify Autoplay setup info %q", marker)
		}
	}
	keys := []string{
		"spotify_autoplay_title", "spotify_autoplay_status",
		"spotify_autoplay_check", "spotify_autoplay_help",
		"spotify_autoplay_scope",
	}
	if !strings.Contains(page, "Wichtig: Spotify Autoplay deaktivieren") ||
		!strings.Contains(page, "MuPiBox verhindert das nicht selbst") {
		t.Fatal("Spotify setup must recommend disabling Autoplay, without promising an NG workaround")
	}
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "sv"} {
		raw, err := content.ReadFile("static/admin/locales/" + lang + ".json")
		if err != nil {
			t.Fatalf("read %s: %v", lang, err)
		}
		var messages map[string]string
		if err := json.Unmarshal(raw, &messages); err != nil {
			t.Fatalf("%s JSON: %v", lang, err)
		}
		for _, key := range keys {
			if strings.TrimSpace(messages[key]) == "" {
				t.Errorf("%s missing translation %q", lang, key)
			}
		}
	}
}
