package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTidalMusicAssistantSourceClassification(t *testing.T) {
	tests := []struct {
		name, source, uri string
		want              bool
	}{
		{"tidal domain", "tidal", "tidal://album/123", true},
		{"tidal instance", "tidal--account123", "tidal://playlist/123", true},
		{"tidal uri without source", "", "tidal://album/123", true},
		{"spotify provider", "spotify--test", "spotify://album/123", false},
		{"library uri", "library", "library://album/123", false},
		{"fake prefix", "tidal-mock", "tidal-mock://album/123", false},
		{"wrong URI", "library", "tidal.evil://album/123", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := tidalMAItem(externalSearchItem{Source: tc.source, ProviderURI: tc.uri}); got != tc.want {
				t.Fatalf("source=%q uri=%q: got %v want %v", tc.source, tc.uri, got, tc.want)
			}
		})
	}
}

func TestTidalMusicAssistantSearchFiltersMixedProviders(t *testing.T) {
	var requests int
	ma := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api" || r.Header.Get("Authorization") != "Bearer ma-token" {
			t.Errorf("unexpected MA path/auth: %s / %s", r.URL.Path, r.Header.Get("Authorization"))
		}
		var req struct {
			Command string         `json:"command"`
			Args    map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Command != "music/search" || req.Args["search_query"] != "Testalbum" {
			t.Errorf("unexpected search request: %#v", req)
		}
		providers, ok := req.Args["providers"].([]any)
		if !ok || len(providers) != 1 || providers[0] != "tidal" {
			t.Errorf("TIDAL must be scoped to MA provider domain: %#v", req.Args["providers"])
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"artists":[],"albums":[
			{"item_id":"a1","provider":"tidal--main","name":"TIDAL Album","uri":"tidal://album/a1","media_type":"album"},
			{"item_id":"s1","provider":"spotify--main","name":"Spotify Album","uri":"spotify://album/s1","media_type":"album"},
			{"item_id":"l1","provider":"library","name":"Library Album","uri":"library://album/l1","media_type":"album"}
		],"tracks":[],"playlists":[]}`))
	}))
	defer ma.Close()
	api, db := externalMediaTestAPI(t)
	setExternalSettings(t, db, "music-assistant", ma.URL, "ma-token")
	w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/tidal/music-assistant/search?q=Testalbum", "")
	if w.Code != http.StatusOK {
		t.Fatalf("search HTTP %d: %s", w.Code, w.Body.String())
	}
	var payload struct {
		Items []externalSearchItem `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Items) != 1 || payload.Items[0].Name != "TIDAL Album" ||
		payload.Items[0].Provider != "music-assistant" || payload.Items[0].Source != "tidal--main" {
		t.Fatalf("unexpected TIDAL-only result %#v", payload.Items)
	}
	if requests != 1 {
		t.Fatalf("unexpected MA request count %d", requests)
	}
}

func TestTidalMusicAssistantSearchRequiresEnabledProvider(t *testing.T) {
	api, _ := externalMediaTestAPI(t)
	for _, query := range []string{"Test", "a", strings.Repeat("x", 151)} {
		w := ttsRequest(t, api.Handler(), http.MethodGet, "/api/admin/tidal/music-assistant/search?q="+query, "")
		if w.Code == http.StatusOK {
			t.Fatalf("search %q must be rejected while MA disabled", query)
		}
	}
}
