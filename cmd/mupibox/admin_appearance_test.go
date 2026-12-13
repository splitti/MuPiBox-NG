package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Admin appearance is a browser-local preference and must not change the
// selected player theme stored in SQLite or the on-device preview.
func TestAdminAppearanceToggleAssets(t *testing.T) {
	root := filepath.Join("..", "..", "webui", "static", "admin")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	html := read("index.html")
	for _, part := range []string{
		`id="admin-appearance-toggle"`,
		`href="/admin/appearance.css"`,
		`mupibox-admin-appearance`,
		`dataset.adminAppearance="light"`,
	} {
		if !strings.Contains(html, part) {
			t.Errorf("index.html missing %q", part)
		}
	}
	js := read("admin.js")
	for _, part := range []string{
		"const ADMIN_APPEARANCE_KEY='mupibox-admin-appearance'",
		"function setAdminAppearance(mode)",
		"localStorage.setItem(ADMIN_APPEARANCE_KEY,mode)",
		"updateAdminAppearanceToggle();",
		"function syncAdminPresentationTheme()",
	} {
		if !strings.Contains(js, part) {
			t.Errorf("admin.js missing %q", part)
		}
	}
	css := read("appearance.css")
	for _, part := range []string{
		`html[data-admin-appearance="light"]`,
		`html[data-theme="admin-mobile"][data-admin-appearance="light"]`,
		`.admin-appearance-toggle:focus-visible`,
		`html[data-admin-appearance="light"] #admin-nav`,
		`html[data-admin-appearance="light"] .admin-header #state`,
		`html[data-admin-appearance="light"] .admin-group-nav`,
	} {
		if !strings.Contains(css, part) {
			t.Errorf("appearance.css missing %q", part)
		}
	}
	sw := read("sw.js")
	if !strings.Contains(sw, `'/admin/appearance.css'`) {
		t.Error("new CSS must be included in offline PWA cache")
	}
	for _, lang := range []string{"de", "en", "es", "fr", "it", "nl", "sv"} {
		var translation map[string]string
		if err := json.Unmarshal([]byte(read(filepath.Join("locales", lang+".json"))), &translation); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"admin_appearance_switch_light", "admin_appearance_switch_dark"} {
			if translation[key] == "" {
				t.Errorf("%s missing %s", lang, key)
			}
		}
	}
}
