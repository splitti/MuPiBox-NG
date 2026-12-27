package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommunityLinkValidation(t *testing.T) {
	allowed := []communityLink{{Title: "Song Maker", URL: "https://musiclab.chromeexperiments.com/Song-Maker/"}, {Title: "HA dashboard", URL: "http://192.168.249.10:8123/lovelace/0"}}
	for _, l := range allowed {
		if _, err := validateCommunityLink(l); err != nil {
			t.Fatalf("%v rejected: %v", l, err)
		}
	}
	invalid := []string{"javascript:alert(1)", "file:///etc/passwd", (&url.URL{Scheme: "https", User: url.UserPassword("user", "secret"), Host: "example.org"}).String(), "http://example.org", "http://8.8.8.8", "https://x.org/#fragment", "https://e.org/\nBad", "//example.org", "https://", "https://example.org\\@evil.test"}
	for _, raw := range invalid {
		if _, err := validateCommunityLink(communityLink{Title: "Test", URL: raw}); err == nil {
			t.Errorf("accepted unsafe URL %q", raw)
		}
	}
	if _, err := validateCommunityLinks(communityLinksConfig{AllowedURLs: []string{allowed[0].URL}, Favorites: []communityLink{allowed[0], allowed[0]}}); err == nil {
		t.Fatal("duplicate not rejected")
	}
}
func TestCommunityLinkFavoriteRequiresWhitelist(t *testing.T) {
	if _, err := validateCommunityLinks(communityLinksConfig{Favorites: []communityLink{{Title: "Home", URL: "https://example.org"}}}); err == nil {
		t.Fatal("unapproved favorite accepted")
	}
	cfg, err := validateCommunityLinks(communityLinksConfig{AllowedURLs: []string{"https://example.org"}, Favorites: []communityLink{{Title: "Home", URL: "https://example.org"}}})
	if err != nil || len(cfg.Favorites) != 1 {
		t.Fatalf("valid favorite rejected: %v", err)
	}
}
func TestChildHAAllowlistAndNoTokenLeak(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	var actionCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-secret" {
			t.Errorf("missing/incorrect token")
			w.WriteHeader(403)
			return
		}
		if r.URL.Path == "/api/states" {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`[{"entity_id":"light.kinderzimmer","state":"on"},{"entity_id":"lock.eingang","state":"unlocked"}]`))
			return
		}
		if r.URL.Path == "/api/services/light/turn_off" {
			actionCalls++
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte("[]"))
			return
		}
		t.Errorf("unexpected target route %s", r.URL.Path)
		w.WriteHeader(404)
	}))
	defer server.Close()
	cfg := childHAConfig{Enabled: true, URL: server.URL, Token: "test-secret", Entities: []childHAEntity{{ID: "light.kinderzimmer", Name: "Licht", Actions: []string{"turn_off"}}}}
	if err := saveChildHAConfig(cfg); err != nil {
		t.Fatal(err)
	}
	a := &API{}
	rec := httptest.NewRecorder()
	a.pluginChildHA(rec, httptest.NewRequest("GET", "/local", nil), "homeassistant.list", nil)
	if rec.Code != 200 {
		t.Fatalf("list %d: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "test-secret") || strings.Contains(body, "lock.eingang") {
		t.Fatalf("leaked secret/unapproved entity: %s", body)
	}
	if !strings.Contains(body, "light.kinderzimmer") {
		t.Fatal("missing approved entity")
	}
	rec = httptest.NewRecorder()
	a.pluginChildHA(rec, httptest.NewRequest("POST", "/local", nil), "homeassistant.command", json.RawMessage(`{"entity_id":"lock.eingang","action":"turn_on"}`))
	if rec.Code != 403 || actionCalls != 0 {
		t.Fatalf("unapproved command: %d calls %d", rec.Code, actionCalls)
	}
	rec = httptest.NewRecorder()
	a.pluginChildHA(rec, httptest.NewRequest("POST", "/local", nil), "homeassistant.command", json.RawMessage(`{"entity_id":"light.kinderzimmer","action":"turn_off"}`))
	if rec.Code != 200 || actionCalls != 1 {
		t.Fatalf("approved command: %d calls %d %s", rec.Code, actionCalls, rec.Body.String())
	}
	data, err := os.ReadFile(filepath.Join(pluginAppManager().Root, "integrations", "homeassistant.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "test-secret") {
		t.Fatal("HA token wasn't persisted")
	}
}
func TestChildHAValidationBlocksPublicAndDangerousServices(t *testing.T) {
	for _, url := range []string{"https://example.com", "http://169.254.169.254", "file:///etc/passwd", "http://127.0.0.1:8123/api/states"} {
		_, err := validateChildHAConfig(childHAConfig{URL: url})
		if err == nil {
			t.Errorf("accepted unsafe Home Assistant URL %s", url)
		}
	}
	for _, ent := range []childHAEntity{{ID: "lock.front_door", Actions: []string{"turn_on"}}, {ID: "scene.night", Actions: []string{"turn_off"}}, {ID: "light.room", Actions: []string{"unlock"}}} {
		_, err := validateChildHAConfig(childHAConfig{Entities: []childHAEntity{ent}})
		if err == nil {
			t.Errorf("accepted unsafe entity %+v", ent)
		}
	}
}
