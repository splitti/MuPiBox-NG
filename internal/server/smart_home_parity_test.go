package server

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/jpeg"
	"image/png"
	"mupibox/internal/store"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSmartHomeCommandCatalogParity(t *testing.T) {
	for _, c := range smartCommands {
		if c.Command == "/help" {
			continue
		}
		text := c.Command
		if c.Example != "" {
			text += " " + c.Example
		}
		name, _ := smartCommandAction(text)
		action, ok := (&API{}).smartHomeActionFor(name)
		if !ok || action.scope != c.Scope {
			t.Fatalf("%s scope: %s %s", text, name, action.scope)
		}
	}
	config := telegramSettings{Control: true}
	help := smartCommandHelp(config.allows, true)
	if !strings.Contains(help, "/play") || strings.Contains(help, "/shutdown") || strings.Contains(help, "/extend") || strings.Contains(help, "/screen") {
		t.Fatal(help)
	}
	for _, text := range []string{"/play unexpected", "/limit set mon -1", "/gameextend 241", "/vol 101", "/quietnow 1441"} {
		if name, _ := smartCommandAction(text); name != "" {
			t.Fatal(text)
		}
	}
}
func TestSmartHomeAppScopes(t *testing.T) {
	db, e := store.Open(":memory:")
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	a := &API{Store: db}
	mux := http.NewServeMux()
	a.registerAppSmartHomeRoutes(mux)
	a.registerAppScreenshotRoutes(mux)
	control, _ := randomAppToken()
	parent, _ := randomAppToken()
	if _, e = db.CreateScopedAppPairing("control", control, "control"); e != nil {
		t.Fatal(e)
	}
	if _, e = db.CreateScopedAppPairing("parent", parent, "parent"); e != nil {
		t.Fatal(e)
	}
	call := func(method, path, body, token string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := call("GET", "/api/app/actions", "", ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	for _, tc := range []struct {
		token string
		want  bool
	}{{control, false}, {parent, true}} {
		w := call("GET", "/api/app/actions", "", tc.token)
		if w.Code != 200 || strings.Contains(w.Body.String(), `"command":"/extend"`) != tc.want || strings.Contains(w.Body.String(), `"command":"/screen"`) != tc.want {
			t.Fatal(w.Code, w.Body.String())
		}
	}
	if w := call("POST", "/api/app/actions/run", `{"command":"/extend 15"}`, control); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/api/app/actions/run", `{"command":"/shutdown"}`, parent); w.Code != 409 {
		t.Fatal(w.Code)
	}
	if w := call("POST", "/api/app/screenshot/start", "{}", control); w.Code != 403 {
		t.Fatal(w.Code)
	}
}
func TestSmartHomeScreenshotGuard(t *testing.T) {
	a := &API{}
	a.powerState.setUIStage("off")
	if _, e := a.smartCaptureScreenshot(context.Background()); e == nil {
		t.Fatal("display off allowed")
	}
	a.powerState.setUIStage("awake")
	if _, e := a.issueAppPairingCode("parent"); e != nil {
		t.Fatal(e)
	}
	if _, e := a.smartCaptureScreenshot(context.Background()); e == nil {
		t.Fatal("pairing allowed")
	}
	a.appPairingMu.Lock()
	a.appPairingChallenge = appPairingChallenge{}
	a.appPairingMu.Unlock()
	a.haV1DisplayMessage("Pair", "code", time.Minute)
	if _, e := a.smartCaptureScreenshot(context.Background()); e == nil {
		t.Fatal("HA pairing allowed")
	}
	var b bytes.Buffer
	if e := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 1200, 800))); e != nil {
		t.Fatal(e)
	}
	raw, e := smartScreenshotJPEG(b.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := jpeg.DecodeConfig(bytes.NewReader(raw))
	if e != nil || cfg.Width > 960 || len(raw) > 100*1024 {
		t.Fatal(cfg, e)
	}
	if _, e = smartScreenshotJPEG([]byte("invalid")); e == nil {
		t.Fatal("invalid image accepted")
	}
}
func TestSmartHomeRemoteCatalogBound(t *testing.T) {
	data, e := json.Marshal(map[string]any{"commands": smartCommandCatalog(func(string) bool { return true })})
	if e != nil || len(data) > 12*1024 {
		t.Fatal(len(data), e)
	}
}
