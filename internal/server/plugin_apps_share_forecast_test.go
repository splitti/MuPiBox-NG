package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"mupibox/internal/store"
)

// A paired browser shows the weather and football apps like the box does
// (Plugins#164). Every other app stays without them.
func TestPairedBrowserReadsForecastAndFootball(t *testing.T) {
	t.Setenv("MUPIBOX_PLUGIN_APPS_DIR", t.TempDir())
	manager := pluginAppManager()
	db, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBoxSettings(store.NormalizeBoxSettings(store.BoxSettings{
		Language: "de", AdminLanguage: "de", Theme: "modern-dark",
		Audio:    store.AudioSettings{StartupVolume: 30, MaxVolume: 60},
		Display:  store.DisplaySettings{Brightness: 90},
		Services: store.ServiceSettings{Games: store.GamesServiceSettings{Enabled: true}},
	})); err != nil {
		t.Fatal(err)
	}
	a := &API{Store: db}
	bridge := func(id, method string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"method":"`+method+`"}`))
		a.handlePluginAppBridgeForView(w, r, manager, id, true, nil)
		return w
	}
	available := func(id string) map[string]bool {
		t.Helper()
		w := bridge(id, "host.capabilities")
		var caps struct {
			Methods []struct {
				Method    string
				Available bool
			}
		}
		if err := json.Unmarshal(w.Body.Bytes(), &caps); w.Code != 200 || err != nil {
			t.Fatal(id, w.Code, err, w.Body.String())
		}
		out := map[string]bool{}
		for _, m := range caps.Methods {
			out[m.Method] = m.Available
		}
		return out
	}
	for id, permissions := range map[string][]string{
		"community.mupi-weather":  {"weather", "storage", "audio"},
		"community.mupi-football": {"football", "storage"},
		"community.other":         {"storage"},
	} {
		if _, err := manager.Install(photoFixturePackage(t, id, permissions), permissions); err != nil {
			t.Fatal(id, err)
		}
	}
	for _, c := range []struct{ id, method, other string }{
		{"community.mupi-weather", "weather.forecast", "football.data"},
		{"community.mupi-football", "football.data", "weather.forecast"},
	} {
		// The browser speaks itself, for an app that may use sound.
		speaks := c.id == "community.mupi-weather"
		if caps := available(c.id); !caps[c.method] || caps[c.other] || caps["tts.speak"] != speaks || caps["audio.note"] {
			t.Errorf("%s: wrong capabilities: %v", c.id, caps)
		}
		// Not set up by the parents: the app's handler answers, not the filter.
		if w := bridge(c.id, c.method); w.Code == 200 || strings.Contains(w.Body.String(), "shared app session") ||
			strings.Contains(w.Body.String(), "permission not granted") {
			t.Errorf("%s: %d %s", c.id, w.Code, w.Body.String())
		}
		if w := bridge(c.id, c.other); w.Code != 403 {
			t.Errorf("%s may use %s: %d", c.id, c.other, w.Code)
		}
		if w := bridge("community.other", c.method); w.Code != 403 {
			t.Errorf("a foreign app may use %s: %d", c.method, w.Code)
		}
	}
	if caps := available("community.other"); caps["weather.forecast"] || caps["football.data"] {
		t.Error("a foreign app is offered forecasts")
	}
}
